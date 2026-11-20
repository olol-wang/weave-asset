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
	List(ctx context.Context, f model.ListFilter) (items []model.Asset, total int, nextCursor string, err error)
	// UpdateMeta 改展示名与 alt；不存在返回 ErrNotFound。改名不得改动寻址（R2）。
	UpdateMeta(ctx context.Context, id string, filename *string, alt *string) (model.Asset, error)
	// Delete 删除一条资产；不存在返回 ErrNotFound。
	Delete(ctx context.Context, id string) error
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
