/**
 * **假后端** —— 按 `spec/openapi.yaml` 造响应，不连任何真服务。
 *
 * 它是验收 A4（「换一个假后端也能工作」）的载体：
 * 面板的测试**全程只打这个假 fetch** ⇒ 说明它只依赖 HTTP 契约。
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
}

/** 假后端的配置。 */
export interface FakeBackendOptions {
  /** 资产池（列表从这里按 kind 过滤后返回）。 */
  assets?: Asset[]
  /** 固定返回的错误（模拟非 2xx）。 */
  failWith?: { status: number; code: string; message?: string; detail?: Record<string, unknown> }
  /** 每页条数（模拟服务端分页）。 */
  pageSize?: number
}

/** 假后端：返回一个可注入的 `fetch` ＋ 调用记录。 */
export function createFakeBackend(options: FakeBackendOptions = {}): {
  fetch: FetchLike
  calls: RecordedCall[]
} {
  const assets = options.assets ?? [makeAsset()]
  const calls: RecordedCall[] = []
  const pageSize = options.pageSize ?? 50

  const fetchImpl: FetchLike = async (input, init) => {
    const method = init?.method ?? 'GET'
    const headers: Record<string, string> = {}
    for (const [key, value] of Object.entries((init?.headers ?? {}) as Record<string, string>)) {
      headers[key.toLowerCase()] = value
    }
    calls.push({ url: input, method, headers })

    if (options.failWith) {
      const { status, code, message, detail } = options.failWith
      return jsonResponse(status, { code, message: message ?? code, detail })
    }

    const url = new URL(input, 'http://fake.local')
    if (url.pathname.endsWith('/assets')) {
      const kind = url.searchParams.get('kind')
      const cursor = url.searchParams.get('cursor')
      const limit = Number(url.searchParams.get('limit') ?? pageSize)
      const filtered = kind ? assets.filter((a) => a.kind === kind) : assets
      const start = cursor ? Number(cursor) : 0
      const page = filtered.slice(start, start + limit)
      const next = start + limit < filtered.length ? String(start + limit) : null
      const body: AssetList = { items: page, total: filtered.length, next_cursor: next }
      return jsonResponse(200, body)
    }

    const idMatch = /\/assets\/([^/?]+)$/.exec(url.pathname)
    if (idMatch) {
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
