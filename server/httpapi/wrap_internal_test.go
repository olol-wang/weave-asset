package httpapi

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// countingWriter 假装是「底层」的 ResponseWriter，分别记下走 ReadFrom 与 Write 的字节数。
type countingWriter struct {
	header  http.Header
	status  int
	viaRead int64
	viaWrite int64
}

func (w *countingWriter) Header() http.Header { return w.header }
func (w *countingWriter) WriteHeader(code int) { w.status = code }
func (w *countingWriter) Write(b []byte) (int, error) {
	w.viaWrite += int64(len(b))
	return len(b), nil
}
func (w *countingWriter) ReadFrom(r io.Reader) (int64, error) {
	n, err := io.Copy(io.Discard, r)
	w.viaRead += n
	return n, err
}

// TestStatusRecorderKeepsReadFrom 守「包一层访问日志不会丢掉 io.Copy 的优化路径」（审计 F-20）。
//
// ⚠️ 源必须是**不实现 `io.WriterTo`** 的 reader：`strings.Reader` 自带 `WriteTo`，
// `io.Copy` 会优先走它、根本轮不到目标的 `ReadFrom` —— 那样这条用例就没有分辨力了。
// `io.LimitReader` 返回的 `*io.LimitedReader` 只有 `Read`。
func TestStatusRecorderKeepsReadFrom(t *testing.T) {
	inner := &countingWriter{header: http.Header{}}
	rec := &statusRecorder{ResponseWriter: inner}

	n, err := io.Copy(rec, io.LimitReader(strings.NewReader("hello"), 5))
	if err != nil {
		t.Fatalf("io.Copy 失败: %v", err)
	}
	if n != 5 {
		t.Fatalf("复制了 %d 字节，期望 5", n)
	}
	if inner.viaRead != 5 {
		t.Errorf("底层 ReadFrom 只收到 %d 字节（Write 收到 %d）—— 优化路径被包丢了",
			inner.viaRead, inner.viaWrite)
	}
	if rec.statusCode() != http.StatusOK {
		t.Errorf("statusCode() = %d，期望 200", rec.statusCode())
	}
}

// TestStatusRecorderReadFromFallsBack 守住「底层**不是** ReaderFrom 时的退路」。
func TestStatusRecorderReadFromFallsBack(t *testing.T) {
	inner := httptest.NewRecorder()
	rec := &statusRecorder{ResponseWriter: inner}

	if _, err := io.Copy(rec, io.LimitReader(strings.NewReader("hello"), 5)); err != nil {
		t.Fatalf("io.Copy 失败: %v", err)
	}
	if inner.Body.String() != "hello" {
		t.Fatalf("body = %q，期望 hello", inner.Body.String())
	}
	if rec.statusCode() != http.StatusOK {
		t.Errorf("statusCode() = %d，期望 200", rec.statusCode())
	}
}

// collectAccess 把 AccessLog 收进一个带缓冲的 channel。
//
// ⚠️ 不能用「共享 slice ＋ 直接 append」：回调是在 **http.Server 的 goroutine** 里执行的，
// 测试 goroutine 直接读它就是数据竞争 —— `CGO_ENABLED=1 go test -race` 实测会报
// `TestWrapLogsPanickedRequest` 的 read/write race。channel 自带同步。
func collectAccess() (func(AccessLog), chan AccessLog) {
	ch := make(chan AccessLog, 8)
	return func(e AccessLog) { ch <- e }, ch
}

// drain 取走全部已到达的条目。
//
// ⚠️ 调用前必须先 `srv.Close()`：它会等所有连接 goroutine 结束，之后 channel 里
// 的数据才是完整的（否则可能读到 0 条，测出来的绿是假的）。
func drain(ch chan AccessLog) []AccessLog {
	var out []AccessLog
	for {
		select {
		case e := <-ch:
			out = append(out, e)
		default:
			return out
		}
	}
}

// TestWrapLogsPanickedRequest 是「panic 也要留一行访问日志」的回归探针。
//
// 旧实现的日志写在 `next.ServeHTTP` 之后 ⇒ handler panic 时那一行**根本执行不到**，
// 而 http.Server 会 recover 并直接断开连接 ⇒ 这次请求在访问日志里完全消失
// （复审发现的既有缺口）。
func TestWrapLogsPanickedRequest(t *testing.T) {
	record, entries := collectAccess()
	h := &handler{requestLog: record}
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })

	srv := httptest.NewUnstartedServer(h.wrap(next))
	// http.Server 会把 panic 打到 ErrorLog；测试里静音，避免污染输出。
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.Start()

	// 客户端看到的是连接被重置（预期）—— 这里只关心服务端有没有留下日志。
	resp, err := http.Get(srv.URL + "/api/v1/assets")
	if err == nil {
		resp.Body.Close()
	}
	// ⚠️ 必须**先关**（会等连接 goroutine 结束）再断言，否则可能读到 0 条。
	srv.Close()

	got := drain(entries)
	if len(got) != 1 {
		t.Fatalf("panic 请求应恰好记一行访问日志，实际 %d 行：%+v", len(got), got)
	}
	entry := got[0]
	if !entry.Panicked {
		t.Error("Panicked = false，期望 true")
	}
	if entry.Status != http.StatusInternalServerError {
		t.Errorf("Status = %d，期望 500", entry.Status)
	}
	if entry.Path != "/api/v1/assets" {
		t.Errorf("Path = %q", entry.Path)
	}
	if entry.RequestID == "" {
		t.Error("RequestID 为空 —— 排障时无法与其它日志串联")
	}
}

// TestWrapLogsNormalRequestOnce 守住「正常请求只记一行、且不带 Panicked」。
func TestWrapLogsNormalRequestOnce(t *testing.T) {
	record, entries := collectAccess()
	h := &handler{requestLog: record}
	srv := httptest.NewServer(h.wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))

	resp, err := http.Get(srv.URL + "/api/v1/assets")
	if err != nil {
		srv.Close()
		t.Fatalf("请求失败: %v", err)
	}
	resp.Body.Close()
	srv.Close()

	got := drain(entries)
	if len(got) != 1 {
		t.Fatalf("正常请求应只记一行，实际 %d 行", len(got))
	}
	if got[0].Panicked || got[0].Status != http.StatusNoContent {
		t.Fatalf("日志 = %+v，期望 status=204 且 Panicked=false", got[0])
	}
}
