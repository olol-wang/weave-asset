package store_test

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// benchmarkReadsPerWrite：每 4 次操作里 1 次写。
//
// 刻意贴近真实热点 —— 异步派生图回写是一次短 UPDATE，列表/详情是 SELECT。
const benchmarkReadsPerWrite = 3

// BenchmarkConcurrentReadWrite 对比回滚日志与 WAL 在「1 写 + 3 读」并发下的表现。
//
// ⚠️ 基准**不进门禁**：性能数字跨机器不可比（见 AGENTS.md 的门禁说明）。
// 复现方式（同机才有效）：
//
//	go -C server test ./store -run '^$' -bench BenchmarkConcurrentReadWrite -benchtime 2000x -count 3
//
// ⚠️ 只变 journal_mode：busy_timeout 与 synchronous 两边相同，否则量到的是别的差异。
func BenchmarkConcurrentReadWrite(b *testing.B) {
	for _, mode := range []string{"DELETE", "WAL"} {
		mode := mode
		b.Run("journal="+mode, func(b *testing.B) {
			db := openBenchDB(b, mode)
			defer db.Close()

			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				// 每个 goroutine 自己的计数器：共享一个会引入额外竞争。
				var n int
				for pb.Next() {
					n++
					var err error
					if n%(benchmarkReadsPerWrite+1) == 0 {
						_, err = db.Exec(`UPDATE assets SET state = ? WHERE id = 'a'`, fmt.Sprintf("state-%d", n))
					} else {
						var count int
						err = db.QueryRow(`SELECT count(*) FROM assets`).Scan(&count)
					}
					if err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
	}
}

// openBenchDB 造一个只够跑基准的最小库，并**校验 journal_mode 真的生效** ——
// PRAGMA 拼错时 SQLite 会静默忽略，不校验就会拿两种相同的模式比出「无差异」。
func openBenchDB(b *testing.B, journalMode string) *sql.DB {
	b.Helper()

	path := filepath.Join(b.TempDir(), "bench.db")
	dsn := path + "?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(" + journalMode + ")" +
		"&_pragma=synchronous(NORMAL)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		b.Fatalf("开库失败: %v", err)
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(8)

	for _, stmt := range []string{
		`CREATE TABLE assets (id TEXT PRIMARY KEY, state TEXT NOT NULL)`,
		`INSERT INTO assets (id, state) VALUES ('a', 'pending')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			b.Fatalf("准备基准库失败: %v", err)
		}
	}

	var got string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&got); err != nil {
		db.Close()
		b.Fatalf("读 journal_mode 失败: %v", err)
	}
	if !strings.EqualFold(got, journalMode) {
		db.Close()
		b.Fatalf("journal_mode = %q，期望 %q", got, journalMode)
	}

	var sync int
	if err := db.QueryRow("PRAGMA synchronous").Scan(&sync); err != nil {
		db.Close()
		b.Fatalf("读 synchronous 失败: %v", err)
	}
	if sync != 1 {
		db.Close()
		b.Fatalf("synchronous = %d，期望 1（NORMAL）", sync)
	}

	return db
}
