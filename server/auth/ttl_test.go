package auth_test

// F-09 的回归探针：令牌 TTL 上限。
//
// 背景：鉴权是无状态的（无吊销名单、无 introspection）⇒ 令牌一旦签发，
// 在 `exp` 之前服务端无法收回。宿主把 TTL 设成 24h 时，「停用用户」的
// 实际生效时间就是 24h 之后。契约（auth.md §2）规定了 900s 的建议上限，
// 服务端对超长 TTL 打 warn —— 不拒绝，因为拒绝会让不带 `iat` 的存量令牌失效。

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"gitee.com/juzee_admin/weave-asset/server/auth"
)

// ttlBuffer 是并发安全的日志落点。
type ttlBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *ttlBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *ttlBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLogs 把默认 slog 换成写入 buffer 的 TextHandler，返回读取函数。
func captureLogs(t *testing.T) func() string {
	t.Helper()
	var buf ttlBuffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf.String
}

// signTTL 签一个带 iat/exp 的令牌；iat 为 nil 表示不带 iat。
func signTTL(t *testing.T, sub string, issuedAt *time.Time, ttl time.Duration) string {
	t.Helper()
	claims := jwt.MapClaims{
		"sub":   sub,
		"scope": []string{"asset:read"},
	}
	if issuedAt != nil {
		claims["iat"] = issuedAt.Unix()
	}
	claims["exp"] = time.Now().Add(ttl).Unix()
	return signWith(t, jwt.SigningMethodHS256, secret, claims)
}

// TestVerifyParsesIssuedAt 确认 `iat` 被解析进 Claims（warn 的判据靠它）。
func TestVerifyParsesIssuedAt(t *testing.T) {
	issued := time.Now().Add(-time.Minute).Truncate(time.Second)
	// TTL 取 10 分钟（限内）：这个用例只验 `iat` 的解析，别把 warn 噪音混进来。
	token := signTTL(t, "u_iat", &issued, 10*time.Minute)

	claims, err := auth.NewVerifier(secret).Verify(token)
	if err != nil {
		t.Fatalf("验签失败: %v", err)
	}
	if claims.IssuedAt.IsZero() {
		t.Fatal("IssuedAt 没被解析（零值）")
	}
	if !claims.IssuedAt.Equal(issued) {
		t.Fatalf("IssuedAt = %v，期望 %v", claims.IssuedAt, issued)
	}
}

// TestVerifyWarnsOnLongTTL：24h 的令牌要告警，且带上可核对的字段。
func TestVerifyWarnsOnLongTTL(t *testing.T) {
	logs := captureLogs(t)
	issued := time.Now()
	token := signTTL(t, "u_long", &issued, 24*time.Hour)

	// 验签本身必须成功 —— 这是「只告警不拒绝」的核心断言。
	if _, err := auth.NewVerifier(secret).Verify(token); err != nil {
		t.Fatalf("超长 TTL 不该被拒（只告警）: %v", err)
	}

	out := logs()
	if !strings.Contains(out, "level=WARN") {
		t.Fatalf("没有 warn 日志：\n%s", out)
	}
	if !strings.Contains(out, "sub=u_long") {
		t.Errorf("warn 没带 sub：\n%s", out)
	}
	if !strings.Contains(out, "max_ttl_seconds=900") {
		t.Errorf("warn 没带上限：\n%s", out)
	}
	// 24h ≈ 86400s（允许 1s 的取整误差）。
	if !strings.Contains(out, "ttl_seconds=8640") {
		t.Errorf("warn 的 ttl_seconds 不对：\n%s", out)
	}
}

// TestVerifyDoesNotWarnWithinLimit：900s 以内一个字都不该打。
func TestVerifyDoesNotWarnWithinLimit(t *testing.T) {
	logs := captureLogs(t)
	issued := time.Now()
	token := signTTL(t, "u_short", &issued, 10*time.Minute)

	if _, err := auth.NewVerifier(secret).Verify(token); err != nil {
		t.Fatalf("验签失败: %v", err)
	}
	if out := logs(); strings.TrimSpace(out) != "" {
		t.Fatalf("合法 TTL 不该有日志：\n%s", out)
	}
}

// TestVerifyDoesNotWarnWithoutIssuedAt：存量令牌没有 `iat` ⇒ 算不出 TTL，不告警。
func TestVerifyDoesNotWarnWithoutIssuedAt(t *testing.T) {
	logs := captureLogs(t)
	token := signTTL(t, "u_legacy", nil, 24*time.Hour)

	if _, err := auth.NewVerifier(secret).Verify(token); err != nil {
		t.Fatalf("缺 iat 的令牌不该被拒（auth.md §2 里 iat 是建议字段）: %v", err)
	}
	if out := logs(); strings.TrimSpace(out) != "" {
		t.Fatalf("缺 iat 不该告警：\n%s", out)
	}
}

// TestVerifyWarnsOncePerSubject：同一个超长令牌连验两次，只该有一行 warn。
//
// ⚠️ 不去重会怎样：一个 24h 令牌在有效期内每个请求写一行 warn ⇒
// 访问日志与审计行被冲掉，反而毁掉取证。
func TestVerifyWarnsOncePerSubject(t *testing.T) {
	logs := captureLogs(t)
	issued := time.Now()
	token := signTTL(t, "u_once", &issued, 24*time.Hour)
	v := auth.NewVerifier(secret)

	for i := 0; i < 3; i++ {
		if _, err := v.Verify(token); err != nil {
			t.Fatalf("第 %d 次验签失败: %v", i+1, err)
		}
	}

	if n := strings.Count(logs(), "level=WARN"); n != 1 {
		t.Fatalf("warn 条数 = %d，期望 1：\n%s", n, logs())
	}
}
