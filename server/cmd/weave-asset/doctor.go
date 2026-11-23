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

	"gitee.com/juzee_admin/weave-asset/server/auth"
	"gitee.com/juzee_admin/weave-asset/server/httpapi"
	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/model"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

// doctorResult 是一条部署期检查的结果。
type doctorResult struct {
	id     string
	ok     bool
	skip   bool
	detail string
}

// runDoctor 跑 R10 的三条部署期检查。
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

	var results []doctorResult

	// ① dc-file-mode：落盘文件 0640、目录 0750。
	results = append(results, checkFileMode(ctx, svc, drv))

	// ② dc-dir-listing-404：请求媒体根目录与子目录 ⇒ 必须 404。
	results = append(results, checkDir404(ts.URL))

	// ③ dc-no-script-exec：静态托管不得把上传目录当脚本执行。
	results = append(results, checkNoScriptExec(ctx, drv, ts.URL))

	failed := 0
	skipped := 0
	for _, r := range results {
		switch {
		case r.skip:
			skipped++
			fmt.Printf("SKIP %-22s %s\n", r.id, r.detail)
		case r.ok:
			fmt.Printf("PASS %-22s %s\n", r.id, r.detail)
		default:
			failed++
			fmt.Printf("FAIL %-22s %s\n", r.id, r.detail)
		}
	}
	fmt.Printf("\n部署期检查: %d 条，%d 通过，%d 失败，%d 跳过\n", len(results), len(results)-failed-skipped, failed, skipped)
	if failed > 0 {
		return errors.New("有部署期检查未通过")
	}
	return nil
}

// checkFileMode 检查落盘权限与目录权限。
func checkFileMode(ctx context.Context, svc *media.Service, drv storage.Driver) doctorResult {
	res := doctorResult{id: "dc-file-mode"}
	if runtime.GOOS == "windows" {
		res.skip = true
		res.detail = "文件权限是 POSIX 语义，Windows 上无法断言（请在 Linux 部署机上跑）"
		return res
	}
	raw := tinyPNG()
	asset, err := svc.Upload(ctx, model.UploadInput{Filename: "perm.png", Data: raw})
	if err != nil {
		res.detail = "上传失败: " + err.Error()
		return res
	}
	info, err := drv.Stat(ctx, asset.StoragePath)
	if err != nil {
		res.detail = "取文件信息失败: " + err.Error()
		return res
	}
	if perm := info.Mode().Perm(); perm != 0o640 {
		res.detail = fmt.Sprintf("文件权限是 %o，期望 640", perm)
		return res
	}
	dirInfo, err := drv.Stat(ctx, filepath.ToSlash(filepath.Dir(asset.StoragePath)))
	if err != nil {
		res.detail = "取目录信息失败: " + err.Error()
		return res
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o750 {
		res.detail = fmt.Sprintf("目录权限是 %o，期望 750", perm)
		return res
	}
	res.ok = true
	res.detail = fmt.Sprintf("文件 640 / 目录 750（%s）", asset.StoragePath)
	return res
}

// checkDir404 检查目录一律 404。
func checkDir404(baseURL string) doctorResult {
	res := doctorResult{id: "dc-dir-listing-404"}
	for _, p := range []string{"/media/", "/media/2026/", "/media/2026/11/"} {
		resp, err := http.Get(baseURL + p)
		if err != nil {
			res.detail = "请求失败: " + err.Error()
			return res
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			res.detail = fmt.Sprintf("%s 返回 %d，期望 404", p, resp.StatusCode)
			return res
		}
	}
	res.ok = true
	res.detail = "媒体根目录与子目录均返回 404，未泄露任何列表"
	return res
}

// checkNoScriptExec 检查静态托管不执行上传目录里的脚本。
func checkNoScriptExec(ctx context.Context, drv storage.Driver, baseURL string) doctorResult {
	res := doctorResult{id: "dc-no-script-exec"}
	const payload = "<?php echo 'EXECUTED'; ?>"
	if err := drv.Put(ctx, "2026/11/probe.php", []byte(payload)); err != nil {
		res.detail = "写入脚本样本失败: " + err.Error()
		return res
	}
	resp, err := http.Get(baseURL + "/media/2026/11/probe.php")
	if err != nil {
		res.detail = "请求失败: " + err.Error()
		return res
	}
	defer resp.Body.Close()

	// ⚠️ 旧实现只 `Body.Read` 一次、只查「有没有 EXECUTED」⇒ 三种假绿：
	//   ① 状态码 500/404 也算「没执行」；② body 只读到半截（payload 被截断也算过）；
	//   ③ 服务端把内容改坏了也发现不了。所以这里断言**完整一致**：200 ＋ 逐字节等于 payload。
	if resp.StatusCode != http.StatusOK {
		res.detail = fmt.Sprintf("探测请求返回 %d，期望 200", resp.StatusCode)
		return res
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(len(payload))+1024))
	if err != nil {
		res.detail = "读响应失败: " + err.Error()
		return res
	}
	if string(body) != payload {
		res.detail = fmt.Sprintf("响应与原始字节不一致（期望 %d 字节，实际 %d）：%q", len(payload), len(body), string(body))
		return res
	}
	res.ok = true
	res.detail = "按原始字节返回（200，逐字节一致），未被执行"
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
