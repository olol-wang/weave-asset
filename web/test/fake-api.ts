/**
 * **假后端** —— 按 `spec/openapi.yaml` 造响应，不连任何真服务。
 *
 * 它是验收 A4（「换一个假后端也能工作」）的载体：
 * 面板的测试**全程只打这个假 fetch** ⇒ 说明它只依赖 HTTP 契约。
 *
 * 覆盖的端点（v0.5.0）：
 * - `GET /assets`（kind / q / prefix / **folder** / limit / cursor / **offset**）
 * - `POST /assets`（multipart，含 **folder** 隐式建目录）
 * - `GET /assets/{id}` / `PATCH /assets/{id}`（filename / alt / **folder**）/ `DELETE /assets/{id}`
 * - `GET /folders`（parent / kind → **子树**计数）/ `POST /folders`（幂等）/ `DELETE /folders`（只能删空）
 */
import type { FetchLike } from '../src/index.ts'
import type { Asset, AssetList, Folder, FolderCreated, FolderList } from '../src/types.ts'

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
    folder: '',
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
  /** 上传请求的原始 body（`FormData`）或 PATCH 的 JSON 字符串。 */
  body?: unknown
}

/** 假后端的配置。 */
export interface FakeBackendOptions {
  /** 资产池（列表从这里按筛选条件过滤后返回）。 */
  assets?: Asset[]
  /** 已有的文件夹路径（不含根）。 */
  folders?: string[]
  /** 固定返回的错误（模拟非 2xx）。 */
  failWith?: { status: number; code: string; message?: string; detail?: Record<string, unknown> }
  /** 每页条数（模拟服务端分页）。 */
  pageSize?: number
  /** 上传成功后要返回的资产（不传就默认造一条）。 */
  uploaded?: Asset
  /** 上传接口要返回的错误（模拟 413 / 415 / 422）。 */
  uploadFailWith?: { status: number; code: string; message?: string; detail?: Record<string, unknown> }
  /** 前 N 次上传强制失败（用来验「重试失败项」）。 */
  uploadFailFirstN?: number
  /** 上传的人为延迟（毫秒）。配合 `init.signal` 用来验「取消」。 */
  uploadDelayMs?: number
  /**
   * 列表端点（`GET /assets` 与 `GET /folders`）的人为延迟（毫秒）。
   *
   * ⚠️ 并发导航的用例靠它制造「请求还在飞」的窗口：没有它，假后端的响应
   *    在同一微任务里就回来了，`await settle()` 天然串行 ⇒ 抓不到竞态。
   */
  listDelayMs?: number
  /**
   * 逐次延迟表（**按端点分别计数**），优先于 `listDelayMs`。
   *
   * ⚠️ 为什么需要它：`listDelayMs` 对每次调用给同样长的时间 ⇒ 先发出的请求
   *    **必然**先回来，于是「旧响应后到」这个真正危险的时序根本构造不出来，
   *    `seq` 判断删掉也照样绿（实测过）。让**后发的那次更快**才能证明它有用。
   *
   * 用法：`{ assets: [60, 5] }` = 第 1 次 `GET /assets` 等 60ms、第 2 次等 5ms，
   * 超出表长的调用沿用最后一项（没有表项则退回 `listDelayMs`）。
   */
  listDelayPlan?: { assets?: number[]; folders?: number[] }
  /** PATCH 要返回的错误。 */
  patchFailWith?: { status: number; code: string; message?: string; detail?: Record<string, unknown> }
  /** 删除资产要返回的错误。 */
  deleteFailWith?: { status: number; code: string; message?: string; detail?: Record<string, unknown> }
  /** 删除文件夹要返回的错误（模拟 409 folder_not_empty）。 */
  folderDeleteFailWith?: { status: number; code: string; message?: string; detail?: Record<string, unknown> }
  /**
   * 是否要求带令牌（模拟真服务的鉴权）。
   *
   * ⚠️ 用来复现「`<script>` 场景：元素先连上、宿主后注入 getToken」——
   * 首次请求会 401，之后注入令牌必须能自动恢复。
   */
  requireToken?: boolean
}

/** 路径的父级（`''` = 根）。 */
function parentOf(path: string): string {
  const parts = path.split('/').filter(Boolean)
  parts.pop()
  return parts.join('/')
}

/** 是否落在某文件夹的**子树**里（含它自己）。 */
function inSubtree(folder: string, path: string): boolean {
  if (!path) return !folder
  return folder === path || folder.startsWith(`${path}/`)
}

/** 假后端：返回一个可注入的 `fetch` ＋ 调用记录。 */
export function createFakeBackend(options: FakeBackendOptions = {}): {
  fetch: FetchLike
  calls: RecordedCall[]
  assets: Asset[]
  folders: string[]
} {
  const assets = [...(options.assets ?? [makeAsset()])]
  const folders = [...(options.folders ?? [])]
  const calls: RecordedCall[] = []
  const pageSize = options.pageSize ?? 50
  /** 上传尝试次数（`uploadFailFirstN` 用）。 */
  let uploadAttempts = 0

  /** 列表端点的人为延迟（并发导航用例要制造「请求在飞」的窗口）。 */
  const listDelay = async (endpoint: 'assets' | 'folders', nth: number): Promise<void> => {
    const plan = options.listDelayPlan?.[endpoint]
    const planned = plan && plan.length ? (plan[Math.min(nth, plan.length - 1)] as number) : undefined
    const wait = planned ?? options.listDelayMs
    if (wait) {
      await new Promise<void>((resolve) => setTimeout(resolve, wait))
    }
  }
  /** 各列表端点已被调用的次数（`listDelayPlan` 的下标）。 */
  const listCalls = { assets: 0, folders: 0 }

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

    // ── 文件夹（/folders）────────────────────────────────
    if (url.pathname.endsWith('/folders')) {
      if (method === 'GET') {
        const parent = url.searchParams.get('parent') ?? ''
        const kind = url.searchParams.get('kind') ?? ''
        const kinds = kind
          .split(',')
          .map((part) => part.trim())
          .filter(Boolean)
        const items: Folder[] = folders
          .filter((path) => parentOf(path) === parent)
          .sort((a, b) => (a < b ? -1 : a > b ? 1 : 0))
          .map((path) => {
            const matched = assets.filter(
              (asset) =>
                inSubtree(asset.folder ?? '', path) && (!kinds.length || kinds.includes(asset.kind)),
            )
            return {
              path,
              name: path.split('/').filter(Boolean).pop() ?? path,
              asset_count: matched.length,
              folder_count: folders.filter((candidate) => parentOf(candidate) === path).length,
            }
          })
          // R16：给了 kind ⇒ 只返回子树里有匹配资产的文件夹。
          .filter((folder) => (kinds.length ? folder.asset_count > 0 : true))
        const body: FolderList = { items }
        await listDelay('folders', listCalls.folders++)
        return jsonResponse(200, body)
      }

      if (method === 'POST') {
        const text = typeof init?.body === 'string' ? init.body : '{}'
        const parsed = JSON.parse(text) as { path?: string }
        const raw = (parsed.path ?? '').replace(/^\/+|\/+$/g, '')
        if (!raw) return jsonResponse(400, { code: 'invalid_request', message: '文件夹名为空', detail: { reason: 'invalid_folder_path' } })
        // mkdir -p：祖先一并建。
        const segments = raw.split('/').filter(Boolean)
        let created = false
        for (let index = 1; index <= segments.length; index += 1) {
          const path = segments.slice(0, index).join('/')
          if (!folders.includes(path)) {
            folders.push(path)
            created = true
          }
        }
        const body: FolderCreated = { path: segments.join('/'), created }
        return jsonResponse(200, body)
      }

      if (method === 'DELETE') {
        if (options.folderDeleteFailWith) {
          const { status, code, message, detail } = options.folderDeleteFailWith
          return jsonResponse(status, { code, message: message ?? code, detail })
        }
        const path = url.searchParams.get('path') ?? ''
        if (!folders.includes(path)) return jsonResponse(404, { code: 'not_found', message: '文件夹不存在' })
        const hasAssets = assets.some((asset) => (asset.folder ?? '') === path)
        const hasChildren = folders.some((candidate) => parentOf(candidate) === path)
        if (hasAssets || hasChildren) {
          return jsonResponse(409, {
            code: 'folder_not_empty',
            message: '文件夹非空',
          })
        }
        folders.splice(folders.indexOf(path), 1)
        return new Response(null, { status: 204 })
      }
    }

    // ── 上传（POST /assets）─────────────────────────────
    if (method === 'POST' && url.pathname.endsWith('/assets')) {
      if (options.uploadDelayMs) {
        // 与浏览器 fetch 同形状：signal 中止 ⇒ 抛 AbortError。
        const signal = init?.signal ?? null
        await new Promise<void>((resolve, reject) => {
          const timer = setTimeout(resolve, options.uploadDelayMs)
          signal?.addEventListener('abort', () => {
            clearTimeout(timer)
            const error = new Error('Aborted')
            error.name = 'AbortError'
            reject(error)
          })
        })
      }
      uploadAttempts += 1
      if (options.uploadFailFirstN && uploadAttempts <= options.uploadFailFirstN) {
        return jsonResponse(500, { code: 'storage_error', message: 'upload boom' })
      }
      if (options.uploadFailWith) {
        const { status, code, message, detail } = options.uploadFailWith
        return jsonResponse(status, { code, message: message ?? code, detail })
      }
      const created = options.uploaded ?? makeAsset({ id: '01J8ZQ3K7YB2M4N6P8R0T2V4UP', filename: 'uploaded.png' })
      const form = init?.body as FormData | undefined
      const folder = (form?.get('folder') as string | null) ?? ''
      if (folder) {
        // R14：上传带 folder ⇒ 隐式建目录（mkdir -p）。
        const segments = folder.split('/').filter(Boolean)
        for (let index = 1; index <= segments.length; index += 1) {
          const path = segments.slice(0, index).join('/')
          if (!folders.includes(path)) folders.push(path)
        }
      }
      const withFolder: Asset = { ...created, folder }
      assets.unshift(withFolder)
      return jsonResponse(201, withFolder)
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
      const hasFolder = url.searchParams.has('folder')
      const folder = url.searchParams.get('folder') ?? ''
      const offset = url.searchParams.get('offset')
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
      /*
       * R13/R15 的三档语义：不传 ⇒ 不限；空串 ⇒ 只要根；`a/b` ⇒ 只要该文件夹直属。
       * ⚠️ 必须用 `has('folder')` 判「传了没有」—— 取值的真值判断会把空串当成没传。
       */
      if (hasFolder) filtered = filtered.filter((a) => (a.folder ?? '') === folder)

      const start = cursor ? Number(cursor) : offset ? Number(offset) : 0
      const page = filtered.slice(start, start + limit)
      const next = start + limit < filtered.length ? String(start + limit) : null
      const body: AssetList = { items: page, total: filtered.length, next_cursor: next }
      await listDelay('assets', listCalls.assets++)
      return jsonResponse(200, body)
    }

    // ── 详情 / 改 / 删（/assets/{id}）─────────────────────
    const idMatch = /\/assets\/([^/?]+)$/.exec(url.pathname)
    if (idMatch) {
      const id = decodeURIComponent(idMatch[1] ?? '')
      const found = assets.find((a) => a.id === id)

      if (method === 'GET') {
        if (!found) return jsonResponse(404, { code: 'not_found', message: '资产不存在' })
        return jsonResponse(200, found)
      }

      if (method === 'PATCH') {
        if (options.patchFailWith) {
          const { status, code, message, detail } = options.patchFailWith
          return jsonResponse(status, { code, message: message ?? code, detail })
        }
        if (!found) return jsonResponse(404, { code: 'not_found', message: '资产不存在' })
        const text = typeof init?.body === 'string' ? init.body : '{}'
        const parsed = JSON.parse(text) as { filename?: string; alt?: string; folder?: string }
        if (parsed.filename !== undefined) found.filename = parsed.filename
        if (parsed.alt !== undefined) found.alt = parsed.alt
        if (parsed.folder !== undefined) {
          // R14：**移动**的目标必须已存在（与上传的隐式创建刻意不同）。
          if (parsed.folder && !folders.includes(parsed.folder)) {
            return jsonResponse(400, {
              code: 'invalid_request',
              message: '目标文件夹不存在',
              detail: { reason: 'folder_not_found' },
            })
          }
          found.folder = parsed.folder
        }
        return jsonResponse(200, found)
      }

      if (method === 'DELETE') {
        if (options.deleteFailWith) {
          const { status, code, message, detail } = options.deleteFailWith
          return jsonResponse(status, { code, message: message ?? code, detail })
        }
        if (!found) return jsonResponse(404, { code: 'not_found', message: '资产不存在' })
        assets.splice(assets.indexOf(found), 1)
        return new Response(null, { status: 204 })
      }
    }

    return jsonResponse(404, { code: 'not_found', message: '没有这个端点' })
  }

  return { fetch: fetchImpl, calls, assets, folders }
}

/** 造一个 JSON 响应（形状与真服务一致）。 */
function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}
