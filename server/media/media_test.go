package media_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	svc, drv, _ := setupWithStore(t)
	return svc, drv
}

// setupWithStore 同 setup，但把库句柄也交出来（模拟「派生图已落盘、还没回写库」要用）。
func setupWithStore(t *testing.T) (*media.Service, storage.Driver, *store.SQLite) {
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
	return media.New(st, drv, media.Options{PublicPrefix: "/media/"}), drv, st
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
	// 兜底断言「整棵树为空」：只断言某个具体路径会把命名规则复刻进测试，
	// 也会漏掉扩展名不同的档位（WebP 的派生图是 .png —— 见下一条用例）。
	left, err := drv.List(ctx, "")
	if err != nil {
		t.Fatalf("列目录失败: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("删除后仍有残留（期望 0）：%v", left)
	}
}

// TestDeleteRemovesDerivativesForWebP 守 F-02：WebP 的派生图是 `.png`，而原图是 `.webp`。
//
// ⚠️ 旧实现按**原图扩展名**重算命名（`<词干>_<宽度>.webp`）⇒ 三个路径全部落空，
//    删除接口返回 204，磁盘上却仍留着 320/768/1600 三个公开可读的 PNG。
//    这里断言「删完整棵树为空」，而不是断言某个具体文件名 —— 后者只能证明
//    「实现算出了同一个名字」，证明不了「文件真的没了」。
func TestDeleteRemovesDerivativesForWebP(t *testing.T) {
	svc, drv := setup(t)
	ctx := context.Background()
	data, err := os.ReadFile(filepath.Join("..", "..", "spec", "testdata", "webp.webp"))
	if err != nil {
		t.Skipf("读不到 webp.webp 样本: %v", err)
	}
	asset, err := svc.Upload(ctx, model.UploadInput{
		Filename:    "shot.webp",
		Data:        data,
		Derivatives: "sync",
	})
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	if asset.Mime != "image/webp" {
		t.Fatalf("样本应当判成 image/webp，实际 %q", asset.Mime)
	}
	if len(asset.Derivatives) == 0 {
		t.Fatal("WebP 样本应当生成派生图（D3 / D4）")
	}
	before, err := drv.List(ctx, "")
	if err != nil {
		t.Fatalf("列目录失败: %v", err)
	}
	if want := 1 + len(asset.Derivatives); len(before) != want {
		t.Fatalf("落盘文件数不符：原图 1 ＋ 派生图 %d = %d，实际 %d（%v）",
			len(asset.Derivatives), want, len(before), before)
	}
	if err := svc.Delete(ctx, asset.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	left, err := drv.List(ctx, "")
	if err != nil {
		t.Fatalf("列目录失败: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("删除 WebP 资产后仍有残留（期望 0）：%v", left)
	}
}

// TestDeleteCleansUnrecordedDerivatives 守「文件已落盘、库里还没回写」这条兜底：
// 异步任务在 Put 之后、UpdateState 之前崩溃，且用户在补扫（10 分钟）之前就删了资产。
//
// ⚠️ 兜底只做「同目录 ＋ 同词干前缀」匹配 ⇒ 必须证明它**不会误删同目录的邻居**。
func TestDeleteCleansUnrecordedDerivatives(t *testing.T) {
	svc, drv, st := setupWithStore(t)
	ctx := context.Background()
	data, err := os.ReadFile(filepath.Join("..", "..", "spec", "testdata", "webp.webp"))
	if err != nil {
		t.Skipf("读不到 webp.webp 样本: %v", err)
	}
	upload := func(name string) model.Asset {
		asset, uerr := svc.Upload(ctx, model.UploadInput{
			Filename:    name,
			Data:        data,
			Derivatives: "sync",
		})
		if uerr != nil {
			t.Fatalf("上传 %s 失败: %v", name, uerr)
		}
		return asset
	}
	victim := upload("victim.webp")
	neighbour := upload("neighbour.webp")

	// 抹掉 victim 的派生图清单 ⇒ 模拟「文件在盘上、库里的 derivatives 是空的」。
	if err := st.UpdateState(ctx, victim.ID, model.StatePending, nil, nil); err != nil {
		t.Fatalf("抹掉派生图清单失败: %v", err)
	}

	if err := svc.Delete(ctx, victim.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	left, err := drv.List(ctx, "")
	if err != nil {
		t.Fatalf("列目录失败: %v", err)
	}
	// 邻居必须原样留着（原图 1 ＋ 派生图 3）。
	if want := 1 + len(neighbour.Derivatives); len(left) != want {
		t.Fatalf("兜底误删了邻居或漏删了残留：期望 %d 个文件，实际 %d（%v）",
			want, len(left), left)
	}
	for _, rel := range left {
		if strings.HasPrefix(filepath.Base(rel), victim.ID) {
			t.Fatalf("victim 的文件没删干净：%v", rel)
		}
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

// ---------------------------------------------------------------------------
// v0.5.0 文件夹规则的**反事实开关**（R13–R16）
// ---------------------------------------------------------------------------

// tinyPNG 是一张能过二次解码的 1×1 PNG。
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

// newServiceWithRules 建一套干净环境，但可以改规则开关（反向控制用）。
//
// 时钟注入成单调递增：否则同一毫秒入库的几条资产排序不确定，翻页断言会闪。
func newServiceWithRules(t *testing.T, rules media.Rules) *media.Service {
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
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	tick := 0
	return media.New(st, drv, media.Options{
		PublicPrefix: "/media/",
		Rules:        &rules,
		Now: func() time.Time {
			tick++
			return base.Add(time.Duration(tick) * time.Second)
		},
	})
}

// uploadN 上传 n 张图到指定文件夹，返回资产（按上传顺序）。
func uploadN(t *testing.T, svc *media.Service, n int, folder string) []model.Asset {
	t.Helper()
	out := make([]model.Asset, 0, n)
	for i := 0; i < n; i++ {
		a, err := svc.Upload(context.Background(), model.UploadInput{
			Filename: "p.png",
			Data:     tinyPNG(),
			Folder:   folder,
		})
		if err != nil {
			t.Fatalf("上传失败: %v", err)
		}
		out = append(out, a)
	}
	return out
}

// TestFolderRuleSwitches 证明五个契约开关**真的被 service 读到**。
//
// ⚠️ 这不是「测开关」而是**测规则**：每个开关打开后，它对应规则的观测量必须变。
// 如果哪个开关关掉等于没关，`cmd/contract -mutations` 的那一条反证就是假红/假绿。
func TestFolderRuleSwitches(t *testing.T) {
	ctx := context.Background()

	t.Run("FolderNormalizeDisabled（R13）", func(t *testing.T) {
		normal := newServiceWithRules(t, media.DefaultRules())
		got := uploadN(t, normal, 1, `\a//b/./c`)[0]
		if got.Folder != "a/b/c" {
			t.Fatalf("正常路径应当规范化成 a/b/c，实际 %q", got.Folder)
		}

		mutated := media.DefaultRules()
		mutated.FolderNormalizeDisabled = true
		raw := uploadN(t, newServiceWithRules(t, mutated), 1, `\a//b/./c`)[0]
		if raw.Folder == "a/b/c" {
			t.Fatalf("关掉 R13 规范化后不该还是 a/b/c，实际 %q", raw.Folder)
		}
	})

	t.Run("FolderDeleteAllowNonEmpty（R14）", func(t *testing.T) {
		normal := newServiceWithRules(t, media.DefaultRules())
		uploadN(t, normal, 1, "pics")
		err := normal.DeleteFolder(ctx, "pics")
		if e, ok := errs.As(err); !ok || e.Code != errs.CodeFolderNotEmpty {
			t.Fatalf("非空文件夹应当拒删（folder_not_empty），实际 %v", err)
		}

		mutated := media.DefaultRules()
		mutated.FolderDeleteAllowNonEmpty = true
		svc := newServiceWithRules(t, mutated)
		uploadN(t, svc, 1, "pics")
		if err := svc.DeleteFolder(ctx, "pics"); err != nil {
			t.Fatalf("开关打开后应当允许删非空，实际 %v", err)
		}
	})

	t.Run("FolderCountAllKinds（R16）", func(t *testing.T) {
		video := []string{string(model.KindVideo)}
		normal := newServiceWithRules(t, media.DefaultRules())
		uploadN(t, normal, 1, "pics") // 只有图片
		list, err := normal.ListFolders(ctx, "", video, 100)
		if err != nil {
			t.Fatalf("列文件夹失败: %v", err)
		}
		if len(list.Items) != 0 {
			t.Fatalf("kind=video 时只有图片的文件夹不该出现，实际 %d 条", len(list.Items))
		}

		mutated := media.DefaultRules()
		mutated.FolderCountAllKinds = true
		svc := newServiceWithRules(t, mutated)
		uploadN(t, svc, 1, "pics")
		list, err = svc.ListFolders(ctx, "", video, 100)
		if err != nil {
			t.Fatalf("列文件夹失败: %v", err)
		}
		if len(list.Items) != 1 {
			t.Fatalf("开关打开后应当忽略 kind，实际 %d 条", len(list.Items))
		}
	})

	t.Run("ListIgnoreOffset（R15）", func(t *testing.T) {
		normal := newServiceWithRules(t, media.DefaultRules())
		assets := uploadN(t, normal, 3, "")
		newest := assets[len(assets)-1].ID
		page, err := normal.List(ctx, model.ListFilter{Limit: 1, Offset: 1, OffsetSet: true})
		if err != nil {
			t.Fatalf("列表失败: %v", err)
		}
		if len(page.Items) != 1 || page.Items[0].ID == newest {
			t.Fatalf("offset=1 应当跳过最新一条，实际 %+v", page.Items)
		}

		mutated := media.DefaultRules()
		mutated.ListIgnoreOffset = true
		svc := newServiceWithRules(t, mutated)
		assets = uploadN(t, svc, 3, "")
		newest = assets[len(assets)-1].ID
		page, err = svc.List(ctx, model.ListFilter{Limit: 1, Offset: 1, OffsetSet: true})
		if err != nil {
			t.Fatalf("列表失败: %v", err)
		}
		if len(page.Items) != 1 || page.Items[0].ID != newest {
			t.Fatalf("关掉 offset 后应当返回首页（最新一条），实际 %+v", page.Items)
		}
	})

	t.Run("ListAllowCursorOffset（R15）", func(t *testing.T) {
		normal := newServiceWithRules(t, media.DefaultRules())
		uploadN(t, normal, 3, "")
		first, err := normal.List(ctx, model.ListFilter{Limit: 1})
		if err != nil || first.NextCursor == "" {
			t.Fatalf("取游标失败: %v（next_cursor=%q）", err, first.NextCursor)
		}
		_, err = normal.List(ctx, model.ListFilter{Limit: 1, Cursor: first.NextCursor, Offset: 1, OffsetSet: true})
		if e, ok := errs.As(err); !ok || e.Code != errs.CodeInvalidRequest {
			t.Fatalf("cursor+offset 应当报 invalid_request，实际 %v", err)
		}

		mutated := media.DefaultRules()
		mutated.ListAllowCursorOffset = true
		svc := newServiceWithRules(t, mutated)
		uploadN(t, svc, 3, "")
		first, err = svc.List(ctx, model.ListFilter{Limit: 1})
		if err != nil || first.NextCursor == "" {
			t.Fatalf("取游标失败: %v（next_cursor=%q）", err, first.NextCursor)
		}
		if _, err := svc.List(ctx, model.ListFilter{Limit: 1, Cursor: first.NextCursor, Offset: 1, OffsetSet: true}); err != nil {
			t.Fatalf("开关打开后不该再拒绝 cursor+offset，实际 %v", err)
		}
	})
}
