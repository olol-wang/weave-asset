/**
 * 面板的**界面文案**（i18n 插槽）。
 *
 * ## 为什么要有这一层
 *
 * v1 曾经把中文硬编码在模板里（票 08 的取舍）。但「面板要能被别的项目用」
 * 这条（G1/G2）决定了它不能只服务中文宿主 —— 所以文案集中到这张表：
 *
 * - `locale` 属性切内置语言包（`zh` / `en`）；
 * - `messages` 属性做**部分覆盖**（宿主只写要改的那几条，不用写全）；
 * - ⚠️ 覆盖是**深合并**：`messages.errors` 只写一个码也只会覆盖那一个码。
 *
 * ⚠️ 契约 `spec/errors.md` §4 要求「面板不得把码翻成英文再显示给中文用户」——
 * 这里的 `en` 包是给**英文宿主**的，不是给中文用户看英文错误。
 */

/** 面板支持的内置语言。 */
export type PickerLocale = 'zh' | 'en'

/** 一条资产的选中结果（与内核 `PickedAsset` 同形）。 */
export interface PickerMessages {
  /** 类型筛选项的标签（v0.4.0 起五档）。 */
  tabs: { all: string; image: string; video: string; audio: string; document: string }
  /** 卡片占位上的类型名（非图片资产看不到缩略图，靠这个说明它是什么）。 */
  kinds: { image: string; video: string; audio: string; document: string; other: string }
  /** 搜索框占位符。 */
  searchPlaceholder: string
  /** 搜索框无障碍名称。 */
  searchLabel: string
  /** 上传入口。 */
  upload: string
  /** 上传中。 */
  uploading: string
  /** 加载中。 */
  loading: string
  /** 空列表。 */
  empty: string
  /** 结果数，格式 `共 {total} 项`。 */
  count: string
  /** 加载更多。 */
  loadMore: string
  /** 预览按钮（无障碍名称 + title），格式 `预览 {name}`。 */
  preview: string
  /** 关闭。 */
  close: string
  /** 取消。 */
  cancel: string
  /** 选用 / 确定。 */
  use: string
  /** 多选已选的条数，格式 `已选 {count} 张`。 */
  selectedCount: string
  /** 清空选择。 */
  clear: string
  /** 拖拽悬停时的提示。 */
  dropHint: string
  /** 体积超限，格式 `文件超过体积上限（{max}）`。 */
  tooLargeLimit: string
  /** 错误码 → 文案（认识的码用这张表，不认识的回落服务端 `message`）。 */
  errors: Record<string, string>
}

/** 简体中文（默认）。 */
export const ZH_MESSAGES: PickerMessages = {
  tabs: { all: '全部', image: '图片', video: '视频', audio: '音频', document: '文档' },
  kinds: { image: '图片', video: '视频', audio: '音频', document: '文档', other: '文件' },
  searchPlaceholder: '搜索素材名或替代文本',
  searchLabel: '搜索素材',
  upload: '上传',
  uploading: '上传中…',
  loading: '加载中…',
  empty: '还没有素材',
  count: '共 {total} 项',
  loadMore: '加载更多',
  preview: '预览 {name}',
  close: '关闭',
  cancel: '取消',
  use: '选用',
  selectedCount: '已选 {count} 张',
  clear: '清除',
  dropHint: '松开即可上传',
  tooLargeLimit: '文件超过体积上限（{max}）',
  errors: {
    unauthenticated: '登录已失效，请重新登录后重试',
    forbidden: '没有该目录的权限',
    unsupported_type: '该文件类型不受支持（支持 JPEG / PNG / GIF / WebP、MP4 / WebM、MP3 / WAV / OGG、PDF / Office 文档）',
    svg_not_allowed: '不接受 SVG 文件',
    too_large: '文件超过体积上限',
    corrupt_image: '文件内容不是有效图片',
    storage_error: '服务端存储出错，可以重试',
    derivative_failed: '原图已入库，但缩略图生成失败',
    not_found: '资产不存在或已被删除',
    invalid_request: '请求参数不合法',
  },
}

/** English. */
export const EN_MESSAGES: PickerMessages = {
  tabs: { all: 'All', image: 'Images', video: 'Videos', audio: 'Audio', document: 'Documents' },
  kinds: { image: 'Image', video: 'Video', audio: 'Audio', document: 'Document', other: 'File' },
  searchPlaceholder: 'Search by name or alt text',
  searchLabel: 'Search assets',
  upload: 'Upload',
  uploading: 'Uploading…',
  loading: 'Loading…',
  empty: 'No assets yet',
  count: '{total} in total',
  loadMore: 'Load more',
  preview: 'Preview {name}',
  close: 'Close',
  cancel: 'Cancel',
  use: 'Use this',
  selectedCount: '{count} selected',
  clear: 'Clear',
  dropHint: 'Drop to upload',
  tooLargeLimit: 'File exceeds the size limit ({max})',
  errors: {
    unauthenticated: 'Session expired — please sign in again',
    forbidden: 'You do not have access to this folder',
    unsupported_type: 'Unsupported file type (JPEG / PNG / GIF / WebP, MP4 / WebM, MP3 / WAV / OGG, PDF / Office)',
    svg_not_allowed: 'SVG files are not accepted',
    too_large: 'File exceeds the size limit',
    corrupt_image: 'The file is not a valid image',
    storage_error: 'The service failed to store it — you can retry',
    derivative_failed: 'Original stored, but the thumbnail failed',
    not_found: 'Asset not found or already deleted',
    invalid_request: 'Invalid request',
  },
}

/** 内置语言包。 */
export const MESSAGES: Record<PickerLocale, PickerMessages> = {
  zh: ZH_MESSAGES,
  en: EN_MESSAGES,
}

/** 宿主可以只写要改的那几条（`errors` 是按键合并，不是整表替换）。 */
export type PickerMessagesOverrides = Partial<Omit<PickerMessages, 'tabs' | 'errors'>> & {
  tabs?: Partial<PickerMessages['tabs']>
  kinds?: Partial<PickerMessages['kinds']>
  errors?: Record<string, string>
}

/** 把 {name} 这类占位符替换掉（没提供的原样保留 —— 宁可显示 `{max}` 也不静默吞掉）。 */
export function formatMessage(template: string, values: Record<string, string | number>): string {
  return template.replace(/\{(\w+)\}/g, (whole, key: string) =>
    Object.prototype.hasOwnProperty.call(values, key) ? String(values[key]) : whole,
  )
}

/**
 * 解析出最终文案：内置语言包 ← 宿主覆盖（深合并 `tabs` / `errors`）。
 *
 * ⚠️ 返回的是新对象，不改内置包（否则一个实例改了会污染其它实例）。
 */
export function resolveMessages(
  locale: PickerLocale | string | undefined,
  overrides?: PickerMessagesOverrides,
): PickerMessages {
  const base = MESSAGES[(locale === 'en' ? 'en' : 'zh') as PickerLocale]
  if (!overrides) return base
  return {
    ...base,
    ...overrides,
    tabs: { ...base.tabs, ...(overrides.tabs ?? {}) },
    kinds: { ...base.kinds, ...(overrides.kinds ?? {}) },
    errors: { ...base.errors, ...(overrides.errors ?? {}) },
  }
}
