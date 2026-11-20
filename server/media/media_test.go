package media_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/derive"
	"gitee.com/juzee_admin/weave-asset/server/errs"
	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/model"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

// setup 建一套干净环境（空库 ＋ 空存储）。
func setup(t *testing.T) (*media.Service, storage.Driver) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.OpenSQLite(context.Background(), filepath.Join(dir, "meta.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	drv, err := storage.NewLocalDisk(filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("建存储根失败: %v", err)
	}
	return media.New(st, drv, media.Options{PublicPrefix: "/media/"}), drv
}

// wideSample 读 400×300 的宽图样本（派生图探针的源图）。
func wideSample(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "spec", "testdata", "wide.png"))
	if err != nil {
		t.Skipf("读不到 wide.png 样本: %v", err)
	}
	return data
}

// TestSyncDerivatives 验证同步模式：请求返回前派生图已就绪。
func TestSyncDerivatives(t *testing.T) {
	svc, drv := setup(t)
	asset, err := svc.Upload(context.Background(), model.UploadInput{
		Filename:    "wide.png",
		Data:        wideSample(t),
		Derivatives: "sync",
	})
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	if asset.State != model.StateReady {
		t.Fatalf("同步模式返回时应当 ready，实际 %s", asset.State)
	}
	if len(asset.Derivatives) != 1 {
		t.Fatalf("400px 宽的源图应当只生成 320 档，实际 %d 档", len(asset.Derivatives))
	}
	if asset.Derivatives[0].Width != 320 {
		t.Fatalf("档位应是 320，实际 %d", asset.Derivatives[0].Width)
	}
	// 派生图文件必须真的落盘，且命名是 <词干>_320.<扩展名>。
	dir, name := filepath.Split(asset.StoragePath)
	stem := name[:len(name)-len(filepath.Ext(name))]
	want := filepath.Join(dir, stem+"_320.png")
	if _, err := drv.Stat(context.Background(), filepath.ToSlash(want)); err != nil {
		t.Fatalf("派生图没落盘（期望 %s）: %v", want, err)
	}
}

// TestAsyncDerivativesEventuallyReady 验证异步模式：先 pending，后台补齐为 ready。
func TestAsyncDerivativesEventuallyReady(t *testing.T) {
	svc, _ := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc.Start(ctx)

	asset, err := svc.Upload(ctx, model.UploadInput{
		Filename:    "wide.png",
		Data:        wideSample(t),
		Derivatives: "async",
	})
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	if asset.State != model.StatePending {
		t.Fatalf("异步模式返回时应当 pending，实际 %s", asset.State)
	}
	if len(asset.Derivatives) != 0 {
		t.Fatalf("异步模式返回时派生图应当还没就绪，实际 %d 档", len(asset.Derivatives))
	}

	// 等 worker 补齐。
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, gerr := svc.Get(ctx, asset.ID)
		if gerr != nil {
			t.Fatalf("取详情失败: %v", gerr)
		}
		if got.State == model.StateReady && len(got.Derivatives) > 0 {
			if got.Derivatives[0].Width != 320 {
				t.Fatalf("档位应是 320，实际 %d", got.Derivatives[0].Width)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("异步派生图超时未就绪: state=%s derivatives=%d", got.State, len(got.Derivatives))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestDerivativeFailureKeepsOriginal 验证派生图失败**不回滚原图**（derivatives.md §7）。
func TestDerivativeFailureKeepsOriginal(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenSQLite(context.Background(), filepath.Join(dir, "meta.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	defer st.Close()
	drv, err := storage.NewLocalDisk(filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("建存储根失败: %v", err)
	}
	// 注入一个必然失败的派生图生成器。
	svc := media.New(st, drv, media.Options{
		PublicPrefix: "/media/",
		Derive: func(ctx context.Context, data []byte, mime string, srcWidth int) ([]derive.Image, error) {
			return nil, errors.New("注入的失败")
		},
	})
	asset, err := svc.Upload(context.Background(), model.UploadInput{
		Filename:    "wide.png",
		Data:        wideSample(t),
		Derivatives: "sync",
	})
	if err != nil {
		t.Fatalf("派生图失败不该让上传失败: %v", err)
	}
	if asset.State != model.StateReady {
		t.Fatalf("原图应当照常入库且 ready，实际 %s", asset.State)
	}
	if asset.DerivativeError == nil || asset.DerivativeError.Code != string(errs.CodeDerivativeFailed) {
		t.Fatalf("应当带 derivative_failed，实际 %+v", asset.DerivativeError)
	}
	if len(asset.Derivatives) != 0 {
		t.Fatalf("派生图应当缺失，实际 %d 档", len(asset.Derivatives))
	}
	// 原图必须还在。
	if _, err := drv.Stat(context.Background(), asset.StoragePath); err != nil {
		t.Fatalf("原图不见了: %v", err)
	}
}

// TestDeleteRemovesDerivatives 验证删除会一并收掉派生图。
func TestDeleteRemovesDerivatives(t *testing.T) {
	svc, drv := setup(t)
	ctx := context.Background()
	asset, err := svc.Upload(ctx, model.UploadInput{
		Filename:    "wide.png",
		Data:        wideSample(t),
		Derivatives: "sync",
	})
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	dir, name := filepath.Split(asset.StoragePath)
	stem := name[:len(name)-len(filepath.Ext(name))]
	derivative := filepath.ToSlash(filepath.Join(dir, stem+"_320.png"))
	if _, err := drv.Stat(ctx, derivative); err != nil {
		t.Fatalf("派生图没落盘: %v", err)
	}
	if err := svc.Delete(ctx, asset.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, err := drv.Stat(ctx, derivative); err == nil {
		t.Fatal("删除原图后派生图还在")
	}
	if _, err := drv.Stat(ctx, asset.StoragePath); err == nil {
		t.Fatal("删除后原图还在")
	}
}

// TestRecoverPendingRestoresDerivatives 验证崩溃恢复：
// 异步派生图停在 pending（模拟 worker 挂了 / 服务重启）⇒ 重新排队后补齐。
func TestRecoverPendingRestoresDerivatives(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenSQLite(context.Background(), filepath.Join(dir, "meta.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	defer st.Close()
	drv, err := storage.NewLocalDisk(filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("建存储根失败: %v", err)
	}
	svc := media.New(st, drv, media.Options{PublicPrefix: "/media/"})
	ctx := context.Background()

	// 上传时**不启动 worker** ⇒ 任务只会堆在队列里，状态停在 pending。
	asset, err := svc.Upload(ctx, model.UploadInput{
		Filename:    "wide.png",
		Data:        wideSample(t),
		Derivatives: "async",
	})
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	if asset.State != model.StatePending {
		t.Fatalf("应当停在 pending，实际 %s", asset.State)
	}

	// 模拟重启：新进程重新起 worker，并做崩溃恢复。
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	svc2 := media.New(st, drv, media.Options{PublicPrefix: "/media/"})
	svc2.Start(ctx2)
	n, err := svc2.RecoverPending(ctx2)
	if err != nil {
		t.Fatalf("恢复失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("应当恢复 1 条，实际 %d", n)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		got, gerr := svc2.Get(ctx2, asset.ID)
		if gerr != nil {
			t.Fatalf("取详情失败: %v", gerr)
		}
		if got.State == model.StateReady && len(got.Derivatives) == 1 {
			if got.Derivatives[0].Width != 320 {
				t.Fatalf("档位应是 320，实际 %d", got.Derivatives[0].Width)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("恢复后派生图仍未就绪: state=%s derivatives=%d", got.State, len(got.Derivatives))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestUploadRejectsOversize 验证体积上限在写盘之前拒。
func TestUploadRejectsOversize(t *testing.T) {
	svc, _ := setup(t)
	_, err := svc.Upload(context.Background(), model.UploadInput{
		Filename: "big.png",
		Data:     wideSample(t),
		MaxBytes: 10,
	})
	if err == nil {
		t.Fatal("超限应当被拒")
	}
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeTooLarge {
		t.Fatalf("错误码应是 too_large，实际 %v", err)
	}
}
