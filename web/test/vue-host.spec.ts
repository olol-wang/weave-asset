/**
 * **Vue 宿主**的断言 —— 验收 A3 的前半句：「面板在 Vue 里能选图并回传 URL」。
 *
 * ⚠️ 这里用**真的 Vue 实例**（`createApp`）挂载自定义元素，不是 mock ——
 * 要验的正是「Vue 把自定义元素当普通标签渲染」这件事能不能成立。
 *
 * ⚠️ `vue` 只是 **devDependency**：它只出现在测试里，**不进产物**
 * （面板对宿主的承诺是「不需要 Vue」）。
 */
import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, ref } from 'vue'
import { defineAssetPicker, PICK_EVENT } from '../src/index.ts'
import type { PickedAsset, WeaveAssetPickerElement } from '../src/index.ts'
import { createFakeBackend, makeAsset } from './fake-api.ts'

afterEach(() => {
  document.body.innerHTML = ''
})

describe('在 Vue 宿主里（A3 前半句）', () => {
  it('Vue 把自定义元素当普通标签渲染，面板能加载并回传选中结果', async () => {
    defineAssetPicker()
    const backend = createFakeBackend({
      assets: [makeAsset({ url: '/media/2026/11/vue-host.png', filename: 'vue-host.png', width: 640, height: 480 })],
    })

    // Vue 侧「拿到选中结果」的那个状态（真实宿主大概长这样）。
    const picked = ref<PickedAsset | null>(null)

    const host = document.createElement('div')
    const app = createApp({
      render: () =>
        h('weave-asset-picker', {
          // ⚠️ 自定义元素用 `onPick` 不成立（那不是组件事件）⇒ 宿主用 addEventListener 接。
          id: 'picker',
        }),
    })
    // 先挂到**游离**的容器里：此时 connectedCallback 还没跑，可以先注入依赖。
    const vm = app.mount(host) as unknown as { $el: HTMLElement }
    expect(vm.$el.tagName.toLowerCase()).toBe('weave-asset-picker')

    const el = vm.$el as unknown as WeaveAssetPickerElement
    el.baseUrl = '/api/v1'
    el.fetchImpl = backend.fetch
    el.addEventListener(PICK_EVENT, (event) => {
      // 这是宿主会写的那一行：把结果塞进自己的状态（进而回填编辑器表单）。
      picked.value = (event as CustomEvent<PickedAsset>).detail
    })

    // 挂进文档 ⇒ 这时才真正加载。
    document.body.append(host)
    await el.reload()
    await el.updateComplete

    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)

    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete
    // 0.5.0 起单击只选中 ⇒ 还要点头部「选择」（双击卡片是快捷方式）。
    ;(el.shadowRoot?.querySelector('.actions .btn--primary') as HTMLButtonElement).click()

    expect(picked.value).toMatchObject({ url: '/media/2026/11/vue-host.png', width: 640, height: 480 })
    app.unmount()
  })

  it('Vue 的响应式不会和自定义元素的内部状态打架（重渲染后元素还在）', async () => {
    defineAssetPicker()
    const backend = createFakeBackend()
    const tick = ref(0)

    const host = document.createElement('div')
    const app = createApp({
      render: () => h('weave-asset-picker', { id: 'picker', 'data-tick': String(tick.value) }),
    })
    const vm = app.mount(host) as unknown as { $el: HTMLElement }
    const el = vm.$el as unknown as WeaveAssetPickerElement
    el.baseUrl = '/api/v1'
    el.fetchImpl = backend.fetch
    document.body.append(host)
    await el.reload()
    await el.updateComplete

    const before = el.shadowRoot?.querySelectorAll('.cell').length
    tick.value += 1 // 触发 Vue 重渲染
    await Promise.resolve()
    await el.updateComplete

    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(before)
    app.unmount()
  })
})
