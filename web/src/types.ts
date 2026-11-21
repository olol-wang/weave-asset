/**
 * 资产库的**数据形状** —— 与 `spec/openapi.yaml` 一一对应。
 *
 * ⚠️ 本文件是「面板只依赖 HTTP 契约」这条验收（A4）的落点：
 * 这里出现的字段**全部**来自 openapi，没有一条来自 Go 实现的内部结构。
 */

/**
 * 资产大类（由 mime 推导，见 R3）。
 *
 * ⚠️ v0.4.0 起是**五档**：image / video / audio / document / other。
 * `other` 只在服务端 mime 为空时出现 —— 正常上传永远落不到这里。
 */
export type AssetKind = 'image' | 'video' | 'audio' | 'document' | 'other'

/** 资产状态。⚠️ `ready` **不代表**派生图已就绪（看 `derivatives`）。 */
export type AssetState = 'pending' | 'ready' | 'failed'

/** 派生图的一档。 */
export interface Derivative {
  width: 320 | 768 | 1600
  url: string
  mime?: string
  byte_size?: number
}

/** 一条资产。 */
export interface Asset {
  id: string
  /** ⚠️ **相对路径**（R12）—— 拼公开前缀是宿主的事，面板不猜域名。 */
  url: string
  /** 展示名（清洗后，R9）；不参与寻址。 */
  filename: string
  mime?: string
  kind: AssetKind
  byte_size?: number
  width?: number | null
  height?: number | null
  sha256?: string | null
  alt?: string | null
  /**
   * 素材文件夹**逻辑路径**（R13），空串 = 根。
   *
   * ⚠️ 可选：0.5.0 之前的服务端不返回它 ⇒ 消费方按「根」处理，不要假设一定有值。
   * ⚠️ **不参与寻址** —— 与 `url` 无关（改文件夹不会让已发布内容裂图）。
   */
  folder?: string
  state: AssetState
  derivatives?: Derivative[]
  derivative_error?: { code: string; message: string }
  created_at: string
  base_url?: string
}

/** 列表响应。 */
export interface AssetList {
  items: Asset[]
  /** 同一组筛选下的资产总数（**文件夹不计入**，R15）。 */
  total: number
  next_cursor?: string | null
}

/**
 * 一个素材文件夹（R16）。
 *
 * ⚠️ `asset_count` 是**子树计数**：给了 `kind` 时只数匹配项，且只返回 `asset_count > 0` 的文件夹。
 */
export interface Folder {
  /** 逻辑路径（无首尾斜杠、无空段）。 */
  path: string
  /** 最后一段（服务端给的便利字段）。 */
  name?: string
  asset_count: number
  /** 直接子文件夹数 —— 界面用它判断「能不能删」（R14）。 */
  folder_count: number
}

/** 文件夹列表响应。 */
export interface FolderList {
  items: Folder[]
  /** 是否因 `limit` 被截断（R16：不静默）。 */
  truncated?: boolean
}

/** 创建文件夹的结果（R14 幂等）。 */
export interface FolderCreated {
  path: string
  created: boolean
}

/**
 * 面板**选中**后交给宿主的东西。
 *
 * ⚠️ 刻意只带这几项 —— 与 weave-editor 内核的 `PickedAsset` 同形，
 * 宿主可以原样转给 `pickAsset`（胶水层要薄）。
 */
export interface PickedAsset {
  /** ⚠️ 相对路径（R12）。 */
  url: string
  width?: number
  height?: number
  alt?: string
  id?: string
}

/**
 * 面板主题。
 *
 * - `auto`（默认）：跟随系统 `prefers-color-scheme`；
 * - `light` / `dark`：强制，**压过**系统偏好。
 *
 * ⚠️ 宿主应当传自己**实际生效**的那个值：编辑器把 `auto` 解析成 light/dark 之后，
 * 面板若还传 `auto` ⇒ 两边可能一个跟随系统、一个跟随宿主设置。
 */
export type PickerTheme = 'auto' | 'light' | 'dark'

/** 列表查询参数。 */
export interface ListQuery {
  /**
   * 类型过滤，**可多值**（逗号分隔，多值之间是「或」，见 `spec/rules.md` R3）。
   *
   * 例：`video,audio` ＝ 媒体（编辑器「插入视频/音频」入口就传这个）。
   */
  kind?: AssetKind | `${AssetKind},${AssetKind}` | string
  q?: string
  prefix?: string
  /**
   * 素材文件夹过滤（R13）。三档语义，别混：
   * - **不传**（`undefined`）⇒ 不限文件夹（全局，搜索用这个）；
   * - **空串**（`''`）⇒ 只要根下的资产；
   * - `'a/b'` ⇒ 只要该文件夹**直属**的资产（不含子文件夹）。
   */
  folder?: string
  limit?: number
  cursor?: string
  /** 偏移分页（R15）。⚠️ 与 `cursor` **二选一**，同时给 ⇒ `invalid_request`。 */
  offset?: number
  /**
   * 排序字段（R15 / v0.6.0）。缺省 `created_at`。
   * ⚠️ 自定义排序**不能配** `cursor`（游标编码的是 created_at 序）⇒ `sort_cursor_conflict`。
   */
  sort?: AssetSort
  /** 排序方向（R15 / v0.6.0）。缺省 `desc`。 */
  order?: SortOrder
}

/**
 * 排序字段白名单（R15 / v0.6.0）。
 *
 * ⚠️ 面板只发这三值，服务端白名单外会回 `invalid_request{field:"sort"}` ——
 * 不要在这里加「本地排序」之类的第四种值，那会与服务端契约脱节。
 */
export type AssetSort = 'created_at' | 'filename' | 'byte_size'

/** 排序方向白名单（R15 / v0.6.0）。 */
export type SortOrder = 'asc' | 'desc'

/** 文件夹列表的查询参数（R16）。 */
export interface FolderQuery {
  /** 父文件夹路径；缺省或空串 = 根。 */
  parent?: string
  /** 与列表同口径的类型过滤（可多值）；给了它 ⇒ 按**子树**匹配数过滤。 */
  kind?: string
  limit?: number
}

/**
 * 错误码 → 面板该做什么（`spec/errors.md` §4）。
 *
 * ⚠️ 前端**按 `code` 判断业务含义**，不按 HTTP 状态码（errors.md §3.3）。
 */
export interface ContractError {
  code: string
  message: string
  detail?: Record<string, unknown>
}
