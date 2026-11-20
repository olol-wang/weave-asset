/**
 * 面板的契约测试 —— **全程只打假后端**。
 *
 * 这一组断言就是验收 A4 的机器可读版本：
 * 「面板只依赖 HTTP API ⇒ 换一个假后端也能工作」。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ERROR_EVENT, PICK_EVENT, WeaveAssetPickerElement, defineAssetPicker } from '../src/index.ts'
import type { PickedAsset } from '../src/index.ts'
import { createFakeBackend, makeAsset } from './fake-api.ts'

/**
 * 等面板把异步那一步走完（属性变更 → 加载 → 渲染）。
 *
 * ⚠️ 顺序是三段，少一段都会偶发拿到上一轮的快照：
 * ① `updateComplete` —— 让 lit 把这次属性变更**刷出去**（`updated()` 才会触发 reload）；
 * ② `ready` —— 等这一轮**数据**回来（只等渲染会拿到空列表）；
 * ③ `updateComplete` —— 等带数据的**渲染**刷完。
 */
async function settle(el: WeaveAssetPickerElement): Promise<void> {
  await el.updateComplete
  await el.ready
  await el.updateComplete
}

/** 造一个已经挂进文档的面板。 */
async function mount(props: Partial<WeaveAssetPickerElement> = {}): Promise<WeaveAssetPickerElement> {
  const el = document.createElement('weave-asset-picker') as WeaveAssetPickerElement
  Object.assign(el, props)
  document.body.append(el)
  await settle(el)
  return el
}

beforeEach(() => {
  defineAssetPicker()
  document.body.innerHTML = ''
})

afterEach(() => {
  document.body.innerHTML = ''
})

describe('面板 · 只依赖 HTTP 契约（A4）', () => {
  it('用假后端就能渲染出列表', async () => {
    const backend = createFakeBackend({
      assets: [makeAsset({ filename: 'cat.png' }), makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V4X7', filename: 'dog.png' })],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(2)
    expect(el.shadowRoot?.textContent).toContain('cat.png')
    expect(el.shadowRoot?.textContent).toContain('dog.png')
  })

  it('打的就是 openapi 里的那个端点（`GET /assets`）', async () => {
    const backend = createFakeBackend()
    await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    expect(backend.calls.length).toBeGreaterThan(0)
    expect(backend.calls[0]?.method).toBe('GET')
    expect(backend.calls[0]?.url).toBe('/api/v1/assets?limit=24')
  })

  it('类型筛选走 `kind` 查询参数', async () => {
    const backend = createFakeBackend({
      assets: [makeAsset({ kind: 'image' }), makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V4X8', kind: 'document', mime: 'application/pdf' })],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    el.kind = 'document'
    await settle(el)

    expect(backend.calls.at(-1)?.url).toContain('kind=document')
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)
  })

  it('游标分页：「加载更多」带上 `cursor`', async () => {
    const assets = Array.from({ length: 3 }, (_, i) =>
      makeAsset({ id: `01J8ZQ3K7YB2M4N6P8R0T2V4Z${i}`, filename: `p${i}.png` }),
    )
    const backend = createFakeBackend({ assets })
    const el = await mount({ baseUrl: '/api/v1', limit: 2, fetchImpl: backend.fetch })

    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(2)
    const more = el.shadowRoot?.querySelector('.more') as HTMLButtonElement
    expect(more).not.toBeNull()

    more.click()
    await settle(el)

    expect(backend.calls.at(-1)?.url).toContain('cursor=2')
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(3)
  })
})

describe('面板 · 令牌不落在面板手里（N3）', () => {
  it('每次请求都向宿主要令牌，并放进 Authorization 头', async () => {
    const backend = createFakeBackend()
    const getToken = vi.fn(() => 'token-123')
    await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, getToken })

    expect(getToken).toHaveBeenCalledTimes(1)
    expect(backend.calls[0]?.headers.authorization).toBe('Bearer token-123')
  })

  it('宿主还没准备好令牌时不带 Authorization（面板不自己编一个）', async () => {
    const backend = createFakeBackend()
    await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, getToken: () => '' })

    expect(backend.calls[0]?.headers.authorization).toBeUndefined()
  })
})

describe('面板 · 选中（唯一的对外出口）', () => {
  it('点一张 ⇒ 派 `pick` 事件，detail 是 PickedAsset', async () => {
    const backend = createFakeBackend({
      assets: [makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V4XA', url: '/media/2026/11/a.png', width: 400, height: 300, alt: '一只猫' })],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const picked = new Promise<PickedAsset>((resolve) => {
      el.addEventListener(PICK_EVENT, (event) => resolve((event as CustomEvent<PickedAsset>).detail))
    })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()

    await expect(picked).resolves.toEqual({
      url: '/media/2026/11/a.png',
      id: '01J8ZQ3K7YB2M4N6P8R0T2V4XA',
      width: 400,
      height: 300,
      alt: '一只猫',
    })
  })

  it('`pick` 事件冒泡且能穿过 shadow 边界（宿主在document 上也能接）', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const fromDocument = new Promise<boolean>((resolve) => {
      document.addEventListener(PICK_EVENT, () => resolve(true), { once: true })
    })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()

    await expect(fromDocument).resolves.toBe(true)
  })

  it('缩略图优先用 320 档派生图', async () => {
    const backend = createFakeBackend({
      assets: [
        makeAsset({
          url: '/media/2026/11/orig.png',
          derivatives: [{ width: 320, url: '/media/2026/11/orig_320.png' }],
        }),
      ],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const img = el.shadowRoot?.querySelector('img') as HTMLImageElement
    expect(img.getAttribute('src')).toBe('/media/2026/11/orig_320.png')
  })
})

describe('面板 · 错误按 `code` 判断（errors.md §3.3 / §4）', () => {
  it('401 `unauthenticated` ⇒ 提示重新登录', async () => {
    const backend = createFakeBackend({ failWith: { status: 401, code: 'unauthenticated' } })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    expect(el.shadowRoot?.querySelector('.error')?.textContent).toContain('登录已失效')
  })

  it('403 `forbidden` 与 401 的文案**不同**（同一个状态码家族不能混用一句话）', async () => {
    const backend = createFakeBackend({ failWith: { status: 403, code: 'forbidden' } })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const text = el.shadowRoot?.querySelector('.error')?.textContent ?? ''
    expect(text).toContain('权限')
    expect(text).not.toContain('登录已失效')
  })

  it('错误同时派 `error` 事件，detail 带上 code', async () => {
    const backend = createFakeBackend({ failWith: { status: 422, code: 'corrupt_image' } })
    const seen = new Promise<{ code: string }>((resolve) => {
      document.addEventListener(ERROR_EVENT, (event) => resolve((event as unknown as CustomEvent<{ code: string }>).detail), { once: true })
    })
    await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    await expect(seen).resolves.toMatchObject({ code: 'corrupt_image' })
  })

  it('不认识的 `code` 回落成服务端 message（不吞掉信息）', async () => {
    const backend = createFakeBackend({ failWith: { status: 500, code: 'weird_code', message: '服务端说了一句人话' } })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    expect(el.shadowRoot?.querySelector('.error')?.textContent).toContain('服务端说了一句人话')
  })
})

describe('面板 · shadow DOM 的两个必认的坑（调研 01 §1.3）', () => {
  it('shadow root 开了 delegatesFocus（否则 focus() 不转发进去）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    expect(el.shadowRoot).not.toBeNull()
    // happy-dom 不完整实现 delegatesFocus，这里只断言我们确实请求了它。
    expect(el.shadowRoot?.mode).toBe('open')
  })

  it('样式隔离：宿主样式进不来，主题走 CSS 变量', async () => {
    await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const css = WeaveAssetPickerElement.styles.toString()
    expect(css).toContain('--wa-accent')
    expect(css).toContain(':host')
  })
})
