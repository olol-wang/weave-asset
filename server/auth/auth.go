// Package auth 实现宿主签发的 HS256 令牌验签。
//
// 服务不管理用户与角色：只验签、按 scope 与目录前缀放行（auth.md §1）。
package auth

import (
	"log/slog"
	"strings"
	"sync"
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

// maxTokenTTL 是建议的令牌有效期上限（auth.md §2）。
//
// 鉴权是无状态的：没有吊销名单、没有 introspection ⇒ 令牌一旦签发，在 `exp`
// 之前服务端**无法收回**。宿主降权或停用用户后，这段窗口就是「仍然可写」的
// 残留时间 ⇒ 15 分钟是个务实的上限。
//
// ⚠️ 这里只**告警不拒绝**：存量令牌可能压根没有 `iat`，拒绝会让它们立刻失效；
// 而且这属于宿主签发策略，服务端不该单方面把可用的令牌判死。
const maxTokenTTL = 15 * time.Minute

// Claims 是已验签的令牌声明。
type Claims struct {
	// Subject 是宿主用户 id，仅用于审计，服务不解释它。
	Subject string
	// Scopes 是权限集合。
	Scopes []string
	// Folder 是**存储目录**前缀（空串 = 全部目录）。
	//
	// ⚠️ 它**不是**素材文件夹（R13 的逻辑路径，`/folders` 那套）。
	// ⚠️ 字段名是历史遗留：令牌里的正式声明叫 `storage_prefix`（旧名 `folder` 兼容）。
	//    这里不跟着改名，是为了不惊动 pathscope / httpapi 的所有调用点；语义以存储前缀为准。
	Folder string
	// ExpiresAt 是过期时间。
	ExpiresAt time.Time
	// IssuedAt 是签发时间；令牌没带 `iat` 时为零值（存量令牌）。
	IssuedAt time.Time
}

// tokenClaims 是令牌里的声明。
type tokenClaims struct {
	Scope []string `json:"scope"`
	// StoragePrefix 是 v0.8.0 起的**正式**声明名：约束**存储目录**前缀（形如 2026/11）。
	StoragePrefix string `json:"storage_prefix"`
	// Folder 是旧名（兼容别名）：与 StoragePrefix 同义，两者同时出现时以 StoragePrefix 为准。
	//
	// ⚠️ 它**不是**「素材文件夹」（R13 的逻辑路径）—— 那套逻辑目录树完全不受本声明约束。
	//    改名就是因为这个同名不同义的陷阱（auth.md §2.0）。
	Folder string `json:"folder"`
	jwt.RegisteredClaims
}

// Verifier 验签 HS256 JWT。
type Verifier struct {
	secret []byte
	// warnedTTL 记录已经告警过的「主体 + TTL」组合。
	//
	// ⚠️ 不记录会让一个 24h 令牌在有效期内**每个请求**都打一行 warn，
	// 把访问日志与审计行淹掉（真正的取证信息反而被冲掉）。
	warnedTTL sync.Map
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
	issued := time.Time{}
	if tc.IssuedAt != nil {
		issued = tc.IssuedAt.Time
	}
	// storage_prefix 优先；没有才回落旧名 folder（v0.8.0 之前签发的令牌）。
	// 不做「交集」：那会让「只改了一半」的令牌行为不可预测（auth.md §2.0）。
	prefix := strings.Trim(tc.StoragePrefix, "/")
	if prefix == "" {
		prefix = strings.Trim(tc.Folder, "/")
	}
	claims := Claims{
		Subject:   tc.Subject,
		Scopes:    tc.Scope,
		Folder:    prefix,
		ExpiresAt: exp,
		IssuedAt:  issued,
	}
	v.warnIfLongTTL(claims)
	return claims, nil
}

// warnIfLongTTL 对超过 maxTokenTTL 的令牌打一行 warn（不拒绝，理由见 maxTokenTTL）。
//
// ⚠️ 令牌没带 `iat` 时**不告警**：算不出 TTL，而且那是存量令牌的合法形状
// （auth.md §2 里 `iat` 是建议字段，不是必填）。
func (v *Verifier) warnIfLongTTL(c Claims) {
	if c.IssuedAt.IsZero() || c.ExpiresAt.IsZero() {
		return
	}
	ttl := c.ExpiresAt.Sub(c.IssuedAt)
	if ttl <= maxTokenTTL {
		return
	}
	key := ttlWarnKey{subject: c.Subject, ttlSeconds: int64(ttl.Seconds())}
	if _, loaded := v.warnedTTL.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	slog.Warn("令牌有效期超过建议上限（auth.md §2：exp - iat ≤ 900s）—— 无状态鉴权下，降权/停用在令牌到期前不生效",
		"sub", c.Subject,
		"ttl_seconds", int64(ttl.Seconds()),
		"max_ttl_seconds", int64(maxTokenTTL.Seconds()),
	)
}

// ttlWarnKey 是「已经为谁的超长 TTL 告过警」的键。
type ttlWarnKey struct {
	subject    string
	ttlSeconds int64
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

// 目录前缀的判定在 scope.go 的 Scope 里（唯一判定点，读写共用）。
// 这里**不要**再加一份「判断某个路径在不在前缀内」的工具函数 ——
// 每多一份就多一个能与其它几份不一致的地方。
