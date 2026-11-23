package httpapi

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestWrapLogsPanickedRequest 是「panic 也要留一行访问日志」的回归探针。
//
// 旧实现的日志写在 `next.ServeHTTP` 之后 ⇒ handler panic 时那一行**根本执行不到**，
// 而 http.Server 会 recover 并直接断开连接 ⇒ 这次请求在访问日志里完全消失
// （复审发现的既有缺口）。
func TestWrapLogsPanickedRequest(t *testing.T) {
	var entries []AccessLog
	h := &handler{requestLog: func(e AccessLog) { entries = append(entries, e) }}
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })

	srv := httptest.NewUnstartedServer(h.wrap(next))
	// http.Server 会把 panic 打到 ErrorLog；测试里静音，避免污染输出。
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.Start()
	defer srv.Close()

	// 客户端看到的是连接被重置（预期）—— 这里只关心服务端有没有留下日志。
	resp, err := http.Get(srv.URL + "/api/v1/assets")
	if err == nil {
		resp.Body.Close()
	}

	if len(entries) != 1 {
		t.Fatalf("panic 请求应恰好记一行访问日志，实际 %d 行：%+v", len(entries), entries)
	}
	got := entries[0]
	if !got.Panicked {
		t.Error("Panicked = false，期望 true")
	}
	if got.Status != http.StatusInternalServerError {
		t.Errorf("Status = %d，期望 500", got.Status)
	}
	if got.Path != "/api/v1/assets" {
		t.Errorf("Path = %q", got.Path)
	}
	if got.RequestID == "" {
		t.Error("RequestID 为空 —— 排障时无法与其它日志串联")
	}
}

// TestWrapLogsNormalRequestOnce 守住「正常请求只记一行、且不带 Panicked」。
func TestWrapLogsNormalRequestOnce(t *testing.T) {
	var entries []AccessLog
	h := &handler{requestLog: func(e AccessLog) { entries = append(entries, e) }}
	srv := httptest.NewServer(h.wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/v1/assets")
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	resp.Body.Close()

	if len(entries) != 1 {
		t.Fatalf("正常请求应只记一行，实际 %d 行", len(entries))
	}
	if entries[0].Panicked || entries[0].Status != http.StatusNoContent {
		t.Fatalf("日志 = %+v，期望 status=204 且 Panicked=false", entries[0])
	}
}
