/**
 * `AssetApi` 的**直接**单测（以前只有经 element.spec 的间接覆盖）。
 *
 * 这里只测「请求怎么发、响应怎么解」——也就是最容易被后来的改动悄悄弄坏、
 * 而 DOM 层断言又说不清的那部分：
 *   · `folder` 的**三档语义**（不传 / 空串 / `a/b`）不能用真值判断；
 *   · `offset: 0` 是合法值（同样是真值判断的陷阱）；
 *   · 错误一律按 `code` 判断，不按 HTTP 状态码；
 *   · 面板不持凭据 —— 每次请求向宿主要，空令牌就不带 Authorization。
 */
import { describe, expect, it } from 'vitest'
import { AssetApi, AssetApiError } from '../src/api.ts'

interface Recorded {
  url: string
  method: string
  headers: Record<string, string>
  body?: unknown
}

/** 造一个假传输层：记录请求，按 responder 出响应。 */
function fakeFetch(responder: (url: string) => Response) {
  const calls: Recorded[] = []
  const fetchImpl = async (input: string, init?: RequestInit) => {
    calls.push({
      url: String(input),
      method: init?.method ?? 'GET',
      headers: (init?.headers as Record<string, string>) ?? {},
      body: init?.body,
    })
    return responder(String(input))
  }
  return { calls, fetchImpl }
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

const listBody = { items: [], total: 0 }

describe('AssetApi · 请求形状', () => {
  it('baseUrl 的尾斜杠被去掉（不拼出 //assets）', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json(listBody))
    await new AssetApi({ baseUrl: '/api/v1/', fetchImpl }).list()
    expect(calls[0]!.url).toBe('/api/v1/assets')
  })

  it('folder 三档：不传 / 空串（只要根） / a/b（该文件夹直属）', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json(listBody))
    const api = new AssetApi({ baseUrl: '/x', fetchImpl })

    await api.list({})
    await api.list({ folder: '' })
    await api.list({ folder: 'a/b' })

    expect(calls[0]!.url).not.toContain('folder')
    // ⚠️ 空串必须**发出去**：吞掉它会让「只要根」退化成「不限文件夹」。
    expect(calls[1]!.url).toContain('folder=')
    expect(calls[2]!.url).toContain('folder=a%2Fb')
  })

  it('offset 0 也要发（0 是合法页码，不是「没给」）', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json(listBody))
    await new AssetApi({ baseUrl: '/x', fetchImpl }).list({ offset: 0 })
    expect(calls[0]!.url).toContain('offset=0')
  })

  it('sort / order 原样透传（白名单校验在服务端）', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json(listBody))
    await new AssetApi({ baseUrl: '/x', fetchImpl }).list({ sort: 'filename', order: 'asc' })
    expect(calls[0]!.url).toContain('sort=filename')
    expect(calls[0]!.url).toContain('order=asc')
  })

  it('kind 多值（逗号分隔）原样发', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json(listBody))
    await new AssetApi({ baseUrl: '/x', fetchImpl }).list({ kind: 'video,audio' })
    expect(calls[0]!.url).toContain('kind=video%2Caudio')
  })

  it('路径参数会转义（id 里带斜杠也不会跑到别的路由）', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ id: 'x' }))
    await new AssetApi({ baseUrl: '/x', fetchImpl }).get('a/b')
    expect(calls[0]!.url).toBe('/x/assets/a%2Fb')
  })

  it('上传不手设 Content-Type（否则 multipart 会缺 boundary）', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ id: 'x' }, 201))
    const file = new File([new Uint8Array([1, 2, 3])], 'a.png', { type: 'image/png' })
    await new AssetApi({ baseUrl: '/x', fetchImpl }).upload(file)
    const headers = calls[0]!.headers
    expect(Object.keys(headers).some((k) => k.toLowerCase() === 'content-type')).toBe(false)
  })
})

describe('AssetApi · 令牌（面板不持凭据）', () => {
  it('每次请求都向宿主要，并放进 Authorization', async () => {
    let issued = 0
    const { calls, fetchImpl } = fakeFetch(() => json(listBody))
    const api = new AssetApi({
      baseUrl: '/x',
      fetchImpl,
      getToken: () => `t${++issued}`,
    })
    await api.list()
    await api.list()
    expect(calls[0]!.headers.Authorization).toBe('Bearer t1')
    expect(calls[1]!.headers.Authorization).toBe('Bearer t2')
  })

  it('宿主还没准备好令牌时不带 Authorization（面板不自己编一个）', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json(listBody))
    const api = new AssetApi({ baseUrl: '/x', fetchImpl, getToken: () => '' })
    await api.list()
    expect(calls[0]!.headers.Authorization).toBeUndefined()
  })

  it('没给 getToken 时也不带（公开读的场合）', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json(listBody))
    await new AssetApi({ baseUrl: '/x', fetchImpl }).list()
    expect(calls[0]!.headers.Authorization).toBeUndefined()
  })

  it('宿主 getToken 抛错 ⇒ 报 unauthenticated，**不是** storage_error（F-25）', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json(listBody))
    const api = new AssetApi({
      baseUrl: '/x',
      fetchImpl,
      getToken: () => {
        throw new Error('宿主还没登录')
      },
    })
    // 原实现里这个普通 Error 会被面板兜底成「存储出错」，排障方向被带偏。
    await expect(api.list()).rejects.toMatchObject({
      status: 401,
      code: 'unauthenticated',
      message: '宿主还没登录',
    })
    // 取令牌就失败了 ⇒ 一个请求都不该发出去。
    expect(calls.length).toBe(0)
  })

  it('宿主 getToken 异步 reject 也一样翻译', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json(listBody))
    const api = new AssetApi({
      baseUrl: '/x',
      fetchImpl,
      getToken: () => Promise.reject(new Error('令牌服务 502')),
    })
    await expect(api.list()).rejects.toMatchObject({ code: 'unauthenticated' })
    expect(calls.length).toBe(0)
  })
})

describe('AssetApi · 错误口径（按 code 判断，不按状态码）', () => {
  it('非 2xx + JSON ⇒ AssetApiError 带 code / status / detail', async () => {
    const { fetchImpl } = fakeFetch(() =>
      json({ code: 'folder_not_empty', message: '文件夹非空', detail: { asset_count: 2 } }, 409),
    )
    const api = new AssetApi({ baseUrl: '/x', fetchImpl })
    await expect(api.list()).rejects.toBeInstanceOf(AssetApiError)
    try {
      await api.list()
    } catch (err) {
      const e = err as AssetApiError
      expect(e.code).toBe('folder_not_empty')
      expect(e.status).toBe(409)
      expect(e.detail).toEqual({ asset_count: 2 })
    }
  })

  it('非 2xx 且响应体不是 JSON ⇒ 兜底 code 是 storage_error', async () => {
    const { fetchImpl } = fakeFetch(() => new Response('<html>502</html>', { status: 502 }))
    const api = new AssetApi({ baseUrl: '/x', fetchImpl })
    await expect(api.list()).rejects.toMatchObject({ code: 'storage_error', status: 502 })
  })

  it('204 无响应体 ⇒ 正常 resolve，不去 parse JSON', async () => {
    const { fetchImpl } = fakeFetch(() => new Response(null, { status: 204 }))
    const api = new AssetApi({ baseUrl: '/x', fetchImpl })
    await expect(api.remove('id')).resolves.toBeUndefined()
  })

  it('PATCH 带 JSON body 与 Content-Type', async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ id: 'x' }))
    await new AssetApi({ baseUrl: '/x', fetchImpl }).patch('x', { filename: 'b.png' })
    expect(calls[0]!.method).toBe('PATCH')
    expect(calls[0]!.headers['Content-Type']).toBe('application/json')
    expect(JSON.parse(String(calls[0]!.body))).toEqual({ filename: 'b.png' })
  })
})
