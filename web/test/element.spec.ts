/**
 * 面板的契约测试 —— **全程只打假后端**。
 *
 * 这一组断言就是验收 A4 的机器可读版本：
 * 「面板只依赖 HTTP API ⇒ 换一个假后端也能工作」。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ERROR_EVENT, PICK_EVENT, PICK_MANY_EVENT, WeaveAssetPickerElement, defineAssetPicker } from '../src/index.ts'
import type { PickedAsset } from '../src/index.ts'
import { LAYER_ORDER } from '../src/focus.ts'
import { createFakeBackend, makeAsset, type RecordedCall } from './fake-api.ts'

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

/**
 * 先等 `ms` 毫秒再 settle —— 给**慢的那条在途请求**留出落地窗口。
 *
 * ⚠️ 没有它，「旧响应后到」的用例会跑在慢响应到达之前，断言当时是真的、
 *    却证明不了过期响应会被丢弃（`seq` 判断删掉也照样绿，实测过）。
 */
async function settleAfter(el: WeaveAssetPickerElement, ms: number): Promise<void> {
  await new Promise<void>((resolve) => setTimeout(resolve, ms))
  await settle(el)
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

/**
 * 只取打 `/assets` 的调用。
 *
 * ⚠️ 0.5.0 起一次加载会打**两个**端点（`/assets` ＋ `/folders`）⇒
 * `calls.at(-1)` 会抓成文件夹那条，断言就会莫名其妙地失败。
 */
function assetCalls(calls: RecordedCall[]): RecordedCall[] {
  return calls.filter((call) => new URL(call.url, 'http://fake.local').pathname.endsWith('/assets'))
}

/** 最后一次资产列表调用。 */
function lastAssetCall(calls: RecordedCall[]): RecordedCall | undefined {
  return assetCalls(calls).at(-1)
}

/** 查某个查询参数（解过码，便于断言 `kind=video,audio` 这类值）。 */
function paramOf(call: RecordedCall | undefined, name: string): string | null {
  if (!call) return null
  return new URL(call.url, 'http://fake.local').searchParams.get(name)
}

/**
 * 选中第一张并点头部「选择」。
 *
 * ⚠️ 0.5.0 的语义变更：**单击 = 选中**（为了露出头部动作条），
 * 「选用」改成显式第二步（双击卡片是同一件事的快捷方式）。
 */
async function chooseFirst(el: WeaveAssetPickerElement): Promise<void> {
  ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
  await el.updateComplete
  ;(el.shadowRoot?.querySelector('.actions .btn--primary') as HTMLButtonElement).click()
}

/** 打开上传菜单（文件上传 / 文件夹上传二选一）。 */
async function openUploadMenu(el: WeaveAssetPickerElement): Promise<void> {
  ;(el.shadowRoot?.querySelector('.upload > .btn') as HTMLButtonElement).click()
  await el.updateComplete
}

/** 上传菜单里的两个 file input（第 0 个是文件，第 1 个是文件夹）。 */
function uploadInputs(el: WeaveAssetPickerElement): HTMLInputElement[] {
  return Array.from(el.shadowRoot?.querySelectorAll<HTMLInputElement>('.menu input[type="file"]') ?? [])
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
    const first = assetCalls(backend.calls)[0]
    expect(first?.method).toBe('GET')
    // 0.5.0：浏览态必须带 `folder=`（空串 = 只要根）与 `offset`（页码分页）。
    // 0.6.0：排序**显式发**（`sort` + `order`）—— 下拉上写着「最新优先」，
    //        就该把这份意图说出口。不发等于在猜服务端默认值，默认一变，
    //        屏幕上的顺序会悄悄跟着变而界面还说「最新优先」。
    expect(first?.url).toBe('/api/v1/assets?folder=&limit=24&offset=0&sort=created_at&order=desc')
    // 同时要拉当前层的文件夹（R16）。
    expect(backend.calls.some((call) => call.url.includes('/folders?'))).toBe(true)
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

    expect(lastAssetCall(backend.calls)?.url).toContain('kind=document')
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)
  })

  it('页码分页：`offset` 按页推进，`total` 决定页数（R15）', async () => {
    const assets = Array.from({ length: 3 }, (_, i) =>
      makeAsset({ id: `01J8ZQ3K7YB2M4N6P8R0T2V4Z${i}`, filename: `p${i}.png` }),
    )
    const backend = createFakeBackend({ assets })
    const el = await mount({ baseUrl: '/api/v1', limit: 2, fetchImpl: backend.fetch })

    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(2)
    // 第 1 / 2 页（整组居中；页码是**预填当前页**的输入框，不是最右边一个空框）
    expect(el.shadowRoot?.querySelector('.pager')?.textContent).toContain('第 1 / 2 页')
    expect((el.shadowRoot?.querySelector('.pager__page') as HTMLInputElement).value).toBe('1')
    expect(el.shadowRoot?.querySelector('.pager__total')?.textContent?.trim()).toBe('/ 2')

    const pagerButtons = Array.from(el.shadowRoot?.querySelectorAll<HTMLButtonElement>('.pager .btn') ?? [])
    // [首页, 上一页, 下一页, 末页]
    pagerButtons[2]?.click()
    await settle(el)

    expect(paramOf(lastAssetCall(backend.calls), 'offset')).toBe('2')
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)
    expect(el.shadowRoot?.querySelector('.pager')?.textContent).toContain('第 2 / 2 页')
    expect((el.shadowRoot?.querySelector('.pager__page') as HTMLInputElement).value).toBe('2')
  })

  it('排序：切下拉 ⇒ 带 sort/order 重拉，并回到第 1 页（R15 / v0.6.0）', async () => {
    const assets = Array.from({ length: 30 }, (_, i) =>
      makeAsset({ id: `01J8ZQ3K7YB2M4N6P8R0T2W${String(i).padStart(2, '0')}`, filename: `s${i}.png` }),
    )
    const backend = createFakeBackend({ assets })
    const el = await mount({ baseUrl: '/api/v1', limit: 12, fetchImpl: backend.fetch })

    // 先翻到第 2 页：offset 是按**旧顺序**算的，换序必须回第 1 页，
    // 否则用户会看到「换了个排序，素材凭空少了一截」。
    const pagerButtons = Array.from(el.shadowRoot?.querySelectorAll<HTMLButtonElement>('.pager .btn') ?? [])
    pagerButtons[2]?.click()
    await settle(el)
    expect(paramOf(lastAssetCall(backend.calls), 'offset')).toBe('12')

    const select = el.shadowRoot?.querySelector('.sort__select') as HTMLSelectElement
    expect(select).toBeTruthy()
    // 默认值就是契约缺省（`created_at` + `desc`），不是「第一个选项恰好是它」的巧合。
    expect(select.value).toBe('created_at:desc')

    select.value = 'filename:asc'
    select.dispatchEvent(new Event('change'))
    await settle(el)

    const last = lastAssetCall(backend.calls)
    expect(paramOf(last, 'sort')).toBe('filename')
    expect(paramOf(last, 'order')).toBe('asc')
    expect(paramOf(last, 'offset')).toBe('0')
    // 下拉要显示当前生效的那个选项（不被重渲染打回第一项）
    expect((el.shadowRoot?.querySelector('.sort__select') as HTMLSelectElement).value).toBe('filename:asc')
  })

  it('排序下拉只列白名单组合（自造值会被服务端 400 挡掉）', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const select = el.shadowRoot?.querySelector('.sort__select') as HTMLSelectElement
    const values = Array.from(select.options).map((option) => option.value)
    expect(values).toEqual([
      'created_at:desc',
      'created_at:asc',
      'filename:asc',
      'filename:desc',
      'byte_size:desc',
      'byte_size:asc',
    ])
    // 每个值都要能被 `sort` / `order` 两个白名单接住 —— 这条是「面板别自造参数」的守门人。
    for (const value of values) {
      const [sort, order] = value.split(':')
      expect(['created_at', 'filename', 'byte_size']).toContain(sort)
      expect(['asc', 'desc']).toContain(order)
    }
    // 可见标签走 i18n（英文宿主不该看到中文）
    expect(select.options[0]?.textContent?.trim()).toBe('最新优先')
  })

  it('页码框里回车跳页；超出范围夹到末页；不按回车就离开会回到当前页', async () => {
    const assets = Array.from({ length: 5 }, (_, i) =>
      makeAsset({ id: `01J8ZQ3K7YB2M4N6P8R0T2V5${i}`, filename: `q${i}.png` }),
    )
    const backend = createFakeBackend({ assets })
    const el = await mount({ baseUrl: '/api/v1', limit: 2, fetchImpl: backend.fetch })
    expect(el.shadowRoot?.querySelector('.pager__total')?.textContent?.trim()).toBe('/ 3')

    const input = el.shadowRoot?.querySelector('.pager__page') as HTMLInputElement
    input.value = '3'
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await settle(el)
    expect(paramOf(lastAssetCall(backend.calls), 'offset')).toBe('4')
    expect((el.shadowRoot?.querySelector('.pager__page') as HTMLInputElement).value).toBe('3')

    // 输入一个不存在的页 ⇒ 夹到最后一页（不是空白、也不是 0）
    const input2 = el.shadowRoot?.querySelector('.pager__page') as HTMLInputElement
    input2.value = '99'
    input2.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await settle(el)
    expect(paramOf(lastAssetCall(backend.calls), 'offset')).toBe('4')
    // ⚠️ 已经在末页时 `goPage` 会提前 return（不重渲染）⇒ 输入框必须被回填成 3，
    //    否则会留着用户敲的 99（真机验收抓到的）。
    expect((el.shadowRoot?.querySelector('.pager__page') as HTMLInputElement).value).toBe('3')

    // 没按回车就 blur ⇒ 回到当前页（别留下一个看起来生效的假页码）
    const input3 = el.shadowRoot?.querySelector('.pager__page') as HTMLInputElement
    input3.value = '7'
    input3.dispatchEvent(new Event('blur'))
    expect((el.shadowRoot?.querySelector('.pager__page') as HTMLInputElement).value).toBe('3')
  })

  it('只有一页时**整条分页不渲染**（一排禁用按钮 + 空跳页框只会像坏了）', async () => {
    const backend = createFakeBackend({ assets: [makeAsset(), makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V4X9' })] })
    const el = await mount({ baseUrl: '/api/v1', limit: 24, fetchImpl: backend.fetch })

    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(2)
    expect(el.shadowRoot?.querySelector('.pager')).toBeNull()
    // 总条数仍在顶栏（不在页脚重复一遍）
    expect(el.shadowRoot?.querySelector('.count')?.textContent).toContain('共 2 项')
  })

  it('目录前缀走 `prefix` 查询参数', async () => {
    const backend = createFakeBackend({
      assets: [
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V500', url: '/media/2026/11/a.png' }),
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V501', url: '/media/2026/12/b.png' }),
      ],
    })
    const el = await mount({ baseUrl: '/api/v1', prefix: '2026/12', fetchImpl: backend.fetch })

    expect(paramOf(lastAssetCall(backend.calls), 'prefix')).toBe('2026/12')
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

    expect(lastAssetCall(backend.calls)?.url).toContain('q=alpha')
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)
  })
})

describe('面板 · 令牌不落在面板手里（N3）', () => {
  it('每次请求都向宿主要令牌，并放进 Authorization 头', async () => {
    const backend = createFakeBackend()
    const getToken = vi.fn(() => 'token-123')
    await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, getToken })

    expect(getToken).toHaveBeenCalledTimes(2) // /assets ＋ /folders 各一次
    expect(assetCalls(backend.calls)[0]?.headers.authorization).toBe('Bearer token-123')
  })

  it('宿主还没准备好令牌时不带 Authorization（面板不自己编一个）', async () => {
    const backend = createFakeBackend()
    await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, getToken: () => '' })

    expect(assetCalls(backend.calls)[0]?.headers.authorization).toBeUndefined()
  })
})

describe('面板 · 选中（唯一的对外出口）', () => {
  it('单击只选中（露出头部动作条），点「选择」才派 `pick`', async () => {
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

    let picked = 0
    el.addEventListener(PICK_EVENT, () => (picked += 1))

    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete
    // 0.5.0：单击**不再**直接选用 —— 否则选中态与头部动作条没有存在的意义。
    expect(picked).toBe(0)
    expect(el.shadowRoot?.querySelector('.cell')?.getAttribute('aria-selected')).toBe('true')

    const detail = new Promise<PickedAsset>((resolve) => {
      el.addEventListener(PICK_EVENT, (event) => resolve((event as CustomEvent<PickedAsset>).detail))
    })
    ;(el.shadowRoot?.querySelector('.actions .btn--primary') as HTMLButtonElement).click()

    await expect(detail).resolves.toEqual({
      url: '/media/2026/11/a.png',
      id: '01J8ZQ3K7YB2M4N6P8R0T2V4XA',
      width: 400,
      height: 300,
      alt: '一只猫',
    })
  })

  it('双击卡片 = 直接选用（老手感的快捷方式）', async () => {
    const backend = createFakeBackend({ assets: [makeAsset({ url: '/media/2026/11/dbl.png' })] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const picked = new Promise<PickedAsset>((resolve) => {
      el.addEventListener(PICK_EVENT, (event) => resolve((event as CustomEvent<PickedAsset>).detail))
    })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).dispatchEvent(
      new MouseEvent('dblclick', { bubbles: true }),
    )

    await expect(picked).resolves.toMatchObject({ url: '/media/2026/11/dbl.png' })
  })

  it('`pick` 事件冒泡且能穿过 shadow 边界（宿主在 document 上也能接）', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const fromDocument = new Promise<boolean>((resolve) => {
      document.addEventListener(PICK_EVENT, () => resolve(true), { once: true })
    })
    await chooseFirst(el)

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
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.actions .btn--primary') as HTMLButtonElement).click()

    await expect(pending).resolves.toMatchObject({ url: '/media/2026/11/pick.png' })
    expect(el.shadowRoot?.querySelector('.overlay')).toBeNull()
    expect(internals(el).modalOpen).toBe(false)
  })

  it('点遮罩**不**关模态（误触不该丢掉已翻的页 / 已进的文件夹）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })

    const pending = el.pickAsset()
    await settle(el)

    const overlay = el.shadowRoot?.querySelector('.overlay') as HTMLElement
    overlay.click()
    await el.updateComplete

    // 反例：这里若被关掉，用户翻了几页、进了几层文件夹全部白费。
    expect(el.shadowRoot?.querySelector('.overlay')).not.toBeNull()
    expect(internals(el).modalOpen).toBe(true)

    // 但显式出口必须还在 —— 否则这一层就成了关不掉的墙。
    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement).click()
    await expect(pending).resolves.toBeNull()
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

  it('全屏：模态撑满视口；再点还原；关掉重开不会还是满屏', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const pending = el.pickAsset()
    await settle(el)

    const full = () => el.shadowRoot?.querySelector('.modal__full') as HTMLButtonElement
    const overlay = () => el.shadowRoot?.querySelector('.overlay') as HTMLElement
    const modal = () => el.shadowRoot?.querySelector('.modal') as HTMLElement

    // 默认不是满屏 —— 用户没要求就别抢整块屏幕。
    expect(overlay().classList.contains('overlay--full')).toBe(false)
    expect(full().getAttribute('title')).toBe('全屏')
    expect(full().getAttribute('aria-pressed')).toBe('false')

    full().click()
    await el.updateComplete
    // 遮罩与模态必须**一起**切：只切模态的话 16px 内边距会让它溢出、右下被裁。
    expect(overlay().classList.contains('overlay--full')).toBe(true)
    expect(modal().classList.contains('modal--full')).toBe(true)
    expect(full().getAttribute('title')).toBe('退出全屏')
    expect(full().getAttribute('aria-pressed')).toBe('true')

    full().click()
    await el.updateComplete
    expect(overlay().classList.contains('overlay--full')).toBe(false)

    // 撑满是会话内状态：关掉再打开必须回到正常尺寸（否则下次一开就是满屏，像坏了）。
    full().click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement).click()
    await expect(pending).resolves.toBeNull()

    const again = el.pickAsset()
    await settle(el)
    expect(el.shadowRoot?.querySelector('.overlay--full')).toBeNull()
    expect(el.shadowRoot?.querySelector('.modal--full')).toBeNull()
    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement).click()
    await expect(again).resolves.toBeNull()
  })

  it('对话框标题是「文件管理」，不是把搜索框标签顶上去', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const pending = el.pickAsset()
    await settle(el)

    const dialog = el.shadowRoot?.querySelector('.modal') as HTMLElement
    expect(dialog.getAttribute('aria-label')).toBe('文件管理')
    expect(dialog.querySelector('.modal__title')?.textContent?.trim()).toBe('文件管理')
    // 反例：若复用 `searchLabel`，读屏用户听到的是「搜索文件 对话框」——
    // 等于把一个控件的名字当成了整层的名字。
    expect(dialog.getAttribute('aria-label')).not.toBe('搜索文件')

    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement).click()
    await expect(pending).resolves.toBeNull()
  })

  it('界面文案统一到「文件管理」口径（不再出现「素材」）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const pending = el.pickAsset()
    await settle(el)

    const root = el.shadowRoot as ShadowRoot
    expect(root.textContent).not.toContain('素材')
    expect(root.textContent).toContain('文件管理')
    expect((root.querySelector('.search') as HTMLInputElement).placeholder).toBe('搜索文件名或替代文本')

    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement).click()
    await expect(pending).resolves.toBeNull()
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

  it('模态里点「查看」⇒ 预览层必须盖在模态**之上**（否则看起来像没反应）', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const pending = el.pickAsset()
    await settle(el)
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete

    // 真机缺陷：预览与选择器模态同 z-index，而预览排在模态**前面** ⇒ 被盖住。
    // 判据用 DOM 顺序（happy-dom 不算层叠）+ 显式的 .overlay--front。
    const overlays = Array.from(el.shadowRoot?.querySelectorAll('.overlay') ?? [])
    const pickerIndex = overlays.findIndex((node) => node.querySelector('.shell') !== null)
    const previewIndex = overlays.findIndex((node) => node.querySelector('.preview') !== null)
    expect(pickerIndex).toBeGreaterThanOrEqual(0)
    expect(previewIndex).toBeGreaterThan(pickerIndex)
    expect(overlays[previewIndex]?.classList.contains('overlay--front')).toBe(true)
    // 预览按内容自适应高度（选择器那块的 860px 固定高度不适合看小图）
    expect(el.shadowRoot?.querySelector('.modal--preview')).not.toBeNull()

    // 收尾：取消模态，别让 Promise 悬挂
    const pickerModal = el.shadowRoot?.querySelector('.modal .shell')?.closest('.modal')
    ;(pickerModal?.querySelector('.modal__close') as HTMLButtonElement | null)?.click()
    await expect(pending).resolves.toBeNull()
  })

  it('图片预览可以缩放：范围 50%–400%，百分比按钮就是重置键', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete

    const value = () => el.shadowRoot?.querySelector('.preview__zoom-value')?.textContent?.trim()
    const btn = (label: string) =>
      el.shadowRoot?.querySelector(`button[aria-label="${label}"]`) as HTMLButtonElement

    expect(value()).toBe('100%')
    btn('放大').click()
    await el.updateComplete
    expect(value()).toBe('125%')
    btn('缩小').click()
    btn('缩小').click()
    await el.updateComplete
    expect(value()).toBe('75%')

    // 上限 400%（不能无限放大）
    for (let i = 0; i < 20; i += 1) {
      btn('放大').click()
      await el.updateComplete
    }
    expect(value()).toBe('400%')
    expect(btn('放大').disabled).toBe(true)

    // 下限 50%（不能缩到看不见）
    for (let i = 0; i < 30; i += 1) {
      btn('缩小').click()
      await el.updateComplete
    }
    expect(value()).toBe('50%')
    expect(btn('缩小').disabled).toBe(true)

    ;(el.shadowRoot?.querySelector('.preview__zoom-value') as HTMLButtonElement).click()
    await el.updateComplete
    expect(value()).toBe('100%')
  })

  it('重新打开预览回到 100%（上一张的缩放不残留）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('button[aria-label="放大"]') as HTMLButtonElement).click()
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.preview__zoom-value')?.textContent?.trim()).toBe('125%')

    ;(el.shadowRoot?.querySelector('.modal--preview .modal__close') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.preview__zoom-value')?.textContent?.trim()).toBe('100%')
  })

  it('视频/音频预览不显示缩放控件（缩放只对图片有意义）', async () => {
    const backend = createFakeBackend({
      assets: [makeAsset({ kind: 'video', mime: 'video/mp4', filename: 'clip.mp4', width: null, height: null })],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete

    expect(el.shadowRoot?.querySelector('video')).not.toBeNull()
    expect(el.shadowRoot?.querySelector('.preview__zoom')).toBeNull()
    // 手势提示也只对图片有意义（视频没有缩放）。
    expect(el.shadowRoot?.querySelector('.preview__hint')).toBeNull()
  })

  it('Ctrl + 滚轮缩放；不按 Ctrl 的滚轮留给舞台滚动', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete

    const stage = () => el.shadowRoot?.querySelector('.preview__stage') as HTMLElement
    const value = () => el.shadowRoot?.querySelector('.preview__zoom-value')?.textContent?.trim()
    const wheel = (deltaY: number, ctrlKey: boolean) => {
      const event = new WheelEvent('wheel', { deltaY, bubbles: true, cancelable: true })
      // ⚠️ happy-dom 的 WheelEvent 不吃构造参数里的 ctrlKey/deltaY（实测），显式打上。
      Object.defineProperty(event, 'ctrlKey', { value: ctrlKey, configurable: true })
      Object.defineProperty(event, 'deltaY', { value: deltaY, configurable: true })
      stage().dispatchEvent(event)
      return event
    }

    // 不按 Ctrl ⇒ 不缩放（否则普通滚动会把画面一起放大）
    const plain = wheel(-120, false)
    await el.updateComplete
    expect(value()).toBe('100%')
    expect(plain.defaultPrevented).toBe(false)

    // Ctrl + 上滚 ⇒ 放大一格，并拦掉浏览器默认行为（否则整页缩放）
    const up = wheel(-120, true)
    await el.updateComplete
    expect(value()).toBe('125%')
    expect(up.defaultPrevented).toBe(true)

    // Ctrl + 下滚 ⇒ 缩回一格
    wheel(120, true)
    await el.updateComplete
    expect(value()).toBe('100%')
  })

  it('双击在 100% 与 200% 之间切换', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete

    const stage = () => el.shadowRoot?.querySelector('.preview__stage') as HTMLElement
    const value = () => el.shadowRoot?.querySelector('.preview__zoom-value')?.textContent?.trim()
    const doubleClick = () => stage().dispatchEvent(new MouseEvent('dblclick', { bubbles: true }))

    doubleClick()
    await el.updateComplete
    expect(value()).toBe('200%')

    doubleClick()
    await el.updateComplete
    expect(value()).toBe('100%')

    // 从其它比例双击 ⇒ 先回 100%（不是「在 125% 与 200% 之间切」）
    ;(el.shadowRoot?.querySelector('button[aria-label="放大"]') as HTMLButtonElement).click()
    await el.updateComplete
    expect(value()).toBe('125%')
    doubleClick()
    await el.updateComplete
    expect(value()).toBe('100%')
  })

  it('缩放提示是**可见**文本，不是只挂在 title 上', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete

    const hint = el.shadowRoot?.querySelector('.preview__hint')
    expect(hint).not.toBeNull()
    expect(hint?.textContent).toContain('双击')
    expect(hint?.textContent).toContain('Ctrl')
    /*
     * 反例：滚轮 + Ctrl 与双击都不是能猜出来的手势，只挂原生 tooltip 等于没有
     * —— 用户不会去悬停一张大图等提示。所以舞台不留 title，文案必须落在可见元素里。
     */
    expect((el.shadowRoot?.querySelector('.preview__stage') as HTMLElement).getAttribute('title')).toBeNull()
  })

  it('点遮罩**不**关预览（只有 × / 取消 / Esc 才关）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete

    const overlay = el.shadowRoot?.querySelector('.overlay') as HTMLElement
    overlay.click()
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.preview__stage')).not.toBeNull()

    ;(el.shadowRoot?.querySelector('.modal--preview .modal__close') as HTMLButtonElement).click()
    await el.updateComplete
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

/**
 * 在某个元素上按 Tab。
 *
 * ⚠️ `bubbles` + `composed` 都必须有：陷阱挂在 `document` 的**捕获**阶段，
 *    非 composed 的事件走不出 shadow root，那样测的就只剩遮罩上的兜底路径了。
 */
function pressTab(target: Element, shiftKey = false): void {
  target.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', shiftKey, bubbles: true, composed: true }))
}

/**
 * 某个弹层里「可 Tab 到」的元素。
 *
 * ⚠️ 选择器在测试里**手写一遍**、不从源码导出：这样改了源码的口径而忘了改
 * 语义时，测试会红，而不是两边一起改动、一起通过。
 */
function focusables(root: Element): HTMLElement[] {
  return Array.from(
    root.querySelectorAll<HTMLElement>(
      'a[href]:not([tabindex="-1"]), button:not([disabled]):not([tabindex="-1"]), input:not([disabled]):not([tabindex="-1"]), select:not([disabled]):not([tabindex="-1"]), textarea:not([disabled]):not([tabindex="-1"]), [tabindex]:not([tabindex="-1"])',
    ),
  )
}

describe('面板 · 焦点陷阱（Tab 不许溜到弹层背后）', () => {
  /**
   * 层序靠 `data-layer` 显式登记（`src/focus.ts` 的 `LAYER_ORDER`）。
   *
   * ⚠️ 这条断言守的是「模板忘了标」：纯函数 `topLayer` 自己测得再对，
   *    只要渲染出来的遮罩没有 `data-layer`，它就会退回到「最后一个 overlay」——
   *    也就是这个 module 想消灭的那条隐式协议。
   */
  it('每一层遮罩都带登记过的 data-layer', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const pending = el.pickAsset()
    await settle(el)

    const pick = (sel: string) => Array.from(el.shadowRoot?.querySelectorAll<HTMLElement>(sel) ?? [])
    const layers = pick('.overlay').map((node) => node.dataset.layer)
    expect(layers.length).toBeGreaterThan(0)
    for (const layer of layers) {
      expect(LAYER_ORDER).toContain(layer as (typeof LAYER_ORDER)[number])
    }

    // 预览层盖在模态之上 ⇒ 带 data-layer="preview" 的那层必须存在且登记过。
    // 用与其它预览用例相同的入口（`.zoom`），不另造一条私有调用路径。
    const zoom = pick('.zoom')[0] as HTMLButtonElement | undefined
    expect(zoom, '假后端的第一条是图片 ⇒ 卡片上应当有预览入口').toBeTruthy()
    zoom?.click()
    await settle(el)
    const all = pick('.overlay').map((node) => node.dataset.layer)
    expect(all).toContain('preview')
    expect(all.every((layer) => LAYER_ORDER.includes(layer as (typeof LAYER_ORDER)[number]))).toBe(true)

    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement).click()
    await expect(pending).resolves.toBeNull()
  })

  it('模态里：最后一个控件按 Tab 回到第一个', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const pending = el.pickAsset()
    await settle(el)

    const modal = el.shadowRoot?.querySelector('.modal') as HTMLElement
    const items = focusables(modal)
    expect(items.length).toBeGreaterThan(3)
    const first = items[0] as HTMLElement
    const last = items[items.length - 1] as HTMLElement

    last.focus()
    expect(el.shadowRoot?.activeElement).toBe(last)
    pressTab(last)
    // 反例：不拦住 ⇒ 焦点会离开 shadow root，落到宿主页面上
    expect(el.shadowRoot?.activeElement).toBe(first)

    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement).click()
    await expect(pending).resolves.toBeNull()
  })

  it('模态里：第一个控件按 Shift+Tab 回到最后一个', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const pending = el.pickAsset()
    await settle(el)

    const modal = el.shadowRoot?.querySelector('.modal') as HTMLElement
    const items = focusables(modal)
    const first = items[0] as HTMLElement
    const last = items[items.length - 1] as HTMLElement

    first.focus()
    pressTab(first, true)
    expect(el.shadowRoot?.activeElement).toBe(last)

    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement).click()
    await expect(pending).resolves.toBeNull()
  })

  it('带 `tabindex="-1"` 的卡片**不算** Tab 站（否则首尾循环落在到不了的格子上）', async () => {
    const backend = createFakeBackend({
      assets: [
        makeAsset({ id: '01A000000000000000000001', filename: 'a.png' }),
        makeAsset({ id: '01A000000000000000000002', filename: 'b.png' }),
      ],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })
    const pending = el.pickAsset()
    await settle(el)

    const modal = el.shadowRoot?.querySelector('.modal') as HTMLElement
    const tiles = Array.from(modal.querySelectorAll<HTMLElement>('.cell'))
    // roving tabindex：一屏里只有「当前格」是可 Tab 到的
    expect(tiles.length).toBeGreaterThan(1)
    expect(tiles.filter((tile) => tile.getAttribute('tabindex') === '0')).toHaveLength(1)

    const items = focusables(modal)
    /*
     * 反例：把 `-1` 的卡片也算进来（`button:not([disabled])` 就会）⇒ `last` 落到最后一张
     * 卡上，而它根本 Tab 不到 ⇒ 首尾循环在**真正的**最后一个站上不触发、Tab 溜出弹层。
     * 这个缺陷在 happy-dom 里测不出来（`focus()` 对 `-1` 元素照样生效），是真机抓到的。
     */
    expect(items.filter((item) => item.classList.contains('cell'))).toHaveLength(1)
    expect(items.every((item) => item.getAttribute('tabindex') !== '-1')).toBe(true)

    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement).click()
    await expect(pending).resolves.toBeNull()
  })

  it('焦点已经掉到弹层外（点了空白处）⇒ Tab 先把它拉回圈内', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const pending = el.pickAsset()
    await settle(el)

    const overlay = el.shadowRoot?.querySelector('.overlay') as HTMLElement
    ;(el.shadowRoot?.activeElement as HTMLElement | null)?.blur()
    expect(el.shadowRoot?.activeElement).toBeNull()

    pressTab(overlay)
    expect(el.shadowRoot?.activeElement).toBe(focusables(el.shadowRoot?.querySelector('.modal') as HTMLElement)[0])

    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement).click()
    await expect(pending).resolves.toBeNull()
  })

  it('预览层同样圈住焦点（它盖在模态之上，也是模态）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    ;(el.shadowRoot?.querySelector('.zoom') as HTMLElement).click()
    await el.updateComplete

    const dialog = el.shadowRoot?.querySelector('.modal--preview') as HTMLElement
    const items = focusables(dialog)
    const first = items[0] as HTMLElement
    const last = items[items.length - 1] as HTMLElement

    last.focus()
    pressTab(last)
    expect(el.shadowRoot?.activeElement).toBe(first)
  })

  it('对话框打开 ⇒ 焦点落在输入框；关掉 ⇒ 还给触发它的那个按钮', async () => {
    const backend = createFakeBackend({ assets: [makeAsset()] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowManage: true })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete

    const trigger = el.shadowRoot?.querySelector('button[aria-label="改名"]') as HTMLButtonElement
    trigger.focus()
    trigger.click()
    await el.updateComplete
    await el.updateComplete

    const input = el.shadowRoot?.querySelector('.dialog--rename input') as HTMLInputElement
    expect(el.shadowRoot?.activeElement).toBe(input)

    ;(el.shadowRoot?.querySelector('.dialog--rename .btn:not(.btn--primary)') as HTMLButtonElement).click()
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.dialog--rename')).toBeNull()
    // 反例：不还回去 ⇒ 焦点被丢给 body，键盘用户要从头 Tab 一遍
    expect(el.shadowRoot?.activeElement).toBe(trigger)
  })

  it('破坏性对话框默认落在「取消」上（回车不该顺手把东西删掉）', async () => {
    const backend = createFakeBackend({ assets: [makeAsset()] })
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: backend.fetch,
      allowManage: true,
      canDelete: () => true,
    })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('button[aria-label="删除"]') as HTMLButtonElement).click()
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('.dialog--delete')).not.toBeNull(), {
      timeout: 1000,
    })
    await el.updateComplete

    const cancel = el.shadowRoot?.querySelector('.dialog--delete .dialog__foot .btn') as HTMLButtonElement
    expect(el.shadowRoot?.activeElement).toBe(cancel)
    expect(backend.calls.some((call) => call.method === 'DELETE')).toBe(false)
  })
})

describe('面板 · 预览切图（← → 在图片之间走）', () => {
  const images = [
    makeAsset({ id: '01IMG0000000000000000001', url: '/media/2026/11/a.png', filename: 'a.png' }),
    makeAsset({ id: '01IMG0000000000000000002', url: '/media/2026/11/b.png', filename: 'b.png' }),
    makeAsset({ id: '01IMG0000000000000000003', url: '/media/2026/11/c.png', filename: 'c.png' }),
  ]

  /** 打开第 n 张图的预览。 */
  async function openNth(el: WeaveAssetPickerElement, n: number): Promise<void> {
    ;(el.shadowRoot?.querySelectorAll('.zoom')[n] as HTMLElement).click()
    await el.updateComplete
  }

  const overlayOf = (el: WeaveAssetPickerElement) => el.shadowRoot?.querySelector('.overlay') as HTMLElement
  const titleOf = (el: WeaveAssetPickerElement) =>
    el.shadowRoot?.querySelector('.modal__title')?.textContent?.trim()
  const posOf = (el: WeaveAssetPickerElement) =>
    el.shadowRoot?.querySelector('.preview__pos')?.textContent?.trim()

  function arrow(el: WeaveAssetPickerElement, key: 'ArrowLeft' | 'ArrowRight'): void {
    overlayOf(el).dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }))
  }

  it('→ 往前走、← 往回走，首尾停住（不循环）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend({ assets: images }).fetch })
    await openNth(el, 0)

    expect(titleOf(el)).toBe('a.png')
    expect(posOf(el)).toBe('1 / 3')

    arrow(el, 'ArrowRight')
    await el.updateComplete
    expect(titleOf(el)).toBe('b.png')
    expect(posOf(el)).toBe('2 / 3')

    arrow(el, 'ArrowRight')
    await el.updateComplete
    expect(titleOf(el)).toBe('c.png')

    // 到尾了 ⇒ 再按不动（循环会让「到头了」这个信息消失）
    arrow(el, 'ArrowRight')
    await el.updateComplete
    expect(titleOf(el)).toBe('c.png')

    arrow(el, 'ArrowLeft')
    await el.updateComplete
    expect(titleOf(el)).toBe('b.png')
  })

  it('切到下一张 ⇒ 缩放回到 100%（上一张的倍率不残留）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend({ assets: images }).fetch })
    await openNth(el, 0)

    ;(el.shadowRoot?.querySelector('button[aria-label="放大"]') as HTMLButtonElement).click()
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.preview__zoom-value')?.textContent?.trim()).toBe('125%')

    arrow(el, 'ArrowRight')
    await el.updateComplete
    expect(titleOf(el)).toBe('b.png')
    expect(el.shadowRoot?.querySelector('.preview__zoom-value')?.textContent?.trim()).toBe('100%')
  })

  it('前后按钮在首尾是禁用的，且位置计数跟着走', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend({ assets: images }).fetch })
    await openNth(el, 0)

    const prev = () => el.shadowRoot?.querySelector('button[aria-label="上一张"]') as HTMLButtonElement
    const next = () => el.shadowRoot?.querySelector('button[aria-label="下一张"]') as HTMLButtonElement
    expect(prev().disabled).toBe(true)
    expect(next().disabled).toBe(false)

    next().click()
    await el.updateComplete
    expect(posOf(el)).toBe('2 / 3')
    expect(prev().disabled).toBe(false)

    next().click()
    await el.updateComplete
    expect(next().disabled).toBe(true)
    expect(posOf(el)).toBe('3 / 3')
  })

  it('只有一张图 ⇒ 不渲染切图控件，提示里也不提 ← →', async () => {
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: createFakeBackend({ assets: [images[0] as ReturnType<typeof makeAsset>] }).fetch,
    })
    await openNth(el, 0)

    expect(el.shadowRoot?.querySelector('.preview__nav')).toBeNull()
    expect(el.shadowRoot?.querySelector('.preview__hint')?.textContent).not.toContain('←')
  })

  it('多张图时提示里写明 ← →（可见文本，不是只挂 title）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend({ assets: images }).fetch })
    await openNth(el, 0)

    expect(el.shadowRoot?.querySelector('.preview__hint')?.textContent).toContain('←')
    expect(el.shadowRoot?.querySelector('.preview__hint')?.textContent).toContain('→')
  })

  it('视频预览**不抢** ← →（那是播放器的快进 / 快退）', async () => {
    const video = makeAsset({
      id: '01VID0000000000000000001',
      url: '/media/2026/11/v.mp4',
      filename: 'v.mp4',
      mime: 'video/mp4',
      kind: 'video',
    })
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: createFakeBackend({ assets: [images[0] as ReturnType<typeof makeAsset>, video] }).fetch,
    })
    await openNth(el, 1)
    expect(titleOf(el)).toBe('v.mp4')

    arrow(el, 'ArrowRight')
    await el.updateComplete
    // 反例：抢了键 ⇒ 视频预览会被切成图片，播放器再也收不到左右键
    expect(titleOf(el)).toBe('v.mp4')
  })

  it('到本页最后一张按 → 会翻到下一页并落在该页第一张上（跨页切图）', async () => {
    const four = [
      makeAsset({ id: '01IMG0000000000000000011', url: '/media/2026/11/a.png', filename: 'a.png' }),
      makeAsset({ id: '01IMG0000000000000000012', url: '/media/2026/11/b.png', filename: 'b.png' }),
      makeAsset({ id: '01IMG0000000000000000013', url: '/media/2026/11/c.png', filename: 'c.png' }),
      makeAsset({ id: '01IMG0000000000000000014', url: '/media/2026/11/d.png', filename: 'd.png' }),
    ]
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: createFakeBackend({ assets: four }).fetch,
      limit: 2,
    })
    await openNth(el, 0)
    expect(titleOf(el)).toBe('a.png')
    expect(posOf(el)).toBe('1 / 2')

    arrow(el, 'ArrowRight')
    await el.updateComplete
    expect(titleOf(el)).toBe('b.png')

    /*
     * 本页最后一张再按 → ：判据是**页码**还在不在末尾 ——
     * 按钮若按「本页最后一张」就禁用，鼠标用户永远跨不到下一页（键盘却能）。
     */
    const next = () => el.shadowRoot?.querySelector('button[aria-label="下一张"]') as HTMLButtonElement
    expect(next().disabled).toBe(false)

    arrow(el, 'ArrowRight')
    await vi.waitFor(() => expect(titleOf(el)).toBe('c.png'), { timeout: 1000 })
    expect(posOf(el)).toBe('1 / 2')
  })

  it('相邻那页没有图片 ⇒ 退回原页，预览停在原地（不把用户丢在空页码上）', async () => {
    const mixed = [
      makeAsset({ id: '01IMG0000000000000000021', url: '/media/2026/11/a.png', filename: 'a.png' }),
      makeAsset({ id: '01IMG0000000000000000022', url: '/media/2026/11/b.png', filename: 'b.png' }),
      makeAsset({
        id: '01DOC0000000000000000001',
        url: '/media/2026/11/doc.pdf',
        filename: 'doc.pdf',
        kind: 'document',
        mime: 'application/pdf',
      }),
      makeAsset({
        id: '01DOC0000000000000000002',
        url: '/media/2026/11/doc2.pdf',
        filename: 'doc2.pdf',
        kind: 'document',
        mime: 'application/pdf',
      }),
    ]
    const backend = createFakeBackend({ assets: mixed })
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: backend.fetch,
      limit: 2,
    })
    await openNth(el, 0)
    arrow(el, 'ArrowRight')
    await el.updateComplete
    expect(titleOf(el)).toBe('b.png')

    arrow(el, 'ArrowRight')
    /*
     * ⚠️ 不能拿 `.preview__pos` 当等待条件：翻页前它就已经是 `2 / 2`，
     *    `waitFor` 会立刻返回，读到的正是「翻过去、还没翻回来」的中间态。
     *    这里等**两次**列表请求都落地（翻过去 1 次 + 退回 1 次）。
     */
    const before = assetCalls(backend.calls).length
    arrow(el, 'ArrowRight')
    await vi.waitFor(() => expect(assetCalls(backend.calls).length).toBe(before + 2), { timeout: 1500 })
    await el.updateComplete

    expect(titleOf(el)).toBe('b.png')
    const pagerInput = el.shadowRoot?.querySelector('.pager input') as HTMLInputElement
    expect(pagerInput.value).toBe('1')
  })

  it('第一页第一张按 ← 不翻页（跨页也不循环）', async () => {
    const four = [
      makeAsset({ id: '01IMG0000000000000000031', url: '/media/2026/11/a.png', filename: 'a.png' }),
      makeAsset({ id: '01IMG0000000000000000032', url: '/media/2026/11/b.png', filename: 'b.png' }),
      makeAsset({ id: '01IMG0000000000000000033', url: '/media/2026/11/c.png', filename: 'c.png' }),
    ]
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: createFakeBackend({ assets: four }).fetch,
      limit: 2,
    })
    await openNth(el, 0)
    expect(titleOf(el)).toBe('a.png')

    arrow(el, 'ArrowLeft')
    await el.updateComplete
    expect(titleOf(el)).toBe('a.png')
    expect(posOf(el)).toBe('1 / 2')
  })

  it('关掉预览后焦点回到**当前这一张**所在的格子（切过图也不回到旧的那张）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend({ assets: images }).fetch })
    await openNth(el, 0)

    arrow(el, 'ArrowRight')
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.modal--preview .modal__close') as HTMLButtonElement).click()
    await el.updateComplete

    const cells = Array.from(el.shadowRoot?.querySelectorAll<HTMLElement>('.cell') ?? [])
    expect(el.shadowRoot?.activeElement).toBe(cells[1])
  })
})

describe('面板 · 上传（场景 B）', () => {
  it('选了文件 ⇒ POST multipart 到 /assets，成功后刷新列表', async () => {
    const backend = createFakeBackend({
      assets: [makeAsset({ filename: 'old.png' })],
      uploaded: makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2VUP', filename: 'new.png' }),
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowUpload: true })

    await openUploadMenu(el)
    const input = uploadInputs(el)[0] as HTMLInputElement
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

    await openUploadMenu(el)
    const input = uploadInputs(el)[0] as HTMLInputElement
    const file = new File([new Uint8Array([1])], 'big.png', { type: 'image/png' })
    Object.defineProperty(input, 'files', { value: [file], configurable: true })
    input.dispatchEvent(new Event('change'))
    await settle(el)
    await settle(el)

    // 0.5.0：单个文件失败进「失败清单」（不打断整批），不落全局错误条。
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('.report pre')).not.toBeNull(), { timeout: 3000 })
    expect(el.shadowRoot?.querySelector('.report pre')?.textContent).toContain('20 MB')
  })

  it('没开 allowUpload 就不出现上传入口', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    expect(el.shadowRoot?.querySelector('.upload')).toBeNull()
  })

  it('上传中点「取消」⇒ 在途请求中止、后续文件不发，且**不算失败**', async () => {
    // 每次上传加 120ms 延迟：给我们点得到「取消」的窗口。
    const backend = createFakeBackend({ uploadDelayMs: 120 })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowUpload: true })
    await openUploadMenu(el)

    const files = ['a.png', 'b.png', 'c.png'].map(
      (name) => new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], name, { type: 'image/png' }),
    )
    const input = uploadInputs(el)[0] as HTMLInputElement
    Object.defineProperty(input, 'files', { value: files, configurable: true })
    input.dispatchEvent(new Event('change'))

    const cancel = await vi.waitFor(() => {
      const button = Array.from(el.shadowRoot?.querySelectorAll('button') ?? []).find((node) =>
        (node.textContent ?? '').includes('取消上传'),
      )
      expect(button, '上传中应该出现「取消上传」').toBeTruthy()
      return button as HTMLButtonElement
    })

    cancel.click()
    /*
     * ⚠️ 必须**等过延迟窗口**再断言：假后端把人造延迟放在「落库之前」，
     *    点完取消立刻读只能读到「还没来得及落库」的中间态 —— 那样无论有没有真的
     *    中止，断言都会绿（探针实测：不传 signal 时立刻断言仍然绿）。
     */
    await new Promise((resolve) => setTimeout(resolve, 400))
    await el.updateComplete

    const posts = backend.calls.filter((call) => call.method === 'POST')
    expect(posts).toHaveLength(1)
    /*
     * 关键判据：**在途那个请求也必须被中止**。
     * 只断言「后续文件没发」不够 —— 光靠循环开头的 `aborted` 判断也能做到，
     * 那样第一个请求会照常跑完、资产照常落库。
     */
    expect(backend.assets.some((asset) => asset.filename === 'uploaded.png')).toBe(false)
    expect(el.shadowRoot?.textContent).not.toContain('uploaded.png')
    // 取消**不是失败**：不该留下失败清单
    expect(el.shadowRoot?.querySelector('.report')).toBeNull()
    // 也没卡在「上传中」
    expect(
      Array.from(el.shadowRoot?.querySelectorAll('button') ?? []).some((node) =>
        (node.textContent ?? '').includes('取消上传'),
      ),
    ).toBe(false)
    // 也没卡在「上传中」：进度文案回到条数
    expect(el.shadowRoot?.querySelector('.count')?.textContent).not.toContain('已传')
  })

  it('失败项可以一键重试：只重发失败的那个，成功后清单清空', async () => {
    // 前 1 次上传强制失败 ⇒ 第一次留失败清单，重试那次成功。
    const backend = createFakeBackend({ uploadFailFirstN: 1 })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowUpload: true })
    await openUploadMenu(el)

    const input = uploadInputs(el)[0] as HTMLInputElement
    const file = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], 'retry.png', { type: 'image/png' })
    Object.defineProperty(input, 'files', { value: [file], configurable: true })
    input.dispatchEvent(new Event('change'))

    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('.report pre')).not.toBeNull(), { timeout: 3000 })
    const retry = Array.from(el.shadowRoot?.querySelectorAll('button') ?? []).find((node) =>
      (node.textContent ?? '').includes('重试失败项'),
    ) as HTMLButtonElement
    expect(retry, '失败面板里应该有「重试失败项」').toBeTruthy()

    retry.click()
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('.report')).toBeNull(), { timeout: 3000 })

    // 第一次失败 + 重试成功 = 两次 POST
    expect(backend.calls.filter((call) => call.method === 'POST')).toHaveLength(2)
    // 重试成功后列表刷新出上传结果
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('uploaded.png'), { timeout: 3000 })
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
    const search = el.shadowRoot?.querySelector('.search')
    // ⚠️ 用 grid（不是 list）：`aria-selected` / `aria-multiselectable` 只在
    //    grid / gridcell 这类角色上生效 —— 挂在 `role=list` + `<button>` 上时，
    //    读屏完全听不到「选中了哪张」（审计 F-16）。
    expect(list?.getAttribute('role')).toBe('grid')
    expect(list?.querySelectorAll('[role="gridcell"]').length).toBeGreaterThan(0)
    /*
     * ⚠️ 列表名必须**自己的**：曾经借用 `searchLabel`，读屏听到的是
     *    「搜索文件 列表」—— 把一个输入框的名字当成了整片内容区的名字。
     */
    expect(list?.getAttribute('aria-label')).toBe('文件列表')
    expect(search?.getAttribute('aria-label')).toBe('搜索文件')
    expect(list?.getAttribute('aria-label')).not.toBe(search?.getAttribute('aria-label'))
    expect(el.shadowRoot?.querySelector('.count')?.getAttribute('aria-live')).toBe('polite')
  })

  /*
   * ── F-16：选中态必须对读屏可见 ────────────────────────────────
   *
   * 旧实现把 `aria-selected` / `aria-multiselectable` 挂在 `<button class="cell">`
   * 与 `<ul role="list">` 上 —— 这两个属性只对 grid/gridcell（或 listbox/option）
   * 生效，挂在 button 上读屏**完全听不到**选中了哪张。
   */
  it('卡片用 grid/gridcell 承载选中态（aria-selected 读屏可见）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch, multiple: true })

    const grid = el.shadowRoot?.querySelector('.grid')
    expect(grid?.getAttribute('role')).toBe('grid')
    expect(grid?.getAttribute('aria-multiselectable')).toBe('true')

    const cell = el.shadowRoot?.querySelector('.cell') as HTMLElement
    expect(cell.getAttribute('role')).toBe('gridcell')
    expect(cell.getAttribute('aria-selected')).toBe('false')

    cell.click()
    await el.updateComplete
    expect(cell.getAttribute('aria-selected')).toBe('true')
  })

  it('gridcell 的 Enter / Space 能选中（不再只有鼠标能用）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch, multiple: true })
    const cell = el.shadowRoot?.querySelector('.cell') as HTMLElement

    cell.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await el.updateComplete
    expect(cell.getAttribute('aria-selected')).toBe('true')

    cell.dispatchEvent(new KeyboardEvent('keydown', { key: ' ', bubbles: true }))
    await el.updateComplete
    expect(cell.getAttribute('aria-selected')).toBe('false')
  })

  it('预览入口是真正的 button，且只有当前格可 Tab 到（roving）', async () => {
    const backend = createFakeBackend({ assets: [makeAsset({ id: '01A' }), makeAsset({ id: '01B' })] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const zooms = Array.from(el.shadowRoot?.querySelectorAll<HTMLElement>('.zoom') ?? [])
    expect(zooms.length).toBe(2)
    for (const zoom of zooms) expect(zoom.tagName).toBe('BUTTON')
    // roving tabindex：整张网格只有一个预览入口在 Tab 顺序里
    expect(zooms.filter((zoom) => zoom.getAttribute('tabindex') === '0').length).toBe(1)
    // grid 的单元格允许内含交互元素（listbox 的 option 不允许 ⇒ 这是选 grid 的原因）
    expect(zooms[0].closest('[role="gridcell"]')).not.toBeNull()
  })

  it('文件夹入口仍是 button 语义（role 不被 gridcell 覆盖）', async () => {
    // ⚠️ 假后端按 parent 过滤（R16）⇒ 根下要放的是一级路径，不是 '2026/11'。
    const backend = createFakeBackend({ folders: ['2026'] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const open = el.shadowRoot?.querySelector('.folder__open') as HTMLElement
    expect(open, '假后端给了文件夹却没有渲染入口').not.toBeNull()
    expect(open.tagName).toBe('BUTTON')
    // ⚠️ 复审发现：给 <button> 加 role=gridcell 会覆盖原生角色，读屏不再说「按钮」。
    //    gridcell 应放在外层容器上，按钮保持原生语义。
    expect(open.getAttribute('role')).toBeNull()
    expect(open.closest('[role="gridcell"]')).not.toBeNull()
  })

  /*
   * ── F-17：async 窗口不要拿原图当缩略图 ────────────────────────
   *
   * `state=pending` ⇒ 派生图还没生成。旧实现 `thumbnailOf` 直接回落 `asset.url`，
   * 于是刚上传完的每张图都去拉原图（4000px JPEG 在 3M 带宽上会把首屏拖死）。
   */
  it('state=pending 时不渲染原图，改成「处理中」占位', async () => {
    const backend = createFakeBackend({
      assets: [makeAsset({ state: 'pending', derivatives: [] })],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    expect(el.shadowRoot?.querySelector('.thumb img')).toBeNull()
    expect(el.shadowRoot?.querySelector('.placeholder--pending')).not.toBeNull()
    expect(el.shadowRoot?.textContent).toContain('处理中')
  })

  it('state=pending 但 320 派生图已在时照常显示缩略图', async () => {
    const backend = createFakeBackend({
      assets: [
        makeAsset({
          state: 'pending',
          derivatives: [{ width: 320, url: '/media/2026/11/late_320.png' }],
        }),
      ],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const img = el.shadowRoot?.querySelector('.thumb img')
    // ⚠️ 不断言严格相等：happy-dom 会把 img 的 src 规范成绝对 URL（实测）。
    expect(img?.getAttribute('src')).toContain('/media/2026/11/late_320.png')
  })

  it('derivative_error 显示失败角标（不再静默）', async () => {
    const backend = createFakeBackend({
      assets: [
        makeAsset({ derivative_error: { code: 'derivative_failed', message: '解码失败' } }),
      ],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const warn = el.shadowRoot?.querySelector('.warn')
    expect(warn).not.toBeNull()
    expect(warn?.getAttribute('aria-label')).toBe('派生图生成失败')
  })

  it('state=failed 且没有 derivative_error ⇒ 原图兜底、不加失败角标（v1 不产生该值）', async () => {
    const backend = createFakeBackend({ assets: [makeAsset({ state: 'failed', derivatives: [] })] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    // 契约把 failed 标为**预留**（v1 不产生）⇒ 面板不猜语义：
    // 原图兜底、不冒充「处理中」、也不加失败角标。
    expect(el.shadowRoot?.querySelector('.thumb img')?.getAttribute('src')).toContain('/media/2026/11/')
    expect(el.shadowRoot?.querySelector('.warn')).toBeNull()
    expect(el.shadowRoot?.querySelector('.placeholder--pending')).toBeNull()
  })

  it('gridcell 的可访问名是「资产名 ＋ 状态」，不拼接子按钮的「预览」', async () => {
    const backend = createFakeBackend({
      assets: [
        // alt 与文件名不同：可访问名要用**文件名**（卡片显示的就是它），不是 alt。
        makeAsset({ filename: 'photo.png', alt: '一张照片' }),
        makeAsset({
          id: '01BROKEN0000000000000000',
          filename: 'bad.png',
          derivative_error: { code: 'derivative_failed', message: 'boom' },
        }),
      ],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })
    const cells = Array.from(el.shadowRoot?.querySelectorAll('.cell') ?? [])

    expect(cells[0].getAttribute('aria-label')).toBe('photo.png')
    expect(cells[1].getAttribute('aria-label')).toContain('派生图生成失败')
    // 名字里不该出现子按钮的名字（那是「名字由内容派生」的旧形态）
    expect(cells[0].getAttribute('aria-label')).not.toContain('预览')
  })

  it('单选动作条提供「选择」按钮（键盘可完成 pick —— 复审曾误判此处缺失）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })
    const pending = el.pickAsset()
    await settle(el)

    // 未选中 ⇒ 没有动作条
    expect(el.shadowRoot?.querySelector('.actions--selection')).toBeNull()

    ;(el.shadowRoot?.querySelector('.cell') as HTMLElement).click()
    await el.updateComplete

    const bar = el.shadowRoot?.querySelector('.actions--selection')
    expect(bar, '单选动作条不存在').not.toBeNull()
    const choose = bar?.querySelector('button.btn--primary') as HTMLButtonElement | null
    expect(choose, '动作条里没有「选择」按钮').not.toBeNull()

    choose!.click()
    const picked = await pending
    // ⚠️ `PickedAsset` 只有 url/id/alt/width/height，没有 filename。
    expect(picked?.url).toContain('/media/2026/11/')
  })

  /*
   * ── F-24：上传菜单的键盘出口 ──────────────────────────────────
   *
   * 旧实现在 `<label>` 里放透明 input：Tab 进去没有焦点反馈，也没有 Esc 与点外关闭。
   */
  it('上传菜单项是 menuitem 按钮，Esc 收起', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch, allowUpload: true })
    const trigger = el.shadowRoot?.querySelector('.upload > .btn') as HTMLButtonElement

    trigger.click()
    await el.updateComplete

    const item = el.shadowRoot?.querySelector('.menu__item') as HTMLButtonElement
    expect(item.tagName).toBe('BUTTON')
    expect(item.getAttribute('role')).toBe('menuitem')
    // 原生 button ⇒ 在 Tab 顺序里（旧写法的 label 不在）
    expect(item.hasAttribute('tabindex')).toBe(false)

    item.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.menu')).toBeNull()
  })

  it('点面板外收起上传菜单', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch, allowUpload: true })
    const trigger = el.shadowRoot?.querySelector('.upload > .btn') as HTMLButtonElement

    trigger.click()
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.menu')).not.toBeNull()

    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.menu')).toBeNull()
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
    expect(css).toContain('light-dark(')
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
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.actions .btn--primary') as HTMLButtonElement).click()

    await expect(picked).resolves.toMatchObject({ url: '/media/2026/11/rel.png' })
  })
})

describe('面板 · 多选（pick-many）', () => {
  const twoAssets = () => [
    makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2M001', url: '/media/2026/11/m1.png', filename: 'm1.png' }),
    makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2M002', url: '/media/2026/11/m2.png', filename: 'm2.png' }),
  ]

  it('点卡片是**切换**选中，不直接派 `pick`', async () => {
    const backend = createFakeBackend({ assets: twoAssets() })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, multiple: true })

    let single = 0
    el.addEventListener(PICK_EVENT, () => (single += 1))

    const cells = el.shadowRoot?.querySelectorAll('.cell') ?? []
    ;(cells[0] as HTMLButtonElement).click()
    await el.updateComplete
    ;(cells[1] as HTMLButtonElement).click()
    await el.updateComplete

    expect(single).toBe(0)
    expect(el.shadowRoot?.querySelectorAll('[aria-selected="true"]').length).toBe(2)
    expect(el.shadowRoot?.textContent).toContain('已选 2 张')
  })

  it('点「确定」派 `pick-many`，detail 是 PickedAsset 数组（按列表顺序）', async () => {
    const backend = createFakeBackend({ assets: twoAssets() })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, multiple: true })

    const picked = new Promise<PickedAsset[]>((resolve) => {
      el.addEventListener(PICK_MANY_EVENT, (event) => resolve((event as CustomEvent<PickedAsset[]>).detail))
    })
    const cells = el.shadowRoot?.querySelectorAll('.cell') ?? []
    ;(cells[1] as HTMLButtonElement).click()
    await el.updateComplete
    ;(cells[0] as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.selection-bar .btn--primary') as HTMLButtonElement).click()

    // ⚠️ 用 objectContaining：detail 还会带 width/height（资产量到尺寸就带上）。
    await expect(picked).resolves.toEqual([
      expect.objectContaining({ url: '/media/2026/11/m1.png', id: '01J8ZQ3K7YB2M4N6P8R0T2M001' }),
      expect.objectContaining({ url: '/media/2026/11/m2.png', id: '01J8ZQ3K7YB2M4N6P8R0T2M002' }),
    ])
  })

  it('再点一次取消选中；「清除」清空', async () => {
    const backend = createFakeBackend({ assets: twoAssets() })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, multiple: true })
    const cells = el.shadowRoot?.querySelectorAll('.cell') ?? []

    ;(cells[0] as HTMLButtonElement).click()
    await el.updateComplete
    ;(cells[0] as HTMLButtonElement).click()
    await el.updateComplete
    expect(el.shadowRoot?.textContent).not.toContain('已选')

    ;(cells[0] as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.selection-bar .btn') as HTMLButtonElement).click()
    await el.updateComplete
    expect(el.shadowRoot?.textContent).not.toContain('已选')
  })

  it('模态 `pickAsset()` 永远单选（哪怕 multiple 开着）', async () => {
    const backend = createFakeBackend({ assets: twoAssets() })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, multiple: true })

    const pending = el.pickAsset()
    await settle(el)
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.actions .btn--primary') as HTMLButtonElement).click()

    await expect(pending).resolves.toMatchObject({ url: '/media/2026/11/m1.png' })
  })
})

describe('面板 · 键盘导航（roving tabindex）', () => {
  const four = () => [
    makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2K001', filename: 'k1.png' }),
    makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2K002', filename: 'k2.png' }),
    makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2K003', filename: 'k3.png' }),
  ]

  it('只有「当前格」可 Tab 到（tabindex=0），其余是 -1', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend({ assets: four() }).fetch })
    const cells = Array.from(el.shadowRoot?.querySelectorAll('.cell') ?? [])
    expect(cells.map((c) => c.getAttribute('tabindex'))).toEqual(['0', '-1', '-1'])
  })

  it('方向键移动当前格（左右按 1，上下按列数）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend({ assets: four() }).fetch })
    const grid = el.shadowRoot?.querySelector('.grid') as HTMLElement

    grid.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))
    await el.updateComplete
    let cells = Array.from(el.shadowRoot?.querySelectorAll('.cell') ?? [])
    expect(cells.map((c) => c.getAttribute('tabindex'))).toEqual(['-1', '0', '-1'])

    // happy-dom 量不到列数 ⇒ 按 1 列算，ArrowDown 等于 +1
    grid.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
    await el.updateComplete
    cells = Array.from(el.shadowRoot?.querySelectorAll('.cell') ?? [])
    expect(cells.map((c) => c.getAttribute('tabindex'))).toEqual(['-1', '-1', '0'])

    // End / Home 到边界
    grid.dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true }))
    await el.updateComplete
    cells = Array.from(el.shadowRoot?.querySelectorAll('.cell') ?? [])
    expect(cells[0]?.getAttribute('tabindex')).toBe('0')
  })

  it('方向键在边界上不越界', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend({ assets: four() }).fetch })
    const grid = el.shadowRoot?.querySelector('.grid') as HTMLElement
    grid.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true }))
    await el.updateComplete
    const cells = Array.from(el.shadowRoot?.querySelectorAll('.cell') ?? [])
    expect(cells[0]?.getAttribute('tabindex')).toBe('0')
  })
})

describe('面板 · 拖拽与粘贴上传', () => {
  const withFile = (event: Event, key: 'dataTransfer' | 'clipboardData', files: File[]): Event => {
    Object.defineProperty(event, key, { value: { files, types: ['Files'], dropEffect: 'none' }, configurable: true })
    return event
  }

  // ⚠️ 一律从**面板内部**派发（真拖拽的 target 是内部节点，不是宿主）：
  //    这样顺带证明监听挂在 shadow root 上、不依赖事件的 `composed` 语义。
  const inner = (el: HTMLElement): Element => {
    const node = el.shadowRoot?.querySelector('.topbar')
    if (!node) throw new Error('面板内部节点还没渲染出来')
    return node
  }

  it('把文件拖到面板上 ⇒ 上传（不是等用户去点按钮）', async () => {
    const backend = createFakeBackend({ uploaded: makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2U001', filename: 'drop.png' }) })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowUpload: true })

    const file = new File([new Uint8Array([0x89, 0x50])], 'drop.png', { type: 'image/png' })
    const drop = withFile(new Event('drop', { bubbles: true }), 'dataTransfer', [file])
    inner(el).dispatchEvent(drop)

    await vi.waitFor(() => expect(backend.calls.some((c) => c.method === 'POST')).toBe(true), { timeout: 3000 })
  })

  it('粘贴带文件的剪贴板 ⇒ 上传', async () => {
    const backend = createFakeBackend({ uploaded: makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2U002', filename: 'paste.png' }) })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowUpload: true })

    const file = new File([new Uint8Array([0x89, 0x50])], 'paste.png', { type: 'image/png' })
    const paste = withFile(new Event('paste', { bubbles: true }), 'clipboardData', [file])
    inner(el).dispatchEvent(paste)

    await vi.waitFor(() => expect(backend.calls.some((c) => c.method === 'POST')).toBe(true), { timeout: 3000 })
  })

  it('拖拽悬停铺一层提示，**只有真离开面板**才收起（内部换格不收起）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch, allowUpload: true })
    expect(el.shadowRoot?.querySelector('.dropzone')).toBeNull()

    inner(el).dispatchEvent(withFile(new Event('dragover', { bubbles: true }), 'dataTransfer', []))
    await settle(el)
    expect(el.shadowRoot?.querySelector('.dropzone')).not.toBeNull()

    // 面板内部从一格拖到另一格 ⇒ 不算离开（`relatedTarget` 还落在面板里）
    // ⚠️ 这条只能证明「有内部判定」，不能证明跨 shadow 边界的那个分支：
    //    happy-dom 的 `contains()` 是 shadow 包含式的（合规实现不是），
    //    真正的边界行为靠 `.scratch` 里的真浏览器脚本验。
    const cells = el.shadowRoot?.querySelectorAll('.cell') ?? []
    const internal = new Event('dragleave', { bubbles: true })
    Object.defineProperty(internal, 'relatedTarget', { value: cells[1] ?? el, configurable: true })
    inner(el).dispatchEvent(internal)
    await settle(el)
    expect(el.shadowRoot?.querySelector('.dropzone')).not.toBeNull()

    // 真的离开（relatedTarget 为空 / 面板之外）⇒ 收起
    inner(el).dispatchEvent(new Event('dragleave', { bubbles: true }))
    await settle(el)
    expect(el.shadowRoot?.querySelector('.dropzone')).toBeNull()
  })

  it('没开 allowUpload 时，拖拽与粘贴都不接管（宿主想自己处理）', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const file = new File([new Uint8Array([1])], 'x.png', { type: 'image/png' })
    const drop = withFile(new Event('drop', { bubbles: true }), 'dataTransfer', [file])
    inner(el).dispatchEvent(drop)
    await settle(el)

    expect(backend.calls.some((c) => c.method === 'POST')).toBe(false)
  })
})

describe('面板 · i18n 插槽', () => {
  it('`locale="en"` 用内置英文包', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch, locale: 'en' })
    const text = el.shadowRoot?.textContent ?? ''
    expect(text).toContain('Images')
    expect(text).toContain('in total')
    expect(text).not.toContain('共')
  })

  it('`messages` 做**部分覆盖**（只写要改的那几条）', async () => {
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: createFakeBackend().fetch,
      // ⚠️ 上传入口的文案只在 allowUpload 时才渲染。
      allowUpload: true,
      messages: { upload: '传图', empty: '空空如也', tabs: { image: '照片' } },
    })
    const text = el.shadowRoot?.textContent ?? ''
    expect(text).toContain('传图')
    expect(text).toContain('照片')
    // 没覆盖的仍走内置中文包
    expect(text).toContain('全部')
  })

  it('错误文案也走同一张表（覆盖 `errors` 只影响那一个码）', async () => {
    const backend = createFakeBackend({ failWith: { status: 401, code: 'unauthenticated' } })
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: backend.fetch,
      messages: { errors: { unauthenticated: '请重新登录（自定义）' } },
    })
    expect(el.shadowRoot?.querySelector('.error')?.textContent).toContain('请重新登录（自定义）')
  })

  it('英文包下的错误文案也是英文（不是把中文塞给英文宿主）', async () => {
    const backend = createFakeBackend({ failWith: { status: 403, code: 'forbidden' } })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, locale: 'en' })
    const text = el.shadowRoot?.querySelector('.error')?.textContent ?? ''
    expect(text).toContain('access')
    expect(text).not.toContain('权限')
  })
})
describe('面板 · 五类资产与主题（v0.4.0）', () => {
  const video = makeAsset({
    id: '01J8ZQ3K7YB2M4N6P8R0T2V4Y1',
    url: '/media/2026/11/01J8ZQ3K7YB2M4N6P8R0T2V4Y1.mp4',
    filename: 'clip.mp4',
    mime: 'video/mp4',
    kind: 'video',
    width: null,
    height: null,
    sha256: null,
    alt: null,
  })
  const audio = makeAsset({
    id: '01J8ZQ3K7YB2M4N6P8R0T2V4Y2',
    url: '/media/2026/11/01J8ZQ3K7YB2M4N6P8R0T2V4Y2.mp3',
    filename: 'voice.mp3',
    mime: 'audio/mpeg',
    kind: 'audio',
    width: null,
    height: null,
    sha256: null,
    alt: null,
  })
  const doc = makeAsset({
    id: '01J8ZQ3K7YB2M4N6P8R0T2V4Y3',
    url: '/media/2026/11/01J8ZQ3K7YB2M4N6P8R0T2V4Y3.pdf',
    filename: '手册.pdf',
    mime: 'application/pdf',
    kind: 'document',
    width: null,
    height: null,
    sha256: null,
    alt: null,
  })

  it('kind 多值原样发给服务端（视频/音频是同一个入口）', async () => {
    const backend = createFakeBackend({ assets: [makeAsset({ id: 'v1', kind: 'video', mime: 'video/mp4', filename: 'clip.mp4', width: null, height: null }), makeAsset({ id: 'a1', kind: 'audio', mime: 'audio/mpeg', filename: 'voice.mp3', width: null, height: null })] })
    await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, kind: 'video,audio' })

    const url = backend.calls[0]?.url ?? ''
    // 多值必须原样带上，不能只发第一个 —— 否则「插入视频/音频」少一半内容。
    expect(decodeURIComponent(url)).toContain('kind=video,audio')
  })

  it('视频/音频卡片用类型图标，不是裂掉的 <img>', async () => {
    const backend = createFakeBackend({ assets: [video, audio, doc] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, kind: 'video,audio' })

    const cells = el.shadowRoot?.querySelectorAll('.cell') ?? []
    expect(cells.length).toBe(2)
    // 一张 <img> 都不该有（视频没有派生图，塞 img 只会裂）
    expect(el.shadowRoot?.querySelectorAll('.thumb img').length).toBe(0)
    expect(el.shadowRoot?.querySelectorAll('.placeholder svg').length).toBe(2)
    const text = el.shadowRoot?.textContent ?? ''
    expect(text).toContain('视频')
    expect(text).toContain('音频')
  })

  it('预览视频用原生播放器，不是 <img>', async () => {
    const backend = createFakeBackend({ assets: [makeAsset({ id: 'v1', kind: 'video', mime: 'video/mp4', filename: 'clip.mp4', width: null, height: null })] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, kind: 'video' })

    el.shadowRoot?.querySelector<HTMLElement>('.zoom')?.click()
    await el.updateComplete

    const player = el.shadowRoot?.querySelector('video')
    expect(player).toBeTruthy()
    expect(player?.getAttribute('controls')).not.toBeNull()
    // 只取元数据：别为了预览把 50 MiB 视频整段拖下来
    expect(player?.getAttribute('preload')).toBe('metadata')
    expect(el.shadowRoot?.querySelector('.preview img')).toBeNull()
  })

  it('预览音频用原生播放器', async () => {
    const backend = createFakeBackend({ assets: [audio] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, kind: 'audio' })

    el.shadowRoot?.querySelector<HTMLElement>('.zoom')?.click()
    await el.updateComplete

    expect(el.shadowRoot?.querySelector('audio')).toBeTruthy()
  })

  it('预览文档不猜内嵌方式，给可点链接', async () => {
    const backend = createFakeBackend({ assets: [doc] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, kind: 'document' })

    el.shadowRoot?.querySelector<HTMLElement>('.zoom')?.click()
    await el.updateComplete

    const link = el.shadowRoot?.querySelector('.preview__doc a')
    expect(link?.getAttribute('href')).toContain('/media/')
    expect(el.shadowRoot?.querySelector('.preview img')).toBeNull()
  })

  it('theme 反映到 attribute（CSS 靠 :host([theme=…]) 选，不 reflect 就不生效）', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, theme: 'dark' })

    expect(el.getAttribute('theme')).toBe('dark')
    // 默认值是 auto（跟随系统）
    const plain = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })
    expect(plain.getAttribute('theme')).toBe('auto')
  })

  it('上传 accept 跟着 kind 走（图片入口不让选视频）', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, kind: 'image', allowUpload: true })

    await openUploadMenu(el)
    const accept = uploadInputs(el)[0]?.getAttribute('accept') ?? ''
    expect(accept).toContain('image/png')
    expect(accept).not.toContain('video/')
  })

  it('多值 kind 的 accept 是两类格式的并集', async () => {
    const backend = createFakeBackend()
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, kind: 'video,audio', allowUpload: true })

    await openUploadMenu(el)
    const accept = uploadInputs(el)[0]?.getAttribute('accept') ?? ''
    expect(accept).toContain('video/mp4')
    expect(accept).toContain('audio/mpeg')
    expect(accept).not.toContain('image/png')
  })
})

  it('锁定成单一类型时**整栏隐藏**（没有可切换的东西，省出宽度）', async () => {
    const backend = createFakeBackend({ assets: [makeAsset({ id: 'v1', kind: 'video', mime: 'video/mp4', filename: 'clip.mp4', width: null, height: null }), makeAsset({ id: 'a1', kind: 'audio', mime: 'audio/mpeg', filename: 'voice.mp3', width: null, height: null })] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, kind: 'image' })

    // 0 个分类（连「全部」都没有）—— 否则用户点「全部」就能把 mp4 填进 <img>
    expect(el.shadowRoot?.querySelectorAll('.nav-item').length).toBe(0)
    expect(el.shadowRoot?.querySelector('.sidebar')).toBeNull()
    // 搜索框与计数仍在（锁的是类型，不是整个工具栏）
    expect(el.shadowRoot?.querySelector('input.search')).toBeTruthy()
  })

  it('kind 为空时侧栏列全部 / 图片 / 视频 / 音频 / 文档', async () => {
    const backend = createFakeBackend({ assets: [makeAsset({ id: 'v1', kind: 'video', mime: 'video/mp4', filename: 'clip.mp4', width: null, height: null })] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    expect(el.shadowRoot?.querySelectorAll('.nav-item').length).toBe(5)
    expect(el.shadowRoot?.querySelector('.nav-item[aria-current="page"]')?.textContent).toContain('全部')
  })

  it('多值 kind 只列允许的分类（媒体入口能切视频/音频，切不到图片）', async () => {
    const backend = createFakeBackend({ assets: [makeAsset({ id: 'v1', kind: 'video', mime: 'video/mp4', filename: 'clip.mp4', width: null, height: null }), makeAsset({ id: 'a1', kind: 'audio', mime: 'audio/mpeg', filename: 'voice.mp3', width: null, height: null })] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, kind: 'video,audio' })

    const labels = Array.from(el.shadowRoot?.querySelectorAll('.nav-item') ?? []).map((item) =>
      item.textContent?.trim(),
    )
    expect(labels).toEqual(['全部', '视频', '音频'])
  })

describe('面板 · 用户切类 ≠ 宿主锁定（0.4.2 回归）', () => {
  const mixed = () => [
    makeAsset({ id: 'p1', kind: 'image', mime: 'image/png', filename: 'photo.png' }),
    makeAsset({ id: 'v1', kind: 'video', mime: 'video/mp4', filename: 'clip.mp4', width: null, height: null }),
    makeAsset({ id: 'a1', kind: 'audio', mime: 'audio/mpeg', filename: 'voice.mp3', width: null, height: null }),
  ]

  /** 按可见文案点一个切类 tab（文案来自内置中文包）。 */
  async function clickTab(el: WeaveAssetPickerElement, label: string): Promise<void> {
    const target = Array.from(el.shadowRoot?.querySelectorAll<HTMLButtonElement>('.nav-item') ?? []).find(
      (button) => button.textContent?.trim() === label,
    )
    expect(target, `没找到「${label}」按钮`).toBeTruthy()
    target?.click()
    await settle(el)
  }

  /** 侧栏各分类的高亮状态（`aria-current="page"` ⇔ 当前项）。 */
  const tabStates = (el: WeaveAssetPickerElement): string[] =>
    Array.from(el.shadowRoot?.querySelectorAll<HTMLButtonElement>('.nav-item') ?? []).map((button) =>
      button.getAttribute('aria-current') === 'page' ? 'true' : 'false',
    )

  /*
   * 缺陷现场（0.4.1）：`setKind()` 把用户点的 tab 直接写进 `kind` 属性，而「是否锁定」
   * 的判据正是 `kind` 非空 ⇒ 点第一下筛选就把整排 tab 锁没了，用户看到的是
   * 「筛选条件消失、只剩某一类的素材」（真机截图 bug）。
   * 契约：不传 kind 的入口（如「插入链接」）必须一直显示五个 tab，选中项高亮。
   */
  it('点「视频」后五个 tab 全在，且只有「视频」高亮', async () => {
    const backend = createFakeBackend({ assets: mixed() })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    await clickTab(el, '视频')

    expect(el.shadowRoot?.querySelectorAll('.nav-item').length).toBe(5)
    expect(tabStates(el)).toEqual(['false', 'false', 'true', 'false', 'false'])
  })

  it('点「视频」真的按 kind=video 去查（不是只换个高亮）', async () => {
    const backend = createFakeBackend({ assets: mixed() })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    await clickTab(el, '视频')

    const last = backend.calls[backend.calls.length - 1]
    expect(new URL(String(last?.url), 'http://fake.local').searchParams.get('kind')).toBe('video')
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)
  })

  it('点「视频」再点「全部」⇒ 回到不限，tab 仍是五个', async () => {
    const backend = createFakeBackend({ assets: mixed() })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    await clickTab(el, '视频')
    await clickTab(el, '全部')

    expect(tabStates(el)).toEqual(['true', 'false', 'false', 'false', 'false'])
    // 不限 ⇒ 三类都在（假后端按 kind 过滤，没要素材才算过）
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(3)
  })

  it('用户切过类之后，宿主设 kind 仍然能锁定；清空 kind 后 tab 回来', async () => {
    const backend = createFakeBackend({ assets: mixed() })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    await clickTab(el, '音频')
    el.kind = 'image'
    await settle(el)
    expect(el.shadowRoot?.querySelectorAll('.nav-item').length).toBe(0)

    el.kind = ''
    await settle(el)
    expect(el.shadowRoot?.querySelectorAll('.nav-item').length).toBe(5)
  })

  it('模态每次打开都从「全部」开始（上一轮的筛选不残留）', async () => {
    const backend = createFakeBackend({ assets: mixed() })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    await clickTab(el, '视频')
    // 模拟宿主入口（插入链接）打开面板
    const pending = el.pickAsset()
    await settle(el)
    expect(tabStates(el)).toEqual(['true', 'false', 'false', 'false', 'false'])

    // 收尾：取消这次模态，别让 Promise 悬挂
    ;(el.shadowRoot?.querySelector('.modal__close') as HTMLButtonElement | null)?.click()
    await expect(pending).resolves.toBeNull()
  })
})

describe('面板 · 素材文件夹（R13 / R14 / R16）', () => {
  it('文件夹块先于资产渲染，点进去会带 `folder=` 并显示面包屑', async () => {
    const backend = createFakeBackend({
      folders: ['photos', 'photos/2024', 'archive'],
      assets: [
        makeAsset({ id: 'root1', filename: 'root.png', folder: '' }),
        makeAsset({ id: 'p1', filename: 'in-photos.png', folder: 'photos' }),
      ],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    // 根层：两个文件夹块 + 根下的那张图
    expect(el.shadowRoot?.querySelectorAll('.folder__open').length).toBe(2)
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)

    // 进 photos（直接子级按 path 升序 ⇒ 第一个是 archive，不能盲点）
    const photosTile = Array.from(
      el.shadowRoot?.querySelectorAll<HTMLButtonElement>('.folder__open') ?? [],
    ).find((tile) => tile.textContent?.includes('photos'))
    photosTile?.click()
    await settle(el)

    expect(paramOf(lastAssetCall(backend.calls), 'folder')).toBe('photos')
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)
    expect(el.shadowRoot?.querySelector('.crumbs')?.textContent).toContain('photos')
    // photos 下还有一个子文件夹 2024
    expect(el.shadowRoot?.querySelectorAll('.folder__open').length).toBe(1)
  })

  it('面包屑能回到根（`folder=` 空串，不是「不限」）', async () => {
    const backend = createFakeBackend({ folders: ['photos'] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    ;(el.shadowRoot?.querySelector('.folder__open') as HTMLButtonElement).click()
    await settle(el)
    expect(paramOf(lastAssetCall(backend.calls), 'folder')).toBe('photos')

    ;(el.shadowRoot?.querySelector('.crumbs .crumb') as HTMLButtonElement).click()
    await settle(el)
    // ⚠️ 必须是空串（根），不能是 null（不限）—— 否则根会显示「全部文件夹」的资产。
    expect(paramOf(lastAssetCall(backend.calls), 'folder')).toBe('')
  })

  it('空文件夹给的是「这个文件夹是空的」，不是「还没有素材」', async () => {
    const backend = createFakeBackend({ folders: ['empty'], assets: [] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    ;(el.shadowRoot?.querySelector('.folder__open') as HTMLButtonElement).click()
    await settle(el)

    expect(el.shadowRoot?.querySelector('.empty')?.textContent).toContain('这个文件夹是空的')
  })

  it('搜索是**全局**的：搜索态不传 `folder`，并隐藏文件夹块', async () => {
    vi.useFakeTimers()
    const backend = createFakeBackend({
      /*
       * ⚠️ 当前目录**必须有子文件夹**：否则「搜索态不发 folders」在实现删掉那条
       *    早退分支时也照样绿 —— 请求发出去了，但响应回来是空列表。
       */
      folders: ['photos', 'photos/sub'],
      assets: [makeAsset({ filename: 'alpha.png', folder: 'photos' })],
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    ;(el.shadowRoot?.querySelector('.folder__open') as HTMLButtonElement).click()
    await settle(el)

    const input = el.shadowRoot?.querySelector('.search') as HTMLInputElement
    input.value = 'alpha'
    input.dispatchEvent(new Event('input'))
    await vi.advanceTimersByTimeAsync(300)
    vi.useRealTimers()
    await settle(el)

    const call = lastAssetCall(backend.calls)
    expect(paramOf(call, 'q')).toBe('alpha')
    expect(new URL(String(call?.url), 'http://fake.local').searchParams.has('folder')).toBe(false)
    expect(el.shadowRoot?.querySelectorAll('.folder__open').length).toBe(0)
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(1)
    // 搜索态连 `GET /folders` 都不该再打：进入 photos 那一次之后没有第三次。
    const folderLists = backend.calls.filter(
      (item) => item.method === 'GET' && item.url.includes('/folders'),
    )
    expect(folderLists.length).toBe(2)
  })

  it('新建文件夹：路径拼在**当前目录**下（不是永远建在根）', async () => {
    const backend = createFakeBackend({ folders: ['photos'] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowManage: true })

    ;(el.shadowRoot?.querySelector('.folder__open') as HTMLButtonElement).click()
    await settle(el)

    const newFolder = Array.from(el.shadowRoot?.querySelectorAll<HTMLButtonElement>('.topbar .btn') ?? []).find(
      (button) => button.textContent?.includes('新建文件夹'),
    )
    newFolder?.click()
    await el.updateComplete

    const input = el.shadowRoot?.querySelector('.dialog--create input') as HTMLInputElement
    input.value = '2024'
    ;(el.shadowRoot?.querySelector('.dialog--create .btn--primary') as HTMLButtonElement).click()
    await settle(el)
    await settle(el)

    const post = backend.calls.find((call) => call.method === 'POST' && call.url.includes('/folders'))
    expect(JSON.parse(String(post?.body))).toEqual({ path: 'photos/2024' })
  })

  it('删除非空文件夹 ⇒ 把 `folder_not_empty` 翻译成人话（留在对话框里）', async () => {
    const backend = createFakeBackend({
      folders: ['busy'],
      assets: [makeAsset({ folder: 'busy' })],
      folderDeleteFailWith: { status: 409, code: 'folder_not_empty' },
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowManage: true })

    ;(el.shadowRoot?.querySelector('.folder__del') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.dialog--remove-folder .btn--danger') as HTMLButtonElement).click()
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('.dialog__error')).not.toBeNull(), {
      timeout: 3000,
    })

    expect(el.shadowRoot?.querySelector('.dialog__error')?.textContent).toContain('不能删除')
  })

  it('侧栏可收起（`data-collapsed` 驱动宽度）', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend().fetch })

    expect(el.shadowRoot?.querySelector('.layout')?.getAttribute('data-collapsed')).toBe('false')
    ;(el.shadowRoot?.querySelector('.sidebar__toggle') as HTMLButtonElement).click()
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.layout')?.getAttribute('data-collapsed')).toBe('true')
  })
})

describe('面板 · 并发导航（在途请求不许盖掉新意图，F-01）', () => {
  /**
   * 本组用例都靠延迟表制造「请求还在飞」的窗口。
   *
   * ⚠️ 没有它，假后端的响应在同一微任务里就回来了，`await settle()` 天然串行 ⇒
   *    116 条既有用例（含导航类）全都抓不到这个竞态。
   *
   * ⚠️ 而且必须是 `listDelayPlan`（后发的**更短**），不能用统一延迟：统一延迟下
   *    「先发的先回」，删掉过期响应判断仍全绿 —— 真正危险的是「旧响应**后**到」。
   */
  it('在途时切文件夹：新请求必须发出去，旧响应不得覆盖新目录', async () => {
    const backend = createFakeBackend({
      folders: ['a', 'b'],
      assets: [
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2AA01', filename: 'a.png', folder: 'a' }),
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2BB01', filename: 'b.png', folder: 'b' }),
      ],
      // 首次（根）立即回；folder=a 慢 80ms；folder=b 只等 5ms ⇒ a 后到。
      listDelayPlan: { assets: [0, 80, 5] },
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const folderTile = (name: string) =>
      Array.from(el.shadowRoot?.querySelectorAll<HTMLButtonElement>('.folder__open') ?? []).find(
        (node) => node.querySelector('.folder__name')?.textContent === name,
      ) as HTMLButtonElement

    // ⚠️ 两次点击之间**不 await**：第一次导航的请求还在飞，第二次必须自己发请求。
    folderTile('a').click()
    folderTile('b').click()
    // 等到慢的那条（folder=a）也落地 —— 否则断言跑在它到达之前，证明不了它被丢弃。
    await settleAfter(el, 120)

    const folders = assetCalls(backend.calls).map((call) => paramOf(call, 'folder'))
    expect(folders).toContain('a')
    // 旧实现：`pending` 被复用 ⇒ 连一条 `folder=b` 都没发出去，网格停在 a.png。
    expect(folders.at(-1)).toBe('b')
    expect(el.shadowRoot?.querySelector('.crumbs')?.textContent).toContain('b')
    expect(el.shadowRoot?.textContent).toContain('b.png')
    // 旧响应（folder=a）后到 ⇒ 没有代际号判断的话这里会是 a.png。
    expect(el.shadowRoot?.textContent).not.toContain('a.png')
  })

  it('在途时再翻一页：最后一页必须自己发请求，旧页响应不得覆盖', async () => {
    const backend = createFakeBackend({
      assets: [
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2P001', filename: 'first.png' }),
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2P002', filename: 'second.png' }),
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2P003', filename: 'third.png' }),
      ],
      // 第 1 页（offset=1）慢 80ms、第 2 页（offset=2）只等 5ms ⇒ 第 1 页后到。
      listDelayPlan: { assets: [0, 80, 5] },
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, limit: 1 })

    // 分页组里按钮顺序是「首页 / 上一页 / 下一页 / 末页」（中间夹着跳页输入框）。
    const nextPage = () =>
      el.shadowRoot?.querySelectorAll<HTMLButtonElement>('.pager__group .btn--icon')[2] as HTMLButtonElement

    nextPage().click()
    await el.updateComplete // 只等渲染刷完，**不等数据**（请求还在飞）
    nextPage().click()
    // 等到慢的那一页（offset=1）也落地。
    await settleAfter(el, 120)

    const offsets = assetCalls(backend.calls).map((call) => paramOf(call, 'offset'))
    expect(offsets).toContain('1')
    expect(offsets.at(-1)).toBe('2')
    expect(el.shadowRoot?.textContent).toContain('third.png')
    // 第 1 页的响应后到 ⇒ 没有代际号判断的话这里会是 second.png。
    expect(el.shadowRoot?.textContent).not.toContain('second.png')
  })

  it('在途时切文件夹：文件夹块也只认最新那一代（旧 folders 响应不得覆盖）', async () => {
    const backend = createFakeBackend({
      folders: ['a', 'a/a1', 'b', 'b/b1'],
      assets: [],
      // 第 1 次（parent=a）慢 80ms、第 2 次（parent=b）只等 5ms ⇒ 旧的后到。
      listDelayPlan: { folders: [0, 80, 5] },
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const folderTile = (name: string) =>
      Array.from(el.shadowRoot?.querySelectorAll<HTMLButtonElement>('.folder__open') ?? []).find(
        (node) => node.querySelector('.folder__name')?.textContent === name,
      ) as HTMLButtonElement

    folderTile('a').click()
    folderTile('b').click()
    await settleAfter(el, 120)

    const names = Array.from(el.shadowRoot?.querySelectorAll('.folder__name') ?? []).map(
      (node) => node.textContent,
    )
    // 旧响应（parent=a ⇒ a1）后到 ⇒ 没有 foldersSeq 判断的话这里会是 ['a1']。
    expect(names).toEqual(['b1'])
  })

  it('旧请求先完成，不得抹掉新一轮的加载态（loading 属于最新那一代）', async () => {
    const backend = createFakeBackend({
      folders: ['a', 'b'],
      assets: [
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2LA01', filename: 'a.png', folder: 'a' }),
        makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2LB01', filename: 'b.png', folder: 'b' }),
      ],
      // a 只等 5ms、b 等 200ms：**旧的先完成**，新的还在飞。
      listDelayPlan: { assets: [0, 5, 200] },
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    const folderTile = (name: string) =>
      Array.from(el.shadowRoot?.querySelectorAll<HTMLButtonElement>('.folder__open') ?? []).find(
        (node) => node.querySelector('.folder__name')?.textContent === name,
      ) as HTMLButtonElement

    folderTile('a').click()
    folderTile('b').click()
    // 落在「a 已完成（5ms）、b 还没回（200ms）」的窗口里。
    await new Promise<void>((resolve) => setTimeout(resolve, 40))
    await el.updateComplete

    // 旧请求的 `.finally` 若无条件清，这里会掉成「0 个」（数据没到、加载态却消失）。
    expect(el.shadowRoot?.querySelector('.status')?.textContent).toContain('加载中')

    await settleAfter(el, 250)
    expect(el.shadowRoot?.textContent).toContain('b.png')
  })

  it('手动 reload 时，同参数的在途请求必须作废重发（上传 / 删除后的刷新）', async () => {
    const backend = createFakeBackend({
      folders: ['a'],
      assets: [makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2R001', filename: 'a.png', folder: 'a' })],
      listDelayMs: 30,
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })

    ;(el.shadowRoot?.querySelector('.folder__open') as HTMLButtonElement).click()
    // ⚠️ 不 await：这次导航还在飞。reload 的语义是「要最新的」⇒ 必须另发一条，
    //    否则上传 / 改名 / 删除之后看到的是变更前的列表。
    void el.reload()
    await settle(el)

    const folderCalls = assetCalls(backend.calls).filter((call) => paramOf(call, 'folder') === 'a')
    expect(folderCalls.length).toBe(2)
    expect(paramOf(lastAssetCall(backend.calls), 'folder')).toBe('a')
  })

  it('元素从文档摘掉 ⇒ 在途请求作废，迟到响应不写回 state', async () => {
    const backend = createFakeBackend({
      folders: ['a'],
      assets: [makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2DT01', filename: 'a.png', folder: 'a' })],
      // 点进 a 的那一次慢到 80ms —— 元素在它回来之前就被摘掉。
      listDelayPlan: { assets: [0, 80] },
    })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch })
    expect(internals(el).items).toEqual([])

    ;(el.shadowRoot?.querySelector('.folder__open') as HTMLButtonElement).click()
    el.remove()
    await new Promise<void>((resolve) => setTimeout(resolve, 150))

    // 宿主可能复用同一个元素实例再挂回去 ⇒ 迟到响应一旦写回，重挂就会看到旧目录。
    expect(internals(el).items).toEqual([])
  })
})

describe('面板 · 管理动作（allow-manage + canDelete，ADR-0006）', () => {
  const one = () => makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2MG01', filename: 'target.png' })

  it('没开 allow-manage ⇒ 只有选择/查看/下载，没有改名/移动/删除', async () => {
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: createFakeBackend({ assets: [one()] }).fetch })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete

    expect(el.shadowRoot?.querySelector('button[aria-label="改名"]')).toBeNull()
    expect(el.shadowRoot?.querySelector('button[aria-label="移动"]')).toBeNull()
    expect(el.shadowRoot?.querySelector('button[aria-label="删除"]')).toBeNull()
  })

  it('开了 allow-manage 但**没给 canDelete** ⇒ 仍然不渲染删除按钮（D8）', async () => {
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: createFakeBackend({ assets: [one()] }).fetch,
      allowManage: true,
    })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete

    expect(el.shadowRoot?.querySelector('button[aria-label="改名"]')).not.toBeNull()
    expect(el.shadowRoot?.querySelector('button[aria-label="移动"]')).not.toBeNull()
    expect(el.shadowRoot?.querySelector('button[aria-label="删除"]')).toBeNull()
  })

  it('canDelete 返回 false ⇒ 不弹确认框，只给一句提示', async () => {
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: createFakeBackend({ assets: [one()] }).fetch,
      allowManage: true,
      canDelete: () => false,
    })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('button[aria-label="删除"]') as HTMLButtonElement).click()
    await settle(el)

    expect(el.shadowRoot?.querySelector('.dialog--delete')).toBeNull()
    expect(el.shadowRoot?.querySelector('.notice')?.textContent).toContain('不能在这里删除')
  })

  it('canDelete 放行 ⇒ 确认后真的 DELETE，并从列表里消失', async () => {
    const backend = createFakeBackend({ assets: [one()] })
    const el = await mount({
      baseUrl: '/api/v1',
      fetchImpl: backend.fetch,
      allowManage: true,
      canDelete: () => true,
    })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('button[aria-label="删除"]') as HTMLButtonElement).click()
    // ⚠️ `askDelete` 是异步的（要 `await canDelete(asset)`）⇒ 等确认框真的出现再点。
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('.dialog--delete')).not.toBeNull(), {
      timeout: 3000,
    })
    ;(el.shadowRoot?.querySelector('.dialog--delete .btn--danger') as HTMLButtonElement).click()

    await vi.waitFor(() => expect(backend.assets.length).toBe(0), { timeout: 3000 })
    await vi.waitFor(() => expect(el.shadowRoot?.querySelectorAll('.cell').length).toBe(0), {
      timeout: 3000,
    })
    expect(backend.calls.some((call) => call.method === 'DELETE' && call.url.includes('/assets/'))).toBe(true)
  })

  it('点遮罩**不**关对话框（改名填一半点偏了不该整层消失）', async () => {
    const backend = createFakeBackend({ assets: [one()] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowManage: true })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('button[aria-label="改名"]') as HTMLButtonElement).click()
    await el.updateComplete

    const overlay = el.shadowRoot?.querySelector('.overlay') as HTMLElement
    overlay.click()
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.dialog--rename')).not.toBeNull()
    // 没发 PATCH（点遮罩既没关闭、也没当成提交）
    expect(backend.calls.some((call) => call.method === 'PATCH')).toBe(false)

    ;(el.shadowRoot?.querySelector('.dialog--rename .btn:not(.btn--primary)') as HTMLButtonElement).click()
    await el.updateComplete
    expect(el.shadowRoot?.querySelector('.dialog--rename')).toBeNull()
  })

  it('改名 ⇒ PATCH `filename`（不动地址）', async () => {
    const backend = createFakeBackend({ assets: [one()] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowManage: true })
    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('button[aria-label="改名"]') as HTMLButtonElement).click()
    await el.updateComplete

    const input = el.shadowRoot?.querySelector('.dialog--rename input') as HTMLInputElement
    input.value = 'renamed.png'
    ;(el.shadowRoot?.querySelector('.dialog--rename .btn--primary') as HTMLButtonElement).click()
    await settle(el)
    await settle(el)

    const patch = backend.calls.find((call) => call.method === 'PATCH')
    expect(JSON.parse(String(patch?.body))).toEqual({ filename: 'renamed.png' })
    expect(backend.assets[0]?.url).toContain('/media/2026/11/')
  })

  it('移动 ⇒ PATCH `folder`，且 URL 不变（R14 / R2）', async () => {
    const backend = createFakeBackend({ assets: [one()], folders: ['archive'] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowManage: true })
    const originalUrl = backend.assets[0]?.url

    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('button[aria-label="移动"]') as HTMLButtonElement).click()
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('.move__item')).not.toBeNull(), {
      timeout: 3000,
    })

    ;(el.shadowRoot?.querySelector('.move__item') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('.dialog--move .btn--primary') as HTMLButtonElement).click()
    await settle(el)
    await settle(el)

    const patch = backend.calls.find((call) => call.method === 'PATCH')
    expect(JSON.parse(String(patch?.body))).toEqual({ folder: 'archive' })
    expect(backend.assets[0]?.folder).toBe('archive')
    expect(backend.assets[0]?.url).toBe(originalUrl)
  })

  it('移动对话框：文件夹异步回来后焦点落到第一个文件夹项（不是「新建文件夹」输入框）', async () => {
    const backend = createFakeBackend({ assets: [one()], folders: ['archive'] })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowManage: true })

    ;(el.shadowRoot?.querySelector('.cell') as HTMLButtonElement).click()
    await el.updateComplete
    ;(el.shadowRoot?.querySelector('button[aria-label="移动"]') as HTMLButtonElement).click()
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('.move__item')).not.toBeNull(), {
      timeout: 3000,
    })
    await el.updateComplete
    await el.updateComplete

    /*
     * 反例：不挪 ⇒ 焦点留在「新建文件夹」输入框里，而用户来这里是**选去处**。
     * （真机验收抓到的落点不合理；只在焦点还在 `.move__create` 时才挪，
     *   已经开始打字的人不会被抢。）
     */
    const first = el.shadowRoot?.querySelector('.move__item') as HTMLElement
    expect(el.shadowRoot?.activeElement).toBe(first)
  })
})

describe('面板 · 文件夹上传（保留子目录结构）', () => {
  it('按 `webkitRelativePath` 逐段建目录（photos/2024/a.png ⇒ folder=photos/2024）', async () => {
    const backend = createFakeBackend({ uploaded: makeAsset({ filename: 'a.png' }) })
    const el = await mount({ baseUrl: '/api/v1', fetchImpl: backend.fetch, allowUpload: true })
    await openUploadMenu(el)

    const file = new File([new Uint8Array([0x89, 0x50])], 'a.png', { type: 'image/png' })
    Object.defineProperty(file, 'webkitRelativePath', { value: 'photos/2024/a.png', configurable: true })

    const input = uploadInputs(el)[1] as HTMLInputElement
    Object.defineProperty(input, 'files', { value: [file], configurable: true })
    input.dispatchEvent(new Event('change'))

    await vi.waitFor(() => expect(backend.calls.some((call) => call.method === 'POST')).toBe(true), {
      timeout: 3000,
    })
    const post = backend.calls.find((call) => call.method === 'POST')
    expect(((post?.body as FormData).get('folder') as string) ?? '').toBe('photos/2024')
  })
})

