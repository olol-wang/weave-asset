/**
 * 弹层的**层序**与**焦点环绕**——两个纯决策。
 *
 * ## 为什么要单独一个 module
 *
 * 面板里有三层弹层（选择器模态 / 预览 / 对话框），而「哪一层在最上面」曾经是
 * 靠一个 DOM 事实编码的：`querySelectorAll('.overlay')` 的**最后一个**。
 * 这条不变量没有类型、没有名字、也没有测试：
 * 以后在第 3 层前面插一层（toast / 上传抽屉），焦点陷阱就会圈错层，
 * 而 happy-dom 不会真的移动焦点 ⇒ **没有任何测试会红**。
 *
 * ⇒ 层序改成显式的 `data-layer` ＋ 一张 rank 表：插入新层必须在这里登记，
 *   否则它不会被当成最上层（`topLayer` 只认登记过的）。
 *
 * ## 为什么是纯函数
 *
 * 这里不碰 `document`、不挂监听、不读 `activeElement`。事件接线留在元素里，
 * 「该聚焦谁」的判断留在这里 —— 于是它可以被 3 行测试直接打中，
 * 不用为了验一次 Tab 环绕去搭一整个面板。
 */

/** 弹层里「可 Tab 到」的元素。 */
export const FOCUSABLE_SELECTOR = [
  'a[href]:not([tabindex="-1"])',
  'button:not([disabled]):not([tabindex="-1"])',
  'input:not([disabled]):not([tabindex="-1"])',
  'select:not([disabled]):not([tabindex="-1"])',
  'textarea:not([disabled]):not([tabindex="-1"])',
  '[tabindex]:not([tabindex="-1"])',
].join(',')

/**
 * 层序（从下到上）。**插入新弹层必须在这里登记**。
 *
 * ⚠️ 顺序就是语义：训练时不要按「模板里写的先后」猜 —— 模板顺序会变，这张表不会。
 */
export const LAYER_ORDER = ['modal', 'preview', 'dialog'] as const

/** 一个具名层。 */
export type LayerName = (typeof LAYER_ORDER)[number]

/** 容器里所有可 Tab 到的元素（DOM 顺序）。 */
export function focusables(container: ParentNode): HTMLElement[] {
  return Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR))
}

/**
 * Tab / Shift+Tab 该把焦点交给谁。
 *
 * 返回 `null` ⇒ 这次 Tab **照常走**（焦点在圈中间，浏览器自己会走对）。
 * 返回元素 ⇒ 调用方必须 `preventDefault()` 再 `focus()`（首尾环绕，或焦点已经跑到圈外）。
 *
 * @param items   圈内可聚焦元素（DOM 顺序，非空）
 * @param active  当前焦点；不在圈内或为 null 时按「已经溜出去」处理
 */
export function trapTarget(
  items: readonly HTMLElement[],
  active: HTMLElement | null,
  shiftKey: boolean,
): HTMLElement | null {
  if (items.length === 0) return null
  const first = items[0] as HTMLElement
  const last = items[items.length - 1] as HTMLElement
  const inside = active != null && items.includes(active)
  if (shiftKey) {
    if (!inside || active === first) return last
    return null
  }
  if (!inside || active === last) return first
  return null
}

/**
 * 最上面那一层。
 *
 * 只认带 `data-layer` 且登记在 `LAYER_ORDER` 里的元素 —— 未登记的层**永远不会**
 * 成为陷阱目标（它可能只是脏数据 / 以后新增但忘了登记）。一个都没登记时
 * 退回到最后一个 `.overlay`，保持旧行为可控（不会出现「有层开着却没人接 Tab」）。
 */
export function topLayer(overlays: readonly HTMLElement[]): HTMLElement | null {
  if (overlays.length === 0) return null
  let best: HTMLElement | null = null
  let bestRank = -1
  for (const el of overlays) {
    const rank = LAYER_ORDER.indexOf(el.dataset.layer as LayerName)
    if (rank > bestRank) {
      best = el
      bestRank = rank
    }
  }
  return best ?? (overlays[overlays.length - 1] as HTMLElement)
}
