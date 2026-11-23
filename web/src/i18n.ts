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
  /** 侧栏分类的标签（v0.5.0 起从「tab 行」搬到左侧栏，键名保持不变以免宿主覆盖失效）。 */
  tabs: { all: string; image: string; video: string; audio: string; document: string }
  /** 卡片占位上的类型名（非图片资产看不到缩略图，靠这个说明它是什么）。 */
  kinds: { image: string; video: string; audio: string; document: string; other: string }
  /** 弹层的**标题**（对话框无障碍名称）。
   *
   * ⚠️ 别拿 `searchLabel` 顶上 —— 那样读屏用户听到的是「搜索文件 对话框」，
   * 等于把一个控件的名字当成了整层的名字。
   */
  dialogTitle: string
  /** 搜索框占位符。 */
  searchPlaceholder: string
  /** 搜索框无障碍名称。 */
  searchLabel: string
  /** 文件网格（列表）的无障碍名称。
   *
   * ⚠️ 别拿 `searchLabel` 顶上 —— 那样读屏用户听到的是「搜索文件 列表」，
   * 等于把一个输入框的名字当成了整片内容区的名字。
   */
  gridLabel: string
  /** 侧栏（nav）的无障碍名称。 */
  sidebarLabel: string
  /** 把弹层撑满视口。 */
  fullscreen: string
  /** 从撑满状态还原。 */
  exitFullscreen: string
  /** 上传入口（菜单按钮）。 */
  upload: string
  /** 菜单项：上传文件。 */
  uploadFile: string
  /** 菜单项：上传文件夹（保留子目录结构）。 */
  uploadFolder: string
  /** 派生图还在生成时的占位文案（state=pending，审计 F-17）。 */
  processing: string
  /** 派生图生成失败的角标文案（读 derivative_error）。 */
  derivativeFailed: string
  /** 上传中。 */
  uploading: string
  /** 取消上传。 */
  cancelUpload: string
  /** 上传被用户取消（一次性提示）。 */
  uploadCancelled: string
  /** 重试失败项。 */
  retryFailed: string
  /** 上传进度，格式 `正在上传 {done} / {total}`。 */
  uploadProgress: string
  /** 加载中。 */
  loading: string
  /** 空列表。 */
  empty: string
  /** 空文件夹。 */
  emptyFolder: string
  /** 空态里的主行动作（直接选文件上传）。
   *
   * ⚠️ 别复用 `upload`：那是顶栏菜单按钮的短标签（「上传」），
   *    单独摆在空态中央时缺宾语，读起来像半句话。
   */
  emptyAction: string
  /** 结果数，格式 `共 {total} 项`。 */
  count: string
  /** （已弃用，0.5.0 起用页码分页；保留键名避免宿主覆盖报类型错。） */
  loadMore: string
  /**
   * 排序控件（R15 / v0.6.0）。
   *
   * 六个选项对应契约的 `sort` ＋ `order` 组合；面板只做「发给服务端」，
   * 不在本地重排（本地排会把服务端分页顺序与显示顺序搞成两套）。
   */
  sortLabel: string
  sortCreatedDesc: string
  sortCreatedAsc: string
  sortFilenameAsc: string
  sortFilenameDesc: string
  sortSizeDesc: string
  sortSizeAsc: string
  /** 预览按钮（无障碍名称 + title），格式 `预览 {name}`。 */
  preview: string
  /** 关闭。 */
  close: string
  /** 取消。 */
  cancel: string
  /** 确定。 */
  confirm: string
  /** 选用 / 确定。 */
  use: string
  /** 多选已选的条数，格式 `已选 {count} 张`。 */
  selectedCount: string
  /** 单选时的头部提示，格式 `已选：{name}`。 */
  selectedOne: string
  /** 清空选择。 */
  clear: string
  /** 拖拽悬停时的提示。 */
  dropHint: string
  /** 体积超限，格式 `文件超过体积上限（{max}）`。 */
  tooLargeLimit: string

  // ── 侧栏 ──────────────────────────────────────────────
  /** 收起侧栏。 */
  collapseSidebar: string
  /** 展开侧栏。 */
  expandSidebar: string

  // ── 文件夹（R13 / R14） ────────────────────────────────
  /** 面包屑的根。 */
  breadcrumbRoot: string
  /** 新建文件夹按钮。 */
  newFolder: string
  /** 新建文件夹对话框标题。 */
  newFolderTitle: string
  /** 文件夹名输入框占位符。 */
  newFolderPlaceholder: string
  /** 创建。 */
  create: string
  /** 文件夹里的项目数，格式 `{count} 项`。 */
  folderCount: string
  /** 删除文件夹（标题栏按钮的无障碍名称），格式 `删除文件夹 {name}`。 */
  removeFolder: string
  /** 删除文件夹对话框标题。 */
  removeFolderTitle: string
  /** 删除文件夹确认，格式 `确定删除文件夹「{name}」？只能删空文件夹。` */
  removeFolderConfirm: string

  // ── 管理动作（R14 / ADR-0006） ─────────────────────────
  /** 选择。 */
  choose: string
  /** 查看。 */
  view: string
  /** 下载。 */
  download: string
  /** 改名。 */
  rename: string
  /** 改名对话框标题。 */
  renameTitle: string
  /** 改名输入框占位符。 */
  renamePlaceholder: string
  /** 删除资产。 */
  remove: string
  /** 删除资产对话框标题。 */
  removeTitle: string
  /** 删除确认，格式 `确定删除「{name}」？删除后不可恢复。` */
  removeConfirm: string
  /** 宿主钩子判定不可删除。 */
  removeBlocked: string
  /** 移动。 */
  move: string
  /** 移动对话框标题，格式 `移动「{name}」`。 */
  moveTitle: string
  /** 移动到上一级。 */
  moveUp: string
  /** 移到这里（确认）。 */
  moveHere: string
  /** 当前所在位置，格式 `当前位置：{path}`。 */
  moveCurrent: string
  /** 根目录（移动对话框里）。 */
  moveRoot: string

  // ── 分页（R15） ───────────────────────────────────────
  /** 页码信息，格式 `第 {page} / {pages} 页`。 */
  pagerInfo: string
  /** 首页。 */
  firstPage: string
  /** 上一页。 */
  prevPage: string
  /** 下一页。 */
  nextPage: string
  /** 末页。 */
  lastPage: string
  /** 跳页输入框的无障碍名称。 */
  jumpTo: string
  /** 跳页输入框占位符。 */
  jumpPlaceholder: string

  // ── 图片预览缩放 ───────────────────────────────────────
  /** 缩放控件组的无障碍名称。 */
  zoomLabel: string
  /** 放大。 */
  zoomIn: string
  /** 缩小。 */
  zoomOut: string
  /** 重置为 100%（适应窗口）。 */
  zoomReset: string
  /** 舞台上的操作提示（双击 / Ctrl+滚轮）。 */
  zoomHint: string
  /** 预览切图控件组的无障碍名称。 */
  previewNav: string
  /** 上一张。 */
  previewPrev: string
  /** 下一张。 */
  previewNext: string
  /**
   * 切图提示（← →）。
   *
   * ⚠️ 单独一条而不是并进 `zoomHint`：只有一张图时「切换图片」是句空话，
   *    面板只在**确实多于一张**时才把它拼上去。
   */
  previewNavHint: string
  /**
   * 触屏版操作提示（双击放大 / 还原）。
   *
   * ⚠️ 不能复用 `zoomHint`：Ctrl + 滚轮与 ← → 在手机上并不存在，
   *    把桌面话术原样发给手指用户，等于教他做一个做不到的动作。
   */
  zoomHintTouch: string
  /** 触屏版切图提示（左右滑动）。 */
  previewNavHintTouch: string

  // ── 上传结果 ──────────────────────────────────────────
  /** 搜索态提示，格式 `搜索「{q}」`。 */
  searching: string
  /** 清除搜索。 */
  clearSearch: string
  /** 上传失败清单标题，格式 `{count} 个文件上传失败`。 */
  reportTitle: string
  /** 复制失败清单。 */
  copyReport: string
  /** 已复制。 */
  copied: string

  /** `detail.reason` → 文案（比 `invalid_request` 那句通用文案更具体）。 */
  reasons: Record<string, string>
  /** 错误码 → 文案（认识的码用这张表，不认识的回落服务端 `message`）。 */
  errors: Record<string, string>
}

/** 简体中文（默认）。 */
export const ZH_MESSAGES: PickerMessages = {
  tabs: { all: '全部', image: '图片', video: '视频', audio: '音频', document: '文档' },
  kinds: { image: '图片', video: '视频', audio: '音频', document: '文档', other: '文件' },
  dialogTitle: '文件管理',
  searchPlaceholder: '搜索文件名或替代文本',
  searchLabel: '搜索文件',
  gridLabel: '文件列表',
  sidebarLabel: '文件分类',
  fullscreen: '全屏',
  exitFullscreen: '退出全屏',
  upload: '上传',
  uploadFile: '文件上传',
  uploadFolder: '文件夹上传',
  processing: '处理中…',
  derivativeFailed: '派生图生成失败',
  uploading: '上传中…',
  cancelUpload: '取消上传',
  uploadCancelled: '已取消上传（未完成的不算失败）',
  retryFailed: '重试失败项',
  uploadProgress: '正在上传 {done} / {total}',
  loading: '加载中…',
  empty: '还没有文件',
  emptyFolder: '这个文件夹是空的',
  emptyAction: '上传文件',
  count: '共 {total} 项',
  loadMore: '加载更多',
  sortLabel: '排序',
  sortCreatedDesc: '最新优先',
  sortCreatedAsc: '最早优先',
  sortFilenameAsc: '名称 A→Z',
  sortFilenameDesc: '名称 Z→A',
  sortSizeDesc: '最大优先',
  sortSizeAsc: '最小优先',
  preview: '预览 {name}',
  close: '关闭',
  cancel: '取消',
  confirm: '确定',
  use: '选用',
  selectedCount: '已选 {count} 张',
  selectedOne: '已选：{name}',
  clear: '清除',
  dropHint: '松开即可上传',
  tooLargeLimit: '文件超过体积上限（{max}）',
  collapseSidebar: '收起侧栏',
  expandSidebar: '展开侧栏',
  breadcrumbRoot: '全部文件',
  newFolder: '新建文件夹',
  newFolderTitle: '新建文件夹',
  newFolderPlaceholder: '文件夹名，可用 / 分隔多级',
  create: '新建',
  folderCount: '{count} 项',
  removeFolder: '删除文件夹 {name}',
  removeFolderTitle: '删除文件夹',
  removeFolderConfirm: '确定删除文件夹「{name}」？只能删空文件夹。',
  choose: '选择',
  view: '查看',
  download: '下载',
  rename: '改名',
  renameTitle: '重命名文件',
  renamePlaceholder: '展示名（不影响文件地址）',
  remove: '删除',
  removeTitle: '删除文件',
  removeConfirm: '确定删除「{name}」？删除后不可恢复。',
  removeBlocked: '这个文件仍在使用中，不能在这里删除',
  move: '移动',
  moveTitle: '移动「{name}」',
  moveUp: '上一级',
  moveHere: '移到这里',
  moveCurrent: '当前位置：{path}',
  moveRoot: '根目录',
  pagerInfo: '第 {page} / {pages} 页',
  firstPage: '首页',
  prevPage: '上一页',
  nextPage: '下一页',
  lastPage: '末页',
  jumpTo: '跳转到指定页',
  jumpPlaceholder: '页码',
  zoomLabel: '图片缩放',
  zoomIn: '放大',
  zoomOut: '缩小',
  zoomReset: '重置为适应窗口（100%）',
  zoomHint: '双击切换 100% / 200%；按住 Ctrl 滚轮缩放',
  previewNav: '图片切换',
  previewPrev: '上一张',
  previewNext: '下一张',
  previewNavHint: '；← → 切换图片',
  zoomHintTouch: '双击放大 / 还原',
  previewNavHintTouch: '；左右滑动切换图片',
  searching: '搜索「{q}」',
  clearSearch: '清除搜索',
  reportTitle: '{count} 个文件上传失败',
  copyReport: '复制清单',
  copied: '已复制到剪贴板',
  reasons: {
    invalid_folder_path: '文件夹名不合法（不能含 / 之外的路径字符、控制字符或首尾的点）',
    folder_too_deep: '文件夹层级太深（最多 8 级）',
    folder_segment_too_long: '文件夹名太长（每级最多 64 个字符）',
    folder_not_found: '目标文件夹不存在',
    cursor_offset_conflict: '分页参数冲突',
  },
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
    folder_not_empty: '这个文件夹里还有文件或子文件夹，不能删除',
    name_taken: '已经有同名的了',
  },
}

/** English. */
export const EN_MESSAGES: PickerMessages = {
  tabs: { all: 'All', image: 'Images', video: 'Videos', audio: 'Audio', document: 'Documents' },
  kinds: { image: 'Image', video: 'Video', audio: 'Audio', document: 'Document', other: 'File' },
  searchPlaceholder: 'Search by name or alt text',
  dialogTitle: 'File manager',
  searchLabel: 'Search files',
  gridLabel: 'File list',
  sidebarLabel: 'File categories',
  fullscreen: 'Fullscreen',
  exitFullscreen: 'Exit fullscreen',
  upload: 'Upload',
  uploadFile: 'File upload',
  uploadFolder: 'Folder upload',
  processing: 'Processing…',
  derivativeFailed: 'Derivative failed',
  uploading: 'Uploading…',
  cancelUpload: 'Cancel upload',
  uploadCancelled: 'Upload cancelled (unfinished files are not failures)',
  retryFailed: 'Retry failed',
  uploadProgress: 'Uploading {done} / {total}',
  loading: 'Loading…',
  empty: 'No files yet',
  emptyFolder: 'This folder is empty',
  emptyAction: 'Upload files',
  count: '{total} in total',
  loadMore: 'Load more',
  sortLabel: 'Sort',
  sortCreatedDesc: 'Newest first',
  sortCreatedAsc: 'Oldest first',
  sortFilenameAsc: 'Name A→Z',
  sortFilenameDesc: 'Name Z→A',
  sortSizeDesc: 'Largest first',
  sortSizeAsc: 'Smallest first',
  preview: 'Preview {name}',
  close: 'Close',
  cancel: 'Cancel',
  confirm: 'Confirm',
  use: 'Use this',
  selectedCount: '{count} selected',
  selectedOne: 'Selected: {name}',
  clear: 'Clear',
  dropHint: 'Drop to upload',
  tooLargeLimit: 'File exceeds the size limit ({max})',
  collapseSidebar: 'Collapse sidebar',
  expandSidebar: 'Expand sidebar',
  breadcrumbRoot: 'All files',
  newFolder: 'New folder',
  newFolderTitle: 'New folder',
  newFolderPlaceholder: 'Folder name; use / for nested levels',
  create: 'Create',
  folderCount: '{count} items',
  removeFolder: 'Delete folder {name}',
  removeFolderTitle: 'Delete folder',
  removeFolderConfirm: 'Delete folder "{name}"? Only empty folders can be deleted.',
  choose: 'Choose',
  view: 'View',
  download: 'Download',
  rename: 'Rename',
  renameTitle: 'Rename file',
  renamePlaceholder: 'Display name (does not change the URL)',
  remove: 'Delete',
  removeTitle: 'Delete file',
  removeConfirm: 'Delete "{name}"? This cannot be undone.',
  removeBlocked: 'This file is still in use and cannot be deleted here',
  move: 'Move',
  moveTitle: 'Move "{name}"',
  moveUp: 'Up one level',
  moveHere: 'Move here',
  moveCurrent: 'Current: {path}',
  moveRoot: 'Root',
  pagerInfo: 'Page {page} / {pages}',
  firstPage: 'First page',
  prevPage: 'Previous page',
  nextPage: 'Next page',
  lastPage: 'Last page',
  jumpTo: 'Go to page',
  jumpPlaceholder: 'Page',
  zoomLabel: 'Image zoom',
  zoomIn: 'Zoom in',
  zoomOut: 'Zoom out',
  zoomReset: 'Reset to fit (100%)',
  zoomHint: 'Double-click to toggle 100% / 200%; Ctrl + wheel to zoom',
  previewNav: 'Image navigation',
  previewPrev: 'Previous image',
  previewNext: 'Next image',
  previewNavHint: '; ← → to switch images',
  zoomHintTouch: 'Double-tap to zoom in / reset',
  previewNavHintTouch: '; swipe left or right to switch images',
  searching: 'Search "{q}"',
  clearSearch: 'Clear search',
  reportTitle: '{count} file(s) failed to upload',
  copyReport: 'Copy list',
  copied: 'Copied to clipboard',
  reasons: {
    invalid_folder_path: 'Invalid folder name (no control characters, no leading/trailing dots)',
    folder_too_deep: 'Folder is nested too deep (max 8 levels)',
    folder_segment_too_long: 'Folder name is too long (max 64 characters per level)',
    folder_not_found: 'Target folder does not exist',
    cursor_offset_conflict: 'Conflicting pagination parameters',
  },
  errors: {
    unauthenticated: 'Session expired — please sign in again',
    forbidden: 'You do not have access to this folder',
    unsupported_type: 'Unsupported file type (JPEG / PNG / GIF / WebP, MP4 / WebM, MP3 / WAV / OGG, PDF / Office)',
    svg_not_allowed: 'SVG files are not accepted',
    too_large: 'File exceeds the size limit',
    corrupt_image: 'The file is not a valid image',
    storage_error: 'The service failed to store it — you can retry',
    derivative_failed: 'Original stored, but the thumbnail failed',
    not_found: 'File not found or already deleted',
    invalid_request: 'Invalid request',
    folder_not_empty: 'This folder still contains files or subfolders',
    name_taken: 'That name is already taken',
  },
}

/** 内置语言包。 */
export const MESSAGES: Record<PickerLocale, PickerMessages> = {
  zh: ZH_MESSAGES,
  en: EN_MESSAGES,
}

/** 宿主可以只写要改的那几条（`errors` / `reasons` 是按键合并，不是整表替换）。 */
export type PickerMessagesOverrides = Partial<Omit<PickerMessages, 'tabs' | 'errors' | 'reasons'>> & {
  tabs?: Partial<PickerMessages['tabs']>
  kinds?: Partial<PickerMessages['kinds']>
  reasons?: Record<string, string>
  errors?: Record<string, string>
}

/** 把 {name} 这类占位符替换掉（没提供的原样保留 —— 宁可显示 `{max}` 也不静默吞掉）。 */
export function formatMessage(template: string, values: Record<string, string | number>): string {
  return template.replace(/\{(\w+)\}/g, (whole, key: string) =>
    Object.prototype.hasOwnProperty.call(values, key) ? String(values[key]) : whole,
  )
}

/**
 * 解析出最终文案：内置语言包 ← 宿主覆盖（深合并 `tabs` / `errors` / `reasons`）。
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
    reasons: { ...base.reasons, ...(overrides.reasons ?? {}) },
    errors: { ...base.errors, ...(overrides.errors ?? {}) },
  }
}
