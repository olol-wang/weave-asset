package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"gitee.com/juzee_admin/weave-asset/server/errs"
	"gitee.com/juzee_admin/weave-asset/server/model"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

// legacyDDL 是 v0.4.0（spec 0.5.0 之前）的建表语句：**没有** folder 列，也没有 folders 表。
//
// ⚠️ 它必须逐字保留旧形状 —— 用它建出来的库就是「真老库」，
// 新代码打开它时如果只跑 CREATE TABLE IF NOT EXISTS，folder 列永远不会出现。
const legacyDDL = `CREATE TABLE assets (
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
)`

// openStore 开一个干净的库。
func openStore(t *testing.T) *store.SQLite {
	t.Helper()
	st, err := store.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "meta.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// insertAsset 插一条资产（只填断言用得上的字段）。
func insertAsset(t *testing.T, st *store.SQLite, id, folder, mime string, createdAt time.Time) {
	t.Helper()
	err := st.Insert(context.Background(), model.Asset{
		ID:          id,
		StoragePath: "2026/11/" + id + ".bin",
		Filename:    id + ".bin",
		Mime:        mime,
		ByteSize:    1,
		State:       model.StateReady,
		Folder:      folder,
		CreatedAt:   createdAt,
	})
	if err != nil {
		t.Fatalf("插入资产 %s 失败: %v", id, err)
	}
}

// TestMigrateRefusesNewerSchema 守降级保护：更新部署写过的库（user_version 更高）
// 必须显式拒绝；旧实现会拿旧 DDL 继续跑出不兼容结构（ocr 全仓扫描 H8）。
func TestMigrateRefusesNewerSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "newer.db")
	st, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatalf("建库失败: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("关库失败: %v", err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("开裸库失败: %v", err)
	}
	if _, err := raw.ExecContext(ctx, `PRAGMA user_version = 99`); err != nil {
		t.Fatalf("写更新版本失败: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("关裸库失败: %v", err)
	}

	if _, err := store.OpenSQLite(ctx, path); err == nil {
		t.Fatal("更新 schema 的库应被拒绝，旧代码会拿旧 DDL 继续跑")
	}
}

// TestMigrateLegacySchemaKeepsData 是老库升级的回归测试。
//
// ⚠️ 这条是**必须**的：老库上 `CREATE TABLE IF NOT EXISTS assets` 是 no-op，
// 没有显式 ALTER 的话 folder 列不会出现，之后每一次读写都会 "no such column"。
// 断言三件事：列出现了、老行 folder='' （落在根）、数据一个字段都没丢。
func TestMigrateLegacySchemaKeepsData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")

	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("打开老库失败: %v", err)
	}
	if _, err := legacy.ExecContext(ctx, legacyDDL); err != nil {
		t.Fatalf("建老表失败: %v", err)
	}
	const createdAt = int64(1762000000000000000)
	if _, err := legacy.ExecContext(ctx,
		`INSERT INTO assets (id, storage_path, filename, mime, byte_size, width, height, sha256, alt, state, derivative_error, derivatives, created_at)
		 VALUES ('01LEGACYASSET0000000000000', '2026/11/01LEGACYASSET0000000000000.jpg', 'old.jpg', 'image/jpeg', 1234, 8, 6, 'abc', '旧图', 'ready', NULL, '', ?)`,
		createdAt); err != nil {
		t.Fatalf("插入老行失败: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("关老库失败: %v", err)
	}

	// 新代码打开老库 ⇒ 迁移必须补齐列与表。
	st, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatalf("新代码打开老库失败: %v", err)
	}
	got, err := st.Get(ctx, "01LEGACYASSET0000000000000")
	if err != nil {
		st.Close()
		t.Fatalf("读老行失败: %v", err)
	}
	if got.Folder != "" {
		t.Errorf("老行的 folder 应当取默认值（根，空串），实际 %q", got.Folder)
	}
	if got.Filename != "old.jpg" || got.Mime != "image/jpeg" || got.ByteSize != 1234 {
		t.Errorf("老行数据丢了: %+v", got)
	}
	if got.Width == nil || *got.Width != 8 || got.Height == nil || *got.Height != 6 {
		t.Errorf("宽高丢了: %+v", got)
	}
	if got.SHA256 != "abc" || got.Alt == nil || *got.Alt != "旧图" {
		t.Errorf("sha256/alt 丢了: %+v", got)
	}
	if got.CreatedAt.UnixNano() != createdAt {
		t.Errorf("created_at 变了: %d", got.CreatedAt.UnixNano())
	}
	// folders 表也必须建出来（否则 /folders 直接 500）。
	if _, err := st.ListFolders(ctx, "", nil, 10); err != nil {
		st.Close()
		t.Fatalf("迁移后 folders 表不可用: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("关库失败: %v", err)
	}

	// user_version 必须是 2（再开一次不会重复 ALTER）。
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("重开库失败: %v", err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatalf("读 user_version 失败: %v", err)
	}
	if version != 2 {
		t.Fatalf("user_version 期望 2，实际 %d", version)
	}
	// storage_path 索引必须存在（列表 prefix 的段边界区间查询要用）。
	var idxName string
	if err := db.QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type='index' AND name='idx_assets_storage_path'`).
		Scan(&idxName); err != nil {
		t.Fatalf("storage_path 索引不存在: %v", err)
	}

	// 再开一次应当完全无副作用（幂等）。
	st2, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatalf("第二次打开失败（迁移不幂等）: %v", err)
	}
	defer st2.Close()
}

// TestMigrateIsAtomic 验证迁移整体在一个事务里：
// 中途失败时，前面已经跑过的 DDL 必须一起回滚 —— 不能留下「建了一半」的库。
//
// 造法：先手工建一张**结构不对**的 folders 表 ⇒ foldersDDL 里的索引建不出来。
// 旧实现（逐条自动提交）此时 assets 表已经落地、user_version 还是 0;
// 现在两者都应当回滚干净。
func TestMigrateIsAtomic(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "half.db")

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	// 结构不对：没有 parent 列 ⇒ foldersDDL 的 `CREATE INDEX ... (parent)` 必失败。
	if _, err := raw.ExecContext(ctx, `CREATE TABLE folders (wrong TEXT)`); err != nil {
		t.Fatalf("建冲突表失败: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("关库失败: %v", err)
	}

	if _, err := store.OpenSQLite(ctx, path); err == nil {
		t.Fatal("迁移应当失败（folders 表结构冲突）")
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("重开库失败: %v", err)
	}
	defer db.Close()

	var name string
	err = db.QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type='table' AND name='assets'`).Scan(&name)
	if err == nil {
		t.Fatalf("迁移失败却留下了 assets 表（%q）⇒ DDL 没有回滚", name)
	}
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatalf("读 user_version 失败: %v", err)
	}
	if version != 0 {
		t.Fatalf("迁移失败后 user_version 应当仍是 0，实际 %d", version)
	}
}

// TestEnsureFolderIdempotentWithAncestors 验证 R14 的幂等 ＋ mkdir -p。
func TestEnsureFolderIdempotentWithAncestors(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)

	created, err := st.EnsureFolder(ctx, "a/b/c")
	if err != nil {
		t.Fatalf("建文件夹失败: %v", err)
	}
	if !created {
		t.Fatal("首次创建应当 created=true")
	}
	// 祖先必须一并建出来。
	for _, p := range []string{"a", "a/b", "a/b/c"} {
		ok, err := st.FolderExists(ctx, p)
		if err != nil {
			t.Fatalf("查 %s 失败: %v", p, err)
		}
		if !ok {
			t.Fatalf("祖先 %s 没被隐式创建", p)
		}
	}
	// 幂等：再建一次 created=false，且不报错。
	created, err = st.EnsureFolder(ctx, "a/b/c")
	if err != nil {
		t.Fatalf("重复创建失败: %v", err)
	}
	if created {
		t.Fatal("已存在时 created 应当为 false（不是 409）")
	}
	// 根不是 folders 表里的行。
	created, err = st.EnsureFolder(ctx, "")
	if err != nil || created {
		t.Fatalf("根不该被建行：created=%v err=%v", created, err)
	}
}

// TestDeleteFolderRules 验证 R14 的「只删空文件夹」。
func TestDeleteFolderRules(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)

	// ① 不存在 ⇒ ErrNotFound。
	if err := st.DeleteFolder(ctx, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("删不存在的文件夹期望 ErrNotFound，实际 %v", err)
	}

	// ② 空文件夹 ⇒ 删得掉。
	if _, err := st.EnsureFolder(ctx, "empty"); err != nil {
		t.Fatalf("建文件夹失败: %v", err)
	}
	if err := st.DeleteFolder(ctx, "empty"); err != nil {
		t.Fatalf("删空文件夹失败: %v", err)
	}

	// ③ 有直属资产 ⇒ folder_not_empty。
	if _, err := st.EnsureFolder(ctx, "with-asset"); err != nil {
		t.Fatalf("建文件夹失败: %v", err)
	}
	insertAsset(t, st, "01ASSETINFOLDER00000000000", "with-asset", "image/png", time.Now().UTC())
	err := st.DeleteFolder(ctx, "with-asset")
	de, ok := errs.As(err)
	if !ok || de.Code != errs.CodeFolderNotEmpty {
		t.Fatalf("有直属资产时期望 folder_not_empty，实际 %v", err)
	}

	// ④ 有子文件夹 ⇒ folder_not_empty（哪怕子文件夹是空的）。
	if _, err := st.EnsureFolder(ctx, "parent/child"); err != nil {
		t.Fatalf("建文件夹失败: %v", err)
	}
	err = st.DeleteFolder(ctx, "parent")
	if de, ok := errs.As(err); !ok || de.Code != errs.CodeFolderNotEmpty {
		t.Fatalf("有子文件夹时期望 folder_not_empty，实际 %v", err)
	}
	// 子文件夹自己还是空的 ⇒ 可以删；删完父目录也就空了。
	if err := st.DeleteFolder(ctx, "parent/child"); err != nil {
		t.Fatalf("删空子文件夹失败: %v", err)
	}
	if err := st.DeleteFolder(ctx, "parent"); err != nil {
		t.Fatalf("删空的父文件夹失败: %v", err)
	}
}

// TestListFoldersSubtreeCounts 验证 R16：只返直接子级 ＋ 子树计数 ＋ 排序 ＋ kind 感知。
func TestListFoldersSubtreeCounts(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)

	for _, p := range []string{"photos", "photos/2024", "photos/2024/deep", "docs", "empty"} {
		if _, err := st.EnsureFolder(ctx, p); err != nil {
			t.Fatalf("建 %s 失败: %v", p, err)
		}
	}
	// photos 直属一张图；photos/2024 直属一段视频；photos/2024/deep 直属一张图；
	// docs 直属一个 pdf。
	insertAsset(t, st, "01IMGATPHOTOS000000000000", "photos", "image/png", time.Now().UTC())
	insertAsset(t, st, "01VIDEOIN2024000000000000", "photos/2024", "video/mp4", time.Now().UTC())
	insertAsset(t, st, "01IMGDEEP000000000000000", "photos/2024/deep", "image/jpeg", time.Now().UTC())
	insertAsset(t, st, "01DOCINDOCS000000000000000", "docs", "application/pdf", time.Now().UTC())

	// 根的直接子级：docs / empty / photos（path 升序），不含更深层。
	list, err := st.ListFolders(ctx, "", nil, 100)
	if err != nil {
		t.Fatalf("列根文件夹失败: %v", err)
	}
	if list.Truncated {
		t.Fatalf("3 个文件夹不该被 limit=100 截断")
	}
	var paths []string
	for _, it := range list.Items {
		paths = append(paths, it.Path)
	}
	want := []string{"docs", "empty", "photos"}
	if len(paths) != len(want) {
		t.Fatalf("根的直接子级期望 %v，实际 %v", want, paths)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("排序/内容不对：期望 %v，实际 %v", want, paths)
		}
	}

	byPath := map[string]model.Folder{}
	for _, it := range list.Items {
		byPath[it.Path] = it
	}
	// photos 的 asset_count 是**子树**口径：photos(1) + 2024(1) + deep(1) = 3。
	if got := byPath["photos"].AssetCount; got != 3 {
		t.Errorf("photos 的子树资产数期望 3，实际 %d", got)
	}
	if got := byPath["photos"].FolderCount; got != 1 {
		t.Errorf("photos 的直接子文件夹数期望 1，实际 %d", got)
	}
	if got := byPath["empty"].AssetCount; got != 0 {
		t.Errorf("empty 的资产数期望 0，实际 %d", got)
	}

	// kind=image ⇒ 只返回子树内有图片的文件夹，且计数只数图片。
	img, err := st.ListFolders(ctx, "", []string{string(model.KindImage)}, 100)
	if err != nil {
		t.Fatalf("按 kind 列文件夹失败: %v", err)
	}
	imgByPath := map[string]model.Folder{}
	for _, it := range img.Items {
		imgByPath[it.Path] = it
	}
	if _, ok := imgByPath["docs"]; ok {
		t.Error("docs 子树里没有图片，不该出现在 kind=image 的结果里")
	}
	if got := imgByPath["photos"].AssetCount; got != 2 {
		t.Errorf("photos 子树图片数期望 2，实际 %d", got)
	}

	// photos/2024 的下级只有 deep（不含更深层）。
	child, err := st.ListFolders(ctx, "photos/2024", nil, 100)
	if err != nil {
		t.Fatalf("列子级失败: %v", err)
	}
	if len(child.Items) != 1 || child.Items[0].Path != "photos/2024/deep" {
		t.Fatalf("photos/2024 的子级期望只有 deep，实际 %+v", child.Items)
	}
	if child.Items[0].Name != "deep" {
		t.Fatalf("name 应当是最后一段，实际 %q", child.Items[0].Name)
	}

	// limit 截断必须显式：limit=1 ⇒ 1 条 ＋ truncated=true。
	cut, err := st.ListFolders(ctx, "", nil, 1)
	if err != nil {
		t.Fatalf("截断列文件夹失败: %v", err)
	}
	if len(cut.Items) != 1 || !cut.Truncated {
		t.Fatalf("limit=1 期望 1 条 + truncated，实际 %d 条 / %v", len(cut.Items), cut.Truncated)
	}
}

// TestListFoldersSubtreeBoundary 守住「子树计数用半开区间」的边界（v0.6.1）：
// 目录 `a` 的子树**不包含** `ab` / `a0` / `a-b` 这类「同前缀但是兄弟」的目录。
//
// ⚠️ 区间是 `[a+'/', a+'0')`：分隔符 `/`(0x2F) 与上界 `0`(0x30) 之间没有别的字节，
//    所以任何以 `a/` 开头的字符串都落在里面，而 `ab` / `a0` 都不落。
//    这条断言在改成「裸前缀比较」或「去掉上界」时会立刻红。
func TestListFoldersSubtreeBoundary(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)

	paths := []string{"a", "a/child", "ab", "a0", "a-b", "a b"}
	for i, p := range paths {
		if _, err := st.EnsureFolder(ctx, p); err != nil {
			t.Fatalf("建 %s 失败: %v", p, err)
		}
		id := fmt.Sprintf("01BOUNDARY%016d", i)
		insertAsset(t, st, id, p, "image/png", time.Now().UTC().Add(time.Duration(i)))
	}

	list, err := st.ListFolders(ctx, "", nil, 100)
	if err != nil {
		t.Fatalf("列文件夹失败: %v", err)
	}
	byPath := map[string]model.Folder{}
	for _, it := range list.Items {
		byPath[it.Path] = it
	}
	// a 的子树 = a 自己 + a/child = 2；兄弟目录不能算进来。
	if got := byPath["a"].AssetCount; got != 2 {
		t.Fatalf("a 的子树计数期望 2（a ＋ a/child），实际 %d —— 兄弟目录被算进去了", got)
	}
	for _, sibling := range []string{"ab", "a0", "a-b", "a b"} {
		if got := byPath[sibling].AssetCount; got != 1 {
			t.Fatalf("%s 的机会只有直属那一条（1），实际 %d", sibling, got)
		}
	}
}

// TestListFoldersSubtreeMatchIsNotLike 守住「子树匹配不能用 LIKE」。
//
// ⚠️ 文件夹名里允许 `%` 与 `_`（R13 只排除控制字符/零宽字符）。
// 用 LIKE 的话 `a%` 会匹配 `axxx`、`a_` 会匹配 `ab` ⇒ 计数虚高且跨目录串味。
func TestListFoldersSubtreeMatchIsNotLike(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)

	for _, p := range []string{"a%b", "axxb", "a_b", "acb"} {
		if _, err := st.EnsureFolder(ctx, p); err != nil {
			t.Fatalf("建 %s 失败: %v", p, err)
		}
		insertAsset(t, st, "01A"+p+"ASSET0000000000", p, "image/png", time.Now().UTC())
	}

	list, err := st.ListFolders(ctx, "", nil, 100)
	if err != nil {
		t.Fatalf("列文件夹失败: %v", err)
	}
	for _, it := range list.Items {
		if it.AssetCount != 1 {
			// 每个文件夹只有一个直属资产；LIKE 会把它变成 2/3。
			t.Errorf("文件夹 %q 的子树资产数期望 1，实际 %d（有 LIKE 串味？）", it.Path, it.AssetCount)
		}
	}
}

// TestListFolderFilterAndOffset 验证 R14 的精确过滤与 R15 的 offset 分页。
func TestListFolderFilterAndOffset(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)

	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	insertAsset(t, st, "01ROOTASSET100000000000000", "", "image/png", base.Add(1*time.Second))
	insertAsset(t, st, "01ROOTASSET200000000000000", "", "image/png", base.Add(2*time.Second))
	insertAsset(t, st, "01AFOLDERASSET000000000000", "a/b", "image/png", base.Add(3*time.Second))
	insertAsset(t, st, "01AASSET000000000000000000", "a", "image/png", base.Add(4*time.Second))

	// ① nil = 不筛 ⇒ 全部 4 条。
	all, total, _, err := st.List(ctx, model.ListFilter{Limit: 10})
	if err != nil || total != 4 || len(all) != 4 {
		t.Fatalf("不筛文件夹期望 4 条，实际 total=%d len=%d err=%v", total, len(all), err)
	}

	// ② 指向 "" = 只要根。
	root := ""
	roots, total, _, err := st.List(ctx, model.ListFilter{Limit: 10, Folder: &root})
	if err != nil || total != 2 || len(roots) != 2 {
		t.Fatalf("根期望 2 条，实际 total=%d len=%d err=%v", total, len(roots), err)
	}
	for _, a := range roots {
		if a.Folder != "" {
			t.Fatalf("根结果里混进了 %q", a.Folder)
		}
	}

	// ③ 指向 "a/b" = 只要该文件夹直属（不含子文件夹 —— 这里也没有）。
	ab := "a/b"
	items, total, _, err := st.List(ctx, model.ListFilter{Limit: 10, Folder: &ab})
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != "01AFOLDERASSET000000000000" {
		t.Fatalf("a/b 期望 1 条，实际 total=%d len=%d err=%v", total, len(items), err)
	}

	// ④ offset：排序是 created_at DESC ⇒ 第 1 页最新的是 a（4s）。
	first, total, _, err := st.List(ctx, model.ListFilter{Limit: 2})
	if err != nil || total != 4 || len(first) != 2 {
		t.Fatalf("首页失败: total=%d len=%d err=%v", total, len(first), err)
	}
	if first[0].ID != "01AASSET000000000000000000" {
		t.Fatalf("首页第一条应当是最新的 a，实际 %s", first[0].ID)
	}
	page2, total, _, err := st.List(ctx, model.ListFilter{Limit: 2, Offset: 2, OffsetSet: true})
	if err != nil || total != 4 || len(page2) != 2 {
		t.Fatalf("第 2 页失败: total=%d len=%d err=%v", total, len(page2), err)
	}
	// 两页不重复、不遗漏。
	seen := map[string]bool{}
	for _, a := range append(append([]model.Asset{}, first...), page2...) {
		if seen[a.ID] {
			t.Fatalf("翻页重复了 %s", a.ID)
		}
		seen[a.ID] = true
	}
	if len(seen) != 4 {
		t.Fatalf("两页合计应当 4 条，实际 %d", len(seen))
	}

	// ⑤ offset 超出总数 ⇒ 空 items，total 照常。
	far, total, _, err := st.List(ctx, model.ListFilter{Limit: 2, Offset: 99, OffsetSet: true})
	if err != nil || total != 4 || len(far) != 0 {
		t.Fatalf("offset 越界期望空列表 + total=4，实际 total=%d len=%d err=%v", total, len(far), err)
	}
}

// TestUpdateMetaMovesFolderOnly 守住 R13：移动文件夹不动存储路径（寻址不跟着变）。
func TestUpdateMetaMovesFolderOnly(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	insertAsset(t, st, "01MOVEASSET000000000000000", "", "image/png", time.Now().UTC())
	before, err := st.Get(ctx, "01MOVEASSET000000000000000")
	if err != nil {
		t.Fatalf("取资产失败: %v", err)
	}

	folder := "a/b"
	after, err := st.UpdateMeta(ctx, before.ID, nil, nil, &folder)
	if err != nil {
		t.Fatalf("移动文件夹失败: %v", err)
	}
	if after.Folder != "a/b" {
		t.Fatalf("folder 期望 a/b，实际 %q", after.Folder)
	}
	if after.StoragePath != before.StoragePath {
		t.Fatalf("移动文件夹改了存储路径：%s ⇒ %s", before.StoragePath, after.StoragePath)
	}
	if after.Filename != before.Filename {
		t.Fatalf("nil 字段不该被改动：%q ⇒ %q", before.Filename, after.Filename)
	}
}

// TestListPrefixAtSegment 守住「令牌授权根目录」的段边界口径：
// `2026/1` 不得把 `2026/10…12` 的行计进 total / items（auth.md §6.1）。
//
// ⚠️ 裸前缀的既有语义故意保留（普通调用方的 prefix 过滤），
//    只有 PrefixAtSegment 这一档才收成路径段匹配 —— 撤掉它这条测试就红。
func TestListPrefixAtSegment(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	now := time.Now().UTC()

	paths := []string{
		"2026/11/a.png", // 授权根内的行（对齐的 2026/11 才看得见）
		"2026/10/b.png", // 与 `2026/1` 同前缀、不同段的兄弟
		"2026/12/c.png",
	}
	for i, p := range paths {
		a := model.Asset{
			ID:          fmt.Sprintf("01SEG%020d", i),
			StoragePath: p,
			Filename:    filepath.Base(p),
			Mime:        "image/png",
			ByteSize:    1,
			State:       model.StateReady,
			CreatedAt:   now.Add(time.Duration(i)),
		}
		if err := st.Insert(ctx, a); err != nil {
			t.Fatalf("插入 %s 失败: %v", p, err)
		}
	}

	// ① 裸前缀（公开语义）：`2026/1` 命中 10–12 月 —— 保持现状，不改契约。
	_, total, _, err := st.List(ctx, model.ListFilter{Prefix: "2026/1"})
	if err != nil {
		t.Fatalf("列资产失败: %v", err)
	}
	if total != 3 {
		t.Fatalf("裸前缀 2026/1 期望命中 3 条（既有语义），实际 %d", total)
	}

	// ② 授权根（PrefixAtSegment）：`2026/1` 不是任何路径的目录段 ⇒ 一条都不命中。
	items, total, next, err := st.List(ctx, model.ListFilter{Prefix: "2026/1", PrefixAtSegment: true})
	if err != nil {
		t.Fatalf("列资产失败: %v", err)
	}
	if total != 0 || len(items) != 0 || next != "" {
		t.Fatalf("段边界前缀 2026/1 期望全空，实际 total=%d items=%d next=%q", total, len(items), next)
	}

	// ③ 对齐的根：`2026/11` 只命中自己那一条。
	items, total, _, err = st.List(ctx, model.ListFilter{Prefix: "2026/11", PrefixAtSegment: true})
	if err != nil {
		t.Fatalf("列资产失败: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].StoragePath != "2026/11/a.png" {
		t.Fatalf("段边界前缀 2026/11 期望只命中 a.png，实际 total=%d items=%d", total, len(items))
	}
}
