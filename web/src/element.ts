/**
 * `<weave-asset-picker>` —— 素材选择器 / 素材管理器（**自定义元素**）。
 *
 * ## 形态为什么是自定义元素
 *
 * 验收 A3 要求「在 Vue 里能用，**且脱离 Vue 也能用**」⇒ 只有自定义元素
 * 能同时满足：宿主写一个标签就能用，不需要任何框架运行时。
 *
 * ## 三条硬边界（一直没变）
 *
 * - **不持凭据**（N3）：令牌由宿主通过 `getToken` 现取，面板不存。
 * - **不猜部署域名**：只认 `baseUrl`，资产 URL 是相对路径（R12）。
 * - **按 `code` 判断业务含义**（errors.md §3.3），不按 HTTP 状态码。
 *
 * ## 0.5.0 起它同时是「管理器」（ADR-0006）
 *
 * - 默认仍是**纯选择器**；管理动作要靠宿主显式开 `allow-manage`。
 * - 「删除」还**必须**宿主提供 `canDelete(asset)` —— 面板看不见正文引用，
 *   没有资格自己决定能不能删（D8）。**没给钩子就根本不渲染删除按钮**。
 * - ⚠️ 选中语义变了：**单击 = 选中**，**双击 = 直接选用**；另有头部「选择」按钮。
 *   0.4.x 是「单击即选用」，不这样改就没法在选中后给头部动作条。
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
import { unsafeSVG } from 'lit/directives/unsafe-svg.js'
import type { PropertyValues, TemplateResult } from 'lit'
import { AssetApi, type FetchLike } from './api.ts'
import {
  formatMessage,
  resolveMessages,
  type PickerLocale,
  type PickerMessages,
  type PickerMessagesOverrides,
} from './i18n.ts'
import type {
  Asset,
  AssetKind,
  AssetSort,
  Folder,
  PickedAsset,
  PickerTheme,
  SortOrder,
} from './types.ts'

/** 单选：面板选中一张时派发。 */
export const PICK_EVENT = 'pick'
/** 多选：用户点「确定」后派发（`detail` 是 `PickedAsset[]`）。 */
export const PICK_MANY_EVENT = 'pick-many'
/** 面板遇到契约错误时派发。 */
export const ERROR_EVENT = 'error'

/** 每页条数（openapi：`limit` 默认 50、上限 200；面板按网格取 24）。 */
const DEFAULT_LIMIT = 24

/** 搜索输入的防抖（毫秒）。 */
const SEARCH_DEBOUNCE = 300

/** 一次性提示（已复制 / 不能删除）停留多久。 */
const NOTICE_MS = 3000

/**
 * 预览缩放的**上下限**（100% = 适应窗口）。
 *
 * ⚠️ 为什么基准是「适应窗口」而不是自然像素：素材里既有 8×8 的占位图，
 * 也有 4000px 的原图 —— 以自然像素为 100% 时，前者永远是个点、后者一开就巨大。
 * 以「适应窗口」为 100% 对两者都合理；放大后用容器滚动查看（不引入拖拽，
 * 滚动条本身就是键盘可达的平移手段）。
 */
const PREVIEW_ZOOM_MIN = 0.5
const PREVIEW_ZOOM_MAX = 4
const PREVIEW_ZOOM_STEP = 0.25

/** 小图放大的**长边上限**（避免把 8×8 的图标糊成半屏）。 */
const PREVIEW_UPSCALE_MAX_PX = 240

/**
 * 弹层里「可 Tab 到」的元素。
 *
 * ⚠️ 每一类都要显式排掉 `[tabindex="-1"]`。只给最后的裸 `[tabindex]` 加这个条件是不够的：
 *    **`button` 即使带 `tabindex="-1"` 也仍匹配 `button:not([disabled])`** —— 而网格用的是
 *    roving tabindex，一屏里除「当前格」外的卡片全是 `-1`。照那样算，`last` 会落到一张
 *    根本 Tab 不到的卡片上 ⇒ 首尾循环永远不触发，Tab 直接溜出弹层。
 *    （这个缺陷是**真浏览器验收**抓到的：happy-dom 里 `focus()` 对 `-1` 元素照样生效，
 *    单测因此全绿。）
 *
 * ⚠️ 只用选择器判定，**不**按 `offsetWidth` / `getClientRects()` 过滤可见性：
 *    面板从来不用 `display:none` 藏可聚焦控件（那会把按钮移出 Tab 序列），
 *    需要藏的控件一律 `disabled`。换成几何判定反而会在 happy-dom（不布局）里判成空表。
 */
const FOCUSABLE_SELECTOR = [
  'a[href]:not([tabindex="-1"])',
  'button:not([disabled]):not([tabindex="-1"])',
  'input:not([disabled]):not([tabindex="-1"])',
  'select:not([disabled]):not([tabindex="-1"])',
  'textarea:not([disabled]):not([tabindex="-1"])',
  '[tabindex]:not([tabindex="-1"])',
].join(',')

/**
 * 内联图标（Lucide 风格，`stroke=currentColor`）。
 *
 * ⚠️ 为什么不用 emoji / 图标字体 / 外部 sprite：
 * ① 「零外部 CDN」（N9）⇒ 不能引图标库；
 * ② emoji 在不同平台字形不同、且不受 `currentColor` 控制 ⇒
 *    UI/UX 规则里明确「不许拿 emoji 当结构图标」。
 * 内联 SVG 两者都满足：无网络请求、`currentColor` 自动跟随主题。
 */
const ICONS: Record<string, string> = {
  all: '<rect x="3.5" y="3.5" width="7" height="7" rx="1.5" /><rect x="13.5" y="3.5" width="7" height="7" rx="1.5" /><rect x="3.5" y="13.5" width="7" height="7" rx="1.5" /><rect x="13.5" y="13.5" width="7" height="7" rx="1.5" />',
  image: '<rect x="3" y="4" width="18" height="16" rx="2" /><circle cx="8.5" cy="9.5" r="1.5" /><path d="m4 16 4.5-4.5 4 4L16 12l4 4" />',
  video: '<rect x="3" y="5" width="18" height="14" rx="2" /><path d="m10 9 5 3-5 3z" />',
  audio: '<path d="M9 17V5l10-2v12" /><circle cx="6.5" cy="17.5" r="2.5" /><circle cx="16.5" cy="15.5" r="2.5" />',
  document:
    '<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" /><path d="M14 3v5h5" /><path d="M9 13h6M9 17h6" />',
  folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />',
  folderPlus:
    '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" /><path d="M12 11v5M9.5 13.5h5" />',
  search: '<circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" />',
  upload:
    '<path d="M12 16V4" /><path d="m7 9 5-5 5 5" /><path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />',
  trash:
    '<path d="M4 7h16" /><path d="M9 7V5h6v2" /><path d="M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12" />',
  pencil: '<path d="m4 20 4-1 10-10-3-3L5 16z" /><path d="m14 6 3 3" />',
  move: '<path d="M12 3v18M3 12h18" /><path d="m9 6 3-3 3 3M9 18l3 3 3-3M6 9l-3 3 3 3M18 9l3 3-3 3" />',
  download: '<path d="M12 4v12" /><path d="m7 11 5 5 5-5" /><path d="M4 20h16" />',
  /* 撑满 / 还原（Lucide 的 maximize / minimize 形状）。 */
  maximize:
    '<path d="M8 3H5a2 2 0 0 0-2 2v3" /><path d="M21 8V5a2 2 0 0 0-2-2h-3" /><path d="M3 16v3a2 2 0 0 0 2 2h3" /><path d="M16 21h3a2 2 0 0 0 2-2v-3" />',
  minimize:
    '<path d="M8 3v3a2 2 0 0 1-2 2H3" /><path d="M21 8h-3a2 2 0 0 1-2-2V3" /><path d="M3 16h3a2 2 0 0 1 2 2v3" /><path d="M16 21v-3a2 2 0 0 1 2-2h3" />',
  eye: '<path d="M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6S2 12 2 12z" /><circle cx="12" cy="12" r="2.5" />',
  check: '<path d="m5 12 4.5 4.5L19 7" />',
  close: '<path d="M6 6l12 12M18 6L6 18" />',
  copy: '<rect x="9" y="9" width="11" height="11" rx="2" /><path d="M5 15V6a2 2 0 0 1 2-2h9" />',
  chevronLeft: '<path d="m14 6-6 6 6 6" />',
  chevronRight: '<path d="m10 6 6 6-6 6" />',
  chevronsLeft: '<path d="m13 6-6 6 6 6M19 6l-6 6 6 6" />',
  chevronsRight: '<path d="m11 6 6 6-6 6M5 6l6 6-6 6" />',
  chevronDown: '<path d="m6 10 6 6 6-6" />',
  chevronUp: '<path d="m6 14 6-6 6 6" />',
  cornerUp: '<path d="M9 5 4 10l5 5" /><path d="M4 10h11a5 5 0 0 1 5 5v4" />',
  plus: '<path d="M12 5v14M5 12h14" />',
  minus: '<path d="M5 12h14" />',
  // Lucide 的 refresh-cw：重试失败项用（不是「撤销」，别拿 cornerUp 凑）
  refresh:
    '<path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" /><path d="M3 3v5h5" /><path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16" /><path d="M21 21v-5h-5" />',
}

/**
 * 取一个内联图标（默认 16px，跟字号对齐）。
 *
 * ⚠️ 图标体必须是**字符串** + `unsafeSVG`，不能是嵌套的 `html` 模板：
 *    嵌套模板是按 **HTML 命名空间**解析的 ⇒ 插进 `<svg>` 里的 `<path>` 会变成
 *    一个不渲染的未知元素（真浏览器验收时图标全是空白方块，单测抓不到）。
 *    这些都是本文件里的字面量，不含用户输入 ⇒ `unsafeSVG` 没有注入面。
 */
function icon(name: keyof typeof ICONS, size = 16): TemplateResult {
  return html`<svg
    width=${size}
    height=${size}
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="1.7"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
    focusable="false"
  >
    ${unsafeSVG(ICONS[name] ?? ICONS.document)}
  </svg>`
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

/** 非图片资产的占位图标名。 */
function kindIcon(kind: AssetKind): keyof typeof ICONS {
  switch (kind) {
    case 'image':
      return 'image'
    case 'video':
      return 'video'
    case 'audio':
      return 'audio'
    default:
      return 'document'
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

/** 拼文件夹路径（`''` = 根；两侧都不留多余斜杠）。 */
function joinFolder(parent: string, child: string): string {
  const head = parent.replace(/^\/+|\/+$/g, '')
  const tail = child.replace(/^\/+|\/+$/g, '')
  if (!head) return tail
  if (!tail) return head
  return `${head}/${tail}`
}

/** 路径 → 面包屑分段。 */
function splitFolder(path: string): string[] {
  return path ? path.split('/').filter(Boolean) : []
}

/** 卡片角标上的扩展名（没有就不显示）。 */
function extOf(filename: string): string {
  const match = /\.([a-z0-9]{1,5})$/i.exec(filename)
  return match ? match[1].toUpperCase() : ''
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
function renderPreviewBody(
  asset: Asset,
  src: string,
  /** 图片分支的缩放内联样式 + 加载回调（量 100% 基准要用 naturalWidth）。 */
  image: {
    style: string
    zoomed: boolean
    onLoad: () => void
    onWheel: (event: WheelEvent) => void
    onDoubleClick: () => void
  },
): unknown {
  switch (asset.kind) {
    case 'image':
      return html`<div
        class="preview__stage"
        data-zoomed=${image.zoomed ? 'true' : 'false'}
        @wheel=${image.onWheel}
        @dblclick=${image.onDoubleClick}
      >
        <img
          class="preview__img"
          src=${src}
          alt=${altOf(asset)}
          style=${image.style}
          @load=${image.onLoad}
        />
      </div>`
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

/** 对话框状态（一次只开一个）。 */
type DialogState =
  | { kind: 'rename'; asset: Asset }
  | { kind: 'delete'; asset: Asset }
  | { kind: 'removeFolder'; folder: Folder }
  | { kind: 'move'; asset: Asset }
  | { kind: 'createFolder' }
  | null

/** 一次上传的计划项（失败后要能原样重发，所以 `File` 与目标目录都得留着）。 */
interface UploadItem {
  file: File
  /** 目标素材文件夹（文件夹上传时是相对子目录，R14 隐式建）。 */
  folder: string
  /** 失败清单里显示的相对路径（`photos/2024/a.jpg`）或文件名。 */
  label: string
}

export class WeaveAssetPickerElement extends LitElement {
  static override properties = {
    /** API 基址，例如 `/api/v1`。 */
    baseUrl: { type: String, attribute: 'base-url' },
    /**
     * 宿主锁定的类型（**可多值**：`'video,audio'`）。
     *
     * ⚠️ 非空 ⇒ **锁定**：侧栏只列这些分类（只剩一项就连侧栏一起隐藏）。
     */
    kind: { type: String },
    /** 目录前缀过滤（如 `2026/11`，存储目录 —— 与素材文件夹不是一回事）。 */
    prefix: { type: String },
    /** 每页条数（R15）。 */
    limit: { type: Number },
    /** 是否显示「上传」入口（宿主给了写权限才开）。 */
    allowUpload: { type: Boolean, attribute: 'allow-upload' },
    /**
     * 是否显示**管理**动作：新建/删除文件夹、改名、移动、删除。
     *
     * ⚠️ 默认 false —— 内容编辑者看到的仍是纯选择器（ADR-0006）。
     * ⚠️ 其中「删除资产」还要宿主提供 `canDelete` 才渲染（见下）。
     */
    allowManage: { type: Boolean, attribute: 'allow-manage' },
    /** 侧栏：`auto`（默认，按容器宽度）/ `expanded` / `collapsed`。 */
    sidebar: { type: String },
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
    /**
     * 删除前的**引用检查**（宿主负责，`auth.md` §6 / D8）。
     *
     * - 返回 `false` ⇒ 面板不打开删除确认，只给一句提示；
     * - 抛错 ⇒ 按「不可删除」处理；
     * - **不提供这个回调 ⇒ 根本不渲染删除按钮**（不是渲染出来点了报错）。
     */
    canDelete: { attribute: false },
    /** 传输实现（测试注入假后端用；默认全局 fetch）。 */
    fetchImpl: { attribute: false },

    // ── 内部状态：用 lit 的 `state` 声明 ⇒ 赋值即触发渲染 ──
    // ⚠️ 别在这些字段上手写 `requestUpdate()`：那会在 `updated()` 里再调度一次更新，
    //    lit dev 模式会警告「scheduled an update after an update completed」。
    items: { state: true },
    folders: { state: true },
    total: { state: true },
    page: { state: true },
    folder: { state: true },
    loading: { state: true },
    uploading: { state: true },
    uploadDone: { state: true },
    uploadTotal: { state: true },
    uploadFailures: { state: true },
    errorText: { state: true },
    noticeText: { state: true },
    selectedIds: { state: true },
    activeIndex: { state: true },
    query: { state: true },
    previewAsset: { state: true },
    previewZoom: { state: true },
    previewBase: { state: true },
    modalOpen: { state: true },
    /*
     * 模态是否**撑满视口**（v0.6.0）。
     *
     * ⚠️ 这是 CSS 层面的最大化，**不是** Fullscreen API：
     *   ① 面板常被嵌进宿主的 iframe ⇒ `requestFullscreen()` 没有 `allowfullscreen`
     *      就直接失败，而这里在任何容器里都一样；
     *   ② 真全屏下浏览器自己接管 Esc（先退全屏再轮到面板），用户会以为「按 Esc 没关掉」。
     *   代价是浏览器标签栏还在 —— 用户要的是「框太小、想看更多」，那就够。
     */
    modalFull: { state: true },
    dragging: { state: true },
    filter: { state: true },
    sort: { state: true },
    order: { state: true },
    sidebarCollapsed: { state: true },
    uploadMenuOpen: { state: true },
    dialog: { state: true },
    dialogError: { state: true },
    movePath: { state: true },
    moveFolders: { state: true },
  }

  declare baseUrl: string
  /**
   * 类型筛选（宿主锁定）。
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
  declare allowManage: boolean
  declare sidebar: 'auto' | 'expanded' | 'collapsed' | string
  declare multiple: boolean
  declare locale: PickerLocale | string
  /** 主题：`auto` / `light` / `dark`（默认 auto）。 */
  declare theme: PickerTheme | string
  declare messages?: PickerMessagesOverrides
  declare getToken?: () => string | Promise<string>
  declare canDelete?: (asset: Asset) => boolean | Promise<boolean>
  declare fetchImpl?: FetchLike

  declare private items: Asset[]
  declare private folders: Folder[]
  declare private total: number
  /** 当前页（0 基）。 */
  declare private page: number
  /** 当前所在的素材文件夹（`''` = 根）。 */
  declare private folder: string
  declare private loading: boolean
  declare private uploading: boolean
  declare private uploadDone: number
  declare private uploadTotal: number
  /** 上传失败的清单（每行一条，可复制）。 */
  declare private uploadFailures: string[]
  /** 失败项（连 `File` 一起留着，供「重试失败项」原样重发）。 */
  private failedUploads: UploadItem[] = []
  /** 上传的中止控制器（没在传就是 null）。 */
  private uploadAbort: AbortController | null = null
  declare private errorText: string
  declare private noticeText: string
  /** 已选资产 id（多选用；单选也记一个，用来画高亮与头部动作条）。 */
  declare private selectedIds: string[]
  /** 键盘导航的「当前格」索引（roving tabindex，含文件夹块）。 */
  declare private activeIndex: number
  /** 当前生效的搜索词（输入框防抖后才写进来）。 */
  declare private query: string
  /** 正在预览的大图（null = 没开预览层）。 */
  declare private previewAsset: Asset | null
  /** 预览缩放倍数（1 = 适应窗口；范围见 PREVIEW_ZOOM_MIN/MAX）。 */
  declare private previewZoom: number
  /** 预览图在 100% 时的像素尺寸（量出来之前是 null，此时交给 CSS 自适应）。 */
  declare private previewBase: { w: number; h: number } | null
  /** 模态选择模式是否打开（`pickAsset()` 用）。 */
  declare private modalOpen: boolean
  /** 模态是否撑满视口（CSS 最大化，非 Fullscreen API；见 properties 里的说明）。 */
  declare private modalFull: boolean
  /** 是否正有文件被拖到面板上。 */
  declare private dragging: boolean
  /**
   * **用户**在侧栏里选的那一类（`''` = 全部）。
   *
   * ⚠️ 必须与 `kind` 属性分开存：`kind` 是**宿主的意图**（非空 ⇒ 锁定类型），
   *   `filter` 是**用户的行为**。两者共用一个字段会导致「用户一点筛选，就把自己
   *   锁掉」—— tab 会因为 `kind` 非空而整排消失（0.4.1 的真机缺陷）。
   */
  declare private filter: AssetKind | ''
  /**
   * 排序（R15 / v0.6.0）。缺省 = `created_at` + `desc`（与 0.5.0 行为一致）。
   *
   * ⚠️ 只作为**请求参数**发给服务端，**不在本地重排**：本地排会让
   * 「服务端分页顺序」与「屏幕上的顺序」变成两套，翻页后就会看到重复或漏项。
   */
  declare private sort: AssetSort
  /** 排序方向（与 `sort` 一起决定 ORDER BY，缺省 `desc`）。 */
  declare private order: SortOrder
  /** 侧栏是否收起（`sidebar` 属性可强制）。 */
  declare private sidebarCollapsed: boolean
  /** 上传菜单是否展开。 */
  declare private uploadMenuOpen: boolean
  declare private dialog: DialogState
  declare private dialogError: string
  /** 移动对话框里当前浏览到的文件夹。 */
  declare private movePath: string
  declare private moveFolders: Folder[]

  /**
   * 首次更新是否已经走完。
   *
   * ⚠️ 名字**不能**叫 `firstUpdated` —— 那是 lit 的生命周期方法名，
   * 同名字段会把生命周期顶掉（报 `this.firstUpdated is not a function`）。
   */
  private initialUpdateDone = false

  /** 在途的那一轮资产加载（没有则 null）。 */
  private pending: Promise<void> | null = null
  /** 在途的那一轮文件夹加载。 */
  private pendingFolders: Promise<void> | null = null

  /**
   * 排队中的「属性变更 → 重新加载」。
   *
   * ⚠️ 为什么不在 `updated()` 里**同步**调 `reload()`：那会在更新周期内改
   * reactive state，lit dev 模式会警告「scheduled an update after an update completed」。
   */
  private queued: Promise<void> | null = null

  /** 搜索防抖的定时器。 */
  private searchTimer: ReturnType<typeof setTimeout> | null = null
  /** 一次性提示的定时器。 */
  private noticeTimer: ReturnType<typeof setTimeout> | null = null

  /** 模态选择器的 resolver（选中或取消时结算）。 */
  private resolver: ((value: PickedAsset | null) => void) | null = null

  /** 打开选择器模态前焦点在哪（关闭时归还）。 */
  private lastFocused: Element | null = null

  /**
   * 打开预览前焦点在哪。
   *
   * ⚠️ 与 `lastFocused` 分开存：模态里点「查看」会**覆盖**同一份记录，
   * 于是关掉预览后焦点就回不到那张卡片上（模态还开着，两者生命周期不同）。
   */
  private previewReturnFocus: HTMLElement | null = null

  /** 打开对话框前焦点在哪（对话框关掉时归还，别把焦点丢给 body）。 */
  private dialogReturnFocus: HTMLElement | null = null

  /**
   * 预览切图是否正在跨页（正在等那一页的数据）。
   *
   * ⚠️ 连按 ← → 时如果没有这个闸，两次按键会各自发起一次翻页请求，
   *    回来顺序不同就会「跳到隔一张」—— 和网格方向键当初踩的是同一类问题。
   */
  private previewStepping = false

  /** `document` 级的焦点陷阱是否已挂上（开层时挂、全关掉时摘）。 */
  private trapAttached = false

  constructor() {
    super()
    this.baseUrl = '/api/v1'
    this.kind = ''
    this.prefix = ''
    this.limit = DEFAULT_LIMIT
    this.allowUpload = false
    this.allowManage = false
    this.sidebar = 'auto'
    this.multiple = false
    this.locale = 'zh'
    this.theme = 'auto'
    this.items = []
    this.folders = []
    this.total = 0
    this.page = 0
    this.folder = ''
    this.loading = false
    this.uploading = false
    this.uploadDone = 0
    this.uploadTotal = 0
    this.uploadFailures = []
    this.errorText = ''
    this.noticeText = ''
    this.selectedIds = []
    this.activeIndex = 0
    this.query = ''
    this.previewAsset = null
    this.previewZoom = 1
    this.previewBase = null
    this.modalOpen = false
    this.modalFull = false
    this.dragging = false
    this.filter = ''
    this.sort = 'created_at'
    this.order = 'desc'
    this.sidebarCollapsed = false
    this.uploadMenuOpen = false
    this.dialog = null
    this.dialogError = ''
    this.movePath = ''
    this.moveFolders = []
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
    //    反过来「直接落在宿主元素上」的情形不存在：宿主的盒子被内部 `.shell` 铺满。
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
    window.removeEventListener('resize', this.onPreviewResize)
    document.removeEventListener('keydown', this.onDocumentKeydown, true)
    this.trapAttached = false
    if (this.searchTimer) clearTimeout(this.searchTimer)
    if (this.noticeTimer) clearTimeout(this.noticeTimer)
  }

  protected override updated(changed: PropertyValues): void {
    // 有层打开 ⇒ 挂 document 级焦点陷阱；全关掉 ⇒ 摘掉（幂等）。
    this.syncFocusTrap()
    // 首次更新：宿主注入的属性（baseUrl / getToken / fetchImpl …）这时都已就位 ⇒ 该加载了。
    //
    // ⚠️ 不能在 `connectedCallback` 里加载：`<script>` 场景下元素**先**连上、
    //    宿主**后**注入令牌 ⇒ 首次请求必然 401（真浏览器验收踩到过）。
    if (!this.initialUpdateDone) {
      this.initialUpdateDone = true
      this.queueReload()
      return
    }
    if (changed.has('sidebar')) {
      // 属性是**强制**档：auto 交回 CSS 容器查询决定。
      if (this.sidebar === 'collapsed') this.sidebarCollapsed = true
      else if (this.sidebar === 'expanded') this.sidebarCollapsed = false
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
    /*
     * 预览打开后要量一次「100% = 适应窗口」的基准。
     * ⚠️ 不能在 updated() 里同步写 reactive state（lit 会警告「scheduled an update
     *    after an update completed」）⇒ 延到本轮更新完成之后。
     */
    if (this.previewAsset && !this.previewBase) {
      void this.updateComplete.then(() => this.measurePreview())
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
    this.noticeText = ''
    this.selectedIds = []
    this.dialog = null
    this.dialogError = ''
    this.dialogReturnFocus = null
    // 每次从宿主入口打开都回到「根 + 全部」：上一轮残留的筛选会让人以为素材丢了。
    this.filter = ''
    this.folder = ''
    this.query = ''
    this.uploadMenuOpen = false
    /*
     * ⚠️ resolver 必须在**任何 await 之前**挂上。
     *
     * 否则存在一个真实的竞态：调用方 `const p = picker.pickAsset()` 之后立刻操作面板，
     * 而这里还在 `await reload()` —— 那次选中会被 `settlePicker()` 丢掉（resolver 还是 null），
     * 随后才建好 Promise ⇒ `p` 永远不 resolve（单测里表现为 5s 超时）。
     */
    const pending = new Promise<PickedAsset | null>((resolve) => {
      this.resolver = resolve
    })
    await this.reload()
    await this.updateComplete
    this.modalRoot?.focus()
    return pending
  }

  /** 当前选中的资产（多选模式下是多个；顺序按列表顺序）。 */
  get selection(): Asset[] {
    return this.items.filter((asset) => this.selectedIds.includes(asset.id))
  }

  /** 重新拉第一页（资产 ＋ 文件夹）。 */
  async reload(): Promise<void> {
    this.items = []
    this.folders = []
    this.total = 0
    this.page = 0
    this.errorText = ''
    this.activeIndex = 0
    await this.fetchAll()
  }

  /**
   * 等当前这一轮加载结束（含「属性变更排队的那一次」）。
   *
   * ⚠️ 宿主和测试都需要它：面板的加载是异步的，而 `updateComplete` 只保证
   * **渲染**刷完了，不保证**数据**回来了 ⇒ 只等 `updateComplete` 会拿到空列表。
   */
  get ready(): Promise<void> {
    const waiting = [this.pending, this.pendingFolders, this.queued].filter(
      (p): p is Promise<void> => p !== null,
    )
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
   * 真正发给服务端的类型筛选：**宿主锁定优先**，否则看用户在侧栏选的分类。
   *
   * ⚠️ 所有「按类型」的判断（请求 / `accept` / 侧栏高亮）都必须走这里，
   *   别再直接读 `this.kind` —— 那样又会把两个概念混回去。
   */
  private get activeKind(): string {
    return this.kind || this.filter
  }

  /** 每页条数（防住 `limit="0"` 这种把分页除零的写法）。 */
  private get pageSize(): number {
    return Math.max(1, Math.floor(this.limit) || DEFAULT_LIMIT)
  }

  /** 总页数（空列表也算 1 页，避免「第 1 / 0 页」）。 */
  private get pages(): number {
    return Math.max(1, Math.ceil(this.total / this.pageSize))
  }

  /** 当前页（0 基，夹在合法区间里）。 */
  private get pageIndex(): number {
    return Math.min(Math.max(0, this.page), this.pages - 1)
  }

  /**
   * 排序下拉的选项：`value` 是 `sort:order`，与契约的两个参数一一对应。
   *
   * ⚠️ 只列白名单内的组合。`created_at asc`（最早优先）也留着 ——
   * 它与 `desc` 成对，缺了会让「副序」无法验证；但**不**列 `byte_size asc` 之外的自造值。
   */
  private get sortOptions(): Array<{ value: string; label: string }> {
    const t = this.t
    return [
      { value: 'created_at:desc', label: t.sortCreatedDesc },
      { value: 'created_at:asc', label: t.sortCreatedAsc },
      { value: 'filename:asc', label: t.sortFilenameAsc },
      { value: 'filename:desc', label: t.sortFilenameDesc },
      { value: 'byte_size:desc', label: t.sortSizeDesc },
      { value: 'byte_size:asc', label: t.sortSizeAsc },
    ]
  }

  /** 当前排序对应的 option value（`sort:order`）。 */
  private get sortValue(): string {
    return `${this.sort}:${this.order}`
  }

  /** 侧栏分类（受宿主的 `kind` 锁定约束）。 */
  private get categories(): Array<{ value: AssetKind | ''; label: string; icon: keyof typeof ICONS }> {
    const locked = String(this.kind ?? '')
      .split(',')
      .map((part) => part.trim())
      .filter(Boolean)
    const known: AssetKind[] = ['image', 'video', 'audio', 'document']
    const allowed = locked.length ? known.filter((kind) => locked.includes(kind)) : known
    const entries = allowed.map((kind) => ({
      value: kind as AssetKind | '',
      label: (this.t.tabs as Record<string, string>)[kind] ?? kind,
      icon: kind as keyof typeof ICONS,
    }))
    if (!entries.length) return []
    // 只有一类 ⇒ 没有可切换的东西，侧栏整栏隐藏（Q3 的取舍）。
    if (entries.length === 1) return entries
    return [{ value: '', label: this.t.tabs.all, icon: 'all' }, ...entries]
  }

  /** 侧栏当前高亮项（锁定成单一分类时，那一项就是「当前」）。 */
  private get activeCategory(): string {
    if (this.filter) return this.filter
    const categories = this.categories
    return categories.length === 1 ? String(categories[0].value) : ''
  }

  /** 当前选中的那一个（多选 / 未选 ⇒ null）。 */
  private get selectedAsset(): Asset | null {
    if (this.selectedIds.length !== 1) return null
    return this.items.find((asset) => asset.id === this.selectedIds[0]) ?? null
  }

  /** 多选只在**内联模式**生效（模态 `pickAsset()` 永远是单选，见其注释）。 */
  private get multiActive(): boolean {
    return this.multiple && !this.modalOpen
  }

  /**
   * 要不要渲染侧栏。
   *
   * 判据用 `categories` 而不只是 `kind`：宿主锁成单一类型时分类只有一项，
   * 侧栏没有可切换的东西 ⇒ 隐藏（省出宽度）。
   */
  private get showSidebar(): boolean {
    return this.categories.length > 1
  }

  /** 拉一页资产（首页 / 翻页）。 */
  private fetchAssets(): Promise<void> {
    // 已经在拉 ⇒ 同一轮，直接复用（别并发打两次）。
    if (this.pending) return this.pending
    this.loading = true
    const run = this.client()
      .list({
        kind: this.activeKind || undefined,
        q: this.query || undefined,
        prefix: this.prefix || undefined,
        /*
         * ⚠️ 搜索是**全局**的（Q17）：搜索时**不传** `folder`。
         *    非搜索态必须传 —— 包括空串（= 只要根），否则「根」会退化成「全部」。
         */
        ...(this.query ? {} : { folder: this.folder }),
        limit: this.pageSize,
        offset: this.pageIndex * this.pageSize,
        // 排序原样发给服务端（R15 / v0.6.0）—— 本地不重排，见 `sort` 字段的注释。
        sort: this.sort,
        order: this.order,
      })
      .then((pageResult) => {
        this.items = pageResult.items
        this.total = pageResult.total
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

  /** 拉当前文件夹的直接子级（R16）。搜索态不显示文件夹块。 */
  private fetchFolders(): Promise<void> {
    if (this.query) {
      this.folders = []
      return Promise.resolve()
    }
    if (this.pendingFolders) return this.pendingFolders
    const run = this.client()
      .listFolders({ parent: this.folder, kind: this.activeKind || undefined })
      .then((list) => {
        this.folders = list.items
      })
      .catch(() => {
        // 文件夹列表失败不该把整个面板打成错误态：资产还能选。
        this.folders = []
      })
      .finally(() => {
        this.pendingFolders = null
      })
    this.pendingFolders = run
    return run
  }

  /** 资产与文件夹一起拉（浏览态）；搜索态只拉资产。 */
  private fetchAll(): Promise<void> {
    return Promise.all([this.fetchAssets(), this.fetchFolders()]).then(() => undefined)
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
    // `invalid_request` 的 `detail.reason` 比通用文案具体得多（R13/R14）。
    const reason = typeof detail?.reason === 'string' ? detail.reason : ''
    if (reason && messages.reasons[reason]) return messages.reasons[reason]
    return messages.errors[code] ?? fallback
  }

  /** 一次性提示（3 秒后自动消失；`aria-live=polite` 播报）。 */
  private notice(text: string): void {
    this.noticeText = text
    if (this.noticeTimer) clearTimeout(this.noticeTimer)
    this.noticeTimer = setTimeout(() => {
      this.noticeTimer = null
      this.noticeText = ''
    }, NOTICE_MS)
  }

  // ───────────────────────────── 交互 ─────────────────────────────

  /** 点卡片：多选切换，单选只改高亮（**不再**直接选用 —— 见 0.5.0 的语义变更）。 */
  private onCellClick(asset: Asset, index: number): void {
    this.activeIndex = this.folders.length + index
    if (this.multiActive) {
      this.selectedIds = this.selectedIds.includes(asset.id)
        ? this.selectedIds.filter((id) => id !== asset.id)
        : [...this.selectedIds, asset.id]
      return
    }
    this.selectedIds = [asset.id]
  }

  /** 双击卡片 = 直接选用（老用户的手感；键盘走头部「选择」按钮）。 */
  private onCellDblClick(asset: Asset): void {
    this.pick(asset)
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
    /*
     * ⚠️ 关模态必须一起退出「撑满」：否则下次 `pickAsset()` 一打开就是满屏，
     *    用户会以为面板坏了（他只想要上次那个大小）。
     *
     * ⚠️ 这里是**唯一**的归零点 —— `pickAsset()` 里别再写一遍：
     *    两处都写会让「关掉就还原」这条断言失去分辨力（删掉任意一处测试照样绿，
     *    实测过）。
     */
    this.modalFull = false
    this.dialog = null
    this.dialogReturnFocus = null
    this.uploadMenuOpen = false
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
   * 用户点了侧栏分类。
   *
   * ⚠️ 只写 `filter`，**不动** `kind` 属性：`kind` 是宿主的意图，改了它会把
   *   「锁定」的判据也一起改掉（侧栏整排消失）。手动 `queueReload()`：
   *   `filter` 不是对外属性，不会触发 `updated()` 里的那条重新加载。
   */
  private setCategory(kind: AssetKind | ''): void {
    if (this.filter === kind) return
    this.filter = kind
    this.selectedIds = []
    this.queueReload()
  }

  /** 进 / 出文件夹（`''` = 根）。 */
  private enterFolder(path: string): void {
    const next = path.replace(/^\/+|\/+$/g, '')
    if (next === this.folder) return
    this.folder = next
    this.page = 0
    this.selectedIds = []
    this.activeIndex = 0
    void this.fetchAll()
  }


  /**
   * 翻页（页码 0 基）。
   *
   * 返回的 Promise 在**这一页的数据回来之后**才 resolve —— 预览的跨页切图要靠它
   * （不然切完立刻读 `items` 还是上一页的）。
   */
  private goPage(next: number): Promise<void> {
    const target = Math.min(Math.max(0, next), this.pages - 1)
    if (target === this.pageIndex) return Promise.resolve()
    this.page = target
    this.selectedIds = []
    this.activeIndex = 0
    return this.fetchAssets()
  }

  /** 搜索框输入 ⇒ 防抖后改 `query`（改 `query` 后重新拉 —— 它不是「属性」）。 */
  private onSearchInput(event: Event): void {
    const value = (event.target as HTMLInputElement).value
    if (this.searchTimer) clearTimeout(this.searchTimer)
    this.searchTimer = setTimeout(() => {
      this.searchTimer = null
      const next = value.trim()
      if (this.query === next) return
      this.query = next
      this.selectedIds = []
      this.queueReload()
    }, SEARCH_DEBOUNCE)
  }

  /** 清除搜索（输入框是非受控的 ⇒ 这里手动清空它）。 */
  private clearSearch(): void {
    this.query = ''
    this.selectedIds = []
    const input = this.shadowRoot?.querySelector('.search') as HTMLInputElement | null
    if (input) input.value = ''
    this.queueReload()
  }

  /**
   * 切换排序（R15 / v0.6.0）。
   *
   * ⚠️ 必须**回第 1 页**：offset 是按旧顺序算的，留在第 3 页会看到「换序后
   * 莫名其妙的一段」—— 用户会以为素材丢了。
   *
   * ⚠️ 但**保留 `selectedIds`**：选中是按 id 记的，与顺序无关。排序只是换展示次序，
   * 顺手清空会把「已勾了 6 张再调个顺序」变成一次误伤（D18 同族取舍）。
   */
  private onSortChange(event: Event): void {
    const raw = (event.currentTarget as HTMLSelectElement).value
    const [sort, order] = raw.split(':') as [AssetSort, SortOrder]
    if (sort === this.sort && order === this.order) return
    this.sort = sort
    this.order = order
    this.activeIndex = 0
    /*
     * 回第 1 页由 `queueReload()` → `reload()` 负责（那里是唯一的归零点）。
     * 不在这里重复写 `this.page = 0`：写了也是空转，反而让「谁在归零」变得暧昧。
     * ⚠️ 但这条行为**有断言守着**（切排序后请求必须带 `offset=0`）——
     *    哪天 reload 改成「原地刷新」，那条会立刻红。
     */
    this.queueReload()
  }

  // ── 上传 ────────────────────────────────────────────────────

  /**
   * 上传按钮的 `accept`：**跟着当前类型走**。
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

  /**
   * 上传一批文件。
   *
   * @param keepStructure 文件夹上传时为 true：按 `webkitRelativePath` 建目录
   *   （本地 `photos/2024/a.jpg` ⇒ 库里 `photos/2024/a.jpg` 所在的文件夹）。
   *
   * ⚠️ **串行**上传：低配后端（2C2G）＋ 异步派生图，并发只会互相拖慢。
   * ⚠️ 单个失败**不中断整批**：失败项连 `File` 一起留着，可以一键重试。
   */
  private async uploadFiles(files: File[], keepStructure = false): Promise<void> {
    if (!files.length) return
    const plan: UploadItem[] = files.map((file) => {
      const relative =
        keepStructure && typeof (file as File & { webkitRelativePath?: string }).webkitRelativePath === 'string'
          ? ((file as File & { webkitRelativePath?: string }).webkitRelativePath ?? '')
          : ''
      const segments = relative.split('/').filter(Boolean)
      // 去掉文件名本身，剩下的就是相对目录（可能为空）。
      const folder = segments.length > 1 ? joinFolder(this.folder, segments.slice(0, -1).join('/')) : this.folder
      return { file, folder, label: relative || file.name }
    })
    await this.runUploads(plan)
  }

  /**
   * 跑一批上传（首传与「重试失败项」共用）。
   *
   * ⚠️ 取消用 `AbortController`：`signal.aborted` 之后**不再发下一个文件**，
   *    并且**不把中断记成失败** —— 用户主动取消不该在失败清单里看到自己刚砍掉的东西。
   */
  private async runUploads(plan: UploadItem[]): Promise<void> {
    if (!plan.length) return
    this.uploading = true
    this.errorText = ''
    this.uploadFailures = []
    this.failedUploads = []
    this.uploadTotal = plan.length
    this.uploadDone = 0
    const controller = new AbortController()
    this.uploadAbort = controller
    try {
      for (const item of plan) {
        if (controller.signal.aborted) break
        try {
          await this.client().upload(item.file, {
            filename: item.file.name,
            folder: item.folder,
            signal: controller.signal,
          })
        } catch (caught) {
          if (controller.signal.aborted) break
          this.recordUploadFailure(item, caught)
        }
        this.uploadDone += 1
      }
      await this.reload()
    } finally {
      this.uploading = false
      this.uploadMenuOpen = false
      this.uploadAbort = null
    }
  }

  /** 记一条失败（文本给复制清单，原样的 `File` 留给重试）。 */
  private recordUploadFailure(item: UploadItem, caught: unknown): void {
    const shaped = caught as { code?: unknown; detail?: unknown }
    const code = typeof shaped?.code === 'string' ? shaped.code : 'storage_error'
    const detail =
      typeof shaped?.detail === 'object' && shaped.detail !== null
        ? (shaped.detail as Record<string, unknown>)
        : undefined
    const fallback = caught instanceof Error ? caught.message : this.t.errors.storage_error
    this.failedUploads = [...this.failedUploads, item]
    this.uploadFailures = [...this.uploadFailures, `${item.label} — ${this.describeFailure(code, fallback, detail)}`]
  }

  /** 用户点「取消上传」：中止在途请求，后面的文件不再发。 */
  private cancelUpload(): void {
    if (!this.uploading) return
    this.uploadAbort?.abort()
    this.notice(this.t.uploadCancelled)
  }

  /** 重试失败项（只重发失败的那些，成功的不重来）。 */
  private async retryFailed(): Promise<void> {
    const plan = this.failedUploads
    if (!plan.length || this.uploading) return
    await this.runUploads(plan)
  }

  private onUploadPicked(event: Event): void {
    const input = event.target as HTMLInputElement
    const files = Array.from(input.files ?? [])
    input.value = '' // 清掉，否则再选同一个文件不触发 change
    void this.uploadFiles(files, false)
  }

  private onFolderPicked(event: Event): void {
    const input = event.target as HTMLInputElement
    const files = Array.from(input.files ?? [])
    input.value = ''
    void this.uploadFiles(files, true)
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

  /** 网格里所有可聚焦的块（文件夹块 + 资产卡），顺序与视觉一致。 */
  private get tiles(): HTMLElement[] {
    const root = this.shadowRoot
    if (!root) return []
    return Array.from(root.querySelectorAll<HTMLElement>('.folder__open, .cell'))
  }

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

  /** 方向键 / Home / End 在网格里移动「当前块」。 */
  private onGridKeydown(event: KeyboardEvent): void {
    const tiles = this.tiles
    const last = tiles.length - 1
    if (last < 0) return
    // ⚠️ 起点取**实际焦点所在的块**，而不是只看 `activeIndex`：
    //    `@focus` 未必在所有环境都会触发（真浏览器里见过焦点在格子上、
    //    但 activeIndex 还停在旧值的情形）⇒ 那样按一次右键会跳到隔一格。
    const focused = tiles.indexOf(this.shadowRoot?.activeElement as HTMLElement)
    const from = focused >= 0 ? focused : Math.min(this.activeIndex, last)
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
    // 等 roving tabindex 刷完再 focus，否则目标块的 tabindex 还是 -1。
    void this.updateComplete.then(() => {
      const refreshed = this.tiles
      refreshed[next]?.focus()
    })
  }

  /** 当前列表里的图片（预览切图的取景范围：只在**这一页**里走，不跨页）。 */
  private get previewImages(): Asset[] {
    return this.items.filter((asset) => asset.kind === 'image')
  }

  /** 当前预览图在 `previewImages` 里的下标（不在里面 ⇒ -1）。 */
  private get previewImageIndex(): number {
    const id = this.previewAsset?.id
    if (!id) return -1
    return this.previewImages.findIndex((asset) => asset.id === id)
  }

  /** 打开大图预览。 */
  private openPreview(asset: Asset, event: Event): void {
    // ⚠️ 别让点击冒到卡片上（那会改选中态）。
    event.stopPropagation()
    this.previewReturnFocus = (event.currentTarget as HTMLElement | null) ?? null
    window.addEventListener('resize', this.onPreviewResize)
    this.showPreview(asset)
  }

  /**
   * 真正把某张图放进预览层（首开与切图共用）。
   *
   * ⚠️ 每次换图都要把缩放**打回 100% 并重新量基准**：上一张的 fit 是按它自己的
   *    尺寸算的，套到下一张上既不对、也看不出来（表现为「一打开就歪」）。
   * ⚠️ 焦点必须跟着进预览层 —— 否则 Tab 仍从**背后**的网格继续走，
   *    「模态」就只剩视觉效果了（键盘用户能一路摸到背后的按钮）。
   */
  private showPreview(asset: Asset): void {
    this.previewZoom = 1
    this.previewBase = null
    this.previewAsset = asset
    void this.updateComplete.then(() => this.previewDialog?.focus())
  }

  /** 预览层的容器（初始焦点与焦点陷阱都用它）。 */
  private get previewDialog(): HTMLElement | null {
    return (this.shadowRoot?.querySelector('.modal--preview') as HTMLElement | null) ?? null
  }

  /**
   * 切到相邻的图片（`delta` = ±1）。
   *
   * ⚠️ 只在首尾之间走、**不循环**：循环时「到头了」这个信息会消失，
   *    用户会一直按下去以为后面还有。
   */
  /**
   * 切到相邻的图片（`delta` = ±1）。
   *
   * - 当前页内能走就走；
   * - 走到**页边界** ⇒ 翻**相邻一页**再看（跨页切图，一次按键最多一个请求）；
   * - 相邻那页一张图都没有（比如整页文档）⇒ **退回原页**，别把用户丢在一个
   *   他看不见的空页码上（预览关掉时才会发现列表被翻走了）；
   * - 不做循环：到第一页 / 末页就停住（循环会让「到头了」这个信息消失）。
   */
  private async stepPreview(delta: number): Promise<void> {
    if (this.previewStepping) return
    const images = this.previewImages
    const current = this.previewImageIndex
    if (images.length) {
      const next = current + delta
      if (current >= 0 && next >= 0 && next < images.length) {
        const target = images[next]
        if (target) this.showPreview(target)
        return
      }
      if (current < 0) {
        const edge = delta > 0 ? images[0] : images[images.length - 1]
        if (edge) this.showPreview(edge)
        return
      }
    }
    const from = this.pageIndex
    const target = from + (delta > 0 ? 1 : -1)
    if (target < 0 || target > this.pages - 1) return
    this.previewStepping = true
    try {
      await this.goPage(target)
      const landed = this.previewImages
      const next = delta > 0 ? landed[0] : landed[landed.length - 1]
      if (next) {
        this.showPreview(next)
        return
      }
      await this.goPage(from)
    } finally {
      this.previewStepping = false
    }
  }

  private closePreview(): void {
    const shown = this.previewAsset
    this.previewAsset = null
    this.previewZoom = 1
    this.previewBase = null
    window.removeEventListener('resize', this.onPreviewResize)
    /*
     * 归还焦点：优先还给**当前这一张**所在的格子 —— 切过图还回到最初那张，
     * 键盘用户会以为自己按错了（视线在 B，焦点在 A）。
     */
    const index = shown ? this.items.findIndex((asset) => asset.id === shown.id) : -1
    const cell = index >= 0 ? (this.tiles[this.folders.length + index] as HTMLElement | undefined) : undefined
    const target = cell ?? this.previewReturnFocus
    this.previewReturnFocus = null
    if (target instanceof HTMLElement) target.focus()
  }

  /** 窗口尺寸变了 ⇒ 100% 的基准也跟着变（重新量一次）。 */
  private onPreviewResize = (): void => {
    if (!this.previewAsset) return
    this.previewBase = null
    void this.updateComplete.then(() => this.measurePreview())
  }

  /** 缩放一档（夹在上下限之间；步进 25%，用整数百分比避免浮点误差）。 */
  private setPreviewZoom(next: number): void {
    const percent = Math.round(next * 100)
    const clamped = Math.min(PREVIEW_ZOOM_MAX * 100, Math.max(PREVIEW_ZOOM_MIN * 100, percent))
    this.previewZoom = clamped / 100
  }

  /**
   * Ctrl + 滚轮缩放（每一格一个步进）。
   *
   * ⚠️ 只在按住 Ctrl 时接管：否则滚轮要留给舞台自己的滚动（放大后正是靠它平移）。
   * ⚠️ 必须 `preventDefault()` —— 不然浏览器会顺手把整页缩放掉。
   */
  private onPreviewWheel = (event: WheelEvent): void => {
    if (!event.ctrlKey || event.deltaY === 0) return
    event.preventDefault()
    this.setPreviewZoom(this.previewZoom + (event.deltaY < 0 ? PREVIEW_ZOOM_STEP : -PREVIEW_ZOOM_STEP))
  }

  /** 双击在 **100% 与 200%** 之间切换（其它比例一律先回 100%）。 */
  private togglePreviewZoom(): void {
    this.setPreviewZoom(this.previewZoom === 1 ? 2 : 1)
  }

  /**
   * 量出「100% ＝ 适应窗口」时图片的像素尺寸。
   *
   * ⚠️ 上限：小图最多放大到长边 240px（8×8 占位图不该糊成半屏）；
   *    大图照常缩小到能放进舞台。量不到（happy-dom / 还没加载）就保持 null，
   *    此时模板不带内联尺寸，交给 CSS 的 max-width/max-height 自适应。
   */
  private measurePreview(): void {
    if (!this.previewAsset) return
    const stage = this.shadowRoot?.querySelector('.preview__stage') as HTMLElement | null
    const img = this.shadowRoot?.querySelector('.preview__img') as HTMLImageElement | null
    if (!stage || !img) return
    const naturalW = img.naturalWidth || this.previewAsset.width || 0
    const naturalH = img.naturalHeight || this.previewAsset.height || 0
    const boxW = stage.clientWidth
    const boxH = stage.clientHeight
    if (!naturalW || !naturalH || !boxW || !boxH) return
    const fit = Math.min(boxW / naturalW, boxH / naturalH)
    const upscaleCap = Math.max(1, PREVIEW_UPSCALE_MAX_PX / Math.max(naturalW, naturalH))
    const scale = Math.min(fit, upscaleCap)
    const next = {
      w: Math.max(1, Math.round(naturalW * scale)),
      h: Math.max(1, Math.round(naturalH * scale)),
    }
    if (this.previewBase?.w === next.w && this.previewBase?.h === next.h) return
    this.previewBase = next
  }

  /** 预览图的内联尺寸（没量到基准时返回空串，交给 CSS）。 */
  private previewImgStyle(): string {
    const base = this.previewBase
    if (!base) return ''
    const width = Math.round(base.w * this.previewZoom)
    const height = Math.round(base.h * this.previewZoom)
    return `width:${width}px;height:${height}px;max-width:none;max-height:none;`
  }

  /** 图片加载完 ⇒ 有了 naturalWidth/Height，可以量基准了。 */
  private onPreviewImageLoad = (): void => {
    void this.updateComplete.then(() => this.measurePreview())
  }

  private get modalRoot(): HTMLElement | null {
    return (this.shadowRoot?.querySelector('.modal') as HTMLElement | null) ?? null
  }

  // ── 弹层焦点（焦点陷阱） ─────────────────────────────────

  /** 当前弹层里「该被圈住」的那一块（截到 `[role=dialog]` / `[role=alertdialog]`）。 */
  private layerDialog(from: EventTarget | null): HTMLElement | null {
    const overlay = from as HTMLElement | null
    if (!overlay) return null
    return overlay.querySelector<HTMLElement>('[role="dialog"], [role="alertdialog"]') ?? overlay
  }

  /** 容器里所有可 Tab 到的元素（DOM 顺序）。 */
  private focusables(container: HTMLElement): HTMLElement[] {
    return Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR))
  }

  /**
   * 焦点陷阱：把 Tab / Shift+Tab 圈在弹层里。
   *
   * ⚠️ 为什么必须自己写：`aria-modal="true"` 只是**语义**，浏览器不会因此挡住
   *    Tab —— 焦点照样能从最后一个按钮走到宿主页面上；更要命的是走出去之后
   *    弹层里的 `Esc` 也收不到了（keydown 不再经过这一层）⇒「关不掉的墙」。
   */
  private trapTabIn(overlay: HTMLElement, event: KeyboardEvent): void {
    const container = this.layerDialog(overlay)
    if (!container) return
    const items = this.focusables(container)
    const active = this.shadowRoot?.activeElement as HTMLElement | null
    if (!items.length) {
      // 圈里没有可聚焦项 ⇒ 焦点钉在容器上，别漏到背后的页面。
      event.preventDefault()
      container.focus()
      return
    }
    const first = items[0] as HTMLElement
    const last = items[items.length - 1] as HTMLElement
    const inside = active != null && container.contains(active)
    if (event.shiftKey) {
      if (!inside || active === first) {
        event.preventDefault()
        last.focus()
      }
      return
    }
    if (!inside || active === last) {
      event.preventDefault()
      first.focus()
    }
  }

  /** 最上面那一层（渲染顺序：选择器模态 → 预览 → 对话框）。 */
  private get topLayerOverlay(): HTMLElement | null {
    const root = this.shadowRoot
    if (!root) return null
    const overlays = root.querySelectorAll<HTMLElement>('.overlay')
    return overlays[overlays.length - 1] ?? null
  }

  /**
   * 有层打开时，在 `document` 的**捕获阶段**拦 Tab。
   *
   * ⚠️ 为什么不能只挂在遮罩的冒泡阶段：宿主（编辑器 / cms-kny）经常会自己给弹层
   *    做焦点管理，也挂在 document 上。实测 weave-editor 的演示页就是这样 ——
   *    面板已经把焦点绕回 `.modal__close`，宿主的处理器**随后**又把它抢到自己的
   *    关闭按钮上，于是 Tab 一碰面板边界就再也回不来。挂到 document 捕获阶段并
   *    `stopPropagation()`，那次 Tab 就不会再传给宿主（原生 Tab 导航是 keydown 的
   *    默认动作，`stopPropagation` 取消不了它，只有 `preventDefault` 才会）。
   *
   * ⚠️ 只接管**从面板内部发出**的 Tab（`composedPath()` 里得有本元素）——
   *    否则会把宿主自己弹层的 Tab 也一起管了。
   */
  private onDocumentKeydown = (event: KeyboardEvent): void => {
    if (event.key !== 'Tab') return
    const path = typeof event.composedPath === 'function' ? event.composedPath() : []
    if (event.target !== this && !path.includes(this)) return
    const overlay = this.topLayerOverlay
    if (!overlay) return
    /*
     * 整段 Tab 都不再外传：宿主对「到边界」的判定和我们的不一样（它把 shadow
     * 里的元素当成圈外），让它看见就必然抢焦点。
     */
    event.stopPropagation()
    this.trapTabIn(overlay, event)
  }

  /** 开 / 关 document 级陷阱（幂等）。 */
  private syncFocusTrap(): void {
    const want = !!(this.modalOpen || this.previewAsset || this.dialog)
    if (want === this.trapAttached) return
    this.trapAttached = want
    if (want) document.addEventListener('keydown', this.onDocumentKeydown, true)
    else document.removeEventListener('keydown', this.onDocumentKeydown, true)
  }

  /**
   * 点遮罩空白处 ⇒ **别让焦点掉出去**。
   *
   * 遮罩本身关不掉任何一层（D18），但它仍会把焦点抢走（浏览器把焦点交给
   * `body`）⇒ 之后按 Tab 就从宿主页面第一个按钮开始走，焦点陷阱被整个绕过。
   * `preventDefault()` 取消「点哪儿聚焦哪儿」的默认动作，再把焦点送回弹层。
   */
  private onOverlayMouseDown = (event: MouseEvent): void => {
    if (event.target !== event.currentTarget) return
    event.preventDefault()
    this.layerDialog(event.currentTarget)?.focus()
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

  // ───────────────────────────── 管理动作 ─────────────────────────────

  /** 每种对话框「打开后焦点该落在哪」（选择器按文档顺序命中的第一个生效）。 */
  private static readonly DIALOG_FIRST_FOCUS: Record<string, string> = {
    rename: 'input',
    createFolder: 'input',
    move: '.move__item, input',
    delete: '.dialog__foot .btn',
    removeFolder: '.dialog__foot .btn',
  }

  /**
   * 打开一个对话框（一次只有一个）。
   *
   * ⚠️ 焦点必须**显式**搬进去：否则它留在背后工具栏的「改名 / 删除」按钮上，
   *    用户按 Tab 走的是背后的按钮，而对话框看起来才刚弹出来。
   * ⚠️ 破坏性对话框默认落在「取消」上 —— 回车不该顺手把东西删掉。
   */
  private openDialog(state: Exclude<DialogState, null>): void {
    this.dialogError = ''
    this.dialogReturnFocus = (this.shadowRoot?.activeElement as HTMLElement | null) ?? null
    this.dialog = state
    const selector = WeaveAssetPickerElement.DIALOG_FIRST_FOCUS[state.kind] ?? 'button'
    void this.updateComplete.then(() => {
      const dialog = this.shadowRoot?.querySelector<HTMLElement>('.dialog')
      if (!dialog) return
      const target = dialog.querySelector<HTMLElement>(selector)
      ;(target ?? dialog).focus()
    })
  }

  /** 关掉对话框，并把焦点还给触发它的那个按钮。 */
  private closeDialog(): void {
    this.dialog = null
    this.dialogError = ''
    const target = this.dialogReturnFocus
    this.dialogReturnFocus = null
    if (target instanceof HTMLElement && target.isConnected) target.focus()
  }

  /** 打开改名对话框。 */
  private openRename(): void {
    const asset = this.selectedAsset
    if (!asset) return
    this.openDialog({ kind: 'rename', asset })
  }

  private async doRename(): Promise<void> {
    if (this.dialog?.kind !== 'rename') return
    const asset = this.dialog.asset
    const value = this.inputValue('.dialog--rename input')
    if (!value) return
    try {
      await this.client().patch(asset.id, { filename: value })
      this.closeDialog()
      this.notice(this.t.rename)
      await this.reload()
    } catch (caught) {
      this.dialogError = this.failureText(caught)
    }
  }

  /**
   * 删除前的宿主检查（D8）。
   *
   * ⚠️ 没有 `canDelete` ⇒ 调用方根本不该渲染这个按钮；这里再兜一次。
   */
  private async askDelete(): Promise<void> {
    const asset = this.selectedAsset
    if (!asset || !this.canDelete) return
    let allowed = false
    try {
      allowed = (await this.canDelete(asset)) !== false
    } catch {
      allowed = false
    }
    if (!allowed) {
      this.notice(this.t.removeBlocked)
      return
    }
    this.openDialog({ kind: 'delete', asset })
  }

  private async doDelete(): Promise<void> {
    if (this.dialog?.kind !== 'delete') return
    const asset = this.dialog.asset
    try {
      await this.client().remove(asset.id)
      this.closeDialog()
      this.selectedIds = []
      await this.reload()
    } catch (caught) {
      this.dialogError = this.failureText(caught)
    }
  }

  /** 打开「新建文件夹」对话框。 */
  private openCreateFolder(): void {
    this.openDialog({ kind: 'createFolder' })
  }

  private async doCreateFolder(): Promise<void> {
    const value = this.inputValue('.dialog--create input')
    if (!value) return
    try {
      await this.client().createFolder(joinFolder(this.folder, value))
      this.closeDialog()
      await this.reload()
    } catch (caught) {
      this.dialogError = this.failureText(caught)
    }
  }

  /** 打开「删除文件夹」确认（只能删空的，R14）。 */
  private openRemoveFolder(folder: Folder): void {
    this.openDialog({ kind: 'removeFolder', folder })
  }

  private async doRemoveFolder(): Promise<void> {
    if (this.dialog?.kind !== 'removeFolder') return
    try {
      await this.client().deleteFolder(this.dialog.folder.path)
      this.closeDialog()
      await this.reload()
    } catch (caught) {
      // 非空 ⇒ folder_not_empty：留在对话框里说清楚，别把它当致命错误关掉。
      this.dialogError = this.failureText(caught)
    }
  }

  /** 打开「移动到…」对话框。 */
  private async openMove(): Promise<void> {
    const asset = this.selectedAsset
    if (!asset) return
    this.dialogError = ''
    this.movePath = asset.folder ?? ''
    this.moveFolders = []
    this.openDialog({ kind: 'move', asset })
    await this.loadMoveFolders()
    /*
     * 文件夹是**异步**回来的：打开那一刻列表还是空的，`openDialog` 只能先落到
     * 「新建文件夹」输入框上。列表到了之后把焦点挪到第一项 —— 用户来这里是选
     * 去处，不是来新建。
     *
     * ⚠️ 只在焦点**还停在** `.move__create` 里时才挪：别抢已经开始打字的人。
     */
    void this.updateComplete.then(() => {
      const root = this.shadowRoot
      if (!root || this.dialog?.kind !== 'move') return
      const active = root.activeElement as HTMLElement | null
      if (!active || !active.closest('.move__create')) return
      root.querySelector<HTMLElement>('.move__item')?.focus()
    })
  }

  private async loadMoveFolders(): Promise<void> {
    try {
      const list = await this.client().listFolders({ parent: this.movePath })
      this.moveFolders = list.items
    } catch {
      this.moveFolders = []
    }
  }

  /** 移动对话框里进 / 出目录。 */
  private async enterMoveFolder(path: string): Promise<void> {
    this.movePath = path
    this.moveFolders = []
    await this.loadMoveFolders()
  }

  private async doMove(): Promise<void> {
    if (this.dialog?.kind !== 'move') return
    const asset = this.dialog.asset
    try {
      await this.client().patch(asset.id, { folder: this.movePath })
      this.closeDialog()
      this.selectedIds = []
      this.notice(this.t.move)
      await this.reload()
    } catch (caught) {
      this.dialogError = this.failureText(caught)
    }
  }

  /** 移动对话框里的「新建文件夹」（在当前浏览位置下建）。 */
  private async createInMove(): Promise<void> {
    const input = this.shadowRoot?.querySelector('.move__create input') as HTMLInputElement | null
    const value = input?.value.trim() ?? ''
    if (!value) return
    try {
      await this.client().createFolder(joinFolder(this.movePath, value))
      if (input) input.value = ''
      await this.loadMoveFolders()
    } catch (caught) {
      this.dialogError = this.failureText(caught)
    }
  }

  /**
   * 下载。
   *
   * ⚠️ 诚实登记：跨源部署时 `download` 属性**无效**，浏览器只会新开标签页
   * （这是规范行为，不是 bug）。媒体读取本身是公开的（D6）。
   */
  private download(asset: Asset): void {
    const anchor = document.createElement('a')
    anchor.href = this.mediaUrl(asset.url)
    anchor.download = asset.filename || ''
    anchor.target = '_blank'
    anchor.rel = 'noreferrer'
    document.body.append(anchor)
    anchor.click()
    anchor.remove()
  }

  /** 把上传失败清单复制到剪贴板（不可用时退化成全选文本）。 */
  private async copyReport(): Promise<void> {
    const text = this.uploadFailures.join('\n')
    if (!text) return
    try {
      await navigator.clipboard.writeText(text)
      this.notice(this.t.copied)
    } catch {
      const pre = this.shadowRoot?.querySelector('.report pre')
      if (pre) {
        const range = document.createRange()
        range.selectNodeContents(pre)
        const selection = window.getSelection()
        selection?.removeAllRanges()
        selection?.addRange(range)
      }
      this.notice(this.t.copyReport)
    }
  }

  /** 对话框 / 提示里用的一句错误文案（不派事件，不污染列表区的 `errorText`）。 */
  private failureText(caught: unknown): string {
    const shaped = caught as { code?: unknown; detail?: unknown }
    const code = typeof shaped?.code === 'string' ? shaped.code : 'storage_error'
    const detail =
      typeof shaped?.detail === 'object' && shaped.detail !== null
        ? (shaped.detail as Record<string, unknown>)
        : undefined
    const fallback = caught instanceof Error ? caught.message : this.t.errors.storage_error
    return this.describeFailure(code, fallback, detail)
  }

  private inputValue(selector: string): string {
    const input = this.shadowRoot?.querySelector(selector) as HTMLInputElement | null
    return input?.value.trim() ?? ''
  }

  // ───────────────────────────── 渲染 ─────────────────────────────

  static override styles = css`
    :host {
      /*
       * 主题（v0.5.0）：一份色值 ＋ color-scheme。
       *
       * ⚠️ 取值**照抄编辑器那套已审计的 --tpe-* 令牌**（light/dark 成对）：
       *    宿主要求「面板看起来像我们自己的组件」，而这些值是被对比度门禁钉过的
       *    （正文 4.5:1、非文字 3:1），随手挑色号迟早不达标。
       *
       * ⚠️ 别退回「@media (prefers-color-scheme: dark) + 再抄一份暗色值」：
       *    那样 theme="light" 压不过系统暗色（媒体查询的优先级高于普通选择器）。
       */
      color-scheme: light dark;
      --wa-bg: light-dark(#ffffff, #111827);
      --wa-surface: light-dark(#f9fafb, #1f2937);
      --wa-surface-2: light-dark(#f3f4f6, #374151);
      --wa-hover: light-dark(#f3f4f6, #374151);
      --wa-border: light-dark(#d1d5db, #374151);
      --wa-separator: light-dark(#e5e7eb, #374151);
      --wa-fg: light-dark(#374151, #e5e7eb);
      --wa-muted: light-dark(#616a78, #a8b0ba);
      --wa-accent: light-dark(#1d4ed8, #93c5fd);
      --wa-accent-solid: #2563eb;
      --wa-accent-weak: light-dark(#dbeafe, #1e3a8a);
      --wa-on-accent: #ffffff;
      --wa-danger: light-dark(#b91c1c, #f87171);
      --wa-danger-weak: light-dark(#fee2e2, #450a0a);
      --wa-selected-bg: #006ce7;
      --wa-radius: 6px;
      --wa-shadow: light-dark(0 4px 12px rgb(0 0 0 / 12%), 0 4px 12px rgb(0 0 0 / 45%));
      --wa-shadow-lg: light-dark(0 12px 32px rgb(0 0 0 / 18%), 0 12px 32px rgb(0 0 0 / 55%));
      --wa-ease: cubic-bezier(0.2, 0, 0.2, 1);
      --wa-dur: 140ms;

      position: relative;
      display: block;
      color: var(--wa-fg);
      font: 13px/1.5 system-ui, -apple-system, 'Segoe UI', 'Microsoft YaHei', sans-serif;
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

    /* ── 盒模型基线 ───────────────────────────────────────── */
    /*
     * ⚠️ 必须显式给 border-box（本组件的样式里没有全局重置）。
     *
     *    content-box 下「宽/高 + padding + border」是相加的，于是：
     *      · .modal  width: 92vw ＋ padding 24 ⇒ 375 的屏上实测 369px 宽、
     *        右缘 385（视口 375）⇒ 被裁掉 10px（真机可复现）；
     *      · .dialog 同样 92vw ＋ 32 ⇒ 377px，右缘 393，裁掉 18px；
     *      · .overlay height: 100dvh ＋ padding 32 ⇒ 699 > 667。
     *    这类缺陷靠「哪坏补哪」会一直漏，所以统一给一份基线。
     *    作用域仅限本 shadow root，不影响宿主页面。
     */
    *,
    *::before,
    *::after {
      box-sizing: border-box;
    }

    /* ── 骨架 ─────────────────────────────────────────────── */
    .shell {
      display: flex;
      flex-direction: column;
      min-height: 0;
      /* 容器查询的定位锚点：窄了就自动收起侧栏（不靠 JS 量宽度）。 */
      container-type: inline-size;
    }
    .layout {
      display: grid;
      grid-template-columns: 176px minmax(0, 1fr);
      min-height: 360px;
      max-height: 72vh;
      border: 1px solid var(--wa-border);
      border-radius: 8px;
      overflow: hidden;
      background: var(--wa-bg);
    }
    .layout[data-collapsed='true'] {
      grid-template-columns: 52px minmax(0, 1fr);
    }
    /*
     * 收起后必须把文字一起藏掉 —— 52px 的列里塞「展开侧栏」会竖着折成一列字
     * （真浏览器验收时看到的就是这个）。
     */
    .layout[data-collapsed='true'] .sidebar__label,
    .layout[data-collapsed='true'] .sidebar__toggle-label {
      display: none;
    }
    /*
     * ⚠️ 侧栏隐藏时必须把第一列一起收掉。
     *    只让 renderSidebar() 返回 nothing 是不够的：grid 仍占着 176px 的第一列，
     *    主区会被挤进那条窄列（真浏览器验收时整块内容只剩 176px 宽，页码竖着折行）。
     */
    .layout[data-sidebar='false'] {
      grid-template-columns: minmax(0, 1fr);
    }
    /*
     * ⚠️ 响应式规则（@container / @media）统一放在本样式表**末尾**的
     *    「响应式与适配」一节 —— 原因见那里的说明，别在中间再插一条。
     */
    .main {
      display: flex;
      flex-direction: column;
      min-width: 0;
      min-height: 0;
    }

    /* ── 侧栏 ─────────────────────────────────────────────── */
    .sidebar {
      display: flex;
      flex-direction: column;
      gap: 2px;
      padding: 8px;
      overflow: auto;
      overscroll-behavior: contain;
      background: var(--wa-surface);
      border-right: 1px solid var(--wa-separator);
    }
    .sidebar__nav {
      display: flex;
      flex-direction: column;
      gap: 2px;
    }
    .nav-item {
      display: flex;
      align-items: center;
      gap: 8px;
      width: 100%;
      /* 32px 高 ≥ WCAG 2.2 的 24×24 最小指针目标。 */
      min-height: 32px;
      padding: 6px 8px;
      border: 0;
      border-radius: var(--wa-radius);
      background: transparent;
      color: var(--wa-fg);
      font: inherit;
      text-align: left;
      cursor: pointer;
    }
    .nav-item:hover {
      background: var(--wa-hover);
    }
    .nav-item[aria-current='page'] {
      background: var(--wa-accent-weak);
      color: var(--wa-accent);
      font-weight: 600;
    }
    .nav-item:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 2px;
    }
    .nav-item svg {
      flex: none;
    }
    .sidebar__label {
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
    }
    .sidebar__spacer {
      flex: 1 1 auto;
    }
    .sidebar__toggle {
      display: flex;
      align-items: center;
      gap: 6px;
      min-height: 30px;
      padding: 4px 8px;
      border: 1px solid transparent;
      border-radius: var(--wa-radius);
      background: transparent;
      color: var(--wa-muted);
      font: inherit;
      cursor: pointer;
    }
    .sidebar__toggle:hover {
      background: var(--wa-hover);
      color: var(--wa-fg);
    }

    /* ── 按钮 ─────────────────────────────────────────────── */
    .btn {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      gap: 6px;
      min-height: 30px;
      padding: 0 10px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
      /*
       * ⚠️ 按钮里的文字**不折行**：中文没有空格，浏览器可以在任意字间断行 ——
       *    被 flex 压窄时「新建文件夹」会变成竖排单列（真机截图见过）。
       *    宁可让按钮变宽、由容器换行，也不要让文案碎成一列。
       */
      white-space: nowrap;
      cursor: pointer;
      transition: background var(--wa-dur) var(--wa-ease), border-color var(--wa-dur) var(--wa-ease);
    }
    /* 顶栏的按钮不参与压缩：宁可换行，不要压扁（见 .topbar 的说明）。 */
    .topbar .btn {
      flex: 0 0 auto;
    }
    .btn:hover:not([disabled]) {
      background: var(--wa-hover);
    }
    .btn:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 2px;
    }
    .btn[disabled] {
      opacity: 0.5;
      cursor: default;
    }
    .btn--icon {
      width: 30px;
      padding: 0;
    }
    .btn--primary {
      border-color: var(--wa-accent-solid);
      background: var(--wa-accent-solid);
      color: var(--wa-on-accent);
    }
    .btn--primary:hover:not([disabled]) {
      border-color: var(--wa-accent-solid);
      background: var(--wa-accent-solid);
      filter: brightness(1.06);
    }
    .btn--danger {
      border-color: var(--wa-danger);
      color: var(--wa-danger);
    }
    .btn--danger:hover:not([disabled]) {
      background: var(--wa-danger-weak);
    }

    /* ── 顶部：搜索 / 计数 / 上传 / 新建 ───────────────────── */
    /*
     * 顶部：搜索 / 排序 / 计数 / 新建 / 上传。
     *
     * ⚠️ 必须允许换行：窄容器（手机、编辑器侧栏）里这一行放不下五个东西，
     *    不换行时 flex 会把每个按钮压到「一个字宽」——
     *    真机实测「新建文件夹」被压成竖排单列、「上传」直接被挤出可视区。
     *    换行后放不下的元素整块掉到下一行，比压扁可读得多。
     */
    .topbar {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 8px;
      row-gap: 6px;
      padding: 8px 10px;
      border-bottom: 1px solid var(--wa-separator);
      background: var(--wa-surface);
    }
    .search {
      flex: 1 1 180px;
      min-width: 120px;
      min-height: 30px;
      padding: 0 10px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
    }
    .search:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }
    .count {
      color: var(--wa-muted);
      font-size: 12px;
      white-space: nowrap;
    }
    /*
     * 排序（R15 / v0.6.0）：窄容器下只留下拉，把文字标签藏掉 ——
     * 搜索框要留住宽度（它带 min-width），排序本身靠 select 的
     * aria-label 仍有可访问名称。
     */
    .sort {
      display: flex;
      flex: 0 0 auto;
      align-items: center;
      gap: 6px;
    }
    .sort__label {
      color: var(--wa-muted);
      font-size: 12px;
      white-space: nowrap;
    }
    .sort__select {
      max-width: 132px;
      min-height: 30px;
      padding: 0 6px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
      font-size: 12px;
    }
    .sort__select:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }

    /* 上传：菜单按钮 + 两个隐藏 file input */
    .upload {
      position: relative;
    }
    .menu {
      position: absolute;
      top: calc(100% + 4px);
      right: 0;
      z-index: 20;
      display: flex;
      flex-direction: column;
      min-width: 148px;
      padding: 4px;
      border: 1px solid var(--wa-border);
      border-radius: 8px;
      background: var(--wa-bg);
      box-shadow: var(--wa-shadow);
    }
    .menu__item {
      position: relative;
      display: flex;
      align-items: center;
      gap: 8px;
      padding: 7px 8px;
      border-radius: var(--wa-radius);
      color: var(--wa-fg);
      font: inherit;
      text-align: left;
      cursor: pointer;
    }
    .menu__item:hover {
      background: var(--wa-hover);
    }
    .menu__item input {
      position: absolute;
      inset: 0;
      opacity: 0;
      cursor: pointer;
    }

    /* ── 面包屑 / 头部动作条 ──────────────────────────────── */
    .crumbs {
      display: flex;
      align-items: center;
      gap: 8px;
      flex-wrap: wrap;
      min-height: 40px;
      padding: 6px 10px;
      border-bottom: 1px solid var(--wa-separator);
    }
    .crumbs__path {
      display: flex;
      align-items: center;
      gap: 2px;
      flex-wrap: wrap;
      min-width: 0;
    }
    .crumb {
      padding: 3px 6px;
      border: 0;
      border-radius: 4px;
      background: transparent;
      color: var(--wa-muted);
      font: inherit;
      cursor: pointer;
    }
    .crumb:hover {
      background: var(--wa-hover);
      color: var(--wa-fg);
    }
    .crumb[aria-current='page'] {
      color: var(--wa-fg);
      font-weight: 600;
    }
    .crumb:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }
    .crumbs__sep {
      color: var(--wa-muted);
      font-size: 11px;
    }
    .crumbs__note {
      color: var(--wa-fg);
      font-weight: 600;
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
      max-width: 46%;
    }
    .actions {
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
      margin-left: auto;
    }

    /* ── 内容区 ───────────────────────────────────────────── */
    .content {
      flex: 1 1 auto;
      min-height: 220px;
      overflow: auto;
      /* 滚到底别把背后的宿主页面一起带着滚（触屏上是真的会一路滚走）。 */
      overscroll-behavior: contain;
    }
    .grid {
      display: grid;
      /*
       * 两行是同一件事的降级写法：
       *  - 第一行兜底（不支持 cqi 的浏览器拿到固定 118px 轨道）；
       *  - 第二行按容器宽度**连续**缩放：17cqi 让「一行能放几个」随宽度平滑变化，
       *    下限 84px（手机上再小就点不准），上限 118px（再大就稀疏）。
       *
       * ⚠️ 别退回「固定 92 / 118 两档」：那个做法在 520 / 521 的断点处
       *    会从 5 列直接掉到 3 列（真机量到过：520→5 列 93px，560→3 列 154px，
       *    宽度变大反而更稀疏）。
       */
      grid-template-columns: repeat(auto-fill, minmax(118px, 1fr));
      grid-template-columns: repeat(auto-fill, minmax(clamp(84px, 17cqi, 118px), 1fr));
      gap: 10px;
      margin: 0;
      padding: 12px;
      list-style: none;
      align-content: start;
    }
    .tile {
      min-width: 0;
    }

    /* 文件夹块：**打开**与**删除**是两个兄弟按钮（button 不能嵌套 button）。 */
    .folder {
      position: relative;
      height: 100%;
      border: 1px solid var(--wa-border);
      border-radius: 8px;
      background: var(--wa-bg);
      overflow: hidden;
    }
    .folder:hover {
      border-color: var(--wa-accent);
      background: var(--wa-hover);
    }
    .folder__open {
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 6px;
      width: 100%;
      padding: 16px 8px 12px;
      border: 0;
      background: transparent;
      color: inherit;
      font: inherit;
      cursor: pointer;
    }
    .folder__open:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: -2px;
    }
    .folder__open svg {
      color: var(--wa-accent);
    }
    .folder__name {
      max-width: 100%;
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
      font-size: 12px;
    }
    .folder__count {
      color: var(--wa-muted);
      font-size: 11px;
    }
    .folder__del {
      position: absolute;
      top: 4px;
      right: 4px;
      display: grid;
      place-items: center;
      width: 24px;
      height: 24px;
      padding: 0;
      border: 1px solid transparent;
      border-radius: 4px;
      background: transparent;
      color: var(--wa-muted);
      cursor: pointer;
      /*
       * ⚠️ 不能用 display:none —— 那会把按钮移出 Tab 序列（键盘用户点不到）。
       *     0.72 是「安静」与「看得见」的分界：再淡就跌破非文字对比 3:1
       *     （--wa-muted #616a78 在 0.72 时约 3.0:1），这里是**下限**，别往下调。
       */
      opacity: 0.72;
    }
    .folder__del:hover,
    .folder__del:focus-visible,
    .folder__del:active {
      opacity: 1;
      color: var(--wa-danger);
      background: var(--wa-danger-weak);
      border-color: var(--wa-danger);
    }
    /*
     * 焦点环单独写一条：上面那条只改配色，outline 会落回 UA 默认
     * （真机实测 0.67px auto 黑），与其余控件的 2px accent 不一致 ——
     * 键盘用户扫一眼就能看出这个按钮「不像同一套」。
     */
    .folder__del:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }

    /* 资产卡 */
    .cell {
      position: relative;
      display: block;
      width: 100%;
      height: 100%;
      padding: 0;
      border: 1px solid var(--wa-border);
      border-radius: 8px;
      background: var(--wa-bg);
      color: inherit;
      text-align: left;
      overflow: hidden;
      cursor: pointer;
      transition: border-color var(--wa-dur) var(--wa-ease), box-shadow var(--wa-dur) var(--wa-ease);
    }
    .cell:hover {
      border-color: var(--wa-accent);
    }
    .cell[aria-selected='true'] {
      border-color: var(--wa-selected-bg);
      /* 边框之外再给一圈柔光：不靠颜色**单独**表达选中（另有对勾）。 */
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
      background: var(--wa-surface-2);
    }
    .placeholder {
      display: grid;
      place-items: center;
      align-content: center;
      gap: 6px;
      width: 100%;
      aspect-ratio: 1;
      background: var(--wa-surface-2);
      color: var(--wa-muted);
      font-size: 12px;
    }
    .placeholder svg {
      color: var(--wa-accent);
    }
    .badge {
      position: absolute;
      top: 4px;
      left: 4px;
      padding: 1px 5px;
      border-radius: 4px;
      background: rgb(0 0 0 / 58%);
      color: #fff;
      font-size: 10px;
      letter-spacing: 0.02em;
    }
    .check {
      position: absolute;
      top: 4px;
      right: 4px;
      display: grid;
      place-items: center;
      width: 20px;
      height: 20px;
      border-radius: 50%;
      background: var(--wa-selected-bg);
      color: #fff;
    }
    .zoom {
      position: absolute;
      right: 4px;
      bottom: 4px;
      display: grid;
      place-items: center;
      width: 24px;
      height: 24px;
      border: 1px solid var(--wa-border);
      border-radius: 4px;
      background: var(--wa-bg);
      color: var(--wa-fg);
      cursor: zoom-in;
    }
    .zoom:hover {
      border-color: var(--wa-accent);
      color: var(--wa-accent);
    }
    .name {
      display: block;
      padding: 5px 6px;
      color: var(--wa-muted);
      font-size: 12px;
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    }

    /* ── 空态 / 错误 / 提示 / 上传清单 ────────────────────── */
    .empty,
    .status {
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 8px;
      margin: 36px 16px;
      color: var(--wa-muted);
      text-align: center;
    }
    /*
     * 空态里的上传按钮：label 包着一个透明 file input（与顶栏菜单同一套写法）。
     * ⚠️ 焦点可见性要挂在 :focus-within 上 —— 真正拿到焦点的是那个透明 input，
     *    只在 label 上画 focus 会什么都看不到。
     */
    .empty__action {
      position: relative;
      margin-top: 4px;
      overflow: hidden;
    }
    .empty__action input {
      position: absolute;
      inset: 0;
      opacity: 0;
      cursor: pointer;
    }
    .empty__action:focus-within {
      outline: 2px solid var(--wa-accent);
      outline-offset: 2px;
    }
    /*
     * 空态图标是「这里什么都没有」，不是可交互图形 ⇒ 用弱色。
     * ⚠️ 必须限定**直接子级**：写成 .empty svg 会连上传按钮里的图标一起染成灰的
     *    （按钮是主色底 + 白字，灰图标等于看不见）。
     */
    .empty > svg {
      color: var(--wa-border);
    }
    .error,
    .notice {
      margin: 10px 12px;
      padding: 8px 10px;
      border-radius: var(--wa-radius);
      font-size: 12px;
    }
    .error {
      border: 1px solid var(--wa-danger);
      background: var(--wa-danger-weak);
      color: var(--wa-danger);
    }
    .notice {
      border: 1px solid var(--wa-accent);
      background: var(--wa-accent-weak);
      color: var(--wa-accent);
    }
    .report {
      margin: 10px 12px;
      padding: 8px 10px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-surface);
      font-size: 12px;
    }
    .report__head {
      display: flex;
      align-items: center;
      gap: 8px;
      color: var(--wa-danger);
    }
    .report__head .btn {
      margin-left: auto;
    }
    .report pre {
      max-height: 96px;
      margin: 8px 0 0;
      overflow: auto;
      color: var(--wa-fg);
      font: 11px/1.5 ui-monospace, SFMono-Regular, Menlo, monospace;
      white-space: pre-wrap;
      /* 长路径 / 长文件名要能断开，但别用 break-all —— 那会连正常单词一起劈开。 */
      overflow-wrap: anywhere;
    }

    /* ── 页脚分页 ─────────────────────────────────────────── */
    .pager {
      display: flex;
      /* 窄屏放不下一整条时就换行 —— 压扁会把页码输入框挤到 0 宽。 */
      flex-wrap: wrap;
      row-gap: 6px;
      align-items: center;
      justify-content: center;
      gap: 8px;
      min-height: 42px;
      padding: 6px 10px;
      border-top: 1px solid var(--wa-separator);
      background: var(--wa-surface);
    }
    .pager__group {
      display: inline-flex;
      align-items: center;
      gap: 4px;
    }
    .pager__page {
      width: 46px;
      min-height: 26px;
      padding: 0 4px;
      border: 1px solid var(--wa-border);
      border-radius: 4px;
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
      text-align: center;
    }
    .pager__page:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }
    .pager__total {
      color: var(--wa-muted);
      font-size: 12px;
    }
    /* 只给读屏用的文本（页码变化的播报）。 */
    .visually-hidden {
      position: absolute;
      width: 1px;
      height: 1px;
      margin: -1px;
      padding: 0;
      overflow: hidden;
      clip: rect(0 0 0 0);
      white-space: nowrap;
      border: 0;
    }

    /* ── 多选操作条 ───────────────────────────────────────── */
    .selection-bar {
      position: sticky;
      bottom: 0;
      display: flex;
      align-items: center;
      gap: 8px;
      padding: 8px 10px;
      border-top: 1px solid var(--wa-accent);
      background: var(--wa-accent-weak);
    }
    .selection-bar .count {
      margin-left: 0;
      color: inherit;
    }
    .selection-bar .spacer {
      margin-left: auto;
    }

    /* ── 拖拽悬停层 ───────────────────────────────────────── */
    .dropzone {
      position: absolute;
      inset: 0;
      z-index: 30;
      display: grid;
      place-items: center;
      border: 2px dashed var(--wa-accent);
      border-radius: 8px;
      background: var(--wa-accent-weak);
      color: var(--wa-accent);
      font-size: 14px;
      pointer-events: none;
    }

    /* ── 遮罩层（预览 / 模态 / 对话框共用） ───────────────── */
    .overlay {
      position: fixed;
      inset: 0;
      /*
       * ⚠️ 必须显式给高度：inset: 0 撑开的是**布局视口**，移动端浏览器收起地址栏
       *    时它不变 ⇒ 撑满态（.modal--full）的底部会藏到地址栏 / 手势条后面。
       *    dvh 是动态视口；不认 dvh 的浏览器丢掉这行，退回 inset: 0。
       */
      height: 100dvh;
      /* z-index 分层：遮罩 2147483000；预览/对话框再高一层（见 .overlay--front）。 */
      z-index: 2147483000;
      display: grid;
      /*
       * safe：内容比视口高时退回 start。普通 center 会把顶部顶到视口外，
       * 而且滚不回来（同 .preview__stage 的理由）。
       */
      place-items: safe center;
      padding: 16px;
      /* 刘海／手势条：内边距至少让开安全区（不认 env() 的浏览器保留上一条）。 */
      padding: max(16px, env(safe-area-inset-top)) max(16px, env(safe-area-inset-right))
        max(16px, env(safe-area-inset-bottom)) max(16px, env(safe-area-inset-left));
      background: rgb(0 0 0 / 55%);
    }
    /*
     * 预览层与对话框层：必须**高于**选择器模态。
     * 同 z-index 时靠 DOM 顺序也能赢（render 里已把它们排在模态之后），
     * 但显式分层更不容易被后来的改动破坏。
     */
    .overlay--front {
      z-index: 2147483100;
    }
    .modal {
      display: flex;
      flex-direction: column;
      /* Q4：截图那套是一个「够大」的模态 —— 侧栏 + 页码都要地方。 */
      /*
       * 92vw 是「视口百分比」，而这里的可用宽度是**遮罩的内容盒**（视口 − 32
       * 内边距 − 15 滚动条）⇒ 手机上 92vw 反而更大。实测 375 下模态 345 宽、
       * 右缘 361，比可视区宽 1px；320 下宽 5px（右侧被裁）。
       * 第三个参数 100% 指的是网格区（遮罩内容盒），由它兜住。
       */
      width: min(1200px, 92vw, 100%);
      /* 两行是同一件事的降级写法：不认 dvh 的浏览器保留第一行。 */
      height: min(86vh, 860px);
      height: min(86dvh, 860px);
      max-height: 86vh;
      max-height: 86dvh;
      padding: 12px;
      border-radius: 10px;
      background: var(--wa-bg);
      box-shadow: var(--wa-shadow-lg);
      overflow: hidden;
    }
    .modal .shell {
      flex: 1 1 auto;
      min-height: 0;
    }
    /*
     * ⚠️ 模态里的 .layout 必须把 min-height 清零。
     *    .layout 有 360px 的兜底，而模态在横屏手机（667×375）里自己只有
     *    ~322px 高 ⇒ 兜底赢过 height: 100%，分页与网格底部被 .modal 的
     *    overflow: hidden 直接裁掉，而且滚不回来（真机验收可复现）。
     */
    .modal .layout {
      height: 100%;
      min-height: 0;
      max-height: none;
    }
    .modal .content {
      min-height: 0;
    }
    /*
     * 预览是**按内容自适应**的：选择器模态需要固定高度（三栏要地方），
     * 但预览如果也 860px 高，看一张小图时整块面板都是空的（真机验收看到过）。
     */
    .modal--preview {
      width: min(920px, 92vw, 100%);
      height: auto;
      max-height: 86vh;
      max-height: 86dvh;
      overflow: auto;
    }
    .modal__head {
      display: flex;
      align-items: center;
      gap: 8px;
      margin-bottom: 8px;
    }
    .modal__title {
      flex: 1 1 auto;
      /*
       * ⚠️ 预览标题是**文件名**（用户可控、无空格）。没有 min-width: 0 时
       *    flex 项的最小尺寸是内容的 min-content ⇒ 一个长文件名会把右侧
       *    工具栏整个挤出弹层（溢出被 .modal 裁掉，按钮就点不到了）。
       */
      min-width: 0;
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
      font-weight: 600;
    }
    /*
     * 标题栏里的图标按钮（关闭 / 撑满共用一个样式）。
     *
     * ⚠️ 撑满按钮**不能**复用 .modal__close：那是「关闭」的选择器 ——
     *    测试与宿主都靠它找出口按钮，混进来一个顺序更靠前的同 class 按钮，
     *    就会「点关闭却只是切了全屏」（真机验收时表现为：模态关不掉）。
     */
    .modal__btn {
      display: grid;
      place-items: center;
      width: 30px;
      height: 30px;
      padding: 0;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      cursor: pointer;
    }
    .modal__btn:hover {
      background: var(--wa-hover);
    }
    /* 关闭按钮保持既有选择器（测试与宿主都在用），只继承通用样式。 */
    .modal__close {
      /* 不再需要 margin-left: auto —— 标题的 flex: 1 已经把按钮推到右边。 */
    }
    /*
     * 撑满视口（v0.6.0）。
     *
     * 遮罩本来有 16px 内边距 ⇒ 必须一起归零，否则模态 100% 仍会溢出 32px，
     * 右侧与底部会被裁掉（真机验收最容易漏的就是这一处）。
     */
    .overlay--full {
      padding: 0;
    }
    .modal--full {
      /*
       * ⚠️ 显式 border-box（样式表顶部已有全局基线，这里保留是为了就地可读）：
       *    光写 width: 100% ＋ padding 12px 会变成「视口宽 ＋ 24px」，
       *    真机上实测溢出、右下被裁掉。
       */
      box-sizing: border-box;
      width: 100%;
      height: 100%;
      max-height: none;
      border-radius: 0;
      /*
       * 撑满态下遮罩的内边距已经归零（.overlay--full），12px 的留白只能记在这里；
       * 再叠上安全区，否则 iPhone 的刘海与手势条会压住标题和页脚按钮。
       */
      padding: calc(12px + env(safe-area-inset-top)) calc(12px + env(safe-area-inset-right))
        calc(12px + env(safe-area-inset-bottom)) calc(12px + env(safe-area-inset-left));
    }

    /* ── 预览 ─────────────────────────────────────────────── */
    /*
     * 缩放舞台：固定视口 + 滚动条。
     * ⚠️ 用 place-items: safe center —— 普通 center 在内容大于容器时会把上/左边裁掉，
     *    滚动条也拉不回来（safe 关键字让溢出时退回 start）。
     */
    .preview__stage {
      display: grid;
      place-items: safe center;
      width: 100%;
      height: min(60vh, 560px);
      height: min(60dvh, 560px);
      min-height: 220px;
      overflow: auto;
      overscroll-behavior: contain;
      border-radius: 8px;
      background: var(--wa-surface-2);
      /* 可缩放的操作暗示：未放大时是放大镜，放大后是缩小镜。 */
      cursor: zoom-in;
    }
    .preview__stage[data-zoomed='true'] {
      cursor: zoom-out;
    }
    .preview__img {
      display: block;
      max-width: 100%;
      max-height: 100%;
      object-fit: contain;
    }
    /*
     * 预览工具条：图片下方一行（导航 ＋ 缩放），居中 ——
     * 它两边挨着的就是居中的图和居中的提示文字。
     */
    .preview__tools {
      display: flex;
      align-items: center;
      justify-content: center;
      flex-wrap: wrap;
      gap: 8px;
      row-gap: 6px;
      margin-top: 8px;
    }
    .preview__zoom {
      display: inline-flex;
      align-items: center;
      gap: 4px;
    }
    /*
     * 切图控件：位置计数用等宽数字 —— 否则 9/10 跳到 10/10 时工具栏会左右抖。
     */
    .preview__nav {
      display: inline-flex;
      align-items: center;
      gap: 2px;
    }
    .preview__pos {
      min-width: 44px;
      color: var(--wa-muted);
      font-size: 12px;
      font-variant-numeric: tabular-nums;
      text-align: center;
    }
    .preview__zoom-value {
      min-width: 56px;
      font-variant-numeric: tabular-nums;
    }
    .preview video {
      display: block;
      max-width: 100%;
      max-height: 62vh;
      max-height: 62dvh;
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
    /*
     * 缩放操作提示。⚠️ 必须有**可见**文案：滚轮 + Ctrl 与双击都不是能猜出来的手势，
     * 只挂 title（原生 tooltip）等于没有 —— 用户不会去悬停一张大图等提示。
     */
    .preview__hint {
      margin: 8px 0 0;
      color: var(--wa-muted);
      font-size: 12px;
      text-align: center;
    }
    .modal__foot {
      display: flex;
      flex-wrap: wrap;
      justify-content: flex-end;
      gap: 8px;
      margin-top: 12px;
    }

    /* ── 对话框（改名 / 删除 / 移动 / 新建文件夹） ────────── */
    .dialog {
      display: flex;
      flex-direction: column;
      /* 同上：100% 兜住遮罩内容盒，别让 92vw 在手机上溢出。 */
      width: min(460px, 92vw, 100%);
      max-height: 80vh;
      max-height: 80dvh;
      padding: 16px;
      border-radius: 10px;
      background: var(--wa-bg);
      box-shadow: var(--wa-shadow-lg);
      overflow: auto;
      overscroll-behavior: contain;
    }
    .dialog__title {
      margin: 0 0 10px;
      font-size: 14px;
      font-weight: 600;
    }
    .dialog__body {
      display: flex;
      flex-direction: column;
      gap: 8px;
      min-height: 0;
    }
    .dialog__field {
      display: flex;
      flex-direction: column;
      gap: 4px;
      font-size: 12px;
      color: var(--wa-muted);
    }
    .dialog__field input {
      min-height: 32px;
      padding: 0 8px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
    }
    .dialog__field input:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }
    .dialog__error {
      margin: 0;
      padding: 6px 8px;
      border: 1px solid var(--wa-danger);
      border-radius: var(--wa-radius);
      background: var(--wa-danger-weak);
      color: var(--wa-danger);
      font-size: 12px;
    }
    .dialog__foot {
      display: flex;
      justify-content: flex-end;
      gap: 8px;
      margin-top: 12px;
    }
    .move {
      display: flex;
      flex-direction: column;
      gap: 8px;
      min-height: 0;
    }
    .move__bar {
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
    }
    .move__list {
      max-height: 260px;
      margin: 0;
      padding: 4px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      list-style: none;
      overflow: auto;
      overscroll-behavior: contain;
    }
    .move__item {
      display: flex;
      align-items: center;
      gap: 8px;
      width: 100%;
      min-height: 32px;
      padding: 4px 8px;
      border: 0;
      border-radius: 4px;
      background: transparent;
      color: var(--wa-fg);
      font: inherit;
      text-align: left;
      cursor: pointer;
    }
    .move__item:hover {
      background: var(--wa-hover);
    }
    .move__item svg {
      color: var(--wa-accent);
    }
    .move__create {
      display: flex;
      gap: 6px;
    }
    .move__create input {
      flex: 1 1 auto;
      min-height: 30px;
      padding: 0 8px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
    }

    /*
     * 触屏上「双击缩放」会带来 300ms 的点击延迟 —— 按钮类元素统一交给浏览器
     * 优化（桌面端无副作用）。输入框不加：那边双击是选词。
     */
    .btn,
    .nav-item,
    .cell,
    .crumb,
    .menu__item,
    .move__item,
    .modal__btn,
    .folder__open,
    .folder__del,
    .zoom,
    .pager__page {
      touch-action: manipulation;
    }

    /* ═══════════════════════════════════════════════════════════
     * 响应式与适配（v0.6.1）
     *
     * ⚠️ 这一整段必须留在样式表**最后**。
     *
     *    CSS 级联里同特异性只看先后，而 @container / @media **不增加特异性** ——
     *    写在基础规则前面的那条会被后面的基础规则直接盖掉，且不报错。
     *    上一版就是把 .search 的 flex 与 .sort__select 的 max-width 写在
     *    .search / .sort__select 基础规则之前，两条全静默失效（真机只表现为
     *    「窄屏怎么没按预期收」）。新增适配规则一律追加到这里。
     * ═══════════════════════════════════════════════════════════ */

    /* ── 容器 ≤ 720px：排序只留下拉 ───────────────────────── */
    @container (max-width: 720px) {
      /* 排序：窄容器只留下拉（可访问名称靠 select 的 aria-label） */
      .sort__label {
        display: none;
      }
      .sort__select {
        max-width: 112px;
      }
    }

    /*
     * ── 容器 ≤ 560px：侧栏收成 52px 图标列 ─────────────────
     *
     * ⚠️ 阈值是 **560**，不是 720。
     *
     * 真机实测（2026-11-22，768×1024 的模态宽 707）：图标轨下
     * 侧栏标签与折叠按钮都是 display:none
     * ⇒ 561–720 这一整段既没有文字标签、也没有展开入口；而触屏没有悬停，
     *   nav-item 的 title 提示等于不存在，用户只能靠图标猜。
     *   这一档其实放得下：176px 带文字侧栏 ＋ 内容区 ~500（够 4 列）。
     *
     * ⇒ 图标轨只在真正没地方的时候用；≤520 还会再降级成底部图标条。
     */
    @container (max-width: 560px) {
      .layout {
        grid-template-columns: 52px minmax(0, 1fr);
      }
      .layout[data-sidebar='false'] {
        grid-template-columns: minmax(0, 1fr);
      }
      .sidebar__label,
      .sidebar__toggle-label {
        display: none;
      }
      /*
       * 收成固定 52px 之后，「收起 / 展开」点了不会有任何变化（宽度已被本查询
       * 钉死）—— 留着就是一个能点、但什么都不做的控件。直接收掉。
       */
      .sidebar__toggle {
        display: none;
      }
    }

    /*
     * ── 容器 561–720px：带文字侧栏与顶栏共存的折中 ─────────
     *
     * 侧栏恢复成 176px 之后，顶栏可用宽度比图标轨少了 124px。
     * 实测（2026-11-22，模态宽 616）：换行按**基础宽度**算，不按 grow 之后算 ——
     *   搜索 180（flex-basis）＋ 排序 112（max-width）＋ 新建 37 ＋ 上传 93 ＋ 间距 24
     *   ＝ 446，比可用的 439 只多 7px ⇒ 上传被挤到第二行，那一行只有它一个按钮。
     * ⇒ 把搜索的 flex-basis 压到 130（它仍会长满剩余空间），一行需要 396。
     */
    @container (min-width: 561px) and (max-width: 720px) {
      .topbar .btn__label {
        display: none;
      }
      .search {
        flex: 1 1 130px;
      }
    }
    /*
     * 605–661 是唯一「必须一行且放不下计数」的窄段：
     *   搜索 130 ＋ 排序 112 ＋ 新建 37 ＋ 上传 93 ＋ 间距 24 ＝ 396 ⇒ 刚好；
     *   带上计数（56）就要 452，可用只有 ~405–460 ⇒ 会把上传挤下去。
     * 561–604 走的是两行（下面那条），第二行富裕，计数照常显示。
     */
    @container (min-width: 605px) and (max-width: 661px) {
      .count {
        display: none;
      }
    }
    /*
     * 561–604 这一段连「排序 ＋ 新建 ＋ 上传」都塞不进同一行 ⇒ 让搜索独占一行，
     * 剩下三个按钮均分为第二行（与 ≤480 的手机口径一致），别留下一个孤零零的换行。
     */
    @container (min-width: 561px) and (max-width: 604px) {
      .search {
        flex: 1 1 100%;
      }
    }

    /* ── 容器 ≤ 560px：搜索独占一行，计数让位 ─────────────── */
    @container (max-width: 560px) {
      /*
       * 顶栏压一档：把「新建文件夹」收成纯图标。
       *
       * 带文字时这一项占 112px。320 视口的模态里第二行是「排序 96 ＋ 新建 112 ＋
       * 上传 93 ＋ 间距 12 = 313」，而可用宽度只有 303 —— 差 10px 就把上传挤到第三行；
       * 收成图标只占 41px，整行 242，从三行回到两行。481–560 这一段也因此能并成一行。
       * 可访问名称靠 aria-label，视觉提示靠 title。
       */
      .topbar .btn__label {
        display: none;
      }
      /*
       * 用 visually-hidden 而不是 display:none —— 它是 role="status" 的 live
       * region，从 DOM 里藏掉会让读屏用户彻底听不到「共 N 项」。这里只是视觉让位。
       */
      .count {
        position: absolute;
        width: 1px;
        height: 1px;
        margin: -1px;
        overflow: hidden;
        clip-path: inset(50%);
        white-space: nowrap;
      }
      /*
       * 已选动作条：名字独占一行，按钮整行右对齐。
       *
       * 屏窄时它和面包屑抢同一行，会断成「名字＋选择＋眼睛」＋「下载＋改名＋移动＋删除」
       * 这种参差的两截（真机 372px 宽实测：只差 24px 就能排成一行）。
       * 既然一行放不下，就明确切成「名字 / 按钮」两段，别让按钮在两行之间漂。
       *
       * ⚠️ 只作用于**单选动作条**（.actions--selection）。搜索态的 .actions 里只有
       *    一个「清除搜索」，同样套用会把一行拆成两行，纯属浪费。
       */
      .actions--selection {
        flex: 1 1 100%;
        margin-left: 0;
        justify-content: flex-end;
      }
      .actions--selection .crumbs__note {
        flex: 1 1 100%;
        min-width: 0;
        max-width: none;
      }
      /* 危险动作拉开一点（触屏更容易误点）。 */
      .actions--selection .btn--danger {
        margin-left: 4px;
      }
    }

    /* ── 容器 ≤ 480px：搜索独占一行 ───────────────────────── */
    /*
     * 阈值放在 480 而不是 560：图标化之后，481–560 这一段「搜索 ＋ 排序 ＋ 新建 ＋
     * 上传」是 408px，塞进 465px 的内容宽仍有一行；再窄下去就会把上传挤成孤零零
     * 一行（比搜索窄一点难看得多），所以从 480 以下改成两行。
     */
    @container (max-width: 480px) {
      /* 搜索框是最常用的入口，窄容器里值得一整行 */
      .search {
        flex: 1 1 100%;
      }
    }

    /* ── 容器 ≤ 520px（手机竖屏）：分类列改底部图标条 ─────── */
    @container (max-width: 520px) {
      /*
       * 52px 的图标列在 320 宽的屏上吃掉近 1/5 的内容宽度，网格只能排一列
       * （真机：320px 下每格 245px，一张图占满整行）。改成底部一条图标条，
       * 整宽还给网格 —— 顺带落在手机上拇指够得着的位置。
       */
      .layout,
      .layout[data-collapsed='true'] {
        grid-template-columns: minmax(0, 1fr);
        grid-template-rows: minmax(0, 1fr) auto;
      }
      .layout[data-sidebar='false'] {
        grid-template-rows: minmax(0, 1fr);
      }
      .main {
        order: 1;
      }
      .sidebar {
        order: 2;
        flex-direction: row;
        align-items: center;
        gap: 6px;
        padding: 4px 8px;
        overflow-x: auto;
        overflow-y: hidden;
        border-right: 0;
        border-top: 1px solid var(--wa-separator);
      }
      .sidebar__nav {
        flex: 1 1 auto;
        flex-direction: row;
        /* 居中而不是撑满：分类数是宿主配的，只有 2 项时撑满会变成两个巨块。 */
        justify-content: center;
        gap: 6px;
      }
      .sidebar__spacer {
        display: none;
      }
      /* 固定 48px 一档（命中区 48×32，触屏再涨），条数多了一整条横向滚动。 */
      .nav-item {
        flex: 0 0 auto;
        width: 48px;
        min-width: 48px;
        justify-content: center;
        padding: 6px;
      }
      /* 轨道由 .grid 里的 cqi 规则连续缩放，这里只收紧留白。 */
      .grid {
        gap: 8px;
        padding: 10px;
      }
      .topbar {
        padding: 8px;
      }
      .crumbs {
        padding: 6px 8px;
      }
      .pager {
        gap: 6px;
        padding: 6px 8px;
      }
      /*
       * 文件名在 ~92px 的格子里一行只放得下 6–7 个字，而触屏没有悬停可以看全名
       * ⇒ 手机上放成两行，同样的格宽多看一倍信息。
       */
      .name {
        display: -webkit-box;
        -webkit-box-orient: vertical;
        -webkit-line-clamp: 2;
        white-space: normal;
        overflow-wrap: anywhere;
        line-height: 1.35;
      }
      /* 扩展名角标在缩略图上本来就小，10px 在手机上几乎看不清。 */
      .badge {
        padding: 1px 6px;
        font-size: 11px;
      }
    }

    /* ── 容器 ≤ 400px（窄手机 / 分栏里的窄侧栏）──────────── */
    @container (max-width: 400px) {
      .grid {
        gap: 6px;
        padding: 8px;
      }
      .sort__select {
        max-width: 96px;
      }
      /*
       * 间距从 8 收到 6：顶栏在这样的宽度上本来就差几像素就能少占一行
       * （375 屏的模态里 8px ⇒ 上传单独一行，6px ⇒ 与排序/新建并排）。
       */
      .topbar {
        gap: 6px;
        row-gap: 6px;
      }
      .crumbs__note {
        max-width: 100%;
      }
    }

    /* ── 视口 ≤ 640px：标题栏保持一行，舞台收一档 ─────────── */
    /*
     * 导航与缩放已经挪到图片下方（见 .preview__tools），标题栏只剩
     * 「标题 ＋ 关闭」——标题自己会省略，不用再强制独占一行。
     */
    @media (max-width: 640px) {
      /*
       * 舞台若仍是 60dvh，页脚按钮会被顶到弹层外
       * （实测 320×568 下要滚才看得到「取消 / 使用」）⇒ 手机上收到 44dvh。
       */
      .preview__stage {
        height: min(44vh, 420px);
        height: min(44dvh, 420px);
      }
    }

    /* ── 视口高度 ≤ 480px（横屏手机 / 被压扁的窗口）──────── */
    @media (max-height: 480px) {
      /*
       * 360 / 220 的兜底在矮视口里会把内容顶出容器（.layout 有 overflow: hidden，
       * 分页与网格底部直接被裁掉，且滚不回来）。
       */
      .layout {
        min-height: 0;
      }
      .content {
        min-height: 0;
      }
      .overlay {
        padding: 8px;
      }
      /* 撑满态不吃遮罩内边距，安全区由 .modal--full 自己让。 */
      .overlay--full {
        padding: 0;
      }
      .preview__stage {
        min-height: 140px;
      }
    }

    /* ── 触控设备（手机 / 平板 / 触屏本）───────────────────── */
    /*
     * 判据用 pointer（**主**输入）而不是 any-pointer：带触摸屏的 Windows 本
     * 很常见，any-pointer 会让「用鼠标的人」也拿到 38px 的按钮 —— 那是拿
     * 桌面密度去换一个他用不到的好处。主输入是手指时才放大。
     */
    @media (pointer: coarse) {
      /*
       * 鼠标下 30px 的按钮刚好，手指就不行了。WCAG 2.2 的下限是 24×24，
       * 但那是「允许的最小值」，不是「好点的值」—— 统一抬到 38px。
       */
      .btn {
        min-height: 38px;
        padding: 0 12px;
      }
      .btn--icon {
        width: 38px;
        /*
         * ⚠️ 必须重申 padding: 0。本块前面的 .btn 设了 0 12px，同特异性下
         *    它排在基础规则 .btn--icon 之后 ⇒ 图标按钮会被撑成 38+24px。
         */
        padding: 0;
      }
      .nav-item {
        min-height: 40px;
      }
      .search,
      .sort__select {
        min-height: 38px;
      }
      .modal__btn {
        width: 38px;
        height: 38px;
      }
      .pager__page {
        min-height: 34px;
      }
      .move__item {
        min-height: 38px;
      }
      .dialog__field input,
      .move__create input {
        min-height: 38px;
      }
      .menu__item {
        padding: 10px;
      }
      .crumb {
        padding: 6px 8px;
      }
      /*
       * 触屏没有 hover：删除不能等悬停才显形，命中区也要够大。
       * 但不给满不透明度 —— 满值是「这格最抢眼的东西」，而它只是次要动作；
       * 0.85 仍在 3:1 之上（约 3.9:1），按下（:active）才升到满值。
       */
      .folder__del {
        top: 2px;
        right: 2px;
        width: 32px;
        height: 32px;
        opacity: 0.85;
      }
      .zoom {
        width: 30px;
        height: 30px;
      }
      /*
       * 窄格里的类型标签会被上面那个 30px 预览按钮压住。
       *
       * 真机实测（390 视口、89px 格、4 列）：label 与按钮相交 2×15px，
       * 音频 / 文档 / 视频三种占位卡全部中招 —— 标签右缘被按钮边框切掉，
       * 而「这个文件到底是什么类型」正是用户扫这排格子时最需要读的字。
       *
       * 把内容整体上移（gap 6→4、底部留 34px），实测清出 3px。
       *
       * ⚠️ 只上移还不够：图标会顶到左上角的 WAV/PDF/MP4 徽标底下（实测新重叠
       *    18px）。那枚徽标在触屏占位卡上是第三份重复信息 —— 文件名自带扩展名
       *    （demo-doc.pdf），类型标签也写了「文档」⇒ 这里直接不显示它。
       *    图片卡不在此列：徽标压在缩略图上，不与任何文字抢位置。
       */
      .placeholder {
        gap: 4px;
        padding-bottom: 34px;
      }
      .thumb:has(.placeholder) .badge {
        display: none;
      }
      /*
       * iOS Safari 的输入框字号 < 16px 会在聚焦时把整页放大，而且退不回去
       * （桌面用的 13px 在触屏上必须抬到 16px，这不是美观问题）。
       */
      .search,
      .sort__select,
      .pager__page,
      .dialog__field input,
      .move__create input {
        font-size: 16px;
      }
    }

    /*
     * 强制颜色（Windows 高对比 / forced-colors: active）。
     *
     * 系统会把 color / background-color / border-color 一律改写成系统色 ⇒
     * 选中态原本靠「蓝边 + 淡蓝柔光 + 蓝底对勾」表达，真机实测三项全被吞掉：
     * 选中卡与未选中卡的 border/bg 计算值完全相同（rgb(0,0,0) / 白），
     * box-shadow 直接变 none，只剩一枚 20px 的对勾。当前分类
     * .nav-item[aria-current] 同样失去标记（底色没了，与别的分类一模一样）。
     *
     * ⇒ 用系统色 SelectedItem 画内轮廓，把「哪个被选中 / 现在在哪一类」补回来。
     *   不改任何色值：forced-colors 下作者色值本来就是无效的。
     *   面包屑末级不用管 —— 它靠 font-weight 600 区分，字重不会被系统色吞掉。
     */
    @media (forced-colors: active) {
      .cell[aria-selected='true'],
      .nav-item[aria-current='page'] {
        outline: 2px solid SelectedItem;
        outline-offset: -2px;
      }
      /* 蓝底会被强制成 Canvas ⇒ 对勾悬空；补一圈系统色描边把它兜住。 */
      .check {
        border: 1px solid CanvasText;
      }
    }

    /* 尊重系统的「减少动态效果」。 */
    @media (prefers-reduced-motion: reduce) {
      .btn,
      .cell {
        transition: none;
      }
    }
  `

  private renderSidebar(): TemplateResult | typeof nothing {
    if (!this.showSidebar) return nothing
    const t = this.t
    const collapsed = this.sidebarCollapsed
    return html`<aside class="sidebar" aria-label=${t.sidebarLabel}>
      <nav class="sidebar__nav">
        ${this.categories.map((category) => {
          const active = this.activeCategory === String(category.value)
          return html`<button
            class="nav-item"
            type="button"
            aria-current=${active ? 'page' : nothing}
            title=${category.label}
            @click=${() => this.setCategory(category.value)}
          >
            ${icon(category.icon, 18)}<span class="sidebar__label">${category.label}</span>
          </button>`
        })}
      </nav>
      <span class="sidebar__spacer"></span>
      <button
        class="sidebar__toggle"
        type="button"
        aria-label=${collapsed ? t.expandSidebar : t.collapseSidebar}
        aria-expanded=${collapsed ? 'false' : 'true'}
        title=${collapsed ? t.expandSidebar : t.collapseSidebar}
        @click=${() => (this.sidebarCollapsed = !collapsed)}
      >
        ${icon(collapsed ? 'chevronRight' : 'chevronsLeft', 18)}
        <span class="sidebar__toggle-label">${collapsed ? t.expandSidebar : t.collapseSidebar}</span>
      </button>
    </aside>`
  }

  private renderTopbar(): TemplateResult {
    const t = this.t
    return html`<div class="topbar">
      <input
        class="search"
        type="search"
        placeholder=${t.searchPlaceholder}
        aria-label=${t.searchLabel}
        @input=${this.onSearchInput}
      />
      <div class="sort">
        <span class="sort__label" aria-hidden="true">${t.sortLabel}</span>
        <select class="sort__select" aria-label=${t.sortLabel} @change=${this.onSortChange}>
          ${this.sortOptions.map(
            (option) =>
              html`<option value=${option.value} ?selected=${option.value === this.sortValue}>
                ${option.label}
              </option>`,
          )}
        </select>
      </div>
      <span class="count" role="status" aria-live="polite"
        >${this.uploading
          ? formatMessage(t.uploadProgress, { done: this.uploadDone, total: this.uploadTotal })
          : this.loading
            ? t.loading
            : formatMessage(t.count, { total: this.total })}</span
      >
      ${this.uploading
        ? html`<button class="btn" type="button" @click=${() => this.cancelUpload()}>
            ${icon('close', 14)}<span>${t.cancelUpload}</span>
          </button>`
        : nothing}
      ${this.allowManage
        ? html`<button
            class="btn btn--new-folder"
            type="button"
            aria-label=${t.newFolder}
            title=${t.newFolder}
            @click=${() => this.openCreateFolder()}
          >
            ${icon('folderPlus')}<span class="btn__label">${t.newFolder}</span>
          </button>`
        : nothing}
      ${this.allowUpload ? this.renderUpload() : nothing}
    </div>`
  }

  /** 上传按钮 + 菜单（文件上传 / 文件夹上传）。 */
  private renderUpload(): TemplateResult {
    const t = this.t
    return html`<div class="upload">
      <button
        class="btn btn--primary"
        type="button"
        ?disabled=${this.uploading}
        aria-haspopup="menu"
        aria-expanded=${this.uploadMenuOpen ? 'true' : 'false'}
        @click=${() => (this.uploadMenuOpen = !this.uploadMenuOpen)}
      >
        ${icon('upload')}<span>${this.uploading ? t.uploading : t.upload}</span>${icon('chevronDown', 14)}
      </button>
      ${this.uploadMenuOpen
        ? html`<div class="menu" role="menu">
            <label class="menu__item" role="menuitem">
              ${icon('document')}<span>${t.uploadFile}</span>
              <input
                type="file"
                multiple
                accept=${this.uploadAccept()}
                ?disabled=${this.uploading}
                @change=${this.onUploadPicked}
              />
            </label>
            <label class="menu__item" role="menuitem">
              ${icon('folder')}<span>${t.uploadFolder}</span>
              <input
                type="file"
                webkitdirectory
                ?disabled=${this.uploading}
                @change=${this.onFolderPicked}
              />
            </label>
          </div>`
        : nothing}
    </div>`
  }

  /** 面包屑（搜索态换成「搜索 xxx」）。 */
  private renderCrumbs(): TemplateResult {
    const t = this.t
    if (this.query) {
      return html`<div class="crumbs">
        <span class="crumbs__note">${formatMessage(t.searching, { q: this.query })}</span>
        <div class="actions">
          <button class="btn" type="button" @click=${() => this.clearSearch()}>
            ${icon('close', 14)}<span>${t.clearSearch}</span>
          </button>
        </div>
      </div>`
    }
    const parts = splitFolder(this.folder)
    return html`<div class="crumbs">
      <nav class="crumbs__path" aria-label=${t.breadcrumbRoot}>
        <button
          class="crumb"
          type="button"
          aria-current=${parts.length ? nothing : 'page'}
          @click=${() => this.enterFolder('')}
        >
          ${t.breadcrumbRoot}
        </button>
        ${parts.map(
          (name, index) => html`<span class="crumbs__sep" aria-hidden="true">/</span>
            <button
              class="crumb"
              type="button"
              aria-current=${index === parts.length - 1 ? 'page' : nothing}
              @click=${() => this.enterFolder(parts.slice(0, index + 1).join('/'))}
            >
              ${name}
            </button>`,
        )}
      </nav>
      ${this.renderActions()}
    </div>`
  }

  /** 选中后的头部动作条（Q9：选择 / 查看 / 下载 ＋ 管理态三项）。 */
  private renderActions(): TemplateResult | typeof nothing {
    if (this.multiActive) return nothing
    const asset = this.selectedAsset
    if (!asset) return nothing
    const t = this.t
    return html`<div
      class="actions actions--selection"
      role="toolbar"
      aria-label=${formatMessage(t.selectedOne, { name: asset.filename })}
    >
      <span class="crumbs__note" title=${asset.filename}
        >${formatMessage(t.selectedOne, { name: asset.filename })}</span
      >
      <button class="btn btn--primary" type="button" @click=${() => this.pick(asset)}>
        ${icon('check', 14)}<span>${t.choose}</span>
      </button>
      <button
        class="btn btn--icon"
        type="button"
        aria-label=${t.view}
        title=${t.view}
        @click=${(event: Event) => this.openPreview(asset, event)}
      >
        ${icon('eye')}
      </button>
      <button
        class="btn btn--icon"
        type="button"
        aria-label=${t.download}
        title=${t.download}
        @click=${() => this.download(asset)}
      >
        ${icon('download')}
      </button>
      ${this.allowManage
        ? html`<button class="btn btn--icon" type="button" aria-label=${t.rename} title=${t.rename} @click=${() => this.openRename()}>
              ${icon('pencil')}
            </button>
            <button class="btn btn--icon" type="button" aria-label=${t.move} title=${t.move} @click=${() => void this.openMove()}>
              ${icon('move')}
            </button>`
        : nothing}
      ${this.allowManage && this.canDelete
        ? html`<button class="btn btn--icon btn--danger" type="button" aria-label=${t.remove} title=${t.remove} @click=${() => void this.askDelete()}>
            ${icon('trash')}
          </button>`
        : nothing}
    </div>`
  }

  private renderFolderTile(folder: Folder, index: number): TemplateResult {
    const t = this.t
    const name = folder.name ?? folder.path.split('/').filter(Boolean).pop() ?? folder.path
    return html`<li class="tile">
      <div class="folder">
        <button
          class="folder__open"
          type="button"
          tabindex=${index === this.activeIndex ? 0 : -1}
          title=${folder.path}
          @focus=${() => (this.activeIndex = index)}
          @click=${() => this.enterFolder(folder.path)}
        >
          ${icon('folder', 34)}
          <span class="folder__name">${name}</span>
          <span class="folder__count">${formatMessage(t.folderCount, { count: folder.asset_count })}</span>
        </button>
        ${this.allowManage
          ? html`<button
              class="folder__del"
              type="button"
              aria-label=${formatMessage(t.removeFolder, { name })}
              title=${formatMessage(t.removeFolder, { name })}
              @click=${() => this.openRemoveFolder(folder)}
            >
              ${icon('trash', 14)}
            </button>`
          : nothing}
      </div>
    </li>`
  }

  private renderCell(asset: Asset, index: number): TemplateResult {
    const t = this.t
    const selected = this.selectedIds.includes(asset.id)
    const multi = this.multiActive
    // 单选与多选都用 aria-selected：头部动作条就是「选中什么就操作什么」。
    const tileIndex = this.folders.length + index
    const ext = extOf(asset.filename)
    return html`<li class="tile">
      <button
        class="cell"
        type="button"
        tabindex=${tileIndex === this.activeIndex ? 0 : -1}
        aria-selected=${selected ? 'true' : 'false'}
        aria-multiselectable=${multi ? 'true' : nothing}
        title=${asset.filename}
        @focus=${() => (this.activeIndex = tileIndex)}
        @click=${() => this.onCellClick(asset, index)}
        @dblclick=${() => this.onCellDblClick(asset)}
      >
        <span class="thumb">
          ${asset.kind === 'image'
            ? html`<img src=${this.mediaUrl(thumbnailOf(asset))} alt=${altOf(asset)} loading="lazy" />`
            : html`<span class="placeholder" data-kind=${asset.kind}>
                ${icon(kindIcon(asset.kind), 26)}
                <span class="kind-label">${kindLabelOf(asset.kind, t.kinds)}</span>
              </span>`}
          ${ext ? html`<span class="badge" aria-hidden="true">${ext}</span>` : nothing}
          ${selected ? html`<span class="check" aria-hidden="true">${icon('check', 12)}</span>` : nothing}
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
          >
            ${icon('eye', 14)}
          </span>
        </span>
        <span class="name">${asset.filename}</span>
      </button>
    </li>`
  }

  private renderGrid(): TemplateResult {
    const t = this.t
    return html`<ul class="grid" role="list" aria-label=${t.gridLabel} @keydown=${this.onGridKeydown}>
      ${this.folders.map((folder, index) => this.renderFolderTile(folder, index))}
      ${this.items.map((asset, index) => this.renderCell(asset, index))}
    </ul>`
  }

  private renderContent(): TemplateResult {
    const t = this.t
    const empty = !this.folders.length && !this.items.length
    return html`<div class="content">
      ${this.errorText ? html`<p class="error" role="alert">${this.errorText}</p>` : nothing}
      ${this.noticeText ? html`<p class="notice" role="status" aria-live="polite">${this.noticeText}</p>` : nothing}
      ${this.uploadFailures.length
        ? html`<div class="report">
            <div class="report__head">
              <span>${formatMessage(t.reportTitle, { count: this.uploadFailures.length })}</span>

              <button class="btn btn--primary" type="button" @click=${() => void this.retryFailed()}>
                ${icon('refresh', 14)}<span>${t.retryFailed}</span>
              </button>              <button class="btn" type="button" @click=${() => void this.copyReport()}>
                ${icon('copy', 14)}<span>${t.copyReport}</span>
              </button>
            </div>
            <pre>${this.uploadFailures.join('\n')}</pre>
          </div>`
        : nothing}
      ${empty
        ? html`<p class="empty">
            ${icon(this.folder ? 'folder' : 'image', 28)}
            <span>${this.folder ? t.emptyFolder : t.empty}</span>
            ${/*
             * 空态直接给一个上传入口：否则用户得把视线挪回顶栏、再展开菜单，
             * 而这里正是「什么都没有、下一步只能上传」的时刻。
             * 搜索无结果时不出现 —— 那不是「空文件夹」，传进去也不解决。
             */ ''}
            ${this.allowUpload && !this.query
              ? html`<label class="btn btn--primary empty__action">
                  ${icon('upload', 14)}<span>${t.emptyAction}</span>
                  <input type="file" multiple accept=${this.uploadAccept()} @change=${this.onUploadPicked} />
                </label>`
              : nothing}
          </p>`
        : html`${this.renderGrid()} ${this.renderSelectionBar()}`}
      ${this.loading && empty ? html`<p class="status">${t.loading}</p>` : nothing}
    </div>`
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

  /**
   * 页脚分页。
   *
   * 设计取舍（2026-11-21 用户反馈「分页效果不太好」后重做）：
   * - **只有一页时整条不渲染** —— 一排禁用按钮 ＋ 最右边一个空的跳页框，看着像坏了；
   * - 页码从「最右边孤零零的空输入框」挪到**中间**，与上一页/下一页同一组（CKBox 的做法），
   *   并且**预填当前页**而不是留空当占位符；
   * - 页脚不再重复「共 N 项」：顶栏已经有同一个数，两遍只是噪音；
   * - 整组**居中**，不再「左信息右按钮」地拉成一条空荡荡的横线。
   */
  private renderPager(): TemplateResult | typeof nothing {
    const t = this.t
    const pages = this.pages
    // 单页没有可翻的东西 ⇒ 整条收掉，把高度还给网格。
    if (pages <= 1) return nothing
    const page = this.pageIndex
    return html`<footer class="pager">
      <span class="visually-hidden" role="status" aria-live="polite"
        >${formatMessage(t.pagerInfo, { page: page + 1, pages })}</span
      >
      <div class="pager__group">
        <button
          class="btn btn--icon"
          type="button"
          aria-label=${t.firstPage}
          title=${t.firstPage}
          ?disabled=${page <= 0}
          @click=${() => this.goPage(0)}
        >
          ${icon('chevronsLeft', 14)}
        </button>
        <button
          class="btn btn--icon"
          type="button"
          aria-label=${t.prevPage}
          title=${t.prevPage}
          ?disabled=${page <= 0}
          @click=${() => this.goPage(page - 1)}
        >
          ${icon('chevronLeft', 14)}
        </button>
        <input
          class="pager__page"
          type="text"
          inputmode="numeric"
          aria-label=${t.jumpTo}
          .value=${String(page + 1)}
          @keydown=${(event: KeyboardEvent) => {
            if (event.key !== 'Enter') return
            const input = event.currentTarget as HTMLInputElement
            const wanted = Number.parseInt(input.value, 10)
            if (!Number.isFinite(wanted)) {
              input.value = String(this.pageIndex + 1)
              return
            }
            const target = Math.min(Math.max(0, wanted - 1), pages - 1)
            /*
             * ⚠️ 先回填再翻页。`goPage(target)` 在 `target === 当前页` 时会提前 return
             *    （不触发重渲染）—— 那样输入框会留着用户敲的越界值（真机验到过：敲 99
             *    停在末页时，框里显示 99 而实际还在第 2 页）。
             */
            input.value = String(target + 1)
            this.goPage(target)
          }}
          @blur=${(event: Event) => {
            // 没按回车就离开 ⇒ 回到当前页（别留下一个「看起来生效了」的假页码）
            ;(event.currentTarget as HTMLInputElement).value = String(this.pageIndex + 1)
          }}
        />
        <span class="pager__total">/ ${pages}</span>
        <button
          class="btn btn--icon"
          type="button"
          aria-label=${t.nextPage}
          title=${t.nextPage}
          ?disabled=${page >= pages - 1}
          @click=${() => this.goPage(page + 1)}
        >
          ${icon('chevronRight', 14)}
        </button>
        <button
          class="btn btn--icon"
          type="button"
          aria-label=${t.lastPage}
          title=${t.lastPage}
          ?disabled=${page >= pages - 1}
          @click=${() => this.goPage(pages - 1)}
        >
          ${icon('chevronsRight', 14)}
        </button>
      </div>
    </footer>`
  }

  /**
   * 图片预览的缩放控件。
   *
   * 100% ＝ **适应窗口**（不是自然像素）—— 理由见 `PREVIEW_ZOOM_MIN` 的注释。
   * 中间那个百分比按钮**就是重置键**（点回 100%），比再塞一个「1:1」图标更省地方。
   */
  private renderZoomControls(): TemplateResult {
    const t = this.t
    const percent = Math.round(this.previewZoom * 100)
    return html`<div class="preview__zoom" role="group" aria-label=${t.zoomLabel}>
      <button
        class="btn btn--icon"
        type="button"
        aria-label=${t.zoomOut}
        title=${t.zoomOut}
        ?disabled=${percent <= PREVIEW_ZOOM_MIN * 100}
        @click=${() => this.setPreviewZoom(this.previewZoom - PREVIEW_ZOOM_STEP)}
      >
        ${icon('minus', 14)}
      </button>
      <button
        class="btn preview__zoom-value"
        type="button"
        aria-label=${t.zoomReset}
        title=${t.zoomReset}
        @click=${() => this.setPreviewZoom(1)}
      >
        ${percent}%
      </button>
      <button
        class="btn btn--icon"
        type="button"
        aria-label=${t.zoomIn}
        title=${t.zoomIn}
        ?disabled=${percent >= PREVIEW_ZOOM_MAX * 100}
        @click=${() => this.setPreviewZoom(this.previewZoom + PREVIEW_ZOOM_STEP)}
      >
        ${icon('plus', 14)}
      </button>
    </div>`
  }

  /**
   * 预览层的「上一张 / 下一张」。
   *
   * ⚠️ 只在**真有别的东西可切**时出现：本页只有一张图、但还有别的页 ⇒ 照样出现
   *    （否则键盘能跨页、鼠标只能干瞪眼）。
   * ⚠️ 首尾禁用的判据必须把**页码**算进去：本页最后一张 + 后面还有页 ⇒ 不该禁用。
   */
  private renderPreviewNav(): TemplateResult | typeof nothing {
    const images = this.previewImages
    const page = this.pageIndex
    const pages = this.pages
    if (images.length <= 1 && pages <= 1) return nothing
    const index = this.previewImageIndex
    const atFirst = index <= 0 && page <= 0
    const atLast = index >= images.length - 1 && page >= pages - 1
    const t = this.t
    return html`<div class="preview__nav" role="group" aria-label=${t.previewNav}>
      <button
        class="btn btn--icon"
        type="button"
        aria-label=${t.previewPrev}
        title=${t.previewPrev}
        ?disabled=${atFirst}
        @click=${() => void this.stepPreview(-1)}
      >
        ${icon('chevronLeft', 16)}
      </button>
      <span class="preview__pos" aria-live="polite">${index + 1} / ${images.length}</span>
      <button
        class="btn btn--icon"
        type="button"
        aria-label=${t.previewNext}
        title=${t.previewNext}
        ?disabled=${atLast}
        @click=${() => void this.stepPreview(1)}
      >
        ${icon('chevronRight', 16)}
      </button>
    </div>`
  }

  /** 大图预览层。 */
  private renderPreview(asset: Asset): TemplateResult {
    const t = this.t
    /** 能切图吗（只有图片有多张时才有意义）。 */
    // 本页只有一张也算「可切」——只要还有别的页（跨页切图）。
    const navable = asset.kind === 'image' && (this.previewImages.length > 1 || this.pages > 1)
    return html`<div
      class="overlay overlay--front"
      @keydown=${(event: KeyboardEvent) => {
          if (event.key === 'Escape') {
          event.stopPropagation()
          this.closePreview()
          return
        }
        /*
         * ← → 切图**只对图片生效**：视频的左右键是播放器的快进 / 快退，
         * 抢过来会让人以为「视频拖不动」。
         */
        if (!navable) return
        if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
        event.preventDefault()
        event.stopPropagation()
        void this.stepPreview(event.key === 'ArrowLeft' ? -1 : 1)
      }}
      @mousedown=${this.onOverlayMouseDown}
    >
      <div class="modal modal--preview" role="dialog" aria-modal="true" aria-label=${formatMessage(t.preview, { name: asset.filename })} tabindex="-1">
        <div class="modal__head">
          <!-- 标题会按宽度省略，title 兜住完整文件名（触屏上没有悬停，但桌面有）。 -->
          <span class="modal__title" title=${asset.filename}>${asset.filename}</span>
          <button class="modal__btn modal__close" type="button" aria-label=${t.close} title=${t.close} @click=${() => this.closePreview()}>
            ${icon('close', 16)}
          </button>
        </div>
        <div class="preview">
          ${renderPreviewBody(asset, this.mediaUrl(asset.url), {
            style: this.previewImgStyle(),
            zoomed: this.previewZoom !== 1,
            onLoad: this.onPreviewImageLoad,
            onWheel: this.onPreviewWheel,
            onDoubleClick: () => this.togglePreviewZoom(),
          })}
          ${/*
           * ⚠️ 导航与缩放放在**图片下方**，不放标题栏。
           *    手机上标题栏里塞「标题 ＋ 上一张/计数/下一张 ＋ 缩放三个 ＋ 关闭」，
           *    一行根本放不下 ⇒ 标题独占一行、控件再折一行，顶部 96px 全是 chrome
           *    （真机实测）。挪到图下后标题栏只剩一行，而且这些控件就挨着它们
           *    操作的那张图。
           */ ''}
          ${asset.kind === 'image' || navable
            ? html`<div class="preview__tools">
                ${navable ? this.renderPreviewNav() : nothing}
                ${asset.kind === 'image' ? this.renderZoomControls() : nothing}
              </div>`
            : nothing}
          ${asset.kind === 'image'
            ? html`<p class="preview__hint">${t.zoomHint}${navable ? t.previewNavHint : ''}</p>`
            : nothing}
          <p class="preview__meta">
            ${asset.mime ?? asset.kind}${asset.width ? ` · ${asset.width}×${asset.height ?? '?'}` : ''}${asset.alt
              ? ` · alt: ${asset.alt}`
              : ''}${asset.folder ? ` · ${asset.folder}` : ''}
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

  /** 改名 / 删除 / 删除文件夹 / 移动 / 新建文件夹 —— 一次只有一个。 */
  private renderDialog(): TemplateResult | typeof nothing {
    const dialog = this.dialog
    if (!dialog) return nothing
    const t = this.t
    const close = () => {
      this.closeDialog()
    }
    const error = this.dialogError ? html`<p class="dialog__error" role="alert">${this.dialogError}</p>` : nothing
    /*
     * ⚠️ 遮罩**点不掉**任何一层弹窗（选择器模态 / 预览 / 本对话框口径一致）。
     *
     * 真机反馈：点偏一点点就把整个面板关掉 —— 已翻的页、已进的文件夹、已勾的
     * 选中全丢，代价远大于「点背景省一次点击」。所以只留**显式**出口：
     * 关闭 / 取消 / × 按钮，外加 Esc（键盘用户必须有个可预期的逃生键）。
     */
    /*
     * 这一层管两件事：`Esc` 关掉（键盘用户唯一的逃生键）、`Tab` 圈在里面
     * （圈外就是背后那层选择器模态 —— 焦点跑出去等于「看得见摸不着」）。
     */
    const layerKeydown = (event: KeyboardEvent): void => {
      if (event.key === 'Escape') {
        event.stopPropagation()
        close()
      }
    }

    if (dialog.kind === 'rename') {
      return html`<div class="overlay overlay--front" @keydown=${layerKeydown} @mousedown=${this.onOverlayMouseDown}>
        <div class="dialog dialog--rename" role="dialog" aria-modal="true" aria-label=${t.renameTitle}>
          <h2 class="dialog__title">${t.renameTitle}</h2>
          <div class="dialog__body">
            <label class="dialog__field">
              <span>${t.renamePlaceholder}</span>
              <input type="text" .value=${dialog.asset.filename} @keydown=${(event: KeyboardEvent) => {
                if (event.key === 'Enter') void this.doRename()
              }} />
            </label>
            ${error}
          </div>
          <div class="dialog__foot">
            <button class="btn" type="button" @click=${close}>${t.cancel}</button>
            <button class="btn btn--primary" type="button" @click=${() => void this.doRename()}>${t.confirm}</button>
          </div>
        </div>
      </div>`
    }

    if (dialog.kind === 'delete') {
      return html`<div class="overlay overlay--front" @keydown=${layerKeydown} @mousedown=${this.onOverlayMouseDown}>
        <div class="dialog dialog--delete" role="alertdialog" aria-modal="true" aria-label=${t.removeTitle}>
          <h2 class="dialog__title">${t.removeTitle}</h2>
          <div class="dialog__body">
            <p>${formatMessage(t.removeConfirm, { name: dialog.asset.filename })}</p>
            ${error}
          </div>
          <div class="dialog__foot">
            <button class="btn" type="button" @click=${close}>${t.cancel}</button>
            <button class="btn btn--danger" type="button" @click=${() => void this.doDelete()}>${t.remove}</button>
          </div>
        </div>
      </div>`
    }

    if (dialog.kind === 'removeFolder') {
      const name = dialog.folder.name ?? dialog.folder.path
      return html`<div class="overlay overlay--front" @keydown=${layerKeydown} @mousedown=${this.onOverlayMouseDown}>
        <div class="dialog dialog--remove-folder" role="alertdialog" aria-modal="true" aria-label=${t.removeFolderTitle}>
          <h2 class="dialog__title">${t.removeFolderTitle}</h2>
          <div class="dialog__body">
            <p>${formatMessage(t.removeFolderConfirm, { name })}</p>
            ${error}
          </div>
          <div class="dialog__foot">
            <button class="btn" type="button" @click=${close}>${t.cancel}</button>
            <button class="btn btn--danger" type="button" @click=${() => void this.doRemoveFolder()}>
              ${t.remove}
            </button>
          </div>
        </div>
      </div>`
    }

    if (dialog.kind === 'createFolder') {
      return html`<div class="overlay overlay--front" @keydown=${layerKeydown} @mousedown=${this.onOverlayMouseDown}>
        <div class="dialog dialog--create" role="dialog" aria-modal="true" aria-label=${t.newFolderTitle}>
          <h2 class="dialog__title">${t.newFolderTitle}</h2>
          <div class="dialog__body">
            <label class="dialog__field">
              <span>${t.newFolderPlaceholder}</span>
              <input type="text" @keydown=${(event: KeyboardEvent) => {
                if (event.key === 'Enter') void this.doCreateFolder()
              }} />
            </label>
            ${error}
          </div>
          <div class="dialog__foot">
            <button class="btn" type="button" @click=${close}>${t.cancel}</button>
            <button class="btn btn--primary" type="button" @click=${() => void this.doCreateFolder()}>
              ${t.create}
            </button>
          </div>
        </div>
      </div>`
    }

    // 移动
    const current = this.movePath || t.moveRoot
    return html`<div class="overlay overlay--front" @keydown=${layerKeydown} @mousedown=${this.onOverlayMouseDown}>
      <div class="dialog dialog--move" role="dialog" aria-modal="true" aria-label=${formatMessage(t.moveTitle, { name: dialog.asset.filename })}>
        <h2 class="dialog__title">${formatMessage(t.moveTitle, { name: dialog.asset.filename })}</h2>
        <div class="dialog__body">
          <div class="move">
            <div class="move__bar">
              <button
                class="btn btn--icon"
                type="button"
                aria-label=${t.moveUp}
                title=${t.moveUp}
                ?disabled=${!this.movePath}
                @click=${() => {
                  const parts = splitFolder(this.movePath)
                  parts.pop()
                  void this.enterMoveFolder(parts.join('/'))
                }}
              >
                ${icon('cornerUp', 14)}
              </button>
              <span class="crumbs__note" title=${current}>${formatMessage(t.moveCurrent, { path: current })}</span>
            </div>
            <ul class="move__list">
              ${this.moveFolders.length
                ? this.moveFolders.map(
                    (folder) => html`<li>
                      <button class="move__item" type="button" @click=${() => void this.enterMoveFolder(folder.path)}>
                        ${icon('folder', 18)}<span>${folder.name ?? folder.path}</span>
                      </button>
                    </li>`,
                  )
                : html`<li class="status">${t.emptyFolder}</li>`}
            </ul>
            <div class="move__create">
              <input type="text" placeholder=${t.newFolderPlaceholder} aria-label=${t.newFolderTitle} />
              <button class="btn" type="button" @click=${() => void this.createInMove()}>
                ${icon('folderPlus', 14)}<span>${t.create}</span>
              </button>
            </div>
          </div>
          ${error}
        </div>
        <div class="dialog__foot">
          <button class="btn" type="button" @click=${close}>${t.cancel}</button>
          <button class="btn btn--primary" type="button" @click=${() => void this.doMove()}>
            ${t.moveHere}
          </button>
        </div>
      </div>
    </div>`
  }

  /** 骨架：侧栏 + 主区（顶栏 / 面包屑 / 内容 / 分页）。 */
  private renderShell(): TemplateResult {
    const collapsed = this.sidebarCollapsed
    return html`<div class="shell">
      <div
        class="layout"
        data-collapsed=${collapsed ? 'true' : 'false'}
        data-sidebar=${this.showSidebar ? 'true' : 'false'}
      >
        ${this.renderSidebar()}
        <div class="main">
          ${this.renderTopbar()} ${this.renderCrumbs()} ${this.renderContent()} ${this.renderPager()}
        </div>
      </div>
    </div>`
  }

  /** 模态选择层（`pickAsset()` 用）。 */
  private renderModalPicker(): TemplateResult {
    const t = this.t
    return html`<div
      class=${this.modalFull ? 'overlay overlay--full' : 'overlay'}
      @keydown=${(event: KeyboardEvent) => {
          if (event.key === 'Escape' && !this.dialog) {
          event.stopPropagation()
          this.cancelModal()
        }
      }}
      @mousedown=${this.onOverlayMouseDown}
    >
      <div
        class=${this.modalFull ? 'modal modal--full' : 'modal'}
        role="dialog"
        aria-modal="true"
        aria-label=${t.dialogTitle}
        tabindex="-1"
      >
        <div class="modal__head">
          <span class="modal__title">${t.dialogTitle}</span>
          <button
            class="modal__btn modal__full"
            type="button"
            aria-label=${this.modalFull ? t.exitFullscreen : t.fullscreen}
            title=${this.modalFull ? t.exitFullscreen : t.fullscreen}
            aria-pressed=${this.modalFull ? 'true' : 'false'}
            @click=${() => (this.modalFull = !this.modalFull)}
          >
            ${icon(this.modalFull ? 'minimize' : 'maximize', 16)}
          </button>
          <button class="modal__btn modal__close" type="button" aria-label=${t.cancel} title=${t.cancel} @click=${() => this.cancelModal()}>
            ${icon('close', 16)}
          </button>
        </div>
        ${this.renderShell()}
      </div>
    </div>`
  }

  protected override render(): TemplateResult {
    return html`
      ${this.modalOpen ? nothing : this.renderShell()}
      ${this.dragging && this.allowUpload ? html`<div class="dropzone">${this.t.dropHint}</div>` : nothing}
      ${this.modalOpen ? this.renderModalPicker() : nothing}
      ${
        /*
         * ⚠️ 预览与对话框必须排在**选择器模态之后**。
         *    三者都用同一个 `.overlay` 遮罩；同 z-index 时**后面的 DOM 赢** ⇒
         *    预览若排在前面，就会被模态盖住：点「查看」看起来什么都没发生
         *    （真机验收时抓到的缺陷，用户的原话是「查看图层被挡住了」）。
         *    另外再给一层 `.overlay--front` 的 z-index，双保险。
         */
        this.previewAsset ? this.renderPreview(this.previewAsset) : nothing
      }
      ${this.dialog ? this.renderDialog() : nothing}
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
