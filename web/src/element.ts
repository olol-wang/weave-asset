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
import {
  formatMessage,
  resolveMessages,
  type PickerLocale,
  type PickerMessages,
  type PickerMessagesOverrides,
} from './i18n.ts'
import type { Asset, AssetKind, PickedAsset, PickerTheme } from './types.ts'

/** 单选：面板选中一张时派发。 */
export const PICK_EVENT = 'pick'
/** 多选：用户点「确定」后派发（`detail` 是 `PickedAsset[]`）。 */
export const PICK_MANY_EVENT = 'pick-many'
/** 面板遇到契约错误时派发。 */
export const ERROR_EVENT = 'error'

/** 每页条数（openapi：默认 50，上限 200）。 */
const DEFAULT_LIMIT = 24

/** 搜索输入的防抖（毫秒）。 */
const SEARCH_DEBOUNCE = 300

/** 取缩略图地址：优先 320 档派生图，没有就用原图。 */
function thumbnailOf(asset: Asset): string {
  const small = asset.derivatives?.find((d) => d.width === 320)
  return small?.url ?? asset.url
}

/** 一张资产卡片上的图片描述（alt 优先，其次展示名 —— 不写空 alt）。 */
function altOf(asset: Asset): string {
  return asset.alt || asset.filename
}

/**
 * 非图片资产的占位图标。
 *
 * ⚠️ 用**纯文本字符**而不是图标库/SVG sprite：面板要求「零外部 CDN」（N9），
 * 为四个字形引一套图标体系不划算。
 */
function kindGlyph(kind: AssetKind): string {
  switch (kind) {
    case 'video':
      return '▶'
    case 'audio':
      return '♪'
    case 'document':
      return '▤'
    default:
      return '◆'
  }
}

/** 类型名（来自 i18n 的 `kinds` 表；缺失时回落到 kind 字面量，不显示空串）。 */
function kindLabelOf(kind: AssetKind, kinds: Record<string, string>): string {
  return kinds[kind] ?? kind
}

/** 资产 → 对外回传的形状（与 weave-editor 的 `PickedAsset` 同形）。 */
function toPicked(asset: Asset): PickedAsset {
  const picked: PickedAsset = { url: asset.url, id: asset.id }
  if (typeof asset.width === 'number') picked.width = asset.width
  if (typeof asset.height === 'number') picked.height = asset.height
  if (asset.alt) picked.alt = asset.alt
  return picked
}

/**
 * 预览层的主体：按 kind 分派。
 *
 * - 图片 ⇒ `<img>`；
 * - 视频 / 音频 ⇒ 原生播放器（`preload="metadata"`：只取时长与首帧，不整段下载）；
 * - 文档 ⇒ 不猜内嵌方式（浏览器对 doc/xls 没有一致的内嵌支持），给一个可点链接。
 *
 * ⚠️ 视频**没有**服务端生成的首帧缩略图（D4：派生图只对图片）⇒ 这是宿主/用户
 *    能看到的第一个画面，不是「缓存没命中」。
 */
function renderPreviewBody(asset: Asset, src: string): unknown {
  switch (asset.kind) {
    case 'image':
      return html`<img src=${src} alt=${altOf(asset)} />`
    case 'video':
      return html`<video src=${src} controls preload="metadata"></video>`
    case 'audio':
      return html`<audio src=${src} controls preload="metadata"></audio>`
    default:
      return html`<p class="preview__doc">
        <a href=${src} target="_blank" rel="noreferrer">${asset.filename}</a>
      </p>`
  }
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
    /** 多选模式：点卡片切换选中，点「确定」派 `pick-many`。 */
    multiple: { type: Boolean },
    /** 内置语言：`zh`（默认）/ `en`。 */
    locale: { type: String },
    /**
     * 主题：`auto`（默认，跟随系统）/ `light` / `dark`。
     *
     * 宿主应当把自己**实际生效**的主题传进来（编辑器已把 `auto` 解析成 light/dark
     * 的场合，就别再传 `auto` —— 否则面板会去问系统偏好，可能与宿主不一致）。
     */
    theme: { type: String, reflect: true },
    /** 文案覆盖（只写要改的那几条）。 */
    messages: { attribute: false },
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
    selectedIds: { state: true },
    activeIndex: { state: true },
    query: { state: true },
    previewAsset: { state: true },
    modalOpen: { state: true },
    dragging: { state: true },
    filter: { state: true },
  }

  declare baseUrl: string
  /**
   * 类型筛选。
   *
   * **可多值**：逗号分隔，多值之间是「或」（`'video,audio'` ＝ 媒体）。
   * 类型声明用 `AssetKind | '' | (string & {})`：前两段保住编辑器里的字面量补全，
   * 最后一段让多值字符串也能通过 —— 写成 `AssetKind | string` 会塌缩成 `string`，
   * 补全就没了。
   */
  declare kind: AssetKind | '' | (string & {})
  declare prefix: string
  declare limit: number
  declare allowUpload: boolean
  declare multiple: boolean
  declare locale: PickerLocale | string
  /** 主题：`auto` / `light` / `dark`（默认 auto）。 */
  declare theme: PickerTheme | string
  declare messages?: PickerMessagesOverrides
  declare getToken?: () => string | Promise<string>
  declare fetchImpl?: FetchLike

  declare private items: Asset[]
  declare private total: number
  declare private nextCursor: string | null
  declare private loading: boolean
  declare private uploading: boolean
  declare private errorText: string
  /** 已选资产 id（多选用；单选也会记一个，用来画高亮）。 */
  declare private selectedIds: string[]
  /** 键盘导航的「当前格」索引（roving tabindex）。 */
  declare private activeIndex: number
  /** 当前生效的搜索词（输入框防抖后才写进来）。 */
  declare private query: string
  /** 正在预览的大图（null = 没开预览层）。 */
  declare private previewAsset: Asset | null
  /** 模态选择模式是否打开（`pickAsset()` 用）。 */
  declare private modalOpen: boolean
  /** 是否正有文件被拖到面板上。 */
  declare private dragging: boolean
  /**
   * **用户**在切类 tab 里选的那一类（`''` = 全部）。
   *
   * ⚠️ 必须与 `kind` 属性分开存：`kind` 是**宿主的意图**（非空 ⇒ 锁定类型），
   *   `filter` 是**用户的行为**。两者共用一个字段会导致「用户一点筛选，就把自己
   *   锁掉」—— tab 会因为 `kind` 非空而整排消失（0.4.1 的真机缺陷）。
   */
  declare private filter: AssetKind | ''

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
    this.multiple = false
    this.locale = 'zh'
    this.theme = 'auto'
    this.items = []
    this.total = 0
    this.nextCursor = null
    this.loading = false
    this.uploading = false
    this.errorText = ''
    this.selectedIds = []
    this.activeIndex = 0
    this.query = ''
    this.previewAsset = null
    this.modalOpen = false
    this.dragging = false
    this.filter = ''
  }

  /**
   * ⚠️ `delegatesFocus: true` 是必须的 ——
   * shadow DOM 里的自定义交互元素**默认不可聚焦**，`focus()` 也不会转发进去（调研 01 §1.3）。
   *
   * ⚠️ 必须用 `shadowRootOptions` 而不是重写 `createRenderRoot()`：
   * lit 是在 `createRenderRoot()` 里**顺带把 `static styles` 挂上去**的（`adoptStyles`），
   * 自己重写又不调 `super` ⇒ 子元素渲染是好的、但**样式全丢**（真浏览器验收时踩到过）。
   */
  static override shadowRootOptions: ShadowRootInit = {
    mode: 'open',
    delegatesFocus: true,
  }

  override connectedCallback(): void {
    super.connectedCallback()
    // ⚠️ 初始加载放到首次 `updated()` 里（理由见那里的注释）。
    //    拖拽 / 粘贴监听挂在这里（幂等：先移除再加，避免重复挂）。
    //
    // ⚠️ 挂在 **shadow root** 上，不是宿主自己 —— 真拖拽的 target 是面板**内部**的格子，
    //    而这些事件能不能冒出 shadow 边界取决于浏览器的 `composed` 语义（不同事件不一样，
    //    不必赌）；挂在 shadow root 上则内部事件**必然**经过，与其 `composed` 无关。
    //    反过来「直接落在宿主元素上」的情形不存在：宿主的盒子被内部 `.wrap` 铺满。
    const root = this.shadowRoot ?? this
    root.addEventListener('dragover', this.onDragOver)
    root.addEventListener('dragleave', this.onDragLeave)
    root.addEventListener('drop', this.onDrop)
    root.addEventListener('paste', this.onPaste)
  }

  override disconnectedCallback(): void {
    super.disconnectedCallback()
    const root = this.shadowRoot ?? this
    root.removeEventListener('dragover', this.onDragOver)
    root.removeEventListener('dragleave', this.onDragLeave)
    root.removeEventListener('drop', this.onDrop)
    root.removeEventListener('paste', this.onPaste)
    if (this.searchTimer) clearTimeout(this.searchTimer)
  }

  protected override updated(changed: PropertyValues): void {
    // 首次更新：宿主注入的属性（baseUrl / getToken / fetchImpl …）这时都已就位 ⇒ 该加载了。
    //
    // ⚠️ 不能在 `connectedCallback` 里加载：`<script>` 场景下元素**先**连上、
    //    宿主**后**注入令牌 ⇒ 首次请求必然 401（真浏览器验收踩到过）。
    if (!this.initialUpdateDone) {
      this.initialUpdateDone = true
      this.queueReload()
      return
    }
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
    // 列数在方向键按下时**按需**计算（见 `gridColumns` 的注释）。
  }

  /**
   * 排队一次「重新拉第一页」。
   *
   * ⚠️ 延后一拍再做，避免在更新周期内改 reactive state（见 `queued` 的注释）。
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
   *
   * ⚠️ 模态模式**永远按单选**走（哪怕开了 `multiple`）—— 这个方法的返回类型是单张。
   *    要多选请用内联模式 ＋ 监听 `pick-many`。
   */
  async pickAsset(): Promise<PickedAsset | null> {
    // 重复调用 ⇒ 先结算上一次（避免悬挂的 Promise）。
    this.settlePicker(null)
    this.lastFocused = this.shadowRoot?.activeElement ?? document.activeElement
    this.modalOpen = true
    this.errorText = ''
    this.selectedIds = []
    // 每次从宿主入口打开都从「全部」开始：上一轮残留的类型筛选会让人以为素材丢了。
    this.filter = ''
    await this.reload()
    await this.updateComplete
    this.modalRoot?.focus()
    return new Promise<PickedAsset | null>((resolve) => {
      this.resolver = resolve
    })
  }

  /** 当前选中的资产（多选模式下是多个；顺序按列表顺序）。 */
  get selection(): Asset[] {
    return this.items.filter((asset) => this.selectedIds.includes(asset.id))
  }

  /** 重新拉第一页。 */
  async reload(): Promise<void> {
    this.items = []
    this.nextCursor = null
    this.total = 0
    this.errorText = ''
    this.activeIndex = 0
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
    return Promise.all(waiting).then(() => this.ready)
  }

  // ───────────────────────────── 数据 ─────────────────────────────

  /** 当前语言包（内置语言包 ⊕ 宿主覆盖）。 */
  private get t(): PickerMessages {
    return resolveMessages(this.locale, this.messages)
  }

  /** API 客户端（每次按当前属性现造 —— 属性都可以在运行期变）。 */
  private client(): AssetApi {
    return new AssetApi({
      baseUrl: this.baseUrl,
      getToken: this.getToken,
      fetchImpl: this.fetchImpl,
    })
  }

  /**
   * 真正发给服务端的类型筛选：**宿主锁定优先**，否则看用户选的 tab。
   *
   * ⚠️ 所有「按类型」的判断（请求 / `accept` / tab 高亮）都必须走这里，
   *   别再直接读 `this.kind` —— 那样又会把两个概念混回去。
   */
  private get activeKind(): string {
    return this.kind || this.filter
  }

  /** 拉一页（首页或「加载更多」）。 */
  private fetchPage(): Promise<void> {
    // 已经在拉 ⇒ 同一轮，直接复用（别并发打两次）。
    if (this.pending) return this.pending
    this.loading = true
    const run = this.client()
      .list({
        kind: this.activeKind || undefined,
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
      typeof shaped?.detail === 'object' && shaped.detail !== null
        ? (shaped.detail as Record<string, unknown>)
        : undefined
    const fallback = caught instanceof Error ? caught.message : this.t.errors.storage_error
    this.errorText = this.describeFailure(code, fallback, detail)
    this.dispatchEvent(
      new CustomEvent(ERROR_EVENT, {
        detail: { code, message: this.errorText },
        bubbles: true,
        composed: true,
      }),
    )
  }

  /** 错误码 → 文案（认识的码用面板文案，不认识的回落服务端 `message`）。 */
  private describeFailure(code: string, fallback: string, detail?: Record<string, unknown>): string {
    const messages = this.t
    // `too_large` 用契约给的 `detail.max_bytes`（errors.md §4 明确要求用它）。
    if (code === 'too_large' && typeof detail?.max_bytes === 'number') {
      const bytes = detail.max_bytes as number
      const mb = bytes / (1024 * 1024)
      const max = `${mb.toFixed(mb >= 1 ? 0 : 1)} MB`
      return formatMessage(messages.tooLargeLimit, { max })
    }
    return messages.errors[code] ?? fallback
  }

  // ───────────────────────────── 交互 ─────────────────────────────

  /** 多选只在**内联模式**生效（模态 `pickAsset()` 永远是单选，见其注释）。 */
  private get multiActive(): boolean {
    return this.multiple && !this.modalOpen
  }

  /** 点卡片：多选切换，单选直接选中。 */
  private onCellClick(asset: Asset, index: number): void {
    this.activeIndex = index
    if (!this.multiActive) {
      this.pick(asset)
      return
    }
    this.selectedIds = this.selectedIds.includes(asset.id)
      ? this.selectedIds.filter((id) => id !== asset.id)
      : [...this.selectedIds, asset.id]
  }

  /** 单选：派 `pick`（模态下顺便结算并关掉）。 */
  private pick(asset: Asset): void {
    this.selectedIds = [asset.id]
    const detail = toPicked(asset)
    this.dispatchEvent(new CustomEvent(PICK_EVENT, { detail, bubbles: true, composed: true }))
    if (this.modalOpen) {
      this.closeModal()
      this.settlePicker(detail)
    }
  }

  /** 多选：点「确定」派 `pick-many`。 */
  private confirmMulti(): void {
    const picked = this.selection.map(toPicked)
    if (!picked.length) return
    this.dispatchEvent(new CustomEvent(PICK_MANY_EVENT, { detail: picked, bubbles: true, composed: true }))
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

  /**
   * 用户点了切类 tab。
   *
   * ⚠️ 只写 `filter`，**不动** `kind` 属性：`kind` 是宿主的意图，改了它会把
   *   「锁定」的判据也一起改掉（tab 整排消失）。手动 `queueReload()`：
   *   `filter` 不是对外属性，不会触发 `updated()` 里的那条重新加载。
   */
  private setFilter(kind: AssetKind | ''): void {
    if (this.filter === kind) return
    this.filter = kind
    this.queueReload()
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

  /** 上传一个或多个文件（服务端判定类型/体积 —— 面板不重复实现 R4/R6）。 */
  private async uploadFiles(files: File[]): Promise<void> {
    if (!files.length) return
    this.uploading = true
    this.errorText = ''
    try {
      for (const file of files) {
        // 串行：低配后端 + 异步派生图，并发上传只会互相拖慢。
        await this.client().upload(file, { filename: file.name })
      }
      await this.reload()
    } catch (caught) {
      this.fail(caught)
    } finally {
      this.uploading = false
    }
  }

  private onUploadPicked(event: Event): void {
    const input = event.target as HTMLInputElement
    const files = Array.from(input.files ?? [])
    input.value = '' // 清掉，否则再选同一个文件不触发 change
    void this.uploadFiles(files)
  }

  // ── 拖拽 / 粘贴上传 ────────────────────────────────────────
  //
  // ⚠️ 四个监听器写成**箭头函数字段**，不是原型方法：它们挂在 shadow root 上，
  //    `addEventListener` 会用**监听目标**当 `this` —— 原型方法写法下 `this` 变成
  //    `ShadowRoot`，`this.allowUpload` 是 `undefined`，整套拖拽上传会静默失效
  //    （踩过一次：事件明明到了，handler 里读属性全是 undefined）。
  //    箭头字段同时保证 `removeEventListener` 拿到的是同一个引用。
  //
  // ⚠️ 参数类型写 `Event` 再就地收窄：`ShadowRootEventMap` 不含 `paste` 等条目，
  //    直接写 `ClipboardEvent` 会退化成字符串重载（要求 `EventListener`）而类型不过。

  private onDragOver = (event: Event): void => {
    const drag = event as DragEvent
    if (!this.allowUpload || !drag.dataTransfer?.types?.includes('Files')) return
    drag.preventDefault()
    drag.dataTransfer.dropEffect = 'copy'
    this.dragging = true
  }

  private onDragLeave = (event: Event): void => {
    // ⚠️ 只在**真正离开面板**时收起提示：在面板内部从一格拖到另一格也会派 `dragleave`，
    //    按它收起提示就会一路闪。判据必须覆盖两种可见形态：
    //    ① 监听在 shadow root 上 ⇒ 看到的是**真实**的 `relatedTarget`（内部某个格子，
    //       而 `Element.contains()` 不跨 shadow 边界，直接判会误认为「离开了」）；
    //    ② 事件跨过边界被重定向时，`relatedTarget` 会落成宿主自身。
    const to = (event as DragEvent).relatedTarget as Node | null
    const inside =
      to != null && (to === this || to.getRootNode?.() === this.shadowRoot || this.contains(to))
    if (inside) return
    this.dragging = false
  }

  private onDrop = (event: Event): void => {
    if (!this.allowUpload) return
    const files = Array.from((event as DragEvent).dataTransfer?.files ?? [])
    if (!files.length) return
    event.preventDefault()
    this.dragging = false
    void this.uploadFiles(files)
  }

  private onPaste = (event: Event): void => {
    if (!this.allowUpload) return
    const files = Array.from((event as ClipboardEvent).clipboardData?.files ?? [])
    if (!files.length) return
    // 只有**真带文件**时才接管（纯文本粘贴照样交给宿主的输入框）；
    // 接管了就拦掉默认动作，否则浏览器还会把同一张图往别处塞一份。
    event.preventDefault()
    void this.uploadFiles(files)
  }

  // ── 键盘导航 ──────────────────────────────────────────────

  /**
   * 网格当前有几列（方向键上下移动要用）。
   *
   * ⚠️ **按需计算，不存进 state** —— 存了就要在 `updated()` 里写它，
   * 那会在更新周期内改 reactive state，lit 会警告「scheduled an update after
   * an update completed」。这里现算一次很便宜。
   *
   * 解析的是 `grid-template-columns` 的计算值（Chrome 会展开成 `112px 112px …`）；
   * 量不到（happy-dom / 未布局）就当 1 列。
   */
  private get gridColumns(): number {
    const grid = this.shadowRoot?.querySelector('.grid') as HTMLElement | null
    if (!grid || typeof getComputedStyle !== 'function') return 1
    const template = getComputedStyle(grid).gridTemplateColumns
    if (!template || template === 'none') return 1
    const count = template.split(/\s+/).filter((part) => /px$/.test(part)).length
    return Math.max(1, count)
  }

  /** 方向键 / Home / End 在网格里移动「当前格」。 */
  private onGridKeydown(event: KeyboardEvent): void {
    const last = this.items.length - 1
    if (last < 0) return
    // ⚠️ 起点取**实际焦点所在的格子**，而不是只看 `activeIndex`：
    //    `@focus` 未必在所有环境都会触发（真浏览器里见过焦点在格子上、
    //    但 activeIndex 还停在旧值的情形）⇒ 那样按一次右键会跳到隔一格。
    const cells = Array.from(this.shadowRoot?.querySelectorAll('.cell') ?? [])
    const focused = cells.indexOf(this.shadowRoot?.activeElement as Element)
    const from = focused >= 0 ? focused : this.activeIndex
    let next = from
    switch (event.key) {
      case 'ArrowRight':
        next = Math.min(last, from + 1)
        break
      case 'ArrowLeft':
        next = Math.max(0, from - 1)
        break
      case 'ArrowDown':
        next = Math.min(last, from + this.gridColumns)
        break
      case 'ArrowUp':
        next = Math.max(0, from - this.gridColumns)
        break
      case 'Home':
        next = 0
        break
      case 'End':
        next = last
        break
      default:
        return
    }
    event.preventDefault()
    this.activeIndex = next
    // 等 roving tabindex 刷完再 focus，否则目标格的 tabindex 还是 -1。
    void this.updateComplete.then(() => {
      const refreshed = this.shadowRoot?.querySelectorAll('.cell')
      ;(refreshed?.[next] as HTMLElement | undefined)?.focus()
    })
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
   * ⚠️ 但 `pick` 事件里回传的仍然是**相对路径**：拼成什么域名由宿主决定。
   */
  private mediaUrl(path: string): string {
    if (!path || !path.startsWith('/')) return path
    try {
      const base = new URL(this.baseUrl || '/', globalThis.location?.href)
      return new URL(path, base).toString()
    } catch {
      return path
    }
  }

  // ───────────────────────────── 渲染 ─────────────────────────────

  static override styles = css`
    :host {
      /* ⚠️ 宿主定制样式的唯一入口 —— shadow DOM 的样式进不来，
         所以把这些变量暴露在 :host 上（CSS 变量能穿透 shadow 边界）。 */
      /*
       * 主题（v0.4.0）：一份色值 ＋ color-scheme。
       *
       * light-dark() 按 color-scheme 解析 ⇒ 暗/亮两套值各写一次就够；
       * 三种 theme 取值只改 color-scheme：
       *   - auto（默认）⇒ light dark，跟随系统；
       *   - light / dark ⇒ 强制，压过系统偏好。
       *
       * ⚠️ 别退回「@media (prefers-color-scheme: dark) + 再抄一份暗色值」：
       *    那样 theme="light" 压不过系统暗色（媒体查询的优先级高于普通选择器），
       *    而重复一份暗色值迟早与另一份漂移 —— 这正是本组件在此之前与宿主主题
       *    「一个亮一个暗」的根因。
       */
      color-scheme: light dark;
      --wa-bg: light-dark(#fff, #16181d);
      --wa-fg: light-dark(#1f2328, #e6e8eb);
      --wa-muted: light-dark(#6b7280, #9aa3af);
      --wa-border: light-dark(#e5e7eb, #2b2f36);
      --wa-accent: light-dark(#2563eb, #60a5fa);
      --wa-accent-weak: light-dark(#eff6ff, #1e293b);
      --wa-danger: light-dark(#b91c1c, #f87171);
      position: relative;
      display: block;
      color: var(--wa-fg);
      font: 13px/1.5 system-ui, -apple-system, 'Segoe UI', sans-serif;
    }

    /* 显式主题：只改 color-scheme，色值仍是上面那一份。 */
    :host([theme='light']) {
      color-scheme: light;
    }
    :host([theme='dark']) {
      color-scheme: dark;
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
    .cell[aria-current='true'],
    .cell[aria-selected='true'] {
      border-color: var(--wa-accent);
      box-shadow: 0 0 0 2px var(--wa-accent-weak);
    }
    .cell:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 2px;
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
      align-content: center;
      gap: 6px;
      width: 100%;
      aspect-ratio: 1;
      background: var(--wa-accent-weak);
      color: var(--wa-muted);
      font-size: 12px;
    }
    .placeholder .glyph {
      font-size: 26px;
      line-height: 1;
      color: var(--wa-accent);
    }
    .placeholder .kind-label {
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

    /* 多选操作条 */
    .selection-bar {
      display: flex;
      align-items: center;
      gap: 8px;
      margin-top: 10px;
      padding: 8px 10px;
      border: 1px solid var(--wa-accent);
      border-radius: 6px;
      background: var(--wa-accent-weak);
    }
    .selection-bar .count {
      margin-left: 0;
      color: inherit;
    }
    .selection-bar .spacer {
      margin-left: auto;
    }

    /* 拖拽悬停层 */
    .dropzone {
      position: absolute;
      inset: 0;
      z-index: 2;
      display: grid;
      place-items: center;
      border: 2px dashed var(--wa-accent);
      border-radius: 8px;
      background: var(--wa-accent-weak);
      color: var(--wa-accent);
      font-size: 14px;
      pointer-events: none;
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
    /* 视频 / 音频预览（D4：视频没有首帧派生图，所以这里直接放播放器）。 */
    .preview video {
      display: block;
      max-width: 100%;
      max-height: 62vh;
      margin: 0 auto;
      background: #000;
    }
    .preview audio {
      display: block;
      width: 100%;
      margin: 0 auto;
    }
    .preview .preview__doc {
      margin: 0;
      padding: 16px;
      border: 1px dashed var(--wa-border);
      border-radius: 8px;
      color: var(--wa-muted);
      text-align: center;
    }
    .preview .preview__doc a {
      color: var(--wa-accent);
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

  /**
   * 上传入口的 `accept`：**跟着当前 kind 走**。
   *
   * 为什么不写死全量列表：编辑器「插入图片」入口里，用户选到视频只会拿到一个
   * 必然失败的 415 —— 在选文件前就挡住是更便宜的做法。
   *
   * ⚠️ `accept` 只是浏览器的**过滤器**，不是准入校验：用户仍可选「所有文件」，
   *    真正的判定在服务端（R4/R5）。`kind='other'` ⇒ 返回空串（不限制）。
   */
  private uploadAccept(): string {
    const byKind: Record<string, string> = {
      image: 'image/jpeg,image/png,image/gif,image/webp',
      video: 'video/mp4,video/webm',
      audio: 'audio/mpeg,audio/wav,audio/ogg',
      document: '.pdf,.doc,.docx,.xls,.xlsx',
    }
    const active = String(this.activeKind ?? '')
      .split(',')
      .map((part) => part.trim())
      .filter(Boolean)
    if (!active.length) {
      // 不限 ⇒ 白名单的全集（别写 `*​/*`：那会让用户以为 SVG 也能传）。
      return Object.values(byKind).join(',')
    }
    return active
      .map((kind) => byKind[kind] ?? '')
      .filter(Boolean)
      .join(',')
  }

  private renderToolbar(): TemplateResult {
    const t = this.t
    const tabs: Array<{ value: AssetKind | ''; label: string }> = [
      { value: '', label: t.tabs.all },
      { value: 'image', label: t.tabs.image },
      { value: 'video', label: t.tabs.video },
      { value: 'audio', label: t.tabs.audio },
      { value: 'document', label: t.tabs.document },
    ]
    /*
     * kind 非空 ⇒ **锁定**：不渲染切类 tab。
     *
     * 宿主指定了类型，就说明「这个入口只能选这一类」（插入图片 / 插入视频）。
     * 再给一排 tab 等于把限制做成摆设 —— 用户点「全部」就能把 mp4 填进 `<img>`，
     * 插出来的东西必然裂图（真浏览器验收时踩到过）。
     * 要「默认某一类、但允许切换」的场景，界面上没有这个开关：那种场景应当由宿主
     * 决定传不传 kind，而不是让面板再去猜。
     *
     * ⚠️ 判据只能是**属性** `kind`（宿主意图）。点击 tab 改的是 `filter`
     *   （用户行为），两者共用一个字段会让 tab 在第一次点击后整排消失。
     */
    const locked = Boolean(this.kind)
    const active = this.activeKind
    return html`<div class="toolbar" role="toolbar" aria-label="${t.searchLabel}">
      ${locked
        ? nothing
        : tabs.map(
            (tab) => html`<button
              class="tab"
              type="button"
              aria-pressed=${active === tab.value ? 'true' : 'false'}
              @click=${() => this.setFilter(tab.value)}
            >
              ${tab.label}
            </button>`,
          )}
      <input
        class="search"
        type="search"
        placeholder=${t.searchPlaceholder}
        aria-label=${t.searchLabel}
        @input=${this.onSearchInput}
      />
      ${
        this.allowUpload
          ? html`<label class="tab upload">
              ${this.uploading ? t.uploading : t.upload}
              <input
                type="file"
                multiple
                accept=${this.uploadAccept()}
                @change=${this.onUploadPicked}
                ?disabled=${this.uploading}
              />
            </label>`
          : nothing
      }
      <span class="count" role="status" aria-live="polite"
        >${this.loading ? t.loading : formatMessage(t.count, { total: this.total })}</span
      >
    </div>`
  }

  private renderGrid(): TemplateResult {
    const t = this.t
    const multi = this.multiActive
    return html`<ul
      class="grid"
      role="list"
      aria-label=${t.searchLabel}
      aria-multiselectable=${multi ? 'true' : nothing}
      @keydown=${this.onGridKeydown}
    >
      ${this.items.map((asset, index) => {
        const selected = this.selectedIds.includes(asset.id)
        // 单选看 aria-current（「当前项」），多选看 aria-selected（「已选」）——
        // 两者语义不同，别混用。
        const currentAttr = multi ? nothing : selected ? 'true' : 'false'
        const selectedAttr = multi ? (selected ? 'true' : 'false') : nothing
        return html`<li>
          <button
            class="cell"
            type="button"
            tabindex=${index === this.activeIndex ? 0 : -1}
            aria-current=${currentAttr}
            aria-selected=${selectedAttr}
            title=${asset.filename}
            @focus=${() => (this.activeIndex = index)}
            @click=${() => this.onCellClick(asset, index)}
          >
            <span class="thumb">
              ${
                asset.kind === 'image'
                  ? html`<img src=${this.mediaUrl(thumbnailOf(asset))} alt=${altOf(asset)} loading="lazy" />`
                  : html`<span class="placeholder" data-kind=${asset.kind}>
                      <span class="glyph" aria-hidden="true">${kindGlyph(asset.kind)}</span>
                      <span class="kind-label">${kindLabelOf(asset.kind, t.kinds)}</span>
                    </span>`
              }
              <span
                class="zoom"
                role="button"
                tabindex="-1"
                aria-label=${formatMessage(t.preview, { name: asset.filename })}
                title=${formatMessage(t.preview, { name: asset.filename })}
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
    const t = this.t
    return html`
      ${this.errorText ? html`<p class="error" role="alert">${this.errorText}</p>` : nothing}
      ${this.items.length ? this.renderGrid() : this.loading ? nothing : html`<p class="empty">${t.empty}</p>`}
      ${
        this.nextCursor
          ? html`<button class="more" type="button" ?disabled=${this.loading} @click=${() => void this.fetchPage()}>
              ${this.loading ? t.loading : t.loadMore}
            </button>`
          : nothing
      }
      ${this.loading && !this.items.length ? html`<p class="status">${t.loading}</p>` : nothing}
      ${this.renderSelectionBar()}
    `
  }

  /** 多选操作条（只在多选模式且选了东西时出现）。 */
  private renderSelectionBar(): TemplateResult | typeof nothing {
    if (!this.multiActive || !this.selectedIds.length) return nothing
    const t = this.t
    return html`<div class="selection-bar" role="group">
      <span class="count" role="status" aria-live="polite"
        >${formatMessage(t.selectedCount, { count: this.selectedIds.length })}</span
      >
      <span class="spacer"></span>
      <button class="btn" type="button" @click=${() => (this.selectedIds = [])}>${t.clear}</button>
      <button class="btn btn--primary" type="button" @click=${() => this.confirmMulti()}>${t.use}</button>
    </div>`
  }

  /** 大图预览层。 */
  private renderPreview(asset: Asset): TemplateResult {
    const t = this.t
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
      <div class="modal" role="dialog" aria-modal="true" aria-label=${formatMessage(t.preview, { name: asset.filename })} tabindex="-1">
        <div class="modal__head">
          <span class="modal__title">${asset.filename}</span>
          <button class="modal__close" type="button" @click=${() => this.closePreview()}>${t.close}</button>
        </div>
        <div class="preview">
          ${renderPreviewBody(asset, this.mediaUrl(asset.url))}
          <p class="preview__meta">
            ${asset.mime ?? asset.kind}${asset.width ? ` · ${asset.width}×${asset.height ?? '?'}` : ''}${asset.alt
              ? ` · alt: ${asset.alt}`
              : ''}
          </p>
        </div>
        <div class="modal__foot">
          <button class="btn" type="button" @click=${() => this.closePreview()}>${t.cancel}</button>
          <button
            class="btn btn--primary"
            type="button"
            @click=${() => {
              this.closePreview()
              this.pick(asset)
            }}
          >
            ${t.use}
          </button>
        </div>
      </div>
    </div>`
  }

  /** 模态选择层（`pickAsset()` 用）。 */
  private renderModalPicker(): TemplateResult {
    const t = this.t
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
      <div class="modal" role="dialog" aria-modal="true" aria-label=${t.searchLabel} tabindex="-1">
        <div class="modal__head">
          <span class="modal__title">${t.searchLabel}</span>
          <button class="modal__close" type="button" @click=${() => this.cancelModal()}>${t.cancel}</button>
        </div>
        ${this.renderToolbar()} ${this.renderList()}
      </div>
    </div>`
  }

  protected override render(): TemplateResult {
    return html`
      ${this.modalOpen ? nothing : this.renderToolbar()} ${this.modalOpen ? nothing : this.renderList()}
      ${this.dragging && this.allowUpload ? html`<div class="dropzone">${this.t.dropHint}</div>` : nothing}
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
