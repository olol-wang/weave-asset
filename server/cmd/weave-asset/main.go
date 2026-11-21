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

	"gitee.com/juzee_admin/weave-asset/server/auth"
	"gitee.com/juzee_admin/weave-asset/server/httpapi"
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
		PublicPrefix: env("WEAVE_ASSET_PUBLIC_PREFIX", "/media/"),
		Derivatives:  env("WEAVE_ASSET_DERIVATIVES", "async"),
	}
	if v := os.Getenv("WEAVE_ASSET_MAX_BYTES"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return cfg, fmt.Errorf("WEAVE_ASSET_MAX_BYTES 不是整数: %w", err)
		}
		cfg.MaxBytes = n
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

// serve 启动 HTTP 服务。
func serve() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if len(cfg.Secret) == 0 {
		return errors.New("缺少 WEAVE_ASSET_SECRET（共享密钥）")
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
