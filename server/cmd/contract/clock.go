package main

import (
	"sync"
	"time"
)

// stepClock 是契约执行器注入给 media.Service 的**严格递增**时钟。
//
// 为什么不用 time.Now：`list-sort-default-created-desc` 断言「默认序 = 创建倒序」，
// 这条断言要求多次 upload 的 `created_at` **可区分**。用真实时钟时，若两次上传
// 落在同一时钟粒度内，`created_at` 相同 ⇒ 排序退化为 `id DESC`（ULID 是随机的）
// ⇒ 断言偶发失败。
//
// ⚠️ 这不是假想：开 WAL 后上传明显变快，同一个变异矩阵在 `R1-dir` / `R14-implicit`
// 下会时而多红一个 `list-sort-default-created-desc`（实测 14 ↔ 16 摇摆）；
// 临时关掉 WAL 则稳定 14。执行器必须自己造出可区分的时间，而不是赌系统时钟精度。
//
// 起始时间固定在 2026-01-01（UTC），每次前进 1ms ⇒ 既跨过任何时钟粒度，
// 也远小于任何超时；固定起点让「换机器复现同一个执行顺序」更容易。
type stepClock struct {
	mu  sync.Mutex
	now time.Time
}

func newStepClock() *stepClock {
	return &stepClock{now: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)}
}

// Next 每次调用前进 1ms 并返回新时间（方法值可直接作为 func() time.Time）。
func (c *stepClock) Next() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(time.Millisecond)
	return c.now
}
