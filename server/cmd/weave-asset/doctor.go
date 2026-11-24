package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/auth"
	"gitee.com/juzee_admin/weave-asset/server/httpapi"
	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/model"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

// runDoctor 跑部署期检查：本地盘三条 R10 ＋ **这台机器配置的那个驱动**（往返探针与桶侧策略）。
//
// ⚠️ 「文件权限」是 POSIX 语义 ⇒ 在 Windows 上**显式跳过**，不能假绿。
func runDoctor(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "weave-asset-doctor-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	mediaRoot := filepath.Join(dir, "media")
	dbPath := filepath.Join(dir, "assets.db")

	st, err := store.OpenSQLite(ctx, dbPath)
	if err != nil {
		return fmt.Errorf("开库: %w", err)
	}
	defer st.Close()

	drv, err := storage.NewLocalDisk(mediaRoot)
	if err != nil {
		return fmt.Errorf("建存储根: %w", err)
	}

	svc := media.New(st, drv, media.Options{PublicPrefix: media.DefaultPublicPrefix})
	handler := httpapi.New(svc, drv, auth.NewVerifier([]byte("doctor-only-secret")), httpapi.Options{PublicPrefix: media.DefaultPublicPrefix})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	var results []storage.AuditFinding

	// ① dc-file-mode：落盘文件 0640、目录 0750。
	results = append(results, checkFileMode(ctx, svc, drv))

	// ② dc-dir-listing-404：请求媒体根目录与子目录 ⇒ 必须 404。
	results = append(results, checkDir404(ts.URL))

	// ③ dc-no-script-exec：静态托管不得把上传目录当脚本执行。
	results = append(results, checkNoScriptExec(ctx, drv, ts.URL))

	// ④+ 配置的那个驱动：能不能真的往返 ＋ 桶侧策略（ACL / 防盗链）。
	//     本地盘没有后一条；对象存储的「白名单没配 = 桶完全公开」只能在这里提醒。
	results = append(results, checkConfiguredStorage(ctx)...)

	failed := 0
	skipped := 0
	for _, r := range results {
		switch {
		case r.Skip:
			skipped++
			fmt.Printf("SKIP %-22s %s\n", r.ID, r.Detail)
		case r.OK:
			fmt.Printf("PASS %-22s %s\n", r.ID, r.Detail)
		default:
			failed++
			fmt.Printf("FAIL %-22s %s\n", r.ID, r.Detail)
		}
	}
	fmt.Printf("\n部署期检查: %d 条，%d 通过，%d 失败，%d 跳过\n", len(results), len(results)-failed-skipped, failed, skipped)
	if failed > 0 {
		return errors.New("有部署期检查未通过")
	}
	return nil
}

// checkConfiguredStorage 检查**这台机器真正要用的那个驱动**。
//
// ⚠️ 与上面三条的区别：那三条用临时目录验「实现的语义」，这里验「这个部署的配置」。
func checkConfiguredStorage(ctx context.Context) []storage.AuditFinding {
	cfg, err := loadConfig()
	if err != nil {
		return []storage.AuditFinding{{ID: "dc-storage-config", Detail: "读配置失败: " + err.Error()}}
	}
	// 打一行「这次检查的是哪个驱动」：环境变量没生效的人，看到 local 就知道配置没读进来。
	fmt.Printf("存储驱动: %s\n\n", cfg.Storage)
	// 本地盘不跑往返探针：那会把 `_doctor/…` 写进**生产存储根**，而本地盘的可写性
	// 已由上面三条（临时目录）与启动时建根覆盖。对象存储才是「建客户端永远成功、
	// 第一次写才报错」的那一类，探针要留在那儿。
	// ⚠️ 判断放在构造驱动之前：NewLocalDisk 会把配置的存储根建出来，doctor 不该有这种副作用。
	if isLocalStorage(cfg.Storage) {
		return nil
	}
	drv, err := newDriver(cfg)
	if err != nil {
		return []storage.AuditFinding{{ID: "dc-storage-config", Detail: "建驱动失败: " + err.Error()}}
	}
	out := []storage.AuditFinding{checkStorageRoundtrip(ctx, drv)}
	auditor, ok := drv.(storage.BucketAuditor)
	if !ok {
		return out
	}
	findings, aerr := auditor.AuditBucket(ctx)
	if aerr != nil {
		return append(out, storage.AuditFinding{ID: "dc-bucket-audit", Detail: "自检桶策略失败: " + aerr.Error()})
	}
	return append(out, findings...)
}

// checkStorageRoundtrip 用配置的驱动做一次真实的写入 → 读回 → 删除。
//
// 这是最常见的部署错误（endpoint / 桶名 / AK 权限）唯一能一眼看出来的地方：
// 建客户端永远成功，真正失败都在第一次写。
//
// ⚠️ 探针 key 是 `_doctor/<纳秒>.png`，**不在 R1 的 `YYYY/MM/<ULID>.<ext>` 形状里**。
//    这是刻意的豁免：它是运行完立刻删掉的临时对象，不进数据库、也不该占用资产命名空间
//    （万一被误当成资产列举出来，反而会让人以为库里多了个东西）。
func checkStorageRoundtrip(ctx context.Context, drv storage.Driver) storage.AuditFinding {
	res := storage.AuditFinding{ID: "dc-storage-roundtrip"}
	key := "_doctor/" + strconv.FormatInt(time.Now().UnixNano(), 10) + ".png"
	payload := []byte("weave-asset doctor probe")
	if err := drv.Put(ctx, key, payload); err != nil {
		res.Detail = "写入失败（endpoint / 桶名 / AK 权限？）: " + err.Error()
		return res
	}
	// 兜底清理：读回失败或字节不一致时把探针删掉；删除本身失败就删不掉（只能如实报红并给出残留 key）。
	defer func() { _ = drv.Delete(context.Background(), key) }()
	got, err := storage.ReadAll(ctx, drv, key)
	if err != nil {
		res.Detail = "读回失败: " + err.Error()
		return res
	}
	if string(got) != string(payload) {
		res.Detail = "读回的字节与写入不一致"
		return res
	}
	// ⚠️ 删除要**断言**，不能在 defer 里删了就当通过：Detail 里写着「删除均成功」，
	//    而 AK 缺 DeleteObject 时写入/读回都可能成功 ⇒ 那会是一条假绿。
	if err := drv.Delete(context.Background(), key); err != nil {
		res.Detail = "删除探针失败（AK 缺 DeleteObject？）: " + err.Error() + "；探针 " + key + " 会残留在桶里，请手工删除"
		return res
	}
	res.OK = true
	res.Detail = "写入 → 读回 → 删除 均成功（探针 " + key + "，已删除）"
	return res
}

// checkFileMode 检查落盘权限与目录权限。
func checkFileMode(ctx context.Context, svc *media.Service, drv storage.Driver) storage.AuditFinding {
	res := storage.AuditFinding{ID: "dc-file-mode"}
	if runtime.GOOS == "windows" {
		res.Skip = true
		res.Detail = "文件权限是 POSIX 语义，Windows 上无法断言（请在 Linux 部署机上跑）"
		return res
	}
	raw := tinyPNG()
	asset, err := svc.Upload(ctx, model.UploadInput{Filename: "perm.png", Data: raw})
	if err != nil {
		res.Detail = "上传失败: " + err.Error()
		return res
	}
	info, err := drv.Stat(ctx, asset.StoragePath)
	if err != nil {
		res.Detail = "取文件信息失败: " + err.Error()
		return res
	}
	if perm := info.Mode().Perm(); perm != 0o640 {
		res.Detail = fmt.Sprintf("文件权限是 %o，期望 640", perm)
		return res
	}
	dirInfo, err := drv.Stat(ctx, filepath.ToSlash(filepath.Dir(asset.StoragePath)))
	if err != nil {
		res.Detail = "取目录信息失败: " + err.Error()
		return res
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o750 {
		res.Detail = fmt.Sprintf("目录权限是 %o，期望 750", perm)
		return res
	}
	res.OK = true
	res.Detail = fmt.Sprintf("文件 640 / 目录 750（%s）", asset.StoragePath)
	return res
}

// checkDir404 检查目录一律 404。
func checkDir404(baseURL string) storage.AuditFinding {
	res := storage.AuditFinding{ID: "dc-dir-listing-404"}
	for _, p := range []string{"/media/", "/media/2026/", "/media/2026/11/"} {
		resp, err := http.Get(baseURL + p)
		if err != nil {
			res.Detail = "请求失败: " + err.Error()
			return res
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			res.Detail = fmt.Sprintf("%s 返回 %d，期望 404", p, resp.StatusCode)
			return res
		}
	}
	res.OK = true
	res.Detail = "媒体根目录与子目录均返回 404，未泄露任何列表"
	return res
}

// checkNoScriptExec 检查静态托管不执行上传目录里的脚本。
func checkNoScriptExec(ctx context.Context, drv storage.Driver, baseURL string) storage.AuditFinding {
	res := storage.AuditFinding{ID: "dc-no-script-exec"}
	const payload = "<?php echo 'EXECUTED'; ?>"
	if err := drv.Put(ctx, "2026/11/probe.php", []byte(payload)); err != nil {
		res.Detail = "写入脚本样本失败: " + err.Error()
		return res
	}
	resp, err := http.Get(baseURL + "/media/2026/11/probe.php")
	if err != nil {
		res.Detail = "请求失败: " + err.Error()
		return res
	}
	defer resp.Body.Close()

	// ⚠️ 旧实现只 `Body.Read` 一次、只查「有没有 EXECUTED」⇒ 三种假绿：
	//   ① 状态码 500/404 也算「没执行」；② body 只读到半截（payload 被截断也算过）；
	//   ③ 服务端把内容改坏了也发现不了。所以这里断言**完整一致**：200 ＋ 逐字节等于 payload。
	if resp.StatusCode != http.StatusOK {
		res.Detail = fmt.Sprintf("探测请求返回 %d，期望 200", resp.StatusCode)
		return res
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(len(payload))+1024))
	if err != nil {
		res.Detail = "读响应失败: " + err.Error()
		return res
	}
	if string(body) != payload {
		res.Detail = fmt.Sprintf("响应与原始字节不一致（期望 %d 字节，实际 %d）：%q", len(payload), len(body), string(body))
		return res
	}
	res.OK = true
	res.Detail = "按原始字节返回（200，逐字节一致），未被执行"
	return res
}

// tinyPNG 造一张 1×1 的 PNG（用于权限检查）。
func tinyPNG() []byte {
	return []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xDE, 0x00, 0x00, 0x00, 0x0C, 0x49, 0x44, 0x41,
		0x54, 0x08, 0xD7, 0x63, 0xF8, 0xCF, 0xC0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xDD, 0x8D,
		0xB0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4E,
		0x44, 0xAE, 0x42, 0x60, 0x82,
	}
}
