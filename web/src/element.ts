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
 * ## 用法
 *
 * ```html
 * <weave-asset-picker base-url="/api/v1"></weave-asset-picker>
 * <script type="module">
 *   const el = document.querySelector('weave-asset-picker')
 *   el.getToken = () => myTokenProvider()
 *   el.addEventListener('pick', (e) => console.log(e.detail.url))
 * </script>
 * ```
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

/**
 * 错误码 → 面板该做什么（`spec/errors.md` §4）。
 *
 * ⚠️ 这是**面板自己的文案**，不是把服务端的 `message` 原样弹出来 ——
 * 契约要求面板按自己的 i18n 决定显示什么，`message` 只是兜底。
 */
const ERROR_COPY: Record<string, string> = {
  unauthenticated: '登录已失效，请重新登录后重试',
  forbidden: '没有该目录的权限',
  unsupported_type: '该文件类型不受支持',
  svg_not_allowed: '不接受 SVG 文件',
  too_large: '文件超过体积上限',
  corrupt_image: '文件内容不是有效图片',
  storage_error: '服务端存储出错，可以重试',
  derivative_failed: '原图已入库，但缩略图生成失败',
  not_found: '资产不存在或已被删除',
  invalid_request: '请求参数不合法',
}

/** 把契约错误翻成一句给用户看的话。 */
function describeFailure(code: string, fallback: string): string {
  return ERROR_COPY[code] ?? fallback
}

/** 取缩略图地址：优先 320 档派生图，没有就用原图。 */
function thumbnailOf(asset: Asset): string {
  const small = asset.derivatives?.find((d) => d.width === 320)
  return small?.url ?? asset.url
}

export class WeaveAssetPickerElement extends LitElement {
  static override properties = {
    /** API 基址，例如 `/api/v1`。 */
    baseUrl: { type: String, attribute: 'base-url' },
    /** 只显示某一类资产；空 = 不限。 */
    kind: { type: String },
    /** 每页条数。 */
    limit: { type: Number },
    /** 取令牌的回调（⚠️ 面板不存令牌，每次现取）。 */
    getToken: { attribute: false },
    /** 传输实现（测试注入假后端用；默认全局 fetch）。 */
    fetchImpl: { attribute: false },
  }

  declare baseUrl: string
  declare kind: AssetKind | ''
  declare limit: number
  declare getToken?: () => string | Promise<string>
  declare fetchImpl?: FetchLike

  private items: Asset[] = []
  private total = 0
  private nextCursor: string | null = null
  private loading = false
  private errorText = ''
  private selectedId = ''
  /**
   * 首次更新是否已经走完。
   *
   * ⚠️ 必须跳过第一次 `updated()`：属性在挂载前就被宿主机设好时，
   * 首次更新会把它们全部算成「变了」⇒ 和 `connectedCallback` 里的首次加载
   * **抢同一个 `loading` 守卫**（一个赢一个被吞）⇒ 面板停在空列表。
   */
  private initialUpdateDone = false

  constructor() {
    super()
    this.baseUrl = '/api/v1'
    this.kind = ''
    this.limit = DEFAULT_LIMIT
  }

  /**
   * ⚠️ `delegatesFocus: true` 是必须的 ——
   * shadow DOM 里的自定义交互元素**默认不可聚焦**，
   * `focus()` 也不会转发进去（调研 01 §1.3 的第 2 条）。
   */
  protected override createRenderRoot(): HTMLElement | DocumentFragment {
    return this.attachShadow({ mode: 'open', delegatesFocus: true })
  }

  override connectedCallback(): void {
    super.connectedCallback()
    void this.reload()
  }

  protected override updated(changed: PropertyValues): void {
    // 首次挂载的加载由 connectedCallback 负责（见 initialUpdateDone 的注释）。
    if (!this.initialUpdateDone) {
      this.initialUpdateDone = true
      return
    }
    // 基址或筛选变了 ⇒ 重新拉第一页。
    if (changed.has('baseUrl') || changed.has('kind') || changed.has('limit')) {
      void this.reload()
    }
  }

  /** API 客户端（每次按当前属性现造 —— 属性都可以在运行期变）。 */
  private client(): AssetApi {
    return new AssetApi({
      baseUrl: this.baseUrl,
      getToken: this.getToken,
      fetchImpl: this.fetchImpl,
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
   * 等当前这一轮加载结束。
   *
   * ⚠️ 宿主和测试都需要它：面板的加载是异步的，而 `updateComplete` 只保证
   * **渲染**刷完了，不保证**数据**回来了 ⇒ 只等 `updateComplete` 会拿到空列表。
   */
  get ready(): Promise<void> {
    return this.pending ?? Promise.resolve()
  }

  /** 在途的那一轮加载（没有则 null）。 */
  private pending: Promise<void> | null = null

  /** 拉一页（首页或「加载更多」）。 */
  private fetchPage(): Promise<void> {
    // 已经在拉 ⇒ 同一轮，直接复用（别并发打两次）。
    if (this.pending) return this.pending
    this.loading = true
    // ⚠️ 这些内部字段是**普通字段**（不是 lit 的 reactive state）⇒ 赋值不会自动触发渲染，
    //    必须显式 requestUpdate。已知代价：在 `updated()` 里同步調 fetchPage 时，
    //    这次 requestUpdate 会落在更新周期内，lit dev 模式会警告一次
    //    （「scheduled an update after an update completed」）—— 生产构建无此警告。
    //    后续可把内部状态改声明成 `{ state: true }` 来彻底消除，见票 13 的骨架建议。
    this.requestUpdate()
    const run = this.client()
      .list({
        kind: this.kind || undefined,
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
        // 同上：内部字段是普通字段 ⇒ 收尾也要显式请求一次渲染。
        this.requestUpdate()
      })
    this.pending = run
    return run
  }

  /** 统一处理失败：定文案 ＋ 派 `error` 事件。 */
  private fail(caught: unknown): void {
    const code = typeof (caught as { code?: unknown })?.code === 'string' ? (caught as { code: string }).code : 'storage_error'
    const fallback = caught instanceof Error ? caught.message : '加载失败'
    this.errorText = describeFailure(code, fallback)
    this.dispatchEvent(
      new CustomEvent(ERROR_EVENT, {
        detail: { code, message: this.errorText },
        bubbles: true,
        composed: true,
      }),
    )
  }

  /** 选中一张 ⇒ 派 `pick` 事件（这是面板唯一对外的出口）。 */
  private pick(asset: Asset): void {
    this.selectedId = asset.id
    const detail: PickedAsset = {
      url: asset.url,
      id: asset.id,
    }
    if (typeof asset.width === 'number') detail.width = asset.width
    if (typeof asset.height === 'number') detail.height = asset.height
    if (asset.alt) detail.alt = asset.alt
    this.dispatchEvent(new CustomEvent(PICK_EVENT, { detail, bubbles: true, composed: true }))
  }

  private setKind(kind: AssetKind | ''): void {
    this.kind = kind
  }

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
      display: block;
      color: var(--wa-fg);
      font: 13px/1.5 system-ui, -apple-system, 'Segoe UI', sans-serif;
    }
    :host([hidden]) {
      display: none;
    }
    .toolbar {
      display: flex;
      gap: 6px;
      margin-bottom: 10px;
    }
    .tab {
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
    .grid {
      display: grid;
      grid-template-columns: repeat(auto-fill, minmax(112px, 1fr));
      gap: 8px;
      margin: 0;
      padding: 0;
      list-style: none;
    }
    .cell {
      position: relative;
      padding: 0;
      border: 1px solid var(--wa-border);
      border-radius: 6px;
      background: var(--wa-bg);
      overflow: hidden;
      cursor: pointer;
    }
    .cell[aria-current='true'] {
      border-color: var(--wa-accent);
      box-shadow: 0 0 0 2px var(--wa-accent-weak);
    }
    .cell img {
      display: block;
      width: 100%;
      aspect-ratio: 1;
      object-fit: cover;
    }
    .cell .name {
      padding: 4px 6px;
      color: var(--wa-muted);
      font-size: 12px;
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    }
    .empty,
    .error {
      margin: 12px 0;
      color: var(--wa-muted);
    }
    .error {
      color: #b91c1c;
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
    .count {
      margin-left: auto;
      align-self: center;
      color: var(--wa-muted);
      font-size: 12px;
    }
  `

  private renderTabs(): TemplateResult {
    const tabs: Array<{ value: AssetKind | ''; label: string }> = [
      { value: '', label: '全部' },
      { value: 'image', label: '图片' },
      { value: 'document', label: '文档' },
    ]
    return html`<div class="toolbar" role="toolbar" aria-label="按类型筛选">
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
      <span class="count">共 ${this.total} 项</span>
    </div>`
  }

  private renderGrid(): TemplateResult {
    return html`<ul class="grid" role="listbox" aria-label="资产列表">
      ${this.items.map((asset) => {
        const selected = asset.id === this.selectedId
        return html`<li>
          <button
            class="cell"
            type="button"
            role="option"
            aria-selected=${selected ? 'true' : 'false'}
            aria-current=${selected ? 'true' : 'false'}
            title=${asset.filename}
            @click=${() => this.pick(asset)}
          >
            ${
              asset.kind === 'image'
                ? html`<img src=${thumbnailOf(asset)} alt=${asset.alt ?? asset.filename} loading="lazy">`
                : html`<div class="name">${asset.mime ?? asset.kind}</div>`
            }
            <div class="name">${asset.filename}</div>
          </button>
        </li>`
      })}
    </ul>`
  }

  protected override render(): TemplateResult {
    return html`
      ${this.renderTabs()}
      ${this.errorText ? html`<p class="error" role="alert">${this.errorText}</p>` : nothing}
      ${this.items.length ? this.renderGrid() : this.loading ? nothing : html`<p class="empty">还没有素材</p>`}
      ${
        this.nextCursor
          ? html`<button class="more" type="button" ?disabled=${this.loading} @click=${() => void this.fetchPage()}>
              ${this.loading ? '加载中…' : '加载更多'}
            </button>`
          : nothing
      }
      ${this.loading && !this.items.length ? html`<p class="empty">加载中…</p>` : nothing}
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
