// Command weave-asset 是资产库（素材库）服务的参考实现。
//
// 用法：
//
//	weave-asset serve     启动 HTTP 服务
//	weave-asset doctor    跑 R10 的部署期检查（文件权限 / 目录 404 / 禁脚本执行）
//
// 配置优先读环境变量，其次读命令行参数：
//
//	WEAVE_ASSET_SECRET       HS256 共享密钥（**必填**，不入库、不进仓库）
//	WEAVE_ASSET_MEDIA_ROOT   存储根（必须在 web 根之外，R10）
//	WEAVE_ASSET_DB           SQLite 文件路径
//	WEAVE_ASSET_LISTEN       监听地址，默认 :8080
//	WEAVE_ASSET_PUBLIC_PREFIX 媒体公开路径前缀，默认 /media/
//	WEAVE_ASSET_MAX_BYTES    上传体积上限（字节）。⚠️ 设了它 = **关掉 R6 的分档**
//	                          （所有类型共用这一个值）；不设则用 spec 默认分档（视频 50 MiB、其余 20 MiB）
//	WEAVE_ASSET_DERIVATIVES  派生图默认时机：async（默认）或 sync
//	WEAVE_ASSET_CORS_ORIGINS 允许跨域的前端来源（逗号分隔；拓扑 A 必需）
//	WEAVE_ASSET_MEDIA_CACHE_CONTROL 媒体响应的 Cache-Control（默认公开长缓存；
//	                         若在网关给 /media/ 加鉴权，必须改成 private, no-store）
//	WEAVE_ASSET_TRUST_PROXY  1/true ⇒ 访问日志用 X-Real-IP 作调用方地址。
//	                         ⚠️ 只在确实部署在 nginx 之后才打开（该头可伪造）
//	WEAVE_ASSET_STORAGE      存储驱动：local（默认）或 oss。⚠️ **单活**：同一时刻只有一个
//	                         驱动在服务；换驱动 = 先搬完存量再改这一行（ADR-0007）
//	WEAVE_ASSET_OSS_ENDPOINT / _BUCKET / _ACCESS_KEY_ID / _ACCESS_KEY_SECRET
//	                         OSS 驱动的连接与凭据
//	WEAVE_ASSET_OSS_PUBLIC_BASE
//	                         媒体公开地址前缀（桶域名或 CDN 域名）。设了它 ⇒ /media/ 302 到
//	                         「base + key」，地址稳定、可被浏览器与 CDN 缓存。**推荐**，
//	                         配合桶侧 Referer 白名单（防盗链）使用
//	WEAVE_ASSET_OSS_SIGN_TTL 私有桶模式下的签名有效期（如 5m）；只在**没设** PUBLIC_BASE 时生效
//	WEAVE_ASSET_OBS_ENDPOINT / _BUCKET / _ACCESS_KEY_ID / _ACCESS_KEY_SECRET / _PUBLIC_BASE / _SIGN_TTL
//	                         华为 OBS 的同形六项（endpoint 形如 https://obs.cn-north-4.myhuaweicloud.com）
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/auth"
	"gitee.com/juzee_admin/weave-asset/server/httpapi"
	"gitee.com/juzee_admin/weave-asset/server/media"
)

// config 是服务配置。
type config struct {
	Secret       []byte
	MediaRoot    string
	DBPath       string
	Listen       string
	PublicPrefix string
	MaxBytes     int64
	Derivatives  string
	// CORSOrigins 是允许跨域的前端来源（拓扑 A：浏览器直连服务）。
	//
	// ⚠️ 不配就**不发任何 CORS 头** ⇒ 浏览器直连会被同源策略挡死。
	// 拓扑 B（宿主代理，服务端到服务端）同源，不需要它。
	CORSOrigins []string
	// MediaCacheControl 是媒体响应的 Cache-Control；空 ⇒ 用 httpapi 的默认值。
	//
	// ⚠️ 媒体默认公开（auth.md §5）。若在 CDN / 网关给 /media/ 加鉴权，
	//    必须改成 `private, no-store`（或在网关覆写）。
	MediaCacheControl string
	// Storage 是存储驱动：local（默认）或 oss。
	//
	// ⚠️ **单活**：同一时刻只有一个驱动在服务（ADR-0007）。换驱动 = 搬完存量再改这一行；
	// 没有「新上传写新驱动、旧资产留旧驱动」那种并存形态。
	Storage string
	// OSSEndpoint / OSSBucket / OSSAccessKeyID / OSSAccessKeySecret 是 OSS 驱动的连接参数。
	OSSEndpoint        string
	OSSBucket          string
	OSSAccessKeyID     string
	OSSAccessKeySecret string
	// OSSPublicBase 是媒体的公开地址前缀（桶域名或 CDN 域名）。
	//
	// 非空 ⇒ /media/ 回 302 到「base + key」，**地址稳定** ⇒ 浏览器与 CDN 都能缓存。
	// 空 ⇒ 私有桶模式：每次请求现签一个短时地址，地址不可缓存（每张图首请求都回源一次）。
	OSSPublicBase string
	// OSSSignTTL 是私有桶模式下的签名有效期；只在 OSSPublicBase 为空时生效。
	OSSSignTTL time.Duration
	// OBS 驱动的连接参数（华为的六项与阿里同形，命名对应）。
	OBSEndpoint        string
	OBSBucket          string
	OBSAccessKeyID     string
	OBSAccessKeySecret string
	OBSPublicBase      string
	OBSSignTTL         time.Duration
	// TrustProxy 为 true 时访问日志用 X-Real-IP 作为调用方地址。
	//
	// ⚠️ 只在确实部署在反向代理（nginx 的 proxy_set_header X-Real-IP）之后才打开：
	//    该头客户端可以伪造，直连拓扑下打开会把假 IP 写进审计日志。
	TrustProxy bool
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "doctor":
			if err := runDoctor(context.Background()); err != nil {
				fmt.Fprintf(os.Stderr, "doctor 失败: %v\n", err)
				os.Exit(1)
			}
			return
		case "serve":
			os.Args = append(os.Args[:1], os.Args[2:]...)
		default:
			fmt.Fprintf(os.Stderr, "未知子命令 %q（可用：serve / doctor）\n", os.Args[1])
			os.Exit(2)
		}
	}
	if err := serve(); err != nil {
		fmt.Fprintf(os.Stderr, "服务退出: %v\n", err)
		os.Exit(1)
	}
}

// loadConfig 读配置：环境变量 ＋ 命令行参数。
func loadConfig() (config, error) {
	cfg := config{
		Secret:       []byte(os.Getenv("WEAVE_ASSET_SECRET")),
		MediaRoot:    env("WEAVE_ASSET_MEDIA_ROOT", "./data/media"),
		DBPath:       env("WEAVE_ASSET_DB", "./data/assets.db"),
		Listen:       env("WEAVE_ASSET_LISTEN", ":8080"),
		PublicPrefix: env("WEAVE_ASSET_PUBLIC_PREFIX", media.DefaultPublicPrefix),
		Derivatives:  env("WEAVE_ASSET_DERIVATIVES", "async"),
		// 空串 ⇒ 用 httpapi 的默认值（默认只写一处）。
		MediaCacheControl: os.Getenv("WEAVE_ASSET_MEDIA_CACHE_CONTROL"),
		TrustProxy:        envBool("WEAVE_ASSET_TRUST_PROXY"),
		Storage:           env("WEAVE_ASSET_STORAGE", "local"),
		OSSEndpoint:        os.Getenv("WEAVE_ASSET_OSS_ENDPOINT"),
		OSSBucket:          os.Getenv("WEAVE_ASSET_OSS_BUCKET"),
		OSSAccessKeyID:     os.Getenv("WEAVE_ASSET_OSS_ACCESS_KEY_ID"),
		OSSAccessKeySecret: os.Getenv("WEAVE_ASSET_OSS_ACCESS_KEY_SECRET"),
		OSSPublicBase:      os.Getenv("WEAVE_ASSET_OSS_PUBLIC_BASE"),
		OBSEndpoint:        os.Getenv("WEAVE_ASSET_OBS_ENDPOINT"),
		OBSBucket:          os.Getenv("WEAVE_ASSET_OBS_BUCKET"),
		OBSAccessKeyID:     os.Getenv("WEAVE_ASSET_OBS_ACCESS_KEY_ID"),
		OBSAccessKeySecret: os.Getenv("WEAVE_ASSET_OBS_ACCESS_KEY_SECRET"),
		OBSPublicBase:      os.Getenv("WEAVE_ASSET_OBS_PUBLIC_BASE"),
	}
	if v := os.Getenv("WEAVE_ASSET_MAX_BYTES"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return cfg, fmt.Errorf("WEAVE_ASSET_MAX_BYTES 不是整数: %w", err)
		}
		cfg.MaxBytes = n
	}
	if v := os.Getenv("WEAVE_ASSET_OSS_SIGN_TTL"); v != "" {
		d, derr := time.ParseDuration(v)
		if derr != nil {
			return cfg, fmt.Errorf("WEAVE_ASSET_OSS_SIGN_TTL 不是时长（如 5m）: %w", derr)
		}
		cfg.OSSSignTTL = d
	}
	if v := os.Getenv("WEAVE_ASSET_OBS_SIGN_TTL"); v != "" {
		d, derr := time.ParseDuration(v)
		if derr != nil {
			return cfg, fmt.Errorf("WEAVE_ASSET_OBS_SIGN_TTL 不是时长（如 5m）: %w", derr)
		}
		cfg.OBSSignTTL = d
	}
	// 逗号分隔的来源列表，例如 `https://cms.example.com,http://localhost:5173`。
	cfg.CORSOrigins = splitList(os.Getenv("WEAVE_ASSET_CORS_ORIGINS"))
	return cfg, nil
}

// splitList 把逗号分隔的列表切干净（去空白、丢空项）。
func splitList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// envBool 解析开关型环境变量：1/true/yes/on 为真，其余（含未设置）为假。
//
// ⚠️ 不认识的取值**当假**而不是报错：这些开关都是「默认关闭更安全」的，
// 一个拼错的 true 不会静默打开信任转发头的口子。
func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// serve 启动 HTTP 服务。
func serve() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if len(cfg.Secret) == 0 {
		return errors.New("缺少 WEAVE_ASSET_SECRET（共享密钥）")
	}
	// HS256 的密钥强度就是整个服务的认证强度：短密钥可被离线爆破。
	// < 16 字节直接拒绝启动；16–31 字节放行但告警（避免一刀切挡住存量部署）。
	if len(cfg.Secret) < 16 {
		return errors.New("WEAVE_ASSET_SECRET 过短（< 16 字节）：HS256 密钥可被离线爆破，请用 `openssl rand -base64 32` 重新生成")
	}
	if len(cfg.Secret) < 32 {
		slog.Warn("WEAVE_ASSET_SECRET 短于 32 字节，建议用 `openssl rand -base64 32` 生成的随机密钥")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	svc, cleanup, err := build(ctx, cfg)
	if err != nil {
		return err
	}
	defer cleanup()

	svc.Start(ctx)
	// 崩溃恢复：上一轮没跑完的异步派生图停在 pending ⇒ 重新排队补齐。
	if n, rerr := svc.RecoverPending(ctx); rerr != nil {
		slog.Warn("恢复待生成的派生图失败", "err", rerr)
	} else if n > 0 {
		slog.Info("已恢复待生成的派生图", "count", n)
	}
	handler := httpapi.New(svc, svc.Driver(), auth.NewVerifier(cfg.Secret), httpapi.Options{
		PublicPrefix: cfg.PublicPrefix,
		// ⚠️ 拓扑 A（浏览器直连）必需：不配来源 ⇒ 不发 CORS 头 ⇒ 前端被同源策略挡死。
		CORSOrigins: cfg.CORSOrigins,
		// 空 ⇒ httpapi 默认的公开长缓存；私有化部署改成 private, no-store。
		MediaCacheControl: cfg.MediaCacheControl,
		TrustProxyHeaders: cfg.TrustProxy,
		// 访问日志：**每个**请求一行（含 401/404 与公开媒体读），字段已脱敏。
		// 同一请求的 asset audit 行带同一个 request_id ⇒ 排障时能串起来（F-10）。
		RequestLog: func(e httpapi.AccessLog) {
			slog.Info("access",
				"request_id", e.RequestID,
				"method", e.Method,
				"path", e.Path,
				"status", e.Status,
				"duration_ms", e.Duration.Milliseconds(),
				"remote_ip", e.RemoteIP,
				// panic 的请求会先记一行（status=500），再把 panic 抛回 http.Server。
				"panicked", e.Panicked,
			)
		},
	})
	slog.Info("资产服务已启动", "listen", cfg.Listen, "media_root", cfg.MediaRoot, "derivatives", cfg.Derivatives)

	errCh := make(chan error, 1)
	go func() { errCh <- listenAndServe(ctx, cfg.Listen, handler) }()
	select {
	case <-ctx.Done():
		svc.Stop()
		return nil
	case err := <-errCh:
		svc.Stop()
		return err
	}
}
