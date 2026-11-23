package auth_test

// v0.8.0 的声明改名：`folder` → `storage_prefix`（改名不是语义变更）。
//
// 这里钉住三件事：
//   ① 新名生效；
//   ② 旧名仍被接受（存量令牌不能失效）；
//   ③ 两者同时出现时以新名为准（不做交集 —— 「只改了一半」的令牌行为必须可预测）。

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"gitee.com/juzee_admin/weave-asset/server/auth"
)

// signPrefixed 签一个目录声明令牌；两个参数都给也可以（用于验证优先级）。
func signPrefixed(t *testing.T, storagePrefix, legacyFolder string) string {
	t.Helper()
	claims := jwt.MapClaims{
		"sub":   "u_prefix",
		"scope": []string{"asset:read"},
		"exp":   time.Now().Add(time.Hour).Unix(),
	}
	if storagePrefix != "" {
		claims["storage_prefix"] = storagePrefix
	}
	if legacyFolder != "" {
		claims["folder"] = legacyFolder
	}
	return signWith(t, jwt.SigningMethodHS256, secret, claims)
}

func TestVerifyUsesStoragePrefix(t *testing.T) {
	claims, err := auth.NewVerifier(secret).Verify(signPrefixed(t, "/2026/11/", ""))
	if err != nil {
		t.Fatalf("验签失败: %v", err)
	}
	// 两侧斜杠被 trim（与旧名同一口径）
	if claims.Folder != "2026/11" {
		t.Fatalf("Folder = %q，期望 2026/11", claims.Folder)
	}
}

func TestVerifyAcceptsLegacyFolderAlias(t *testing.T) {
	claims, err := auth.NewVerifier(secret).Verify(signPrefixed(t, "", "2026/12"))
	if err != nil {
		t.Fatalf("旧名 folder 不该被拒（兼容别名）: %v", err)
	}
	if claims.Folder != "2026/12" {
		t.Fatalf("Folder = %q，期望 2026/12", claims.Folder)
	}
}

func TestVerifyPrefersStoragePrefixOverLegacy(t *testing.T) {
	claims, err := auth.NewVerifier(secret).Verify(signPrefixed(t, "2026/11", "1999/01"))
	if err != nil {
		t.Fatalf("验签失败: %v", err)
	}
	if claims.Folder != "2026/11" {
		t.Fatalf("Folder = %q，期望以 storage_prefix 为准（2026/11）", claims.Folder)
	}
}
