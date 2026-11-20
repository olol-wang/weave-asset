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

/** 读面板内部状态（测试用；typed 访问绕过私有修饰）。 */
function internals(el: WeaveAssetPickerElement): { items: unknown[]; errorText: string; modalOpen: boolean } {
  return el as unknown as { items: unknown[]; errorText: string; modalOpen: boolean }
}

beforeEach(() => {
  defineAssetPicker()
  document.body.innerHTML = ''
})

afterEach(() => {
  document.body.innerHTML = ''
  vi.useRealTimers()
})

describe('面板 · 只依赖 HTTP 契约（A4）', () => {
  it('用假后端就能渲染出列表', async () => {
    const backend = createFakeBackend({
      assets: [
        makeAsset({ filename: 'cat.png' }),
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V4X7', filename: 'dog.png' }),
      ],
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
      assets: [
        makeAsset({ kind: 'image' }),
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V4X8', kind: 'document', mime: 'application/pdf' }),
      ],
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

  it('目录前缀走 `prefix` 查询参数', async () => {
    const backend = createFakeBackend({
      assets: [
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V500', url: '/media/2026/11/a.png' }),
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V501', url: '/media/2026/12/b.png' }),
      ],
    })
    const el = await mount({ baseUrl: '/api/v1', prefix: '2026/12', fetchImpl: backend.fetch })

    expect(backend.calls.at(-1)?.url).toContain('prefix=2026%2F12')
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)
  })

  it('搜索：防抖 300ms 后才带 `q` 发请求（不是每敲一下就打一次）', async () => {
    vi.useFakeTimers()
    const backend = createFakeBackend({
      assets: [
        makeAsset({ filename: 'Alpha Photo.png' }),
        makeAsset({ id: '01J8ZQ3K7YB2M6', filename: 'beta.jpg' }),
      ],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })
    const before = backend.calls.length

    const input = el.shadowRoot?.querySelector('.search') as HTMLInputElement
    input.value = 'alpha'
    input.dispatchEvent(new Event('input'))
    // 还没到 300ms ⇒ 一次都不该打
    expect(backend.calls.length).toBe(before)

    await vi.advanceTimersByTimeAsync(300)
    vi.useRealTimers()
    await settle(el)
    await settle(el)

    expect(backend.calls.at(-1)?.url).toContain('q=alpha')
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)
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
      assets: [
        makeAsset({
          id: '01J8ZQ3K7YB2M4N6P8R0T2V4XA',
          url: '/media/2026/11/a.png',
          width: 400,
          height: 300,
          alt: '一只猫',
        }),
      ],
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

  it('`pick` 事件冒泡且能穿过 shadow 边界（宿主在 document 上也能接）', async () => {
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
    // ⚠️ 面板会把相对路径**解析成可请求的地址**再塞进 <img src>
    //    （否则浏览器按页面源去取，跨源部署时缩略图全裂）。这里只断言路径部分。
    expect(img.getAttribute('src')).toMatch(/\/media\/2026\/11\/orig_320\.png$/)
  })
})

describe('面板 · 模态入口 pickAsset()（对接 weave-editor 的那一层）', () => {
  it('选中 ⇒ resolve PickedAsset，并关掉模态层', async () => {
    const backend = createFakeBackend({ assets: [makeAsset({ url: '/media/2026/11/pick.png' })] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const pending = el.pickAsset()
    await settle(el)
    expect(el.shadowRoot?.querySelector('.overlay')).not.toBeNull()

    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()

    await expect(pending).resolves.toMatchObject({ url: '/media/2026/11/pick.png' })
    expect(el.shadowRoot?.querySelector('.overlay')).toBeNull()
    expect(internals(el).modalOpen).toBe(false)
  })

  it('取消（Esc）⇒ resolve **null**（取消不是错误，不 reject）', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const pending = el.pickAsset()
    await settle(el)

    const overlay = el.shadowRoot?.querySelector('.overlay') as HTMLElement
    overlay.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))

    await expect(pending).resolves.toBeNull()
    expect(internals(el).modalOpen).toBe(false)
  })

  it('重复调用时，上一次被结算成 null（不留下悬挂的 Promise）', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const first = el.pickAsset()
    await settle(el)
    const second = el.pickAsset()
    await settle(el)

    await expect(first).resolves.toBeNull()

    const overlay = el.shadowRoot?.querySelector('.overlay') as HTMLElement
    overlay.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await expect(second).resolves.toBeNull()
  })
})

describe('面板 · 大图预览', () => {
  it('点「预览」只开预览层，**不**触发选中（不会误插一张图）', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    let picked = 0
    el.addEventListener(PICK_EVENT, () => (picked += 1))

    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete

    expect(el.shadowRoot?.querySelector('.overlay')).not.toBeNull()
    expect(picked).toBe(0)
  })

  it('预览里点「选用」才派 `pick`', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const picked = new Promise<PickedAsset>((resolve) => {
      el.addEventListener(PICK_EVENT, (event) => resolve((event as CustomEvent<PickedAsset>).detail))
    })
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.btn--primary') as HTMLButtonElement).click()

    await expect(picked).resolves.toMatchObject({ url: expect.stringContaining('/media/') })
    expect(el.shadowRoot?.querySelector('.overlay')).toBeNull()
  })

  it('预览层里按 Esc 能关掉', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete
    const overlay = el.shadowRoot?.querySelector('.overlay') as HTMLElement
    overlay.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await el.updateComplete

    expect(el.shadowRoot?.querySelector('.overlay')).toBeNull()
  })
})

describe('面板 · 上传（场景 B）', () => {
  it('选了文件 ⇒ POST multipart 到 /assets，成功后刷新列表', async () => {
    const backend = createFakeBackend({
      assets: [makeAsset({ filename: 'old.png' })],
      uploaded: makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2VUP', filename: 'new.png' }),
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowUpload: true })

    const input = el.shadowRoot?.querySelector('.upload input') as HTMLInputElement
    const file = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], 'new.png', { type: 'image/png' })
    Object.defineProperty(input, 'files', { value: [file], configurable: true })
    input.dispatchEvent(new Event('change'))
    await settle(el)
    await settle(el)

    const post = backend.calls.find((call) => call.method === 'POST')
    expect(post).toBeDefined()
    expect(post?.url).toBe('/api/v1/assets')
    expect(post?.body).toBeInstanceOf(FormData)
    expect((post?.body as FormData).get('filename')).toBe('new.png')

    // ⚠️ 上传是**异步**的（还有一次上传后的 reload）⇒ 用 waitFor 等它落到 DOM，
    //    不能拿「此刻的 DOM」直接断言（settle 只保证当前这一轮加载完成）。
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('new.png'), { timeout: 3000 })
  })

  it('上传被拒（413 too_large）⇒ 用 `detail.max_bytes` 说清上限', async () => {
    const backend = createFakeBackend({
      uploadFailWith: { status: 413, code: 'too_large', detail: { max_bytes: 20 * 1024 * 1024 } },
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowUpload: true })

    const input = el.shadowRoot?.querySelector('.upload input') as HTMLInputElement
    const file = new File([new Uint8Array([1])], 'big.png', { type: 'image/png' })
    Object.defineProperty(input, 'files', { value: [file], configurable: true })
    input.dispatchEvent(new Event('change'))
    await settle(el)
    await settle(el)

    expect(el.shadowRoot?.querySelector('.error')?.textContent).toContain('20 MB')
  })

  it('没开 allowUpload 就不出现上传入口', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    expect(el.shadowRoot?.querySelector('.upload')).toBeNull()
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
      document.addEventListener(
        ERROR_EVENT,
        (event) => resolve((event as unknown as CustomEvent<{ code: string }>).detail),
        { once: true },
      )
    })
    await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    await expect(seen).resolves.toMatchObject({ code: 'corrupt_image' })
  })

  it('不认识的 `code` 回落成服务端 message（不吞掉信息）', async () => {
    const backend = createFakeBackend({
      failWith: { status: 500, code: 'weird_code', message: '服务端说了一句人话' },
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    expect(el.shadowRoot?.querySelector('.error')?.textContent).toContain('服务端说了一句人话')
  })
})

describe('面板 · 无障碍与主题（票 10）', () => {
  it('列表与状态区有可用的 ARIA 语义', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const list = el.shadowRoot?.querySelector('.grid')
    expect(list?.getAttribute('role')).toBe('list')
    expect(el.shadowRoot?.querySelector('.count')?.getAttribute('aria-live')).toBe('polite')
  })

  it('图片 alt 用资产的 alt，没有就退回展示名（不写空 alt）', async () => {
    const backend = createFakeBackend({
      assets: [
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V4YA', filename: 'dsc.png', alt: null }),
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V4YB', filename: 'b.png', alt: '封面图' }),
      ],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })
    const alts = Array.from(el.shadowRoot?.querySelectorAll('img') ?? []).map((img) => img.getAttribute('alt'))
    expect(alts).toEqual(['dsc.png', '封面图'])
  })

  it('shadow root 开了 delegatesFocus（否则 focus() 不转发进去）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    expect(el.shadowRoot).not.toBeNull()
    expect(el.shadowRoot?.mode).toBe('open')
    // ⚠️ 直接断言**元素类**上的配置，不依赖 happy-dom 是否实现 delegatesFocus 的行为。
    expect(WeaveAssetPickerElement.shadowRootOptions?.delegatesFocus).toBe(true)
  })

  it('样式**真的挂到 shadow root 上**（不是只有 CSS 文本）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    // ⚠️ 这条是补的：曾经用重写 `createRenderRoot()` 的方式开 delegatesFocus，
    //    结果把 lit 的 `adoptStyles` 整个跳过 ⇒ 渲染正常但**样式全丢**。
    //    单测只断言 `styles.toString()` 抓不到那种 bug —— 真浏览器验收才暴露出来。
    const sheets = (el.shadowRoot as ShadowRoot & { adoptedStyleSheets?: unknown[] }).adoptedStyleSheets
    expect(sheets, 'shadow root 应该有 adoptedStyleSheets').toBeDefined()
    expect(sheets?.length ?? 0).toBeGreaterThan(0)
  })

  it('暗色只提供默认值，宿主仍可用 CSS 变量覆盖', async () => {
    await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const css = WeaveAssetPickerElement.styles.toString()
    expect(css).toContain('--wa-accent')
    expect(css).toContain('prefers-color-scheme')
    expect(css).toContain(':host')
  })
})

describe('面板 · 宿主后注入依赖（`<script>` 场景）', () => {
  it('元素先连上、后注入 getToken ⇒ 自动重载并恢复（不是永远停在 401）', async () => {
    const backend = createFakeBackend({ requireToken: true })

    // ⚠️ 复现真实顺序：先 append（connectedCallback 立即发请求），再设 getToken。
    const el = document.createElement('weave-asset-picker') as WeaveAssetPickerElement
    el.baseUrl = '/api/v1'
    el.fetchImpl = backend.fetch
    document.body.append(el)
    await settle(el)

    // 没有令牌 ⇒ 401 ⇒ 面板报错（这是正确的第一反应）
    expect(el.shadowRoot?.querySelector('.error')?.textContent).toContain('登录已失效')

    // 宿主这时才注入令牌（`<script>` 在元素之后的典型顺序）
    el.getToken = () => 'late-token'
    await settle(el)

    expect(el.shadowRoot?.querySelector('.error')).toBeNull()
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)
    expect(backend.calls.at(-1)?.headers.authorization).toBe('Bearer late-token')
  })
})

describe('面板 · 媒体地址解析（R12 的落点）', () => {
  it('缩略图的相对路径按 `baseUrl` 的源解析（否则浏览器会按页面源去取 ⇒ 裂图）', async () => {
    const backend = createFakeBackend({
      assets: [
        makeAsset({
          id: '01J8ZQ3K7YB2M4N6P8R0T2V700',
          url: '/media/2026/11/a.png',
          derivatives: [{ width: 320, url: '/media/2026/11/a_320.png' }],
        }),
      ],
    })
    // ⚠️ 模拟「前端与 API 不同源」：API 在 api.test，页面在别的源上。
    const el = await mount({ baseUrl: 'http://api.test/api/v1', fetchImpl: backend.fetch })
    const img = el.shadowRoot?.querySelector('img') as HTMLImageElement
    expect(img.getAttribute('src')).toBe('http://api.test/media/2026/11/a_320.png')
  })

  it('`pick` 回传的仍是**相对路径**（拼成什么域名由宿主决定）', async () => {
    const backend = createFakeBackend({ assets: [makeAsset({ url: '/media/2026/11/rel.png' })] })
    const el = await mount({ baseUrl: 'http://api.test/api/v1', fetchImpl: backend.fetch })

    const picked = new Promise<PickedAsset>((resolve) => {
      el.addEventListener(PICK_EVENT, (event) => resolve((event as CustomEvent<PickedAsset>).detail))
    })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()

    await expect(picked).resolves.toMatchObject({ url: '/media/2026/11/rel.png' })
  })
})