/**
 * `<weave-asset-picker>` —— 素材选择器面板（**自定义元素**）。
 *
 * ## 形态为什么是自定义元素
 *
 * 验收 A3 要求「在 Vue 里能用，**且脱离 Vue 也能用**」⇒ 只有自定义元素
 * 能同时满足：宿主写一个标签就能用，不需要任何框架运行时。
 *
 * ## 三条硬边界
 *
 * - **不持凭据**（N3）：令牌由宿主通过 `getToken` 现取，面板不存。
 * - **不猜部署域名**：只认 `baseUrl`，资产 URL 是相对路径（R12）。
 * - **按 `code` 判断业务含义**（errors.md §3.3），不按 HTTP 状态码。
 *
 * ## 两种用法
 *
 * 内联（页面里常驻一块）：
 *
 * ```html
 * <weave-asset-picker base-url="/api/v1"></weave-asset-picker>
 * ```
 *
 * 模态（宿主点「从素材库选」时临时打开）：
 *
 * ```ts
 * const picked = await picker.pickAsset()   // 取消 ⇒ null
 * ```
 *
 * ⚠️ `pickAsset()` 的返回值与 weave-editor 的 `AssetPickerHandler` **刻意同形**
 * ⇒ 宿主一行就能转过去：`pickAsset: () => picker.pickAsset()`。
 */
import { LitElement, css, html, nothing } from 'lit'
import type { PropertyValues, TemplateResult } from 'lit'
import { AssetApi, type FetchLike } from './api.ts'
import type { Asset, AssetKind, PickedAsset } from './types.ts'

/** 面板选中资产时派发的事件名。 */
export const PICK_EVENT = 'pick'
/** 面板遇到契约错误时派发的事件名。 */
export const ERROR_EVENT = 'error'

/** 每页条数（openapi：默认 50，上限 200）。 */
const DEFAULT_LIMIT = 24

/** 搜索输入的防抖（毫秒）。 */
const SEARCH_DEBOUNCE = 300

/**
 * 错误码 → 面板该做什么（`spec/errors.md` §4）。
 *
 * ⚠️ 这是**面板自己的文案**，不是把服务端的 `message` 原样弹出来 ——
 * 契约要求面板按自己的 i18n 决定显示什么，`message` 只在**不认识的码**上兜底。
 * ⚠️ v1 只出中文（票 08）：所有码→文案的映射**集中在这一点**，将来加 i18n 只改这里。
 */
const ERROR_COPY: Record<string, string> = {
  unauthenticated: '登录已失效，请重新登录后重试',
  forbidden: '没有该目录的权限',
  unsupported_type: '该文件类型不受支持（支持 JPEG / PNG / GIF / WebP / PDF / Office 文档）',
  svg_not_allowed: '不接受 SVG 文件',
  too_large: '文件超过体积上限',
  corrupt_image: '文件内容不是有效图片',
  storage_error: '服务端存储出错，可以重试',
  derivative_failed: '原图已入库，但缩略图生成失败',
  not_found: '资产不存在或已被删除',
  invalid_request: '请求参数不合法',
}

/** 把错误码翻成一句给用户看的话（认识的码用面板文案，不认识的回落服务端 `message`）。 */
function describeFailure(code: string, fallback: string, detail?: Record<string, unknown>): string {
  // `too_large` 用契约给的 `detail.max_bytes`（errors.md §4 明确要求用它）。
  if (code === 'too_large' && typeof detail?.max_bytes === 'number') {
    const bytes = detail.max_bytes as number
    const mb = bytes / (1024 * 1024)
    return `文件超过体积上限（${mb.toFixed(mb >= 1 ? 0 : 1)} MB）`
  }
  return ERROR_COPY[code] ?? fallback
}

/** 取缩略图地址：优先 320 档派生图，没有就用原图。 */
function thumbnailOf(asset: Asset): string {
  const small = asset.derivatives?.find((d) => d.width === 320)
  return small?.url ?? asset.url
}

/** 一张资产卡片上的图片描述（alt 优先，其次展示名 —— 不写空 alt）。 */
function altOf(asset: Asset): string {
  return asset.alt || asset.filename
}
export class WeaveAssetPickerElement extends LitElement {
  static override properties = {
    /** API 基址，例如 `/api/v1`。 */
    baseUrl: { type: String, attribute: 'base-url' },
    /** 只显示某一类资产；空 = 不限。 */
    kind: { type: String },
    /** 目录前缀过滤（如 `2026/11`）。 */
    prefix: { type: String },
    /** 每页条数。 */
    limit: { type: Number },
    /** 是否显示「上传」入口（宿主给了写权限才开）。 */
    allowUpload: { type: Boolean, attribute: 'allow-upload' },
    /** 取令牌的回调（⚠️ 面板不存令牌，每次现取）。 */
    getToken: { attribute: false },
    /** 传输实现（测试注入假后端用；默认全局 fetch）。 */
    fetchImpl: { attribute: false },

    // ── 内部状态：用 lit 的 `state` 声明 ⇒ 赋值即触发渲染 ──
    // ⚠️ 别在这些字段上手写 `requestUpdate()`：那会在 `updated()` 里再调度一次更新，
    //    lit dev 模式会警告「scheduled an update after an update completed」。
    items: { state: true },
    total: { state: true },
    nextCursor: { state: true },
    loading: { state: true },
    uploading: { state: true },
    errorText: { state: true },
    selectedId: { state: true },
    query: { state: true },
    previewAsset: { state: true },
    modalOpen: { state: true },
  }

  declare baseUrl: string
  declare kind: AssetKind | ''
  declare prefix: string
  declare limit: number
  declare allowUpload: boolean
  declare getToken?: () => string | Promise<string>
  declare fetchImpl?: FetchLike

  declare private items: Asset[]
  declare private total: number
  declare private nextCursor: string | null
  declare private loading: boolean
  declare private uploading: boolean
  declare private errorText: string
  declare private selectedId: string
  /** 当前生效的搜索词（输入框防抖后才写进来）。 */
  declare private query: string
  /** 正在预览的大图（null = 没开预览层）。 */
  declare private previewAsset: Asset | null
  /** 模态选择模式是否打开（`pickAsset()` 用）。 */
  declare private modalOpen: boolean

  /**
   * 首次更新是否已经走完。
   *
   * ⚠️ 名字**不能**叫 `firstUpdated` —— 那是 lit 的生命周期方法名，
   * 同名字段会把生命周期顶掉（报 `this.firstUpdated is not a function`）。
   */
  private initialUpdateDone = false

  /** 在途的那一轮加载（没有则 null）。 */
  private pending: Promise<void> | null = null

  /**
   * 排队中的「属性变更 → 重新加载」。
   *
   * ⚠️ 为什么不在 `updated()` 里**同步**调 `reload()`：那会在更新周期内改
   * reactive state，lit dev 模式会警告「scheduled an update after an update completed」。
   * 改成微任务延迟一拍 ⇒ 警告消失，且 `ready` 会把它一起等掉（见下）。
   */
  private queued: Promise<void> | null = null

  /** 搜索防抖的定时器。 */
  private searchTimer: ReturnType<typeof setTimeout> | null = null

  /** 模态选择器的 resolver（选中或取消时结算）。 */
  private resolver: ((value: PickedAsset | null) => void) | null = null

  /** 打开弹层前焦点在哪（关闭时归还）。 */
  private lastFocused: Element | null = null

  constructor() {
    super()
    this.baseUrl = '/api/v1'
    this.kind = ''
    this.prefix = ''
    this.limit = DEFAULT_LIMIT
    this.allowUpload = false
    this.items = []
    this.total = 0
    this.nextCursor = null
    this.loading = false
    this.uploading = false
    this.errorText = ''
    this.selectedId = ''
    this.query = ''
    this.previewAsset = null
    this.modalOpen = false
  }

  /**
   * ⚠️ `delegatesFocus: true` 是必须的 ——
   * shadow DOM 里的自定义交互元素**默认不可聚焦**，`focus()` 也不会转发进去（调研 01 §1.3）。
   *
   * ⚠️ 必须用 `shadowRootOptions` 而不是重写 `createRenderRoot()`：
   * lit 是在 `createRenderRoot()` 里**顺带把 `static styles` 挂上去**的（`adoptStyles`），
   * 自己重写又不调 `super` ⇒ 子元素渲染是好的、但**样式全丢**（真浏览器验收时踩到过，
   * 单测只断言 CSS 文本，抓不到这一类）。
   */
  static override shadowRootOptions: ShadowRootInit = {
    mode: 'open',
    delegatesFocus: true,
  }

  override connectedCallback(): void {
    super.connectedCallback()
    // ⚠️ 这里**不**加载：初始加载放到首次 `updated()` 里。
    //    理由：`<script>` 场景下元素先连上、宿主后注入 `getToken`/`baseUrl`，
    //    在 connectedCallback 里发请求会**必然**少带令牌（真浏览器验收踩到过）。
    //    lit 在 connect 时会调度一次更新，所以首次 updated 一定会来。
  }

  override disconnectedCallback(): void {
    super.disconnectedCallback()
    if (this.searchTimer) clearTimeout(this.searchTimer)
  }

  protected override updated(changed: PropertyValues): void {
    // 首次更新：宿主注入的属性（baseUrl / getToken / fetchImpl …）这时都已就位 ⇒ 该加载了。
    if (!this.initialUpdateDone) {
      this.initialUpdateDone = true
      this.queueReload()
      return
    }
    // 基址 / 筛选 / 前缀 / 条数 / 依赖变了 ⇒ 重新拉第一页。
    if (
      changed.has('baseUrl') ||
      changed.has('kind') ||
      changed.has('prefix') ||
      changed.has('limit') ||
      changed.has('getToken') ||
      changed.has('fetchImpl')
    ) {
      this.queueReload()
    }
  }

  /**
   * 排队一次「重新拉第一页」。
   *
   * ⚠️ 为什么不在 `updated()` 里**同步**调 `reload()`：那会在更新周期内改
   * reactive state，lit dev 模式会警告「scheduled an update after an update completed」。
   * 延后一拍 ⇒ 警告消失，且 `ready` 会把它一起等掉。
   */
  private queueReload(): void {
    this.queued = Promise.resolve()
      .then(() => this.reload())
      .finally(() => {
        this.queued = null
      })
  }

  // ───────────────────────────── 对外 API ─────────────────────────────

  /**
   * **模态**打开面板并等用户选一张。
   *
   * ⚠️ 与 weave-editor 的 `AssetPickerHandler` 同一约定：
   * - 选中 ⇒ resolve `PickedAsset`；
   * - **取消 / Esc ⇒ resolve `null`**（取消不是错误，不 reject）。
   */
  async pickAsset(): Promise<PickedAsset | null> {
    // 重复调用 ⇒ 先结算上一次（避免悬挂的 Promise）。
    this.settlePicker(null)
    this.lastFocused = this.shadowRoot?.activeElement ?? document.activeElement
    this.modalOpen = true
    this.errorText = ''
    await this.reload()
    await this.updateComplete
    this.modalRoot?.focus()
    return new Promise<PickedAsset | null>((resolve) => {
      this.resolver = resolve
    })
  }

  /** 重新拉第一页。 */
  async reload(): Promise<void> {
    this.items = []
    this.nextCursor = null
    this.total = 0
    this.errorText = ''
    await this.fetchPage()
  }

  /**
   * 等当前这一轮加载结束（含「属性变更排队的那一次」）。
   *
   * ⚠️ 宿主和测试都需要它：面板的加载是异步的，而 `updateComplete` 只保证
   * **渲染**刷完了，不保证**数据**回来了 ⇒ 只等 `updateComplete` 会拿到空列表。
   */
  get ready(): Promise<void> {
    const waiting = [this.pending, this.queued].filter((p): p is Promise<void> => p !== null)
    if (!waiting.length) return Promise.resolve()
    // 期间可能又起了新一轮（排队的 reload 触发 pending）⇒ 等干净为止。
    return Promise.all(waiting).then(() => this.ready)
  }

  // ───────────────────────────── 数据 ─────────────────────────────

  /** API 客户端（每次按当前属性现造 —— 属性都可以在运行期变）。 */
  private client(): AssetApi {
    return new AssetApi({
      baseUrl: this.baseUrl,
      getToken: this.getToken,
      fetchImpl: this.fetchImpl,
    })
  }

  /** 拉一页（首页或「加载更多」）。 */
  private fetchPage(): Promise<void> {
    // 已经在拉 ⇒ 同一轮，直接复用（别并发打两次）。
    if (this.pending) return this.pending
    this.loading = true
    const run = this.client()
      .list({
        kind: this.kind || undefined,
        q: this.query || undefined,
        prefix: this.prefix || undefined,
        limit: this.limit,
        cursor: this.nextCursor ?? undefined,
      })
      .then((page) => {
        this.items = [...this.items, ...page.items]
        this.total = page.total
        this.nextCursor = page.next_cursor ?? null
        this.errorText = ''
      })
      .catch((caught: unknown) => {
        this.fail(caught)
      })
      .finally(() => {
        this.loading = false
        this.pending = null
      })
    this.pending = run
    return run
  }

  /** 统一处理失败：定文案 ＋ 派 `error` 事件。 */
  private fail(caught: unknown): void {
    const shaped = caught as { code?: unknown; detail?: unknown }
    const code = typeof shaped?.code === 'string' ? shaped.code : 'storage_error'
    const detail =
      typeof shaped?.detail === 'object' && shaped.detail !== null ? (shaped.detail as Record<string, unknown>) : undefined
    const fallback = caught instanceof Error ? caught.message : '加载失败'
    this.errorText = describeFailure(code, fallback, detail)
    this.dispatchEvent(
      new CustomEvent(ERROR_EVENT, {
        detail: { code, message: this.errorText },
        bubbles: true,
        composed: true,
      }),
    )
  }

  // ───────────────────────────── 交互 ─────────────────────────────

  /** 选中一张 ⇒ 派 `pick` 事件（这是面板对外的「结果」出口）。 */
  private pick(asset: Asset): void {
    this.selectedId = asset.id
    const detail: PickedAsset = { url: asset.url, id: asset.id }
    if (typeof asset.width === 'number') detail.width = asset.width
    if (typeof asset.height === 'number') detail.height = asset.height
    if (asset.alt) detail.alt = asset.alt

    this.dispatchEvent(new CustomEvent(PICK_EVENT, { detail, bubbles: true, composed: true }))

    // 模态模式下顺便结算并关掉（宿主要的是「一次性拿到结果」）。
    if (this.modalOpen) {
      this.closeModal()
      this.settlePicker(detail)
    }
  }

  /** 结算 `pickAsset()` 的 Promise（幂等）。 */
  private settlePicker(value: PickedAsset | null): void {
    const resolve = this.resolver
    this.resolver = null
    if (resolve) resolve(value)
  }

  /** 关掉模态层，把焦点还给打开它的元素。 */
  private closeModal(): void {
    this.modalOpen = false
    const target = this.lastFocused
    this.lastFocused = null
    if (target instanceof HTMLElement) target.focus()
  }

  /** 用户取消（Esc / 点遮罩 / 取消按钮）。 */
  private cancelModal(): void {
    if (!this.modalOpen) return
    this.closeModal()
    this.settlePicker(null)
  }

  private setKind(kind: AssetKind | ''): void {
    this.kind = kind
  }

  /** 搜索框输入 ⇒ 防抖后改 `query`（改 `query` 后手动 reload —— 它不是「属性」）。 */
  private onSearchInput(event: Event): void {
    const value = (event.target as HTMLInputElement).value
    if (this.searchTimer) clearTimeout(this.searchTimer)
    this.searchTimer = setTimeout(() => {
      this.searchTimer = null
      if (this.query === value) return
      this.query = value
      void this.reload()
    }, SEARCH_DEBOUNCE)
  }

  /** 上传：把文件交给服务端判定（面板不自己校验类型/体积 —— 那是 R4/R6 的事）。 */
  private async onUploadPicked(event: Event): Promise<void> {
    const input = event.target as HTMLInputElement
    const file = input.files?.[0]
    input.value = '' // 清掉，否则再选同一个文件不触发 change
    if (!file) return

    this.uploading = true
    this.errorText = ''
    try {
      const asset = await this.client().upload(file, { filename: file.name })
      // 上传成功 ⇒ 回到第一页并把刚传的那张标出来（async 模式下派生图还在后台生成）。
      await this.reload()
      this.selectedId = asset.id
    } catch (caught) {
      this.fail(caught)
    } finally {
      this.uploading = false
    }
  }

  /** 打开大图预览。 */
  private openPreview(asset: Asset, event: Event): void {
    // ⚠️ 别让点击冒到卡片上（那会直接选中并关掉面板）。
    event.stopPropagation()
    this.lastFocused = (event.currentTarget as Element | null) ?? null
    this.previewAsset = asset
  }

  private closePreview(): void {
    this.previewAsset = null
    const target = this.lastFocused
    this.lastFocused = null
    if (target instanceof HTMLElement) target.focus()
  }

  private get modalRoot(): HTMLElement | null {
    return (this.shadowRoot?.querySelector('.modal') as HTMLElement | null) ?? null
  }

  /**
   * 把契约给的**相对**媒体路径（R12）解析成能给 `<img src>` 用的地址。
   *
   * ⚠️ 为什么面板必须做这一步：资产 URL 是相对的（`/media/...`），
   * 直接塞进 `<img src>` 会让浏览器按**页面**的源去取 —— 而服务常常在不同源上
   * （拓扑 A：前端直连另一个域名）。真浏览器验收时缩略图全裂，就是这一步漏了。
   *
   * ⚠️ 但 `pick` 事件里回传的仍然是**相对路径**：拼成什么域名由宿主决定
   * （部署方换域名/CDN 时，面板不该替它记着）。
   */
  private mediaUrl(path: string): string {
    if (!path || !path.startsWith('/')) return path
    try {
      const base = new URL(this.baseUrl || '/', globalThis.location?.href)
      return new URL(path, base).toString()
    } catch {
      // baseUrl 不是合法 URL（例如相对路径且没有 location）⇒ 原样返回，别炸。
      return path
    }
  }

  // ───────────────────────────── 渲染 ─────────────────────────────

  static override styles = css`
    :host {
      /* ⚠️ 宿主定制样式的唯一入口 —— shadow DOM 的样式进不来，
         所以把这些变量暴露在 :host 上（CSS 变量能穿透 shadow 边界）。 */
      --wa-bg: #fff;
      --wa-fg: #1f2328;
      --wa-muted: #6b7280;
      --wa-border: #e5e7eb;
      --wa-accent: #2563eb;
      --wa-accent-weak: #eff6ff;
      --wa-danger: #b91c1c;
      display: block;
      color: var(--wa-fg);
      font: 13px/1.5 system-ui, -apple-system, 'Segoe UI', sans-serif;
    }

    /* 暗色只提供**默认值**，宿主仍可用 --wa-* 覆盖（票 10）。 */
    @media (prefers-color-scheme: dark) {
      :host {
        --wa-bg: #16181d;
        --wa-fg: #e6e8eb;
        --wa-muted: #9aa3af;
        --wa-border: #2b2f36;
        --wa-accent: #60a5fa;
        --wa-accent-weak: #1e293b;
        --wa-danger: #f87171;
      }
    }

    :host([hidden]) {
      display: none;
    }

    .toolbar {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 6px;
      margin-bottom: 10px;
    }
    .tab,
    .btn {
      padding: 4px 12px;
      border: 1px solid var(--wa-border);
      border-radius: 999px;
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
      cursor: pointer;
    }
    .tab[aria-pressed='true'] {
      border-color: var(--wa-accent);
      background: var(--wa-accent-weak);
      color: var(--wa-accent);
    }
    .search {
      flex: 1 1 160px;
      min-width: 120px;
      padding: 5px 10px;
      border: 1px solid var(--wa-border);
      border-radius: 6px;
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
    }
    .count {
      margin-left: auto;
      color: var(--wa-muted);
      font-size: 12px;
    }
    .upload {
      position: relative;
      overflow: hidden;
    }
    .upload input {
      position: absolute;
      inset: 0;
      opacity: 0;
      cursor: pointer;
    }

    .grid {
      display: grid;
      grid-template-columns: repeat(auto-fill, minmax(112px, 1fr));
      gap: 8px;
      margin: 0;
      padding: 0;
      list-style: none;
    }
    .cell {
      display: block;
      width: 100%;
      padding: 0;
      border: 1px solid var(--wa-border);
      border-radius: 6px;
      background: var(--wa-bg);
      color: inherit;
      text-align: left;
      overflow: hidden;
      cursor: pointer;
    }
    .cell[aria-current='true'] {
      border-color: var(--wa-accent);
      box-shadow: 0 0 0 2px var(--wa-accent-weak);
    }
    .thumb {
      position: relative;
      display: block;
    }
    .thumb img {
      display: block;
      width: 100%;
      aspect-ratio: 1;
      object-fit: cover;
      background: var(--wa-accent-weak);
    }
    .placeholder {
      display: grid;
      place-items: center;
      width: 100%;
      aspect-ratio: 1;
      background: var(--wa-accent-weak);
      color: var(--wa-muted);
      font-size: 12px;
    }
    .zoom {
      position: absolute;
      right: 4px;
      bottom: 4px;
      width: 22px;
      height: 22px;
      padding: 0;
      border: 1px solid var(--wa-border);
      border-radius: 4px;
      background: var(--wa-bg);
      color: var(--wa-fg);
      font-size: 12px;
      line-height: 1;
      cursor: zoom-in;
    }
    .name {
      display: block;
      padding: 4px 6px;
      color: var(--wa-muted);
      font-size: 12px;
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    }
    .empty,
    .error,
    .status {
      margin: 12px 0;
      color: var(--wa-muted);
    }
    .error {
      color: var(--wa-danger);
    }
    .more {
      margin-top: 10px;
      padding: 6px 12px;
      border: 1px solid var(--wa-border);
      border-radius: 6px;
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
      cursor: pointer;
    }
    .more[disabled] {
      opacity: 0.5;
      cursor: default;
    }

    /* 遮罩层（预览 / 模态选择共用） */
    .overlay {
      position: fixed;
      inset: 0;
      z-index: 2147483000;
      display: grid;
      place-items: center;
      padding: 24px;
      background: rgb(0 0 0 / 55%);
    }
    .modal {
      display: flex;
      flex-direction: column;
      width: min(880px, 100%);
      max-height: min(80vh, 720px);
      padding: 16px;
      border-radius: 10px;
      background: var(--wa-bg);
      box-shadow: 0 18px 60px rgb(0 0 0 / 35%);
      overflow: auto;
    }
    .modal__head {
      display: flex;
      align-items: center;
      gap: 8px;
      margin-bottom: 10px;
    }
    .modal__title {
      font-weight: 600;
    }
    .modal__close {
      margin-left: auto;
      padding: 2px 8px;
      border: 1px solid var(--wa-border);
      border-radius: 6px;
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
      cursor: pointer;
    }
    .preview img {
      display: block;
      max-width: 100%;
      max-height: 62vh;
      margin: 0 auto;
      object-fit: contain;
    }
    .preview__meta {
      margin: 8px 0 0;
      color: var(--wa-muted);
      font-size: 12px;
      word-break: break-all;
    }
    .modal__foot {
      display: flex;
      justify-content: flex-end;
      gap: 8px;
      margin-top: 12px;
    }
    .btn--primary {
      border-color: var(--wa-accent);
      background: var(--wa-accent);
      color: #fff;
    }
  `

  private renderToolbar(): TemplateResult {
    const tabs: Array<{ value: AssetKind | ''; label: string }> = [
      { value: '', label: '全部' },
      { value: 'image', label: '图片' },
      { value: 'document', label: '文档' },
    ]
    return html`<div class="toolbar" role="toolbar" aria-label="筛选">
      ${tabs.map(
        (tab) => html`<button
          class="tab"
          type="button"
          aria-pressed=${this.kind === tab.value ? 'true' : 'false'}
          @click=${() => this.setKind(tab.value)}
        >
          ${tab.label}
        </button>`,
      )}
      <input
        class="search"
        type="search"
        placeholder="搜索素材名或替代文本"
        aria-label="搜索素材"
        @input=${this.onSearchInput}
      />
      ${
        this.allowUpload
          ? html`<label class="tab upload">
              ${this.uploading ? '上传中…' : '上传'}
              <input
                type="file"
                accept="image/*,.pdf,.doc,.docx,.xls,.xlsx"
                @change=${this.onUploadPicked}
                ?disabled=${this.uploading}
              />
            </label>`
          : nothing
      }
      <span class="count" role="status" aria-live="polite"
        >${this.loading ? '加载中…' : `共 ${this.total} 项`}</span
      >
    </div>`
  }

  private renderGrid(): TemplateResult {
    return html`<ul class="grid" role="list" aria-label="资产列表">
      ${this.items.map((asset) => {
        const selected = asset.id === this.selectedId
        return html`<li>
          <button
            class="cell"
            type="button"
            aria-current=${selected ? 'true' : 'false'}
            title=${asset.filename}
            @click=${() => this.pick(asset)}
          >
            <span class="thumb">
              ${
                asset.kind === 'image'
                  ? html`<img src=${this.mediaUrl(thumbnailOf(asset))} alt=${altOf(asset)} loading="lazy" />`
                  : html`<span class="placeholder">${asset.mime ?? asset.kind}</span>`
              }
              <span
                class="zoom"
                role="button"
                tabindex="0"
                aria-label="预览 ${asset.filename}"
                title="预览"
                @click=${(event: Event) => this.openPreview(asset, event)}
                @keydown=${(event: KeyboardEvent) => {
                  if (event.key === 'Enter' || event.key === ' ') {
                    event.preventDefault()
                    event.stopPropagation()
                    this.openPreview(asset, event)
                  }
                }}
                >⤢</span
              >
            </span>
            <span class="name">${asset.filename}</span>
          </button>
        </li>`
      })}
    </ul>`
  }

  private renderList(): TemplateResult {
    return html`
      ${this.errorText ? html`<p class="error" role="alert">${this.errorText}</p>` : nothing}
      ${this.items.length ? this.renderGrid() : this.loading ? nothing : html`<p class="empty">还没有素材</p>`}
      ${
        this.nextCursor
          ? html`<button class="more" type="button" ?disabled=${this.loading} @click=${() => void this.fetchPage()}>
              ${this.loading ? '加载中…' : '加载更多'}
            </button>`
          : nothing
      }
      ${this.loading && !this.items.length ? html`<p class="status">加载中…</p>` : nothing}
    `
  }

  /** 大图预览层。 */
  private renderPreview(asset: Asset): TemplateResult {
    return html`<div
      class="overlay"
      @click=${(event: Event) => {
        if (event.target === event.currentTarget) this.closePreview()
      }}
      @keydown=${(event: KeyboardEvent) => {
        if (event.key === 'Escape') {
          event.stopPropagation()
          this.closePreview()
        }
      }}
    >
      <div class="modal" role="dialog" aria-modal="true" aria-label="预览 ${asset.filename}" tabindex="-1">
        <div class="modal__head">
          <span class="modal__title">${asset.filename}</span>
          <button class="modal__close" type="button" @click=${() => this.closePreview()}>关闭</button>
        </div>
        <div class="preview">
          <img src=${this.mediaUrl(asset.url)} alt=${altOf(asset)} />
          <p class="preview__meta">
            ${asset.mime ?? asset.kind}${asset.width ? ` · ${asset.width}×${asset.height ?? '?'}` : ''}${asset.alt
              ? ` · 替代文本：${asset.alt}`
              : ''}
          </p>
        </div>
        <div class="modal__foot">
          <button class="btn" type="button" @click=${() => this.closePreview()}>取消</button>
          <button
            class="btn btn--primary"
            type="button"
            @click=${() => {
              this.closePreview()
              this.pick(asset)
            }}
          >
            选用
          </button>
        </div>
      </div>
    </div>`
  }

  /** 模态选择层（`pickAsset()` 用）。 */
  private renderModalPicker(): TemplateResult {
    return html`<div
      class="overlay"
      @click=${(event: Event) => {
        if (event.target === event.currentTarget) this.cancelModal()
      }}
      @keydown=${(event: KeyboardEvent) => {
        if (event.key === 'Escape') {
          event.stopPropagation()
          this.cancelModal()
        }
      }}
    >
      <div class="modal" role="dialog" aria-modal="true" aria-label="从素材库选一张" tabindex="-1">
        <div class="modal__head">
          <span class="modal__title">从素材库选一张</span>
          <button class="modal__close" type="button" @click=${() => this.cancelModal()}>取消</button>
        </div>
        ${this.renderToolbar()} ${this.renderList()}
      </div>
    </div>`
  }

  protected override render(): TemplateResult {
    return html`
      ${this.modalOpen ? nothing : this.renderToolbar()} ${this.modalOpen ? nothing : this.renderList()}
      ${this.previewAsset ? this.renderPreview(this.previewAsset) : nothing}
      ${this.modalOpen ? this.renderModalPicker() : nothing}
    `
  }
}

/** 标签名。 */
export const TAG_NAME = 'weave-asset-picker'

/** 注册元素（重复调用安全）。 */
export function defineAssetPicker(tagName: string = TAG_NAME): void {
  if (typeof customElements === 'undefined') return
  if (!customElements.get(tagName)) {
    customElements.define(tagName, WeaveAssetPickerElement)
  }
}
