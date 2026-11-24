package storage_test

import (
	"errors"
	"testing"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/storage"
)

// TestCleanKey 守「相对路径 → 对象 key」这条共享校验。
//
// ⚠️ 驱动一致性套件**故意不测** `a//b`（本地盘归一化成 `a/b`、对象存储直接拒绝，两种都不危险），
// 所以 CleanKey 的空段分支必须在这里单独钉住 —— 否则它无人守。
// 这条规则两家对象存储共用一份：分叉时同一个 storage_path 会在两个桶里落到不同位置（换桶全 404）。
func TestCleanKey(t *testing.T) {
	bad := []string{
		"",
		"/",
		"//",
		"../etc/passwd",
		"2026/../../x.png",
		"a//b.png",
		"a/./b.png",
		"a\\..\\b.png",
	}
	for _, in := range bad {
		if key, err := storage.CleanKey(in); !errors.Is(err, storage.ErrInvalidPath) {
			t.Errorf("CleanKey(%q) = %q, %v；期望 storage.ErrInvalidPath", in, key, err)
		}
	}

	ok := map[string]string{
		"2026/11/01ABC.png":   "2026/11/01ABC.png",
		"/2026/11/01ABC.png":  "2026/11/01ABC.png",
		"2026\\11\\01ABC.png": "2026/11/01ABC.png",
		" 2026/11/01ABC.png ": "2026/11/01ABC.png",
	}
	for in, want := range ok {
		got, err := storage.CleanKey(in)
		if err != nil {
			t.Errorf("CleanKey(%q) 报错: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("CleanKey(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// TestSignedURLCacheAge 守「签名地址的缓存时长必须短于有效期」。
//
// ⚠️ 关键不变量是**非零**：HTTP 层把 maxAge=0 解释成「公开域名、按默认策略长期缓存」，
// 于是有效期只剩 30 秒的签名地址会被缓存一年 —— 之后每次打开都是裂图。
// 反向控制：把 SignedURLCacheAge 的短有效期分支改回 `return 0`，下面第二条断言必须红。
func TestSignedURLCacheAge(t *testing.T) {
	cases := []struct {
		ttl  time.Duration
		want time.Duration
	}{
		{10 * time.Minute, 9 * time.Minute},
		{5 * time.Minute, 4 * time.Minute},
		{3 * time.Minute, 2 * time.Minute},
		{121 * time.Second, 61 * time.Second},
		{90 * time.Second, 45 * time.Second},
		{time.Minute, 30 * time.Second},
		{time.Second, 500 * time.Millisecond},
		{0, 0},
	}
	for _, tc := range cases {
		if got := storage.SignedURLCacheAge(tc.ttl); got != tc.want {
			t.Errorf("SignedURLCacheAge(%v) = %v，期望 %v", tc.ttl, got, tc.want)
		}
	}

	for _, ttl := range []time.Duration{time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, time.Hour} {
		got := storage.SignedURLCacheAge(ttl)
		if got <= 0 || got >= ttl {
			t.Errorf("SignedURLCacheAge(%v) = %v，期望落在 (0, %v) 内", ttl, got, ttl)
		}
	}
}
