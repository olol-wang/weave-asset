// Package auth 实现宿主签发的 HS256 令牌验签。
//
// 服务不管理用户与角色：只验签、按 scope 与目录前缀放行（auth.md §1）。
package auth

import (
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"gitee.com/juzee_admin/weave-asset/server/errs"
)

const (
	// ScopeRead 允许列表、详情、直传 URL。
	ScopeRead = "asset:read"
	// ScopeWrite 允许上传、改名/alt、删除、生成派生图。
	ScopeWrite = "asset:write"
)

// Claims 是已验签的令牌声明。
type Claims struct {
	// Subject 是宿主用户 id，仅用于审计，服务不解释它。
	Subject string
	// Scopes 是权限集合。
	Scopes []string
	// Folder 是目录前缀限制；空串表示全部目录。
	Folder string
	// ExpiresAt 是过期时间。
	ExpiresAt time.Time
}

// tokenClaims 是令牌里的声明。
type tokenClaims struct {
	Scope  []string `json:"scope"`
	Folder string   `json:"folder"`
	jwt.RegisteredClaims
}

// Verifier 验签 HS256 JWT。
type Verifier struct {
	secret []byte
}

// NewVerifier 造一个验签器。共享密钥不入库、不进仓库。
func NewVerifier(secret []byte) *Verifier {
	return &Verifier{secret: secret}
}

// Verify 验签并校验 exp；失败返回 unauthenticated。
//
// ⚠️ v5 默认放过「缺 exp 的令牌」，而 auth.md §2 明写 exp 必填 ⇒ 必须 WithExpirationRequired。
// ⚠️ v5 不再默认锁定算法 ⇒ 必须 WithValidMethods，防 alg:none 与算法混淆。
func (v *Verifier) Verify(token string) (Claims, error) {
	if v == nil || len(v.secret) == 0 {
		return Claims{}, errs.New(errs.CodeUnauthenticated, nil)
	}
	tc := &tokenClaims{}
	_, err := jwt.ParseWithClaims(token, tc, func(t *jwt.Token) (any, error) {
		return v.secret, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return Claims{}, errs.New(errs.CodeUnauthenticated, nil)
	}
	exp := time.Time{}
	if tc.ExpiresAt != nil {
		exp = tc.ExpiresAt.Time
	}
	return Claims{
		Subject:   tc.Subject,
		Scopes:    tc.Scope,
		Folder:    strings.Trim(tc.Folder, "/"),
		ExpiresAt: exp,
	}, nil
}

// HasScope 判断是否具备某个 scope。
func (v *Verifier) HasScope(c Claims, scope string) bool {
	for _, s := range c.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// AllowsFolder 判断某个存储目录是否落在令牌允许的前缀内。
//
// 缺省（folder 为空）＝ 全部目录。
func AllowsFolder(c Claims, storagePath string) bool {
	if c.Folder == "" {
		return true
	}
	prefix := c.Folder + "/"
	return storagePath == c.Folder || strings.HasPrefix(storagePath, prefix)
}
