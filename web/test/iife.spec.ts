/**
 * **产物级**断言 —— 加载真实构建出来的 `dist/index.iife.js`，不是源码。
 *
 * 为什么单独测它：A3 的后半句是「脱离 Vue 也能用」，
 * 而实际交付给宿主的是**一个 `<script>` 标签 + 全局变量**
 * ⇒ 那条路必须被真的跑过一次（源码测试覆盖不到 IIFE 的全局导出）。
 *
 * ⚠️ 依赖 `pnpm build` 的产物；没构建过就跳过（不假装通过）。
 */
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it, vi } from 'vitest'
import { createFakeBackend } from './fake-api.ts'
import type { PickedAsset } from '../src/types.ts'

// ⚠️ 不能用 import.meta.url —— happy-dom 环境下它不是 file: 协议。vitest 的 cwd 是包根。
const iifePath = resolve(process.cwd(), 'dist/index.iife.js')

interface PickerGlobal {
  defineAssetPicker: (tagName?: string) => void
  WeaveAssetPickerElement: CustomElementConstructor
}

describe.skipIf(!existsSync(iifePath))('产物 · IIFE（一个 <script> 标签就能用）', () => {
  it('全局导出可用，且能注册出 `weave-asset-picker` 并选图', async () => {
    const code = readFileSync(iifePath, 'utf8')
    // 直接执行产物（IIFE 会把导出挂到全局）—— 这是宿主 `<script>` 加载时发生的事。
    ;(0, eval)(code)

    const api = (globalThis as unknown as { WeaveAssetPicker: PickerGlobal }).WeaveAssetPicker
    expect(api).toBeDefined()
    expect(typeof api.defineAssetPicker).toBe('function')

    api.defineAssetPicker()
    expect(customElements.get('weave-asset-picker')).toBeTypeOf('function')

    // 用假后端喂它（A4：不需要真服务）
    const backend = createFakeBackend()
    const el = document.createElement('weave-asset-picker') as HTMLElement & {
      baseUrl: string
      fetchImpl: typeof backend.fetch
      ready: Promise<void>
    }
    el.baseUrl = '/api/v1'
    el.fetchImpl = backend.fetch
    document.body.append(el)

    const picked = new Promise<PickedAsset>((resolve) => {
      el.addEventListener('pick', (event) => resolve((event as unknown as CustomEvent<PickedAsset>).detail))
    })

    await el.ready
    await vi.waitFor(() => expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1))
    // 0.5.0：单击只选中 ⇒ 还要点头部「选择」（双击卡片是快捷方式）。
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('.actions .btn--primary')).not.toBeNull())
    ;(el.shadowRoot?.querySelector('.actions .btn--primary') as HTMLButtonElement).click()

    await expect(picked).resolves.toMatchObject({ url: expect.stringContaining('/media/') })
  })
})
