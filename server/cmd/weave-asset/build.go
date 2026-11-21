package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/auth"
	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

// build 组装服务（开库、建存储根、造服务）。
func build(ctx context.Context, cfg config) (*media.Service, func(), error) {
	st, err := store.OpenSQLite(ctx, cfg.DBPath)
	if err != nil {
		return nil, nil, fmt.Errorf("开库: %w", err)
	}
	drv, err := storage.NewLocalDisk(cfg.MediaRoot)
	if err != nil {
		_ = st.Close()
		return nil, nil, fmt.Errorf("建存储根: %w", err)
	}
	// ⚠️ 显式设了 WEAVE_ASSET_MAX_BYTES ⇒ 关掉分档：老部署的直觉是「一个数就是全局上限」，
	//    别让它因为视频单独一档而失效（否则「设 20 MiB」在视频上变成 50 MiB）。
	svc := media.New(st, drv, media.Options{
		MaxBytes:           cfg.MaxBytes,
		DisableKindLimits:  cfg.MaxBytes > 0,
		DefaultDerivatives: cfg.Derivatives,
		PublicPrefix:       cfg.PublicPrefix,
		Logger:             slog.Default(),
	})
	cleanup := func() {
		_ = st.Close()
	}
	return svc, cleanup, nil
}

// listenAndServe 起 HTTP 服务并等它退出。
func listenAndServe(ctx context.Context, addr string, handler http.Handler) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// ensureDir 确保目录存在（存储根与库文件的父目录）。
func ensureDir(path string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(path, 0o750); err != nil {
		return fmt.Errorf("建目录 %s: %w", path, err)
	}
	return nil
}

// newVerifier 造令牌验签器。
func newVerifier(secret []byte) *auth.Verifier {
	return auth.NewVerifier(secret)
}
