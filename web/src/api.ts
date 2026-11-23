/**
 * API 客户端 —— **只认 HTTP 契约**。
 *
 * ## 为什么 `fetch` 是可注入的
 *
 * 这是「换一个假后端也能工作」（A4）的**证明手段**：测试塞一个按
 * `spec/openapi.yaml` 造响应的假 `fetch` 进来，
 * 面板全程**不打真后端**却能跑完 —— 说明它没有依赖任何实现细节。
 *
 * ## 错误口径
 *
 * 契约要求**按 `code` 判断业务含义**，不按 HTTP 状态码
 * （403 可能是令牌过期也可能是目录无权 ⇒ 处置完全不同）。
 * ⇒ 这里把非 2xx 统一解成 `AssetApiError`，`code` 原样带出。
 *
 * ⚠️ v0.5.0 起多了**文件夹**与**偏移分页**：所有新方法同样只依赖 openapi，
 * 不假设服务端是哪个语言写的。
 */
import type {
  Asset,
  AssetList,
  ContractError,
  FolderCreated,
  FolderList,
  FolderQuery,
  ListQuery,
} from './types.ts'

/** 与 `fetch` 同形的传输函数（默认用全局 `fetch`）。 */
export type FetchLike = (input: string, init?: RequestInit) => Promise<Response>

/** 一次调用的配置。 */
export interface AssetApiOptions {
  /**
   * API 基址，例如 `/api/v1`。
   *
   * ⚠️ 面板**不猜**部署域名 —— 拓扑 A（前端直连）与拓扑 B（宿主代理）形状相同，
   * 只是基址不同（`auth.md` §4）。
   */
  baseUrl: string
  /**
   * 取令牌的回调。
   *
   * ⚠️ **面板不持凭据**（N3）：它自己**不存**令牌，每次请求前向宿主现取。
   */
  getToken?: () => string | Promise<string>
  /** 传输实现（默认 `globalThis.fetch`）；测试注入假后端走这里。 */
  fetchImpl?: FetchLike
}

/** 上传时的可选参数（对应 openapi 的 multipart 字段）。 */
export interface UploadOptions {
  /** 展示名（会被服务端清洗 R9；不参与寻址 R2）。 */
  filename?: string
  /** 替代文本。 */
  alt?: string
  /**
   * 目标素材文件夹（R13）。缺省 = 根。
   * ⚠️ 服务端会**隐式创建**不存在的目录（R14 的 `mkdir -p`），与移动语义不同。
   */
  folder?: string
  /** 派生图时机；不传就用服务端默认（async）。 */
  derivatives?: 'sync' | 'async'
  /**
   * 中止信号（面板的「取消上传」用它）。
   *
   * ⚠️ 取消**不是错误**：调用方要自己区分 `AbortError`，别把它塞进失败清单。
   */
  signal?: AbortSignal
}

/** 改资产时可提交的字段（PATCH /assets/{id}）。 */
export interface PatchOptions {
  filename?: string
  alt?: string
  /** 目标文件夹（移动，R14）。⚠️ 目标必须**已存在**，否则 `invalid_request`。 */
  folder?: string
}

/** 契约错误（非 2xx 响应体）。 */
export class AssetApiError extends Error {
  /** 稳定错误码（`spec/errors.md` §2）。 */
  readonly code: string
  /** HTTP 状态码。⚠️ 只用于日志/兜底，**不要**拿它判断业务含义。 */
  readonly status: number
  /** 结构化上下文（`max_bytes` / `reason` 这类）。 */
  readonly detail?: Record<string, unknown>

  constructor(status: number, body: Partial<ContractError>) {
    super(body.message ?? '请求失败')
    this.name = 'AssetApiError'
    this.status = status
    this.code = body.code ?? 'storage_error'
    this.detail = body.detail
  }
}

/** 归一化后的失败信息（给提示 / 事件 / 上传清单共用）。 */
export interface FailureParts {
  /** 稳定错误码（不认识的一律 `storage_error`）。 */
  code: string
  /** 结构化上下文。 */
  detail?: Record<string, unknown>
  /** 兜底文案：`Error.message`，否则调用方给的内置文案。 */
  fallback: string
}

/**
 * 把任意 `caught` 归一化成契约错误的「码 / detail / 兜底文案」。
 *
 * ⚠️ 这段解包以前在 element 的 `fail` / `failureText` 与 `UploadController.record`
 *    各写一遍：错误形状或兜底口径一变，三处漏一处就会出现两种提示口径。
 */
export function failureOf(caught: unknown, fallbackMessage: string): FailureParts {
  const shaped = caught as { code?: unknown; detail?: unknown }
  const code = typeof shaped?.code === 'string' ? shaped.code : 'storage_error'
  const detail =
    typeof shaped?.detail === 'object' && shaped.detail !== null
      ? (shaped.detail as Record<string, unknown>)
      : undefined
  const fallback = caught instanceof Error ? caught.message : fallbackMessage
  return { code, detail, fallback }
}

/** 资产库 API 客户端。 */
export class AssetApi {
  private readonly baseUrl: string
  private readonly getToken?: () => string | Promise<string>
  private readonly fetchImpl: FetchLike

  constructor(options: AssetApiOptions) {
    // 去掉尾斜杠，避免拼出 `//assets`
    this.baseUrl = options.baseUrl.replace(/\/+$/, '')
    this.getToken = options.getToken
    this.fetchImpl = options.fetchImpl ?? ((input, init) => globalThis.fetch(input, init))
  }

  /** 列表（`GET /assets`）。 */
  async list(query: ListQuery = {}): Promise<AssetList> {
    const params = new URLSearchParams()
    if (query.kind) params.set('kind', query.kind)
    if (query.q) params.set('q', query.q)
    if (query.prefix) params.set('prefix', query.prefix)
    /*
     * ⚠️ `folder` 有**三档语义**（openapi 写死了）：
     *   不传 = 不限文件夹；空串 = 只要根；`a/b` = 只要该文件夹直属。
     *   ⇒ 判据必须是 `!== undefined`，不能用真值判断（空串会被吞掉，
     *   那样「根」就会退化成「全部」，搜索与浏览的行为会悄悄互串）。
     */
    if (query.folder !== undefined) params.set('folder', query.folder)
    if (query.limit) params.set('limit', String(query.limit))
    if (query.cursor) params.set('cursor', query.cursor)
    // `offset` 同理：0 是合法值（第一页），不能用真值判断。
    if (typeof query.offset === 'number') params.set('offset', String(query.offset))
    // 排序（R15 / v0.6.0）：只发白名单值，校验由服务端做（不在这里猜）。
    if (query.sort) params.set('sort', query.sort)
    if (query.order) params.set('order', query.order)
    const qs = params.toString()
    return this.request<AssetList>(`/assets${qs ? `?${qs}` : ''}`)
  }

  /** 详情（`GET /assets/{id}`）。 */
  async get(id: string): Promise<Asset> {
    return this.request<Asset>(`/assets/${encodeURIComponent(id)}`)
  }

  /** 列直接子文件夹（`GET /folders`，R16）。 */
  async listFolders(query: FolderQuery = {}): Promise<FolderList> {
    const params = new URLSearchParams()
    // 同上：`parent=''` 是「根」，与「不传」等价，但显式传更不容易被误读。
    if (query.parent !== undefined) params.set('parent', query.parent)
    if (query.kind) params.set('kind', query.kind)
    if (query.limit) params.set('limit', String(query.limit))
    const qs = params.toString()
    return this.request<FolderList>(`/folders${qs ? `?${qs}` : ''}`)
  }

  /**
   * 创建文件夹（`POST /folders`，R14）。
   *
   * ⚠️ **幂等**：已存在也返回 200，用 `created` 区分「这次真的建了没有」。
   */
  async createFolder(path: string): Promise<FolderCreated> {
    return this.send<FolderCreated>('POST', '/folders', { path })
  }

  /** 删除空文件夹（`DELETE /folders?path=`，R14）。非空 ⇒ `folder_not_empty`。 */
  async deleteFolder(path: string): Promise<void> {
    const params = new URLSearchParams({ path })
    await this.send<null>('DELETE', `/folders?${params.toString()}`)
  }

  /** 改展示名 / 替代文本 / 所属文件夹（`PATCH /assets/{id}`）。 */
  async patch(id: string, body: PatchOptions): Promise<Asset> {
    return this.send<Asset>('PATCH', `/assets/${encodeURIComponent(id)}`, body)
  }

  /** 删除资产（`DELETE /assets/{id}`）。⚠️ 引用检查由宿主先做（auth.md §6）。 */
  async remove(id: string): Promise<void> {
    await this.send<null>('DELETE', `/assets/${encodeURIComponent(id)}`)
  }

  /**
   * 上传（`POST /assets`，multipart）。
   *
   * ⚠️ 契约里这个端点的响应是 **201**，且校验顺序固定
   * （魔数 → 二次解码 → 体积 → EXIF 剥离 → 派生图）—— 面板只负责把文件送到，
   * 判定与拒绝全在服务端；面板按回来的 `code` 给提示。
   */
  async upload(file: File, options: UploadOptions = {}): Promise<Asset> {
    const form = new FormData()
    form.append('file', file, file.name)
    if (options.filename) form.append('filename', options.filename)
    if (options.alt) form.append('alt', options.alt)
    if (options.folder) form.append('folder', options.folder)
    if (options.derivatives) form.append('derivatives', options.derivatives)

    // ⚠️ 不设 Content-Type：让运行时自己带 multipart boundary（手设会漏 boundary）。
    const init: RequestInit = {
      method: 'POST',
      headers: await this.authHeaders(),
      body: form,
    }
    if (options.signal) init.signal = options.signal
    const response = await this.fetchImpl(`${this.baseUrl}/assets`, init)
    return this.parse<Asset>(response)
  }

  /** 取鉴权头（没有令牌就不带 —— 面板不自己编一个）。 */
  private async authHeaders(): Promise<Record<string, string>> {
    const headers: Record<string, string> = { Accept: 'application/json' }
    if (this.getToken) {
      let token: string
      try {
        token = await this.getToken()
      } catch (caught) {
        /*
         * ⚠️ 宿主取令牌失败**不是**存储错误（审计 F-25）：原样抛出去会被面板
         * 兜底成 `storage_error`（「存储出错」），排障方向直接被带偏。
         * 按 401 / `unauthenticated` 报 —— 宿主一眼看出是自己那一侧的问题。
         */
        const reason = caught instanceof Error ? caught.message : String(caught)
        throw new AssetApiError(401, { code: 'unauthenticated', message: reason })
      }
      if (token) headers.Authorization = `Bearer ${token}`
    }
    return headers
  }

  /** 发一次 GET 请求。 */
  private async request<T>(path: string): Promise<T> {
    const response = await this.fetchImpl(`${this.baseUrl}${path}`, {
      method: 'GET',
      headers: await this.authHeaders(),
    })
    return this.parse<T>(response)
  }

  /** 发一次带 JSON body 的写请求（DELETE 也可能没有 body）。 */
  private async send<T>(method: string, path: string, body?: unknown): Promise<T> {
    const headers = await this.authHeaders()
    const init: RequestInit = { method, headers }
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json'
      init.body = JSON.stringify(body)
    }
    const response = await this.fetchImpl(`${this.baseUrl}${path}`, init)
    if (response.status === 204) {
      // 契约：DELETE 成功是 204 且**没有响应体** ⇒ 不能去 parse JSON。
      if (!response.ok) throw new AssetApiError(response.status, {})
      return undefined as T
    }
    return this.parse<T>(response)
  }

  /** 解响应：2xx 出 body，非 2xx 出 `AssetApiError`。 */
  private async parse<T>(response: Response): Promise<T> {
    if (!response.ok) {
      // 契约：错误体恒为 `{ code, message, detail? }`（errors.md §1）。
      let body: Partial<ContractError> = {}
      try {
        body = (await response.json()) as Partial<ContractError>
      } catch {
        // 响应体不是 JSON ⇒ 保持空 body，由下方兜底出码。
      }
      throw new AssetApiError(response.status, body)
    }
    return (await response.json()) as T
  }
}
