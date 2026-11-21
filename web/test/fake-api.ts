/**
 * **假后端** —— 按 `spec/openapi.yaml` 造响应，不连任何真服务。
 *
 * 它是验收 A4（「换一个假后端也能工作」）的载体：
 * 面板的测试**全程只打这个假 fetch** ⇒ 说明它只依赖 HTTP 契约。
 *
 * 覆盖的端点：`GET /assets`（kind / q / prefix / limit / cursor）＋ `POST /assets`（multipart）。
 */
import type { FetchLike } from '../src/index.ts'
import type { Asset, AssetList } from '../src/types.ts'

/** 造一条资产（字段按 openapi 的 `Asset` 填）。 */
export function makeAsset(overrides: Partial<Asset> = {}): Asset {
  const id = overrides.id ?? '01J8ZQ3K7YB2M4N6P8R0T2V4X6'
  return {
    id,
    url: `/media/2026/11/${id}.png`,
    filename: 'photo.png',
    mime: 'image/png',
    kind: 'image',
    byte_size: 82,
    width: 8,
    height: 8,
    sha256: 'a'.repeat(64),
    alt: null,
    state: 'ready',
    created_at: '2026-11-21T00:00:00Z',
    ...overrides,
  }
}

/** 一次假调用的记录（用来断言「打了哪些请求」）。 */
export interface RecordedCall {
  url: string
  method: string
  headers: Record<string, string>
  /** 上传请求的原始 body（`FormData`）。 */
  body?: unknown
}

/** 假后端的配置。 */
export interface FakeBackendOptions {
  /** 资产池（列表从这里按筛选条件过滤后返回）。 */
  assets?: Asset[]
  /** 固定返回的错误（模拟非 2xx）。 */
  failWith?: { status: number; code: string; message?: string; detail?: Record<string, unknown> }
  /** 每页条数（模拟服务端分页）。 */
  pageSize?: number
  /** 上传成功后要返回的资产（不传就默认造一条）。 */
  uploaded?: Asset
  /** 上传接口要返回的错误（模拟 413 / 415 / 422）。 */
  uploadFailWith?: { status: number; code: string; message?: string; detail?: Record<string, unknown> }
  /**
   * 是否要求带令牌（模拟真服务的鉴权）。
   *
   * ⚠️ 用来复现「`<script>` 场景：元素先连上、宿主后注入 getToken」——
   * 首次请求会 401，之后注入令牌必须能自动恢复。
   */
  requireToken?: boolean
}

/** 假后端：返回一个可注入的 `fetch` ＋ 调用记录。 */
export function createFakeBackend(options: FakeBackendOptions = {}): {
  fetch: FetchLike
  calls: RecordedCall[]
} {
  const assets = [...(options.assets ?? [makeAsset()])]
  const calls: RecordedCall[] = []
  const pageSize = options.pageSize ?? 50

  const fetchImpl: FetchLike = async (input, init) => {
    const method = init?.method ?? 'GET'
    const headers: Record<string, string> = {}
    for (const [key, value] of Object.entries((init?.headers ?? {}) as Record<string, string>)) {
      headers[key.toLowerCase()] = value
    }
    calls.push({ url: input, method, headers, body: init?.body })

    const url = new URL(input, 'http://fake.local')

    // 模拟鉴权：没带 Authorization 就 401（与真服务一致）。
    if (options.requireToken && !headers.authorization) {
      return jsonResponse(401, { code: 'unauthenticated', message: '缺少令牌' })
    }

    // ── 上传（POST /assets）─────────────────────────────
    if (method === 'POST' && url.pathname.endsWith('/assets')) {
      if (options.uploadFailWith) {
        const { status, code, message, detail } = options.uploadFailWith
        return jsonResponse(status, { code, message: message ?? code, detail })
      }
      const created = options.uploaded ?? makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V4UP', filename: 'uploaded.png' })
      assets.unshift(created)
      return jsonResponse(201, created)
    }

    // ── 列表（GET /assets）──────────────────────────────
    if (method === 'GET' && url.pathname.endsWith('/assets')) {
      if (options.failWith) {
        const { status, code, message, detail } = options.failWith
        return jsonResponse(status, { code, message: message ?? code, detail })
      }
      const kind = url.searchParams.get('kind')
      const q = url.searchParams.get('q')?.toLowerCase()
      const prefix = url.searchParams.get('prefix')
      const cursor = url.searchParams.get('cursor')
      const limit = Number(url.searchParams.get('limit') ?? pageSize)

      // kind 可多值（v0.4.0）：逗号分隔、多值之间是「或」—— 照抄契约口径，
      // 否则「插入视频/音频」那个入口在假后端上会查出空列表。
      const kinds = (kind ?? '')
        .split(',')
        .map((part) => part.trim())
        .filter(Boolean)
      let filtered = kinds.length ? assets.filter((a) => kinds.includes(a.kind)) : [...assets]
      // 契约 R11：扫 filename ＋ alt 两列，大小写不敏感（假后端照抄这条口径）。
      if (q) {
        filtered = filtered.filter(
          (a) => a.filename.toLowerCase().includes(q) || (a.alt ?? '').toLowerCase().includes(q),
        )
      }
      // 目录前缀：面板传的是存储目录（如 `2026/11`），资产 url 里含它。
      if (prefix) filtered = filtered.filter((a) => a.url.includes(`/${prefix}/`))

      const start = cursor ? Number(cursor) : 0
      const page = filtered.slice(start, start + limit)
      const next = start + limit < filtered.length ? String(start + limit) : null
      const body: AssetList = { items: page, total: filtered.length, next_cursor: next }
      return jsonResponse(200, body)
    }

    // ── 详情（GET /assets/{id}）──────────────────────────
    const idMatch = /\/assets\/([^/?]+)$/.exec(url.pathname)
    if (method === 'GET' && idMatch) {
      const id = decodeURIComponent(idMatch[1] ?? '')
      const found = assets.find((a) => a.id === id)
      if (!found) return jsonResponse(404, { code: 'not_found', message: '资产不存在' })
      return jsonResponse(200, found)
    }

    return jsonResponse(404, { code: 'not_found', message: '没有这个端点' })
  }

  return { fetch: fetchImpl, calls }
}

/** 造一个 JSON 响应（形状与真服务一致）。 */
function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}
