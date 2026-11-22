/**
 * 弹层的两个**纯决策**：层序（`topLayer`）与 Tab 环绕（`trapTarget`）。
 *
 * ⚠️ 这个文件存在的理由：这两条规则以前只存在于 element.ts 的实现细节里，
 *    要验一次「Tab 到最后一个按钮会绕回第一个」得先渲染整个面板。
 *    现在它们是无 DOM 依赖的函数 ⇒ 三行一个用例。
 */
import { describe, expect, it } from 'vitest'
import { LAYER_ORDER, focusables, topLayer, trapTarget } from '../src/focus.ts'

function buttons(count: number): HTMLButtonElement[] {
  const host = document.createElement('div')
  document.body.append(host)
  return Array.from({ length: count }, () => {
    const button = document.createElement('button')
    host.append(button)
    return button
  })
}

describe('弹层层序（topLayer）', () => {
  function overlay(layer?: string): HTMLDivElement {
    const el = document.createElement('div')
    el.className = 'overlay'
    if (layer !== undefined) el.dataset.layer = layer
    return el
  }

  it('按登记的层序取最上面那个，**不是**按 DOM 顺序', () => {
    // DOM 顺序故意与层序相反：dialog 排在最前。
    const dialog = overlay('dialog')
    const preview = overlay('preview')
    const modal = overlay('modal')
    expect(topLayer([dialog, preview, modal])).toBe(dialog)
    expect(topLayer([preview, modal])).toBe(preview)
    expect(topLayer([modal])).toBe(modal)
  })

  it('没开任何层 ⇒ null', () => {
    expect(topLayer([])).toBeNull()
  })

  it('未登记的层不会抢走焦点陷阱', () => {
    // toast 之类新加的层：只要没在 LAYER_ORDER 里登记，就不是「最上层」。
    const modal = overlay('modal')
    const unregistered = overlay('toast')
    expect(topLayer([modal, unregistered])).toBe(modal)
  })

  it('一个都没登记时退回最后一个（旧行为兜底，至少有人接 Tab）', () => {
    const a = overlay()
    const b = overlay()
    expect(topLayer([a, b])).toBe(b)
  })

  it('层序表本身是「从下到上」，别按模板顺序猜', () => {
    expect(LAYER_ORDER).toEqual(['modal', 'preview', 'dialog'])
  })
})

describe('Tab 环绕（trapTarget）', () => {
  it('中间位置照常走（返回 null，不抢默认行为）', () => {
    const items = buttons(3)
    expect(trapTarget(items, items[1]!, false)).toBeNull()
    expect(trapTarget(items, items[1]!, true)).toBeNull()
  })

  it('正向往后走到最后一个 ⇒ 绕回第一个', () => {
    const items = buttons(3)
    expect(trapTarget(items, items[2]!, false)).toBe(items[0])
  })

  it('反向走到第一个 ⇒ 绕回最后一个', () => {
    const items = buttons(3)
    expect(trapTarget(items, items[0]!, true)).toBe(items[2])
  })

  it('焦点已经跑到圈外（或丢了）⇒ 拉回圈内', () => {
    const items = buttons(3)
    const outside = document.createElement('button')
    expect(trapTarget(items, outside, false)).toBe(items[0])
    expect(trapTarget(items, outside, true)).toBe(items[2])
    expect(trapTarget(items, null, false)).toBe(items[0])
  })

  it('只有一个元素时首尾都是它', () => {
    const items = buttons(1)
    expect(trapTarget(items, items[0]!, false)).toBe(items[0])
    expect(trapTarget(items, items[0]!, true)).toBe(items[0])
  })

  it('圈里没有可聚焦项 ⇒ null（调用方自己把焦点钉在容器上）', () => {
    expect(trapTarget([], null, false)).toBeNull()
  })
})

describe('可 Tab 元素的选择（focusables）', () => {
  it('排掉 tabindex="-1" 的按钮（roving tabindex 的网格卡片就是这样）', () => {
    const host = document.createElement('div')
    const normal = document.createElement('button')
    const roving = document.createElement('button')
    roving.tabIndex = -1
    const disabled = document.createElement('button')
    disabled.disabled = true
    host.append(normal, roving, disabled)
    const found = focusables(host)
    // ⚠️ 断言用「结果里不得出现哪些」而不是去复刻选择器字符串 ——
    //    复刻同一条规则会让实现与测试一起错。
    expect(found).toContain(normal)
    for (const el of found) {
      expect(el.tabIndex).not.toBe(-1)
      expect((el as HTMLButtonElement).disabled).not.toBe(true)
    }
  })
})
