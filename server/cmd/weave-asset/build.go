package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/httpapi"
	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	obsstorage "gitee.com/juzee_admin/weave-asset/server/storage/obs"
	ossstorage "gitee.com/juzee_admin/weave-asset/server/storage/oss"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

// build 组装服务（开库、建存储驱动、造服务）。
func build(ctx context.Context, cfg config) (*media.Service, func(), error) {
	st, err := store.OpenSQLite(ctx, cfg.DBPath)
	if err != nil {
		return nil, nil, fmt.Errorf("开库: %w", err)
	}
	drv, err := newDriver(cfg)
	if err != nil {
		_ = st.Close()
		return nil, nil, err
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

// newDriver 按配置造存储驱动。
//
// ⚠️ **单活**：同一时刻只有一个驱动在服务（ADR-0007）。这里刻意不做「按资产选驱动」——
//    那样派生图写回、删除、补扫都得先查资产属于哪个驱动，改动面远大于「加一列」；
//    换驱动 = 搬完存量再改这一行。
func newDriver(cfg config) (storage.Driver, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Storage)) {
	case "", "local", "localdisk":
		drv, err := storage.NewLocalDisk(cfg.MediaRoot)
		if err != nil {
			return nil, fmt.Errorf("建存储根: %w", err)
		}
		return drv, nil
	case "oss":
		// 与 HTTP 层同源：302 之后服务不再发字节，缓存头只能在写入时固化。
		drv, err := ossstorage.New(ossstorage.Config{
			Endpoint:        cfg.OSSEndpoint,
			Bucket:          cfg.OSSBucket,
			AccessKeyID:     cfg.OSSAccessKeyID,
			AccessKeySecret: cfg.OSSAccessKeySecret,
			CacheControl:    mediaCacheControl(cfg),
			SignTTL:         cfg.OSSSignTTL,
			PublicBase:      cfg.OSSPublicBase,
		})
		if err != nil {
			return nil, fmt.Errorf("建 OSS 驱动: %w", err)
		}
		return drv, nil
	case "obs":
		drv, err := obsstorage.New(obsstorage.Config{
			Endpoint:        cfg.OBSEndpoint,
			Bucket:          cfg.OBSBucket,
			AccessKeyID:     cfg.OBSAccessKeyID,
			AccessKeySecret: cfg.OBSAccessKeySecret,
			CacheControl:    mediaCacheControl(cfg),
			SignTTL:         cfg.OBSSignTTL,
			PublicBase:      cfg.OBSPublicBase,
		})
		if err != nil {
			return nil, fmt.Errorf("建 OBS 驱动: %w", err)
		}
		return drv, nil
	default:
		return nil, fmt.Errorf("未知 WEAVE_ASSET_STORAGE=%q（可用：local / oss / obs）", cfg.Storage)
	}
}

// mediaCacheControl 是对象存储要固化到对象上的缓存策略。
//
// ⚠️ 必须与 HTTP 层同源：不设时用 httpapi 的默认值，否则「本地盘部署」与
//    「对象存储部署」会给浏览器两套缓存语义（ADR-0007）。
func mediaCacheControl(cfg config) string {
	if cfg.MediaCacheControl != "" {
		return cfg.MediaCacheControl
	}
	return httpapi.DefaultMediaCacheControl
}

// newServer 造 HTTP 服务（超时与头部上限集中在这里，好测也好调）。
//
// ⚠️ 为什么不能只设 `ReadHeaderTimeout`（审计 F-21）：
//   - `IdleTimeout` 缺省时会退回 `ReadTimeout`，两者都不设 ⇒ keep-alive 连接
//     可以**永久**空闲占着（2 GiB 的机器上几十条就够呛）；
//   - `MaxHeaderBytes` 的缺省值正好是 1 MiB，写出来不改变行为，但把它显式化
//     才能一眼看出「这个上限是被想过的」，也才有一处可调；
//   - `ReadTimeout` / `WriteTimeout` 是**整个请求**的绝对上限。按 64 MiB 上传、
//     视频下载在 3 M 带宽下都要接近 3 分钟 ⇒ 取 5 分钟。要调大必须同时改
//     nginx 的 `client_body_timeout` / `send_timeout`，只改一边等于没改。
func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

// listenAndServe 起 HTTP 服务并等它退出。
func listenAndServe(ctx context.Context, addr string, handler http.Handler) error {
	srv := newServer(addr, handler)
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
