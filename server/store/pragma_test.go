package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestDSNRequestsWALAndNormalSync 盯住 DSN 文案。
//
// ⚠️ 为什么逐条断言字符串：这三个 pragma 各自解决不同的问题（等锁 / 读写互斥 / fsync 次数），
// 少一个都不会让业务测试变红，只会让并发表现悄悄退回修复前。
func TestDSNRequestsWALAndNormalSync(t *testing.T) {
	got := dsn(filepath.Join("x", "meta.db"))
	for _, want := range []string{
		"_pragma=busy_timeout(5000)",
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(NORMAL)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("dsn 缺 %q：%s", want, got)
		}
	}
}

// TestDSNLeavesMemoryAndCustomDSNAlone 两条旁路都必须保持原样：
// `:memory:` 拼上 `?` 就不再是内存库；调用方自带 `?` 时由它接管 DSN。
func TestDSNLeavesMemoryAndCustomDSNAlone(t *testing.T) {
	for _, path := range []string{
		":memory:",
		"file:test.db?_pragma=busy_timeout(1)",
		filepath.Join("x", "meta.db") + "?cache=shared",
	} {
		if got := dsn(path); got != path {
			t.Errorf("dsn(%q) 被改写为 %q", path, got)
		}
	}
}

// TestOpenSQLiteEnablesWAL 是 F-13 的回归探针。
//
// 旧实现（只设 busy_timeout）上：`journal_mode` 返回 `delete`、`synchronous` 返回 2（FULL）
// ⇒ 两条断言都会红。修好之后既是自证，也能挡住「有人把 DSN 改回去」。
func TestOpenSQLiteEnablesWAL(t *testing.T) {
	ctx := context.Background()
	s, err := OpenSQLite(ctx, filepath.Join(t.TempDir(), "meta.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	defer s.Close()

	var mode string
	if err := s.db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("读 journal_mode 失败: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("journal_mode = %q，期望 wal", mode)
	}

	// synchronous：0=OFF 1=NORMAL 2=FULL 3=EXTRA。WAL 下取 NORMAL。
	var sync int
	if err := s.db.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&sync); err != nil {
		t.Fatalf("读 synchronous 失败: %v", err)
	}
	if sync != 1 {
		t.Fatalf("synchronous = %d，期望 1（NORMAL）", sync)
	}

	// busy_timeout 是每连接的（DSN 里带 ⇒ 池里每条新连接都会设）。
	var busy int
	if err := s.db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy); err != nil {
		t.Fatalf("读 busy_timeout 失败: %v", err)
	}
	if busy != busyTimeoutMS {
		t.Fatalf("busy_timeout = %d，期望 %d", busy, busyTimeoutMS)
	}
}

// TestOpenSQLitePoolsFileConns 文件库放开连接池（WAL 下才有意义），内存库必须锁死 1。
//
// ⚠️ 内存库锁死 1 不是性能取舍：每条连接都是**独立的内存库**，放开会出现
// 「这条连接能看到表、那条看不到」（no such table）。
func TestOpenSQLitePoolsFileConns(t *testing.T) {
	ctx := context.Background()

	fileDB, err := OpenSQLite(ctx, filepath.Join(t.TempDir(), "meta.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	defer fileDB.Close()
	if got := fileDB.db.Stats().MaxOpenConnections; got != maxOpenConns {
		t.Errorf("文件库 MaxOpenConnections = %d，期望 %d", got, maxOpenConns)
	}

	memDB, err := OpenSQLite(ctx, ":memory:")
	if err != nil {
		t.Fatalf("开内存库失败: %v", err)
	}
	defer memDB.Close()
	if got := memDB.db.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("内存库 MaxOpenConnections = %d，期望 1", got)
	}
}
