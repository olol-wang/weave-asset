package auth_test

// 验签的三条安全边界。以前这个包只测 `Scope`（路径前缀），
// `Verifier.Verify` 一行测试都没有 —— 把 `WithValidMethods` 与
// `WithExpirationRequired` 同时注释掉，全部 7 个 Go 包依然全绿
// （实测），也就是说这两条「必须」从未被证伪。
//
// 这里每个用例都对应**一行**加固选项，删掉那行就会红：
//   · HS512 同密钥签名 ⇒ 必须拒（WithValidMethods）
//   · 缺 exp        ⇒ 必须拒（WithExpirationRequired）

import (
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"gitee.com/juzee_admin/weave-asset/server/auth"
	"gitee.com/juzee_admin/weave-asset/server/errs"
)

var secret = []byte("verify-test-secret")

// signWith 用指定算法签一个令牌（key 允许传 UnsafeAllowNoneSignatureType）。
func signWith(t *testing.T, method jwt.SigningMethod, key any, claims jwt.MapClaims) string {
	t.Helper()
	token, err := jwt.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		t.Fatalf("签令牌失败（%s）: %v", method.Alg(), err)
	}
	return token
}

func baseClaims() jwt.MapClaims {
	return jwt.MapClaims{
		"sub":    "u_1",
		"scope":  []string{"asset:read"},
		"folder": "/2026/11/",
		"exp":    time.Now().Add(time.Hour).Unix(),
	}
}

// 期望「被拒」并返回契约错误码 unauthenticated。
func expectRejected(t *testing.T, label, token string) {
	t.Helper()
	v := auth.NewVerifier(secret)
	claims, err := v.Verify(token)
	if err == nil {
		t.Fatalf("%s：应当被拒，实际通过（claims=%+v）", label, claims)
	}
	var de *errs.Error
	if !errors.As(err, &de) {
		t.Fatalf("%s：期望契约错误，实际 %T: %v", label, err, err)
	}
	if de.Code != errs.CodeUnauthenticated {
		t.Fatalf("%s：错误码期望 unauthenticated，实际 %s", label, de.Code)
	}
}

func TestVerifyAcceptsHS256(t *testing.T) {
	token := signWith(t, jwt.SigningMethodHS256, secret, baseClaims())
	claims, err := auth.NewVerifier(secret).Verify(token)
	if err != nil {
		t.Fatalf("合法令牌被拒: %v", err)
	}
	if claims.Subject != "u_1" {
		t.Fatalf("sub 解析错: %q", claims.Subject)
	}
	if len(claims.Scopes) != 1 || claims.Scopes[0] != "asset:read" {
		t.Fatalf("scope 解析错: %v", claims.Scopes)
	}
	// folder 会被规整（去首尾斜杠）—— Scope 依赖这一点。
	if claims.Folder != "2026/11" {
		t.Fatalf("folder 应当被规整成 2026/11，实际 %q", claims.Folder)
	}
	if claims.ExpiresAt.IsZero() {
		t.Fatal("exp 应当被解析出来")
	}
}

// TestVerifyRejectsOtherHMACAlgorithms 是 `WithValidMethods` 的探针。
//
// ⚠️ 用**同一把密钥**签 HS512：这是算法混淆的典型形态 ——
//    校验方若不锁定算法，就会拿同一个 []byte 去验 HS512 并放行。
func TestVerifyRejectsOtherHMACAlgorithms(t *testing.T) {
	token := signWith(t, jwt.SigningMethodHS512, secret, baseClaims())
	expectRejected(t, "HS512 同密钥", token)
}

// TestVerifyRejectsNoneAlgorithm alg:none 的兜底。
//
// ⚠️ 这条**不是** `WithValidMethods` 的探针：jwt v5 自身就要求显式传
// `UnsafeAllowNoneSignatureType` 才验 none，所以摘掉那个选项它仍然被拒。
// 留着它是防**依赖升级**把这条默认行为改掉（那时它会红，提示我们补回选项）。
func TestVerifyRejectsNoneAlgorithm(t *testing.T) {
	token := signWith(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, baseClaims())
	expectRejected(t, "alg:none", token)
}

// TestVerifyRequiresExp 是 `WithExpirationRequired` 的探针。
//
// ⚠️ jwt v5 默认**放过**缺 exp 的令牌，而 auth.md §2 写的是 exp 必填。
func TestVerifyRequiresExp(t *testing.T) {
	claims := jwt.MapClaims{"sub": "u_1", "scope": []string{"asset:read"}}
	token := signWith(t, jwt.SigningMethodHS256, secret, claims)
	expectRejected(t, "缺 exp", token)
}

func TestVerifyRejectsExpired(t *testing.T) {
	claims := baseClaims()
	claims["exp"] = time.Now().Add(-time.Minute).Unix()
	token := signWith(t, jwt.SigningMethodHS256, secret, claims)
	expectRejected(t, "已过期", token)
}

func TestVerifyRejectsWrongSecret(t *testing.T) {
	token := signWith(t, jwt.SigningMethodHS256, []byte("别的密钥"), baseClaims())
	expectRejected(t, "密钥不符", token)
}

func TestVerifyRejectsEmptySecret(t *testing.T) {
	// 空密钥的 verifier 必须一律拒绝（配置缺失不能退化成「什么都放行」）。
	token := signWith(t, jwt.SigningMethodHS256, secret, baseClaims())
	for _, key := range [][]byte{nil, []byte("")} {
		if _, err := auth.NewVerifier(key).Verify(token); err == nil {
			t.Fatalf("密钥为空时 Verify 必须失败（key=%q）", key)
		}
	}
}
