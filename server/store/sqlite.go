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

	"gitee.com/juzee_admin/weave-asset/server/model"

	_ "modernc.org/sqlite"
)

// SQLite 是基于 modernc.org/sqlite 的 Store 实现。
type SQLite struct {
	db *sql.DB
}

// errInvalidCursor 表示游标无法解码。
var errInvalidCursor = errors.New("store: invalid cursor")

// 建表语句（幂等）。created_at 存 Unix 纳秒整数；kind 不存列，由 mime 推导（R3）。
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
  state            TEXT NOT NULL,
  derivative_error TEXT,
  derivatives      TEXT,
  created_at       TIMESTAMP NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS idx_assets_created ON assets (created_at DESC, id DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_assets_mime    ON assets (mime)`,
}

// assetColumns 是读取用的列清单，顺序与 scanAsset 一致。
const assetColumns = `id, storage_path, filename, mime, byte_size, width, height, sha256, alt, state, derivative_error, derivatives, created_at`

// OpenSQLite 打开（或创建）SQLite 数据库并建表。
// path 为文件路径；传 ":memory:" 用内存库。
func OpenSQLite(ctx context.Context, path string) (*SQLite, error) {
	if path == "" {
		return nil, errors.New("store: sqlite path is empty")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("store: open sqlite: %w", err)
	}
	if path == ":memory:" {
		// 内存库每条连接各是一个独立库（"no such table"）⇒ 连接池必须收缩到 1。
		db.SetMaxOpenConns(1)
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

// migrate 建表与建索引。
func (s *SQLite) migrate(ctx context.Context) error {
	for _, ddl := range schemaDDL {
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("store: migrate: %w", err)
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
		`INSERT INTO assets (id, storage_path, filename, mime, byte_size, width, height, sha256, alt, state, derivative_error, derivatives, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.StoragePath, a.Filename, a.Mime, a.ByteSize, a.Width, a.Height,
		a.SHA256, a.Alt, string(a.State), derivError, derivs, createdAt.UnixNano())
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
		// 排序是 DESC ⇒ 翻页条件用「小于」。
		conds = append(conds, `(created_at < ? OR (created_at = ? AND id < ?))`)
		listArgs = append(append([]any{}, args...), c.createdAt, c.createdAt, c.id)
	}
	listWhere := whereClause(conds)

	rows, err := s.db.QueryContext(ctx,
		`SELECT `+assetColumns+` FROM assets`+listWhere+` ORDER BY created_at DESC, id DESC LIMIT ?`,
		append(listArgs, limit+1)...)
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
		last := items[len(items)-1]
		nextCursor = encodeCursor(last.CreatedAt.UnixNano(), last.ID)
	}
	return items, total, nextCursor, nil
}

// UpdateMeta 改展示名与 alt；nil 表示该字段不改。
// ⚠️ 只改 filename/alt 两列，storage_path（寻址）不受影响（R2）。
func (s *SQLite) UpdateMeta(ctx context.Context, id string, filename *string, alt *string) (model.Asset, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE assets SET filename = COALESCE(?, filename), alt = COALESCE(?, alt) WHERE id = ?`,
		filename, alt, id)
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
	if len(f.Kinds) > 0 {
		var parts []string
		for _, kind := range f.Kinds {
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
			}
		}
		if len(parts) > 0 {
			conds = append(conds, "("+strings.Join(parts, " OR ")+")")
		}
	}

	if f.Query != "" {
		// ⚠️ 通配符 % / _ 不转义、词条不归一化 —— R11 刻意保留 cms-kny 口径。
		pattern := "%" + f.Query + "%"
		conds = append(conds, `(LOWER(filename) LIKE LOWER(?) OR LOWER(COALESCE(alt, '')) LIKE LOWER(?))`)
		args = append(args, pattern, pattern)
	}
	if f.Prefix != "" {
		conds = append(conds, `storage_path LIKE ? || '%'`)
		args = append(args, f.Prefix)
	}
	if f.State != "" {
		conds = append(conds, `state = ?`)
		args = append(args, f.State)
	}

	return conds, args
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
		&width, &height, &sha256, &alt, &state, &derivError, &derivs, &createdAt)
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

// decodeCursor 解码游标；失败返回 errInvalidCursor（消息为 "store: invalid cursor"）。
func decodeCursor(s string) (cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, errInvalidCursor
	}
	parts := strings.SplitN(string(raw), "\n", 2)
	if len(parts) != 2 || parts[1] == "" {
		return cursor{}, errInvalidCursor
	}
	ns, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return cursor{}, errInvalidCursor
	}
	return cursor{createdAt: ns, id: parts[1]}, nil
}
