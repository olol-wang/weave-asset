// Package store 实现资产元数据的持久化。
// 本文件给出 Store 接口的 SQLite 实现：驱动 modernc.org/sqlite（纯 Go、无 CGO）。
package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/errs"
	"gitee.com/juzee_admin/weave-asset/server/model"

	_ "modernc.org/sqlite"
)

// SQLite 是基于 modernc.org/sqlite 的 Store 实现。
type SQLite struct {
	db *sql.DB
}

// schemaVersion 是当前库结构版本，落在 SQLite 的 `PRAGMA user_version` 里。
//
//	0 ⇒ v0.4.0 及之前的库（assets 没有 folder 列、没有 folders 表）
//	1 ⇒ v0.5.0：assets.folder ＋ folders 表（R13 / R14 / R16）
//	2 ⇒ v0.6.1：assets.storage_path 索引（列表 prefix 的段边界查询）
//
// ⚠️ 只用 `CREATE TABLE IF NOT EXISTS` 是不够的：老库里 assets 已存在，
// 建表语句是 no-op ⇒ folder 列永远不会出现，读它直接报 "no such column"。
// 所以必须有显式的版本与 ALTER。
const schemaVersion = 2

// 建表语句（幂等）。created_at 存 Unix 纳秒整数；kind 不存列，由 mime 推导（R3）。
//
// ⚠️ `folder` 有 `DEFAULT ''`：空串 = 根（R13）。老库靠 ALTER 补这一列时
// 所有既有行都会取默认值 ⇒ 存量资产落在根，数据不丢。
var schemaDDL = []string{
	`CREATE TABLE IF NOT EXISTS assets (
  id               TEXT PRIMARY KEY,
  storage_path     TEXT NOT NULL,
  filename         TEXT NOT NULL,
  mime             TEXT NOT NULL,
  byte_size        INTEGER NOT NULL,
  width            INTEGER,
  height           INTEGER,
  sha256           TEXT,
  alt              TEXT,
  folder           TEXT NOT NULL DEFAULT '',
  state            TEXT NOT NULL,
  derivative_error TEXT,
  derivatives      TEXT,
  created_at       TIMESTAMP NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS idx_assets_created ON assets (created_at DESC, id DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_assets_mime    ON assets (mime)`,
	// state 的索引是给「补扫 pending」用的（media.sweepInterval）：
	// 那个查询每 10 分钟跑一次，没有索引就是全表扫 —— 2 核机器上不该这么花。
	// ⚠️ `IF NOT EXISTS` 在每次开库时都执行 ⇒ 老库下次启动自动补上，不必升 schemaVersion。
	`CREATE INDEX IF NOT EXISTS idx_assets_state   ON assets (state)`,
	// storage_path 的索引：列表的 prefix 过滤（含令牌授权根的段边界区间）会走它。
	// ⚠️ storage_path 从 v0 就有 ⇒ 放在基线 DDL 里对任何版本的库都安全。
	`CREATE INDEX IF NOT EXISTS idx_assets_storage_path ON assets (storage_path)`,
}

// folderIndexDDL 是 `assets.folder` 的索引（R16 的子树计数用）。
//
// ⚠️ 它**不能**放进 schemaDDL：老库的 assets 表一开始没有 folder 这一列，
//    `CREATE TABLE IF NOT EXISTS` 又是空操作 ⇒ 立刻建索引会报 no such column。
//    所以它必须在 ALTER 之后执行（见 migrate）。
var folderIndexDDL = []string{
	`CREATE INDEX IF NOT EXISTS idx_assets_folder ON assets (folder)`,
}

// foldersDDL 是 v1 新增的素材文件夹表（逻辑路径，不进存储路径 —— R13）。
//
// parent 是**直接**父路径（根的子级 parent = ''），name 是最后一段；
// 两者都是冗余列（可由 path 推导），但列表与「能不能删」都要按父级查 ⇒ 建索引。
var foldersDDL = []string{
	`CREATE TABLE IF NOT EXISTS folders (
  path       TEXT PRIMARY KEY,
  parent     TEXT NOT NULL,
  name       TEXT NOT NULL,
  created_at TEXT NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS idx_folders_parent ON folders (parent)`,
}

// assetColumns 是读取用的列清单，顺序与 scanAsset 一致。
const assetColumns = `id, storage_path, filename, mime, byte_size, width, height, sha256, alt, folder, state, derivative_error, derivatives, created_at`

// busyTimeoutMS 是 SQLite 的锁等待上限（毫秒）。
//
// ⚠️ modernc 的默认 busy_timeout 是 **0**：并发读（列表 / 详情）与异步派生图的
// `UPDATE assets SET state=...` 一撞上就立刻返回 SQLITE_BUSY，而不是等一等。
// 后果是**派生图回写静默失败、资产永远停在 pending**（生产上的表现是「派生图莫名
// 不就绪」，只能靠 RecoverPending 事后补救）。
// ⇒ 打开库时统一设一个等待窗口：读等写、写等读都在这条链上解决。
const busyTimeoutMS = 5000

// maxOpenConns 是文件库的连接池上限。
//
// ⚠️ 只有在 WAL 下才敢放开：回滚日志模式里写事务会挡住读，多开连接只是让更多
// 请求一起在 busy_timeout 上排队；WAL 下读写互不阻塞，连接池才有意义。
// SQLite 仍然只有一个写者（写事务串行），所以这不是「调大就更能写」。
const maxOpenConns = 8

// dsn 给库路径补上 pragma 参数。
//
// 三个 pragma 各自解决一件不同的事：
//   - busy_timeout：撞锁时等待而不是立刻失败（动机见上）；
//   - journal_mode(WAL)：读不阻塞写、写不阻塞读。回滚日志模式下，派生图回写
//     （一次短 UPDATE）会挡住期间所有列表/详情查询，表现为毫秒级延迟毛刺；
//   - synchronous(NORMAL)：WAL 下只在 checkpoint 时 fsync。掉电可能丢最后几个
//     事务，但**不会损坏库**（WAL 的崩溃恢复保证）。素材元数据这个等级够用；
//     要零丢失改成 FULL，代价是每次提交一次 fsync。
//
// ⚠️ `:memory:` 原样返回：它是驱动的特殊名字，拼 `?` 之后就不是内存库了；
// 而且内存库本来就把连接池收到 1，不存在锁竞争，WAL 也无意义。
// ⚠️ 调用方自带 `?` 时原样返回（由调用方接管 DSN）—— 那意味着 WAL **不保证**，
// 属于测试或特殊部署；生产走默认路径。
func dsn(path string) string {
	if path == ":memory:" || strings.Contains(path, "?") {
		return path
	}
	return path + "?_pragma=busy_timeout(" + strconv.Itoa(busyTimeoutMS) + ")" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)"
}

// OpenSQLite 打开（或创建）SQLite 数据库并建表。
// path 为文件路径；传 ":memory:" 用内存库。
func OpenSQLite(ctx context.Context, path string) (*SQLite, error) {
	if path == "" {
		return nil, errors.New("store: sqlite path is empty")
	}
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("store: open sqlite: %w", err)
	}
	if path == ":memory:" {
		// 内存库每条连接各是一个独立库（"no such table"）⇒ 连接池必须收缩到 1。
		db.SetMaxOpenConns(1)
	} else {
		// 文件库：WAL 下读写不互斥 ⇒ 连接池放开（写仍然串行，见 maxOpenConns）。
		db.SetMaxOpenConns(maxOpenConns)
		db.SetMaxIdleConns(maxOpenConns)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: ping sqlite: %w", err)
	}
	s := &SQLite{db: db}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// migrate 按 `PRAGMA user_version` 做版本化迁移。
//
// 两条路径都必须成立：
//   - **新库**：建表语句直接带 `folder` 列 ＋ 建 folders 表；
//   - **老库**（v0：assets 已存在、没有 folder 列）：`ALTER TABLE ... ADD COLUMN`，
//     再建 folders 表，最后置版本 —— 既有行的 folder 取默认值 `''`（根），数据不丢。
//
// ⚠️ 不要省掉「列是否存在」这一步判断：只用版本号的话，一个 user_version 仍是 0
// 但已经手工 ALTER 过的库会重复 ADD COLUMN ⇒ 启动直接失败。
// migrate 把库结构推进到 schemaVersion。
//
// ⚠️ 整体在一个事务里：中途失败不会留下「建了一半」的库（之前的写法逐条 DDL 自动提交，
//    第 2 条失败时第 1 条已经生效，下次启动看到的版本号却还是旧的）。
// ⚠️ 版本号在事务内**重新读一遍**：两个实例同时启动时，后到者可能已经等过了前者的提交，
//    这时它看到的就是新版本，不该再去 ALTER（否则 duplicate column）。
//    仍有残余风险：SQLite 的写锁要等到第一条写语句才拿，极小窗口内两者会同时读到旧版本。
//    ⇒ 约定是「一个库同时只有一个写入进程启动」（SQLite 的常规前提，部署侧单实例）。
func (s *SQLite) migrate(ctx context.Context) error {
	version, err := s.readSchemaVersion(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: migrate: begin: %w", err)
	}
	// 提交之后的 Rollback 返回 ErrTxDone，忽略即可。
	defer func() { _ = tx.Rollback() }()

	// 基线建表（幂等）：新库在这一步就建出带 folder 的 assets ＋ 索引。
	if err := execAllOn(ctx, tx, schemaDDL); err != nil {
		return err
	}
	// 事务内重读：别拿 begin 之前那个可能已经过期的版本号做判断。
	if v, err := readSchemaVersionOn(ctx, tx); err != nil {
		return err
	} else {
		version = v
	}
	if version < schemaVersion {
		// v0 ⇒ v1：老库的 assets 没有 folder 列，补上（默认 ''，存量行落在根）。
		hasFolder, err := hasColumnOn(ctx, tx, "assets", "folder")
		if err != nil {
			return err
		}
		if !hasFolder {
			if _, err := tx.ExecContext(ctx,
				`ALTER TABLE assets ADD COLUMN folder TEXT NOT NULL DEFAULT ''`); err != nil {
				return fmt.Errorf("store: migrate: alter assets.folder: %w", err)
			}
		}
	}
	if err := execAllOn(ctx, tx, foldersDDL); err != nil {
		return err
	}
	// folder 索引必须晚于 ALTER（老库的 assets 表这时才有这一列）。
	if err := execAllOn(ctx, tx, folderIndexDDL); err != nil {
		return err
	}
	if version < schemaVersion {
		// PRAGMA 不吃占位符 ⇒ 版本号必须是拼进去的常量（不接受外部输入）。
		if _, err := tx.ExecContext(ctx,
			`PRAGMA user_version = `+strconv.Itoa(schemaVersion)); err != nil {
			return fmt.Errorf("store: migrate: set user_version: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: migrate: commit: %w", err)
	}
	return nil
}

// readSchemaVersion 读 `PRAGMA user_version`（新库是 0）。
func (s *SQLite) readSchemaVersion(ctx context.Context) (int, error) {
	return readSchemaVersionOn(ctx, s.db)
}

// readSchemaVersionOn 在给定的执行器上读版本号（事务内用）。
func readSchemaVersionOn(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (int, error) {
	var v int
	if err := q.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return 0, fmt.Errorf("store: read user_version: %w", err)
	}
	return v, nil
}

// hasColumn 判断某张表是否有某一列（PRAGMA table_info）。表不存在 ⇒ false。
func (s *SQLite) hasColumn(ctx context.Context, table, column string) (bool, error) {
	return hasColumnOn(ctx, s.db, table, column)
}

// hasColumnOn 在给定的执行器上做 table_info 检查（事务内用）。
func hasColumnOn(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, table, column string) (bool, error) {
	rows, err := q.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return false, fmt.Errorf("store: pragma table_info: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dfltValue, &pk); err != nil {
			return false, fmt.Errorf("store: pragma table_info: %w", err)
		}
		if name == column {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("store: pragma table_info: %w", err)
	}
	return false, nil
}

// execAll 顺序执行一组 DDL。
func (s *SQLite) execAll(ctx context.Context, groups ...[]string) error {
	return execAllOn(ctx, s.db, groups...)
}

// execAllOn 在给定的执行器上顺序执行一组 DDL（事务内用）。
func execAllOn(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, groups ...[]string) error {
	for _, group := range groups {
		for _, ddl := range group {
			if _, err := q.ExecContext(ctx, ddl); err != nil {
				return fmt.Errorf("store: migrate: %w", err)
			}
		}
	}
	return nil
}

// Close 关闭底层连接池。
func (s *SQLite) Close() error {
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("store: close sqlite: %w", err)
	}
	return nil
}

// Insert 插入一条资产记录；id 冲突时返回数据库错误。
func (s *SQLite) Insert(ctx context.Context, a model.Asset) error {
	createdAt := a.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	var derivError any
	if a.DerivativeError != nil {
		b, err := json.Marshal(a.DerivativeError)
		if err != nil {
			return fmt.Errorf("store: marshal derivative_error: %w", err)
		}
		derivError = string(b)
	}
	derivs, err := marshalDerivatives(a.Derivatives)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO assets (id, storage_path, filename, mime, byte_size, width, height, sha256, alt, folder, state, derivative_error, derivatives, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.StoragePath, a.Filename, a.Mime, a.ByteSize, a.Width, a.Height,
		a.SHA256, a.Alt, a.Folder, string(a.State), derivError, derivs, createdAt.UnixNano())
	if err != nil {
		return fmt.Errorf("store: insert asset: %w", err)
	}
	return nil
}

// marshalDerivatives 把派生图列表编码成 JSON 列值（空列表存空串）。
func marshalDerivatives(ds []model.Derivative) (any, error) {
	if len(ds) == 0 {
		return "", nil
	}
	b, err := json.Marshal(ds)
	if err != nil {
		return nil, fmt.Errorf("store: marshal derivatives: %w", err)
	}
	return string(b), nil
}

// UpdateState 回写派生图就绪状态、派生图列表与失败信息。
//
// 这是 store.StateWriter 的实现：异步派生图完成后由服务层调用。
func (s *SQLite) UpdateState(ctx context.Context, id string, state model.State, derivatives []model.Derivative, derr *model.ErrorInfo) error {
	var derivError any
	if derr != nil {
		b, err := json.Marshal(derr)
		if err != nil {
			return fmt.Errorf("store: marshal derivative_error: %w", err)
		}
		derivError = string(b)
	}
	derivs, err := marshalDerivatives(derivatives)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE assets SET state = ?, derivative_error = ?, derivatives = ? WHERE id = ?`,
		string(state), derivError, derivs, id)
	if err != nil {
		return fmt.Errorf("store: update state: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update state: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Get 按 id 取一条记录；不存在时返回 ErrNotFound。
func (s *SQLite) Get(ctx context.Context, id string) (model.Asset, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+assetColumns+` FROM assets WHERE id = ?`, id)
	a, err := scanAsset(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Asset{}, ErrNotFound
	}
	if err != nil {
		return model.Asset{}, fmt.Errorf("store: get asset: %w", err)
	}
	return a, nil
}

// List 按筛选条件列出资产。
// total 与 items 用同一组 WHERE（total 不含游标与 limit）；items 恒为非 nil 切片。
func (s *SQLite) List(ctx context.Context, f model.ListFilter) ([]model.Asset, int, string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	conds, args := buildWhere(f)

	total, err := s.count(ctx, whereClause(conds), args)
	if err != nil {
		return nil, 0, "", err
	}

	listArgs := args
	if f.Cursor != "" {
		c, err := decodeCursor(f.Cursor)
		if err != nil {
			return nil, 0, "", err
		}
		// 游标只编码 created_at 位置 ⇒ 只有缺省排序（created_at DESC）能用。
		// 领域层已拒绝「自定义排序 ＋ cursor」（R15），这里按缺省语义拼条件。
		conds = append(conds, `(created_at < ? OR (created_at = ? AND id < ?))`)
		listArgs = append(append([]any{}, args...), c.createdAt, c.createdAt, c.id)
	}
	listWhere := whereClause(conds)
	pageClause, pageArgs := listPage(limit, f)

	rows, err := s.db.QueryContext(ctx,
		`SELECT `+assetColumns+` FROM assets`+listWhere+orderClause(f.Sort, f.Order)+pageClause,
		append(listArgs, pageArgs...)...)
	if err != nil {
		return nil, 0, "", fmt.Errorf("store: list assets: %w", err)
	}
	defer rows.Close()

	items := make([]model.Asset, 0, limit)
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, 0, "", fmt.Errorf("store: list assets: %w", err)
		}
		items = append(items, a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, "", fmt.Errorf("store: list assets: %w", err)
	}

	// 多取一条用于判断还有没有下一页。
	nextCursor := ""
	if len(items) > limit {
		items = items[:limit]
		// ⚠️ 只在**缺省排序**下发游标：游标编码的是 `created_at DESC` 下的位置
		// （encodeCursor 只带 created_at ＋ id），自定义排序下客户端把它送回来
		// 会被 `sort_cursor_conflict` 拒（R15）⇒ 发一个自己会拒的值比不发更难查。
		if cursorEligible(f.Sort, f.Order) {
			last := items[len(items)-1]
			nextCursor = encodeCursor(last.CreatedAt.UnixNano(), last.ID)
		}
	}
	return items, total, nextCursor, nil
}

// cursorEligible 判断这次查询能不能发游标。
//
// 空串算缺省（store 也可以被直接调用，那时 media 那层还没收敛过参数）。
func cursorEligible(sortKey, orderBy string) bool {
	if sortKey != "" && sortKey != model.SortCreatedAt {
		return false
	}
	if orderBy != "" && orderBy != model.OrderDesc {
		return false
	}
	return true
}

// listPage 组装 LIMIT / OFFSET 子句（R15：offset 是另一种翻页方式，与 cursor 二选一）。
//
// ⚠️ offset 为 0 与「没传」结果相同，但只有 OffsetSet 才说明调用方**用了** offset
// （冲突判定要用到这一点，见 media.Service.List）。
func listPage(limit int, f model.ListFilter) (string, []any) {
	args := []any{limit + 1}
	clause := ` LIMIT ?`
	if f.OffsetSet && f.Offset > 0 {
		clause += ` OFFSET ?`
		args = append(args, f.Offset)
	}
	return clause, args
}

// orderClause 把白名单枚举映射成 ORDER BY 子句（R15 / v0.6.0）。
//
// ⚠️ 只认 `model` 里的常量；未知值（或空串）回落到缺省 `created_at DESC`。
// 领域层已做过白名单校验 —— 这里的回落是**防御**，绝不允许把请求字符串拼进 SQL。
//
// ⚠️ `filename` 显式写 `COLLATE BINARY`：契约要求 UTF-8 字节序，不能依赖库的默认
// collation（某些构建/迁移会带上 locale 相关的 collation）⇒ 那样同一条契约向量
// 在不同实现上会给出不同顺序。
// ⚠️ 末尾的 `id <方向>` 是同值行的兜底：少了它，同纳秒入库 / 同体积 / 同名（不同目录）
// 的行在翻页时会**重复或漏掉**。
func orderClause(sortKey, orderBy string) string {
	col := "created_at"
	switch sortKey {
	case model.SortFilename:
		col = "filename COLLATE BINARY"
	case model.SortByteSize:
		col = "byte_size"
	}
	dir := "DESC"
	if orderBy == model.OrderAsc {
		dir = "ASC"
	}
	return " ORDER BY " + col + " " + dir + ", id " + dir
}

// UpdateMeta 改展示名、alt 与所属素材文件夹；nil 表示该字段不改。
// ⚠️ 只改这三列：storage_path（寻址）不受影响（R2），改 folder 也不影响它（R13）。
func (s *SQLite) UpdateMeta(ctx context.Context, id string, filename *string, alt *string, folder *string) (model.Asset, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE assets SET filename = COALESCE(?, filename), alt = COALESCE(?, alt), folder = COALESCE(?, folder) WHERE id = ?`,
		filename, alt, folder, id)
	if err != nil {
		return model.Asset{}, fmt.Errorf("store: update asset: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return model.Asset{}, fmt.Errorf("store: update asset: %w", err)
	}
	if n == 0 {
		return model.Asset{}, ErrNotFound
	}
	return s.Get(ctx, id)
}

// Delete 删除一条记录；不存在时返回 ErrNotFound。
func (s *SQLite) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM assets WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete asset: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete asset: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// 素材文件夹（R13 / R14 / R16）
// ---------------------------------------------------------------------------

// EnsureFolder 幂等创建文件夹：逐段插入祖先（`mkdir -p`）。
//
// created 只反映**目标路径**这一次是否新建；祖先是否新建不体现在返回值里
// （契约只关心目标：已存在 ⇒ false，而不是 409）。
func (s *SQLite) EnsureFolder(ctx context.Context, path string) (created bool, err error) {
	path = strings.Trim(path, "/")
	if path == "" {
		// 根不是 folders 表里的行（空串就是「不属于任何文件夹」）。
		return false, nil
	}
	segs := strings.Split(path, "/")
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("store: ensure folder: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for i := range segs {
		full := strings.Join(segs[:i+1], "/")
		parent := strings.Join(segs[:i], "/")
		res, execErr := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO folders (path, parent, name, created_at) VALUES (?, ?, ?, ?)`,
			full, parent, segs[i], now)
		if execErr != nil {
			return false, fmt.Errorf("store: ensure folder: %w", execErr)
		}
		if i == len(segs)-1 {
			n, rowsErr := res.RowsAffected()
			if rowsErr != nil {
				return false, fmt.Errorf("store: ensure folder: %w", rowsErr)
			}
			created = n > 0
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("store: ensure folder: %w", err)
	}
	return created, nil
}

// FolderExists 判断文件夹是否存在；空串 = 根 ⇒ 恒存在。
func (s *SQLite) FolderExists(ctx context.Context, path string) (bool, error) {
	if strings.Trim(path, "/") == "" {
		return true, nil
	}
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM folders WHERE path = ?`, path).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: folder exists: %w", err)
	}
	return true, nil
}

// DeleteFolder 只删空文件夹（R14：**不做级联删除**）。
//
// 三项判断（存在性 → 非空 → 删除）放在同一个事务里：分开做的话，
// 「查完是空的」与「真的删」之间可能被塞进一个资产，删完就变成孤儿引用。
func (s *SQLite) DeleteFolder(ctx context.Context, path string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: delete folder: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var one int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM folders WHERE path = ?`, path).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("store: delete folder: %w", err)
	}

	var assets, children int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM assets WHERE folder = ?`, path).Scan(&assets); err != nil {
		return fmt.Errorf("store: delete folder: %w", err)
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM folders WHERE parent = ?`, path).Scan(&children); err != nil {
		return fmt.Errorf("store: delete folder: %w", err)
	}
	if assets > 0 || children > 0 {
		// 不做级联：一次点击删掉 N 个可能正被正文引用的资产，而引用检查属宿主
		// （auth.md §6），服务看不见引用。
		return errs.New(errs.CodeFolderNotEmpty, map[string]any{
			"asset_count":  assets,
			"folder_count": children,
		})
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM folders WHERE path = ?`, path); err != nil {
		return fmt.Errorf("store: delete folder: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: delete folder: %w", err)
	}
	return nil
}

// ForceDeleteFolder 无视非空直接删文件夹行（不动资产）。
// ⚠️ 只供 R14 的反事实开关（media.Rules.FolderDeleteAllowNonEmpty）；正常路径不走这里。
func (s *SQLite) ForceDeleteFolder(ctx context.Context, path string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM folders WHERE path = ?`, path)
	if err != nil {
		return fmt.Errorf("store: force delete folder: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: force delete folder: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListFolders 列 parent 的**直接**子文件夹（R16），按 path 升序。
//
// asset_count 是**子树**口径：`folder == P` 或 `folder` 以 `P + "/"` 开头。
//
// ⚠️ **不要用 LIKE 做子树匹配**：文件夹名里的 `%` / `_` 是普通字符，
// 却是 LIKE 的通配符 ⇒ `a%b` 会匹配到 `axxb`。这里用 substr 做定长前缀比对：
// `substr(folder, 1, length(P) + 1) = P || '/'`。
func (s *SQLite) ListFolders(ctx context.Context, parent string, kinds []string, limit int) (model.FolderList, error) {
	if limit <= 0 {
		limit = 200
	}
	const maxFolderListLimit = 500
	if limit > maxFolderListLimit {
		limit = maxFolderListLimit
	}

	// 子树内资产数（R16）：给了 kind ⇒ 只数匹配 kind 的。
	//
	// ⚠️ 子树判定用的是**可索引的半开区间**，不是 `substr(...) = ...`：
	//    以 `f.path + '/'` 开头的字符串，恰好落在 `[f.path+'/', f.path+'0')` 里
	//    （逐字节比较时，分隔符 '/' 0x2F 小于 '0' 0x30，且两者之间没有别的字节）。
	//    旧写法 `substr(a.folder, 1, length(f.path)+1) = f.path || '/'` 语义等价，
	//    但函数调用让 `idx_assets_folder` 完全用不上 —— 每列一个直接子级都要全表扫。
	//    仍然**不用 LIKE**：folder 名里允许 `%` / `_`，那会被当通配符（见
	//    `TestListFoldersSubtreeMatchIsNotLike`）。
	assetCount := `(SELECT COUNT(*) FROM assets a WHERE (a.folder = f.path` +
		` OR (a.folder > f.path || '/' AND a.folder < f.path || '0'))`
	if parts := kindMimeConds(kinds); len(parts) > 0 {
		assetCount += ` AND (` + strings.Join(parts, " OR ") + `)`
	}
	assetCount += `)`

	query := `SELECT f.path, f.name, ` + assetCount + ` AS asset_count,` +
		` (SELECT COUNT(*) FROM folders c WHERE c.parent = f.path) AS folder_count` +
		` FROM folders f WHERE f.parent = ?`
	if len(kinds) > 0 {
		// kind 感知：只返回「子树内存在匹配资产」的文件夹（asset_count > 0）。
		query = `SELECT * FROM (` + query + `) WHERE asset_count > 0`
	}
	query += ` ORDER BY path ASC LIMIT ?`

	// 多取一条判断是否被 limit 截断（R16：不静默）。
	rows, err := s.db.QueryContext(ctx, query, parent, limit+1)
	if err != nil {
		return model.FolderList{}, fmt.Errorf("store: list folders: %w", err)
	}
	defer rows.Close()

	items := make([]model.Folder, 0, limit)
	for rows.Next() {
		var it model.Folder
		if err := rows.Scan(&it.Path, &it.Name, &it.AssetCount, &it.FolderCount); err != nil {
			return model.FolderList{}, fmt.Errorf("store: list folders: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return model.FolderList{}, fmt.Errorf("store: list folders: %w", err)
	}

	truncated := false
	if len(items) > limit {
		items = items[:limit]
		truncated = true
	}
	return model.FolderList{Items: items, Truncated: truncated}, nil
}

// count 按同一组筛选统计总条数（不含游标与 limit）。
func (s *SQLite) count(ctx context.Context, where string, args []any) (int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM assets`+where, args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("store: count assets: %w", err)
	}
	return total, nil
}

// buildWhere 组装筛选条件（不含游标）。
//
// ⚠️ kind 不是表里的列（R3）⇒ 过滤靠 mime 前缀。三种「有前缀」的类各自一个 LIKE，
// document 是**排除式**（非空且不属于 image/video/audio），other 是空 mime。
// 多值之间是「或」—— 编辑器的「插入视频/音频」是一个入口，要同时看到 video 与 audio。
func buildWhere(f model.ListFilter) (conds []string, args []any) {
	if parts := kindMimeConds(f.Kinds); len(parts) > 0 {
		conds = append(conds, "("+strings.Join(parts, " OR ")+")")
	}

	if f.Query != "" {
		// ⚠️ 通配符 % / _ 不转义、词条不归一化 —— R11 刻意保留 cms-kny 口径。
		pattern := "%" + f.Query + "%"
		conds = append(conds, `(LOWER(filename) LIKE LOWER(?) OR LOWER(COALESCE(alt, '')) LIKE LOWER(?))`)
		args = append(args, pattern, pattern)
	}
	if f.Prefix != "" {
		if f.PrefixAtSegment {
			// 段边界谓词：以 `P/` 开头的路径恰好落在 (P+'/', P+'0') 之间
			// （'/' = 0x2F 与 '0' = 0x30 相邻，中间没有别的字节）。
			// ⚠️ 只有「令牌授权的根目录」走这条（model.ListFilter.PrefixAtSegment）：
			//    裸 LIKE 会把 `2026/1` 当成 `2026/11/…` 的前缀，让 total / 游标
			//    把授权范围外的行也算进去（auth.md §6.1 禁止「items 空、total 非 0」）。
			conds = append(conds, `(storage_path = ? OR (storage_path > ? || '/' AND storage_path < ? || '0'))`)
			args = append(args, f.Prefix, f.Prefix, f.Prefix)
		} else {
			conds = append(conds, `storage_path LIKE ? || '%'`)
			args = append(args, f.Prefix)
		}
	}
	if f.State != "" {
		conds = append(conds, `state = ?`)
		args = append(args, f.State)
	}
	// 素材文件夹：**精确**匹配（R14），三档语义由 *string 表达 ——
	// nil = 不筛；"" = 只要根；"a/b" = 只要该文件夹直属（不含子文件夹）。
	if f.Folder != nil {
		conds = append(conds, `folder = ?`)
		args = append(args, *f.Folder)
	}

	return conds, args
}

// kindMimeConds 把 kind（可多值）翻成 mime 前缀条件（R3）。
//
// ⚠️ kind 不是表里的列 ⇒ 过滤只能按 mime 前缀；multi-value 之间是「或」。
// 生成的都是字面量 SQL（无占位符），所以调用方可以把它拼进任何子查询。
func kindMimeConds(kinds []string) []string {
	if len(kinds) == 0 {
		return nil
	}
	parts := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		switch kind {
		case string(model.KindImage):
			parts = append(parts, `mime LIKE 'image/%'`)
		case string(model.KindVideo):
			parts = append(parts, `mime LIKE 'video/%'`)
		case string(model.KindAudio):
			parts = append(parts, `mime LIKE 'audio/%'`)
		case string(model.KindDocument):
			parts = append(parts, `(mime <> '' AND mime NOT LIKE 'image/%'`+
				` AND mime NOT LIKE 'video/%' AND mime NOT LIKE 'audio/%')`)
		case string(model.KindOther):
			parts = append(parts, `mime = ''`)
		default:
			// ⚠️ 不认识的 kind ⇒ **匹配不到任何行**，不是「不加条件」。
			//    后者会让一个拼错的 kind 静默退化成「返回全部」—— 比报错难查得多。
			//    `TestKindMimeCondsCoversAllKinds` 保证 model.AllKinds 里每个值都有上面一支。
			parts = append(parts, `0`)
		}
	}
	return parts
}

// whereClause 把条件拼成 WHERE 子句；无条件时返回空串。
func whereClause(conds []string) string {
	if len(conds) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(conds, " AND ")
}

// rowScanner 兼容 *sql.Row 与 *sql.Rows。
type rowScanner interface {
	Scan(dest ...any) error
}

// scanAsset 把一行记录读成 model.Asset。
func scanAsset(sc rowScanner) (model.Asset, error) {
	var (
		a          model.Asset
		width      sql.NullInt64
		height     sql.NullInt64
		sha256     sql.NullString
		alt        sql.NullString
		derivError sql.NullString
		derivs     sql.NullString
		state      string
		createdAt  int64
	)
	err := sc.Scan(&a.ID, &a.StoragePath, &a.Filename, &a.Mime, &a.ByteSize,
		&width, &height, &sha256, &alt, &a.Folder, &state, &derivError, &derivs, &createdAt)
	if err != nil {
		return model.Asset{}, err
	}

	if width.Valid {
		w := int(width.Int64)
		a.Width = &w
	}
	if height.Valid {
		h := int(height.Int64)
		a.Height = &h
	}
	if sha256.Valid {
		a.SHA256 = sha256.String
	}
	if alt.Valid {
		v := alt.String
		a.Alt = &v
	}
	a.State = model.State(state)
	a.CreatedAt = time.Unix(0, createdAt).UTC()
	a.Kind = kindOf(a.Mime)

	if derivError.Valid && derivError.String != "" {
		var ei model.ErrorInfo
		if err := json.Unmarshal([]byte(derivError.String), &ei); err != nil {
			return model.Asset{}, fmt.Errorf("store: decode derivative_error: %w", err)
		}
		a.DerivativeError = &ei
	}
	if derivs.Valid && derivs.String != "" {
		var list []model.Derivative
		if err := json.Unmarshal([]byte(derivs.String), &list); err != nil {
			return model.Asset{}, fmt.Errorf("store: decode derivatives: %w", err)
		}
		a.Derivatives = list
	}
	return a, nil
}

// kindOf 按 mime 推导 kind（R3：kind 不是表里的列）。
//
// ⚠️ 规则本体在 `model.KindOf` —— 这里只是薄别名。别在这里复制一份 switch：
// store 与 media 各写一份的话，扩类型时漏改一边就会「刚上传是 video、列表里变 document」，
// 而且两份各自自洽、没有任何测试会红。
func kindOf(mime string) model.Kind { return model.KindOf(mime) }

// cursor 是不透明的翻页位置：created_at 的 Unix 纳秒 ＋ id。
type cursor struct {
	createdAt int64
	id        string
}

// encodeCursor 编码游标：base64url(created_at 纳秒 + "\n" + id)。
func encodeCursor(createdAt int64, id string) string {
	raw := strconv.FormatInt(createdAt, 10) + "\n" + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// decodeCursor 解码游标；失败返回 ErrInvalidCursor（调用方要把它映射成 invalid_request）。
func decodeCursor(s string) (cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, ErrInvalidCursor
	}
	parts := strings.SplitN(string(raw), "\n", 2)
	if len(parts) != 2 || parts[1] == "" {
		return cursor{}, ErrInvalidCursor
	}
	ns, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return cursor{}, ErrInvalidCursor
	}
	return cursor{createdAt: ns, id: parts[1]}, nil
}
