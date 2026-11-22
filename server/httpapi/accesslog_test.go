package httpapi_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/httpapi"
)

// accessLogSink 收集访问日志。httptest 的 handler 在别的 goroutine 里回调 ⇒ 必须加锁。
type accessLogSink struct {
	mu      sync.Mutex
	entries []httpapi.AccessLog
}

func (s *accessLogSink) add(e httpapi.AccessLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, e)
}

func (s *accessLogSink) snapshot() []httpapi.AccessLog {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]httpapi.AccessLog(nil), s.entries...)
}

// TestAccessLogFieldsAndRequestID 是 F-10 的回归探针。
//
// 旧实现里 `Options.RequestLog` 从未被接线（死选项）⇒ 一行访问日志都没有，
// 下面的条数与字段断言会全部落空。现在每个请求都必须被记录，
// 而且**读请求与 4xx 也要记**（这是审计报告指出的取证缺口）。
func TestAccessLogFieldsAndRequestID(t *testing.T) {
	sink := &accessLogSink{}
	ts, token := setupWith(t, httpapi.Options{
		PublicPrefix: "/media/",
		RequestLog:   sink.add,
	})

	do := func(req *http.Request) int {
		t.Helper()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("请求失败: %v", err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}

	// ① 带令牌的成功请求（查询串里有假敏感值，用来验证它不进日志）。
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets?q=secret&token=leak", nil)
	if err != nil {
		t.Fatalf("造请求失败: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if code := do(req); code != http.StatusOK {
		t.Fatalf("列表状态码 = %d，期望 200", code)
	}

	// ② 缺令牌 ⇒ 401（旧实现完全无痕）。
	req2, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets", nil)
	if err != nil {
		t.Fatalf("造请求失败: %v", err)
	}
	if code := do(req2); code != http.StatusUnauthorized {
		t.Fatalf("缺令牌状态码 = %d，期望 401", code)
	}

	// ③ 未知端点 ⇒ 404（扫目录/探测的形状）。
	req3, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/nope", nil)
	if err != nil {
		t.Fatalf("造请求失败: %v", err)
	}
	if code := do(req3); code != http.StatusNotFound {
		t.Fatalf("未知端点状态码 = %d，期望 404", code)
	}

	entries := sink.snapshot()
	if len(entries) != 3 {
		t.Fatalf("访问日志条数 = %d，期望 3：%+v", len(entries), entries)
	}

	seen := map[string]bool{}
	for _, e := range entries {
		if e.RequestID == "" {
			t.Errorf("request_id 为空: %+v", e)
		} else if seen[e.RequestID] {
			t.Errorf("request_id 重复: %q", e.RequestID)
		}
		seen[e.RequestID] = true
		if e.RemoteIP == "" {
			t.Errorf("remote_ip 为空: %+v", e)
		}
		// ⚠️ 不断言 Duration > 0：Windows 的时钟分辨率下，401/404 这种极快请求
		// 两次取时可能落在同一个 tick 上 ⇒ 0 是**合法**值（实测本机就是这样）。
		// 用「非负且不到 5 秒」兜住单位写错（把纳秒当秒）这类真错误。
		if e.Duration < 0 || e.Duration > 5*time.Second {
			t.Errorf("duration 不合理（%v）: %+v", e.Duration, e)
		}
		if strings.Contains(e.Path, "?") {
			t.Errorf("path 不该带查询串: %q", e.Path)
		}
	}

	byStatus := map[int]httpapi.AccessLog{}
	for _, e := range entries {
		byStatus[e.Status] = e
	}
	ok, found := byStatus[http.StatusOK]
	if !found {
		t.Fatalf("没记录 200：%+v", entries)
	}
	if ok.Method != http.MethodGet || ok.Path != "/api/v1/assets" {
		t.Errorf("200 记录 = %+v，期望 GET /api/v1/assets", ok)
	}
	if _, found := byStatus[http.StatusUnauthorized]; !found {
		t.Error("没记录 401")
	}
	if _, found := byStatus[http.StatusNotFound]; !found {
		t.Error("没记录 404")
	}
}

// TestAccessLogTrustProxy 校验信任边界的两个方向：默认不信任任何转发头，
// 只有显式打开 TrustProxyHeaders 才取 X-Real-IP。
//
// ⚠️ 反了就是安全问题：直连拓扑下信 X-Real-IP ⇒ 攻击者自己决定审计日志里的 IP。
func TestAccessLogTrustProxy(t *testing.T) {
	cases := []struct {
		name   string
		trust  bool
		wanted string
	}{
		{name: "默认不信任转发头", trust: false, wanted: "127.0.0.1"},
		{name: "明确信任代理时取 X-Real-IP", trust: true, wanted: "203.0.113.7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sink := &accessLogSink{}
			ts, _ := setupWith(t, httpapi.Options{
				PublicPrefix:      "/media/",
				RequestLog:        sink.add,
				TrustProxyHeaders: tc.trust,
			})

			req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets", nil)
			if err != nil {
				t.Fatalf("造请求失败: %v", err)
			}
			req.Header.Set("X-Real-IP", "203.0.113.7")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("请求失败: %v", err)
			}
			resp.Body.Close()

			entries := sink.snapshot()
			if len(entries) != 1 {
				t.Fatalf("访问日志条数 = %d，期望 1", len(entries))
			}
			if entries[0].RemoteIP != tc.wanted {
				t.Errorf("remote_ip = %q，期望 %q", entries[0].RemoteIP, tc.wanted)
			}
		})
	}
}

// syncBuffer 是并发安全的日志落点（handler 在别的 goroutine 里写 slog）。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// logField 从 slog 的一行文本日志里取字段值（`key=value` 或 `key="value with space"`）。
func logField(line, key string) string {
	prefix := key + "="
	for _, part := range strings.Fields(line) {
		if strings.HasPrefix(part, prefix) {
			return strings.Trim(strings.TrimPrefix(part, prefix), `"`)
		}
	}
	return ""
}

// TestAuditSharesRequestIDWithAccessLog 验证一次写请求的「access」与「asset audit」
// 两行日志带同一个 request_id —— 这才叫能串联的取证链。
func TestAuditSharesRequestIDWithAccessLog(t *testing.T) {
	var logs syncBuffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	sink := &accessLogSink{}
	ts, token := setupWith(t, httpapi.Options{
		PublicPrefix: "/media/",
		RequestLog:   sink.add,
	})

	// POST /folders 是最轻的写操作（JSON、无文件），必走 audit。
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/folders", strings.NewReader(`{"path":"audit/check"}`))
	if err != nil {
		t.Fatalf("造请求失败: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("建文件夹状态码 = %d", resp.StatusCode)
	}

	var auditID string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, `msg="asset audit"`) {
			auditID = logField(line, "request_id")
			break
		}
	}
	if auditID == "" {
		t.Fatalf("审计行没带 request_id：\n%s", logs.String())
	}

	entries := sink.snapshot()
	if len(entries) != 1 {
		t.Fatalf("访问日志条数 = %d，期望 1", len(entries))
	}
	if entries[0].RequestID != auditID {
		t.Errorf("access 的 request_id (%q) 与 audit (%q) 不一致 —— 两行日志串不起来",
			entries[0].RequestID, auditID)
	}
}
