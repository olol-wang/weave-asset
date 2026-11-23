package storage_test

// C2 把读取从「取字节」换成「开流」之后，安全相关的行为仍然只在 `resolve`
// 一处判定：越界路径必须被拒，目录必须给 ErrNotRegular（HTTP 层据此 404）。

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"

	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/storage/drivertest"
)

func newDisk(t *testing.T) *storage.LocalDisk {
	t.Helper()
	d, err := storage.NewLocalDisk(filepath.Join(t.TempDir(), "media"))
	if err != nil {
		t.Fatalf("建存储根失败: %v", err)
	}
	return d
}

// TestContract 跑驱动的一致性套件。
//
// ⚠️ 这里是「换驱动不改变行为」的承诺点：同一份用例也跑在对象存储驱动上。
//    harness 不提供可选能力的观察点 ⇒ 套件只跑五个必需方法那部分。
func TestContract(t *testing.T) {
	drivertest.Run(t, func(t *testing.T) drivertest.Harness {
		return drivertest.Harness{Driver: newDisk(t)}
	})
}

// TestNoDirectAddress 守一条边界：本地盘**不该**实现「直取地址」这项可选能力。
//
// 实现了它，HTTP 层就会把一个不存在的地址 302 给浏览器 —— 而不是自己发字节。
func TestNoDirectAddress(t *testing.T) {
	if _, ok := any(newDisk(t)).(storage.Redirector); ok {
		t.Fatal("本地盘不应实现 storage.Redirector")
	}
}

func TestOpenReadsBackPut(t *testing.T) {
	d := newDisk(t)
	ctx := context.Background()
	want := []byte("hello-媒体")
	if err := d.Put(ctx, "2026/11/a.txt", want); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}

	got, err := storage.ReadAll(ctx, d, "2026/11/a.txt")
	if err != nil {
		t.Fatalf("ReadAll 失败: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("读回字节不符：%q vs %q", got, want)
	}

	// 流必须可寻址（http.ServeContent 的 Range 依赖它）。
	rc, info, err := d.Open(ctx, "2026/11/a.txt")
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if info.Size() != int64(len(want)) {
		t.Fatalf("FileInfo.Size = %d，期望 %d", info.Size(), len(want))
	}
	if _, err := rc.Seek(6, 0); err != nil {
		t.Fatalf("流不可寻址: %v", err)
	}
	tail := make([]byte, len(want)-6)
	if _, err := rc.Read(tail); err != nil {
		t.Fatalf("Seek 之后读取失败: %v", err)
	}
	if string(tail) != string(want[6:]) {
		t.Fatalf("Seek 之后读到的不是后半段：%q", tail)
	}
}

func TestOpenRejectsDirectory(t *testing.T) {
	d := newDisk(t)
	ctx := context.Background()
	if err := d.Put(ctx, "2026/11/a.txt", []byte("x")); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	if _, _, err := d.Open(ctx, "2026/11"); !errors.Is(err, storage.ErrNotRegular) {
		t.Fatalf("目录期望 ErrNotRegular，实际 %v", err)
	}
}

func TestOpenRejectsEscapingPaths(t *testing.T) {
	d := newDisk(t)
	ctx := context.Background()
	for _, p := range []string{"../etc/passwd", "2026/../../x", "/abs/path", ""} {
		if _, _, err := d.Open(ctx, p); !errors.Is(err, storage.ErrInvalidPath) {
			t.Fatalf("路径 %q 期望 ErrInvalidPath，实际 %v", p, err)
		}
	}
}

func TestOpenMissingFile(t *testing.T) {
	d := newDisk(t)
	_, _, err := d.Open(context.Background(), "2026/11/nope.txt")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("不存在的文件期望 fs.ErrNotExist，实际 %v", err)
	}
}
