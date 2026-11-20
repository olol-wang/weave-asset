/**
 * API 客户端 —— **只认 HTTP 契约**。
 *
 * ## 为什么 `fetch` 是可注入的
 *
 * 这是「换一个假后端也能工作」（A4）的**证明手段**：
 * 测试塞一个按 `spec/openapi.yaml` 造响应的假 `fetch` 进来，
 * 面板全程**不打真后端**却能跑完 —— 说明它没有依赖任何实现细节。
 *
 * ## 错误口径
 *
 * 契约要求**按 `code` 判断业务含义**，不按 HTTP 状态码
 * （403 可能是令牌过期也可能是目录无权 ⇒ 处置完全不同）。
 * ⇒ 这里把非 2xx 统一解成 `AssetApiError`，`code` 原样带出。
 */
import type { Asset, AssetList, ContractError, ListQuery } from './types.ts'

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
  /** 派生图时机；不传就用服务端默认（async）。 */
  derivatives?: 'sync' | 'async'
}

/** 契约错误（非 2xx 响应体）。 */
export class AssetApiError extends Error {
  /** 稳定错误码（`spec/errors.md` §2）。 */
  readonly code: string
  /** HTTP 状态码。⚠️ 只用于日志/兜底，**不要**拿它判断业务含义。 */
  readonly status: number
  /** 结构化上下文（`max_bytes` 这类）。 */
  readonly detail?: Record<string, unknown>

  constructor(status: number, body: Partial<ContractError>) {
    super(body.message ?? '请求失败')
    this.name = 'AssetApiError'
    this.status = status
    this.code = body.code ?? 'storage_error'
    this.detail = body.detail
  }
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
    if (query.limit) params.set('limit', String(query.limit))
    if (query.cursor) params.set('cursor', query.cursor)
    const qs = params.toString()
    return this.request<AssetList>(`/assets${qs ? `?${qs}` : ''}`)
  }

  /** 详情（`GET /assets/{id}`）。 */
  async get(id: string): Promise<Asset> {
    return this.request<Asset>(`/assets/${encodeURIComponent(id)}`)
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
    if (options.derivatives) form.append('derivatives', options.derivatives)

    // ⚠️ 不设 Content-Type：让运行时自己带 multipart boundary（手设会漏 boundary）。
    const response = await this.fetchImpl(`${this.baseUrl}/assets`, {
      method: 'POST',
      headers: await this.authHeaders(),
      body: form,
    })
    return this.parse<Asset>(response)
  }

  /** 取鉴权头（没有令牌就不带 —— 面板不自己编一个）。 */
  private async authHeaders(): Promise<Record<string, string>> {
    const headers: Record<string, string> = { Accept: 'application/json' }
    if (this.getToken) {
      const token = await this.getToken()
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
