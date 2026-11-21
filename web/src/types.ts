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
  state: AssetState
  derivatives?: Derivative[]
  derivative_error?: { code: string; message: string }
  created_at: string
  base_url?: string
}

/** 列表响应。 */
export interface AssetList {
  items: Asset[]
  total: number
  next_cursor?: string | null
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
  limit?: number
  cursor?: string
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
