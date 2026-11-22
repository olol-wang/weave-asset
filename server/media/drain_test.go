package media_test

// C5：异步派生图队列的**停机语义**。
//
// 旧实现的三条毛病在这里各有一条断言守着：
//  ① 停机丢任务（worker 先命中 ctx.Done）⇒ 队列里剩下的资产永远 pending
//  ② 回写用已取消的 ctx ⇒ 状态写不回库
//  ③ 队列满就静默丢弃 ⇒ 没有任何补偿路径

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/derive"
	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/model"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

// openFixture 开一套干净的库 + 存储根（同一个 t 里可以造两个 Service 共用它们）。
func openFixture(t *testing.T) (*store.SQLite, *storage.LocalDisk) {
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
	return st, drv
}

// slowDerive 让每个任务至少花 delay，制造「队列里还有活没干」的窗口。
func slowDerive(delay time.Duration) media.DeriveFunc {
	return func(ctx context.Context, data []byte, mime string, srcWidth int) ([]derive.Image, error) {
		time.Sleep(delay)
		// 造一档假派生图就够：这里验的是编排，不是图像质量。
		return []derive.Image{{Width: 320, Ext: ".png", Mime: "image/png", Data: []byte("x")}}, nil
	}
}

// TestStopDrainsQueuedTasks 停机时必须把已排队的任务跑完，并把状态写回库。
func TestStopDrainsQueuedTasks(t *testing.T) {
	st, drv := openFixture(t)
	svc := media.New(st, drv, media.Options{
		PublicPrefix: "/media/",
		Workers:      1, // 单个 worker ⇒ 后面的必然排队
		Derive:       slowDerive(30 * time.Millisecond),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc.Start(ctx)

	const n = 4 // 队列容量 = workers × 4 = 4，刚好能全排上
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		asset, err := svc.Upload(context.Background(), model.UploadInput{
			Filename: "tiny.png",
			Data:     tinyPNG(),
		})
		if err != nil {
			t.Fatalf("第 %d 次上传失败: %v", i, err)
		}
		if asset.State != model.StatePending {
			t.Fatalf("异步模式的资产应当是 pending，实际 %s", asset.State)
		}
		ids = append(ids, asset.ID)
	}

	// 立刻停机：此时最多一个任务在跑，其余都还在队列里。
	cancel()
	svc.Stop()

	// 停完之后，**每一个**都必须是 ready 且带派生图。
	for _, id := range ids {
		got, err := svc.Get(context.Background(), id)
		if err != nil {
			t.Fatalf("读回 %s 失败: %v", id, err)
		}
		if got.State != model.StateReady {
			t.Fatalf("停机排空后应当是 ready，实际 %s（资产 %s）", got.State, id)
		}
		if len(got.Derivatives) == 0 {
			t.Fatalf("停机排空后应当有派生图（资产 %s）", id)
		}
	}
}

// TestStopIsIdempotent 停机可能被调用多次（context watcher + 调用方），不许 panic。
func TestStopIsIdempotent(t *testing.T) {
	st, drv := openFixture(t)
	svc := media.New(st, drv, media.Options{PublicPrefix: "/media/", Workers: 1})
	ctx, cancel := context.WithCancel(context.Background())
	svc.Start(ctx)
	cancel()
	svc.Stop()
	svc.Stop() // 再来一次：旧实现这里可能 panic（send on closed channel / close of closed）
}

// TestRecoverPendingRejectsHugeStoredImage 守住「补扫不经过 detect」这条路：
//
// 存储里可能躺着已经被接受过的字节（历史数据、手工拷入、规则变更前入库），
// 补扫是拿它们**直接重新派生**的 —— 上游的像素闸不在链路上。
// ⇒ 闸必须在 derive 自己身上，否则这里就是一次 OOM。
//
// ⚠️ 不做「删掉 derive 的闸再跑」这种反向对照：那会真的分配约 1.6 GiB
// （20000×20000），把测试进程带走。这里断的是**结果**：任务失败并留下
// derivative_error，而不是崩溃或永久 pending。
func TestRecoverPendingRejectsHugeStoredImage(t *testing.T) {
	st, drv := openFixture(t)
	ctx := context.Background()

	// 直接往存储里写一张「只有合法 IHDR」的 PNG，不经过 Upload。
	const rel = "2026/11/01BOMBASSET0000000000000.png"
	if err := drv.Put(ctx, rel, bombHeaderPNG(20000, 20000)); err != nil {
		t.Fatalf("写存储失败: %v", err)
	}
	w, h := 20000, 20000
	if err := st.Insert(ctx, model.Asset{
		ID:          "01BOMBASSET0000000000000",
		StoragePath: rel,
		Filename:    "bomb.png",
		Mime:        "image/png",
		Kind:        model.KindImage,
		ByteSize:    1,
		Width:       &w,
		Height:      &h,
		State:       model.StatePending,
		CreatedAt:   time.Now().UTC(),
	}); err != nil {
		t.Fatalf("插入资产失败: %v", err)
	}

	svc := media.New(st, drv, media.Options{PublicPrefix: "/media/", Workers: 1})
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	svc.Start(runCtx)
	n, err := svc.RecoverPending(runCtx)
	if err != nil {
		t.Fatalf("补扫失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("补扫应当捞回 1 条，实际 %d", n)
	}
	// Stop 会等队列跑完 ⇒ 回来时结果已经写回库。
	svc.Stop()

	got, err := svc.Get(ctx, "01BOMBASSET0000000000000")
	if err != nil {
		t.Fatalf("读回失败: %v", err)
	}
	if got.State != model.StateReady {
		t.Fatalf("派生失败不该改原图状态（R7：失败不回滚原图），实际 %s", got.State)
	}
	if got.DerivativeError == nil || got.DerivativeError.Code != "derivative_failed" {
		t.Fatalf("巨图应当记下 derivative_failed，实际 %+v", got.DerivativeError)
	}
	if len(got.Derivatives) != 0 {
		t.Fatalf("巨图不该产出派生图，实际 %d 档", len(got.Derivatives))
	}
}

// TestRecoverPendingRetriesStuckAsset 队列里没人消费时资产停在 pending，
// 补扫（新进程启动后的 RecoverPending）能把它捞回来 —— 这就是「入队失败不会永久沉默」的兜底。
func TestRecoverPendingRetriesStuckAsset(t *testing.T) {
	st, drv := openFixture(t)

	// 第一个 Service：只入队、不 Start（模拟「入队之后进程就挂了」）。
	stuck := media.New(st, drv, media.Options{
		PublicPrefix: "/media/",
		Workers:      1,
		Derive:       slowDerive(10 * time.Millisecond),
	})
	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		asset, err := stuck.Upload(context.Background(), model.UploadInput{Filename: "tiny.png", Data: tinyPNG()})
		if err != nil {
			t.Fatalf("上传失败: %v", err)
		}
		ids = append(ids, asset.ID)
	}
	stuck.Stop() // 没有 worker，队列里那 3 条不会有人跑

	// 第二个 Service（新进程）接手同一份库与存储。
	next := media.New(st, drv, media.Options{
		PublicPrefix: "/media/",
		Workers:      1,
		Derive:       slowDerive(time.Millisecond),
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	next.Start(ctx)

	n, err := next.RecoverPending(ctx)
	if err != nil {
		t.Fatalf("补扫失败: %v", err)
	}
	if n != len(ids) {
		t.Fatalf("补扫应当捞回 %d 条，实际 %d", len(ids), n)
	}
	next.Stop()

	for _, id := range ids {
		got, err := next.Get(context.Background(), id)
		if err != nil {
			t.Fatalf("读回 %s 失败: %v", id, err)
		}
		if got.State != model.StateReady {
			t.Fatalf("补扫之后应当是 ready，实际 %s（资产 %s）", got.State, id)
		}
	}
}
