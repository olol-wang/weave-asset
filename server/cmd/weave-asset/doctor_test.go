package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"gitee.com/juzee_admin/weave-asset/server/storage"
)

// TestCheckNoScriptExecRejectsFakeGreen 是 F-26 的回归探针。
//
// 旧实现只 `Body.Read` 一次、只查「有没有 EXECUTED」⇒ 三种假绿：
// ① 状态码 500/404 也算「没执行」；② body 只读到半截；③ 服务端改坏内容也发现不了。
// 现在要求 **200 ＋ 逐字节一致** ⇒ 下面三个反例都必须红。
func TestCheckNoScriptExecRejectsFakeGreen(t *testing.T) {
	const payload = "<?php echo 'EXECUTED'; ?>"
	cases := []struct {
		name    string
		handler http.HandlerFunc
		wantOK  bool
	}{
		{
			name: "原样返回 ⇒ 通过",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(payload))
			},
			wantOK: true,
		},
		{
			name: "500 ⇒ 失败",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantOK: false,
		},
		{
			name: "截断 payload ⇒ 失败",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(payload[:8]))
			},
			wantOK: false,
		},
		{
			name: "被执行 ⇒ 失败",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("EXECUTED"))
			},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			drv, err := storage.NewLocalDisk(filepath.Join(t.TempDir(), "media"))
			if err != nil {
				t.Fatalf("建存储失败: %v", err)
			}
			ts := httptest.NewServer(tc.handler)
			defer ts.Close()

			res := checkNoScriptExec(context.Background(), drv, ts.URL)
			if res.OK != tc.wantOK {
				t.Fatalf("ok = %v，期望 %v（detail=%s）", res.OK, tc.wantOK, res.Detail)
			}
		})
	}
}
