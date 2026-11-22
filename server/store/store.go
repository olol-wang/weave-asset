// Package store 定义元数据持久化接口。
//
// 契约不绑数据库：业务层只认 Store 接口，具体实现由部署方选。
package store

import (
	"context"
	"errors"

	"gitee.com/juzee_admin/weave-asset/server/model"
)

// ErrNotFound 表示资产不存在。
var ErrNotFound = errors.New("store: not found")

// ErrInvalidCursor 表示游标无法解码（客户端给的 `cursor` 不合法）。
//
// ⚠️ 它是**调用方输入错误**，不是存储故障：上层必须把它映射成
// `invalid_request`（errors.md §2「分页参数非法」），而不是 `storage_error`。
var ErrInvalidCursor = errors.New("store: invalid cursor")

// Store 是元数据持久化接口。
type Store interface {
	// Insert 写入一条资产。
	Insert(ctx context.Context, a model.Asset) error
	// Get 按 id 取资产；不存在返回 ErrNotFound。
	Get(ctx context.Context, id string) (model.Asset, error)
	// List 按筛选条件返回 items、total 与 nextCursor（无下一页时为空串）。
	//
	// 关键词口径（R11）：扫 filename 与 alt 两列，LIKE '%词%'，大小写不敏感，
	// 不归一化，通配符 % 与 _ 不转义。
	//
	// cursor 无法解码 ⇒ ErrInvalidCursor（调用方输入错误，**不是** ErrNotFound）。
	List(ctx context.Context, f model.ListFilter) (items []model.Asset, total int, nextCursor string, err error)
	// UpdateMeta 改展示名、alt 与所属素材文件夹；nil 表示该字段不改。不存在返回 ErrNotFound。
	// 改名不得改动寻址（R2）；改 folder 也不得改动存储路径（R13）—— folder 是逻辑归类。
	UpdateMeta(ctx context.Context, id string, filename *string, alt *string, folder *string) (model.Asset, error)
	// Delete 删除一条资产；不存在返回 ErrNotFound。
	Delete(ctx context.Context, id string) error

	// EnsureFolder 幂等创建素材文件夹（R14 的 `mkdir -p`）：逐段插入祖先。
	//
	// 返回 created 表示**目标路径这一次**是否真的新建了（已存在 ⇒ false，**不是**错误）。
	// 空串 = 根 ⇒ 不建行、返回 false（根不是 folders 表里的记录）。
	EnsureFolder(ctx context.Context, path string) (created bool, err error)
	// FolderExists 判断素材文件夹是否存在。空串 = 根 ⇒ 恒存在。
	FolderExists(ctx context.Context, path string) (bool, error)
	// DeleteFolder 删除**空**文件夹；不存在返回 ErrNotFound。
	// 有直属资产或有任何子文件夹 ⇒ folder_not_empty（R14：不做级联删除）。
	DeleteFolder(ctx context.Context, path string) error
	// ForceDeleteFolder 无视「非空」直接删掉文件夹行（不动资产）。
	//
	// ⚠️ 只供 R14 的**反事实开关**（media.Rules.FolderDeleteAllowNonEmpty）用 ——
	// 「非空拒删」这条规则没有实现可删，反向控制只能靠它的反面；
	// 正常路径（开关关闭）永远不会走到这里。
	ForceDeleteFolder(ctx context.Context, path string) error
	// ListFolders 列 parent 的**直接**子文件夹（R16）；parent 空串 = 根。
	//
	// kinds 非空 ⇒ 只返回「子树内存在匹配资产」的文件夹，且 AssetCount 按**子树**口径
	// 只数匹配的（不是直属数）；空 ⇒ 子树总数。
	ListFolders(ctx context.Context, parent string, kinds []string, limit int) (model.FolderList, error)

	// Close 关闭底层连接。
	Close() error
}

// StateWriter 是**可选扩展**：能回写「派生图就绪状态 ＋ 派生图列表」的 Store。
//
// 异步派生图（derivatives.md §3）完成后需要把状态与派生图列表落库。
// 不实现它的 Store 只能跑同步派生图。
type StateWriter interface {
	UpdateState(ctx context.Context, id string, state model.State, derivatives []model.Derivative, derr *model.ErrorInfo) error
}
