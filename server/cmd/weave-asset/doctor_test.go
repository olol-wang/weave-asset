package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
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

// TestCheckConfiguredStorageSkipsLocalWithoutSideEffect 守「本地盘在**构造驱动之前**跳过」。
//
// 旧实现在本地盘上也会先 newDriver ⇒ `storage.NewLocalDisk` 的 MkdirAll 把**生产存储根**建出来。
// 部署期检查不该有这种副作用：doctor 是诊断命令，不该因为跑了一次就把目录创建出来。
//
// 判据是「跳过」＋「目录没被创建」两条：把顺序改回「先构造再判断类型」，下面第二条必须红。
func TestCheckConfiguredStorageSkipsLocalWithoutSideEffect(t *testing.T) {
	root := filepath.Join(t.TempDir(), "media-should-not-exist")
	t.Setenv("WEAVE_ASSET_STORAGE", "local")
	t.Setenv("WEAVE_ASSET_MEDIA_ROOT", root)
	// 与本地盘无关的两项清空：别让开发机上的环境变量把 loadConfig 弄红。
	t.Setenv("WEAVE_ASSET_OSS_SIGN_TTL", "")
	t.Setenv("WEAVE_ASSET_OBS_SIGN_TTL", "")

	if got := checkConfiguredStorage(context.Background()); len(got) != 0 {
		t.Fatalf("本地盘不该跑对象存储检查，实际返回 %+v", got)
	}
	if _, err := os.Stat(root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("doctor 不该创建存储根 %s（os.Stat 得 %v）；跳过判断必须在构造驱动之前", root, err)
	}
}

// TestIsLocalStorageMatchesNewDriverDispatch 守「doctor 与 newDriver 共用同一份判定」。
//
// 两条路径各写一遍判定时它们会分叉：doctor 认为本地、newDriver 不认为（或反过来），
// 于是「跳过」与「构造」对不上。大小写与空白都要一致。
func TestIsLocalStorageMatchesNewDriverDispatch(t *testing.T) {
	cases := map[string]bool{
		"":            true, // 未配置 ⇒ 默认本地盘
		"local":       true,
		"LOCAL":       true,
		" localdisk ": true,
		"localdisk":   true,
		"oss":         false,
		"OBS":         false,
		"s3":          false,
	}
	for name, want := range cases {
		if got := isLocalStorage(name); got != want {
			t.Errorf("isLocalStorage(%q) = %v，期望 %v", name, got, want)
		}
	}
}
