/**
 * 媒体 URL 的白名单（`src/media-url.ts`，审计 F-19）。
 *
 * ⚠️ 这个文件存在的理由：这条规则以前是「不以 `/` 开头就原样返回」，而返回值
 *    会进 `<a href>` + 程序化 `click()`（下载按钮）⇒ 一条 `javascript:` 的
 *    `Asset.url` 就是一次可执行跳转。改成纯判定之后，各种形态能逐条钉住。
 */
import { describe, expect, it } from 'vitest'
import { isAcceptableMediaPath, MEDIA_FALLBACK, resolveMediaUrl } from '../src/media-url.ts'

const ORIGIN = 'https://host.example/app/'

describe('媒体 URL · 白名单（isAcceptableMediaPath）', () => {
  it('放行站内绝对路径与显式 http(s)', () => {
    expect(isAcceptableMediaPath('/media/2026/11/a.png')).toBe(true)
    expect(isAcceptableMediaPath('https://cdn.example/a.png')).toBe(true)
    expect(isAcceptableMediaPath('HTTP://cdn.example/a.png')).toBe(true)
  })

  it('挡掉可执行 / 内联协议', () => {
    expect(isAcceptableMediaPath('javascript:alert(1)')).toBe(false)
    expect(isAcceptableMediaPath('JaVaScRiPt:alert(1)')).toBe(false)
    expect(isAcceptableMediaPath('data:image/png;base64,AAAA')).toBe(false)
    expect(isAcceptableMediaPath('blob:https://host.example/x')).toBe(false)
    expect(isAcceptableMediaPath('file:///etc/passwd')).toBe(false)
  })

  it('挡掉**协议相对** URL（`//host/x` 会把请求打到第三方域）', () => {
    expect(isAcceptableMediaPath('//evil.example/a.png')).toBe(false)
    // 只挡两个斜杠：三斜杠是本机路径的畸形写法，同样不接受。
    expect(isAcceptableMediaPath('///evil.example/a.png')).toBe(false)
  })

  it('挡掉反斜杠 / 控制字符绕过（WHATWG URL 把 \\ 当 /、删 tab/换行 ⇒ 协议相对）', () => {
    // ocr 全仓扫描 C3：这两个形态曾通过白名单，node 实测解析到第三方域。
    expect(isAcceptableMediaPath('/\\evil.example/a.png')).toBe(false)
    expect(isAcceptableMediaPath('/\t/evil.example/a.png')).toBe(false)
    expect(isAcceptableMediaPath('/\n/evil.example/a.png')).toBe(false)
    expect(isAcceptableMediaPath('/\r/evil.example/a.png')).toBe(false)
    expect(isAcceptableMediaPath('/media/a.png\t')).toBe(false)
    expect(isAcceptableMediaPath('https://cdn.example\\evil.example/a.png')).toBe(false)
  })

  it('空串不接受', () => {
    expect(isAcceptableMediaPath('')).toBe(false)
  })
})

describe('媒体 URL · 解析（resolveMediaUrl）', () => {
  it('站内路径按 baseUrl 拼（拓扑 A：服务在另一个源上）', () => {
    expect(resolveMediaUrl('/media/a.png', '/api/v1', ORIGIN)).toBe('https://host.example/media/a.png')
  })

  it('绝对 URL 原样通过', () => {
    expect(resolveMediaUrl('https://cdn.example/a.png', '/api/v1', ORIGIN)).toBe(
      'https://cdn.example/a.png',
    )
  })

  it('非法形态降级成 about:blank（既不发请求、也不刷新页面）', () => {
    expect(resolveMediaUrl('javascript:alert(1)', '/api/v1', ORIGIN)).toBe(MEDIA_FALLBACK)
    expect(resolveMediaUrl('//evil.example/a.png', '/api/v1', ORIGIN)).toBe(MEDIA_FALLBACK)
    expect(resolveMediaUrl('', '/api/v1', ORIGIN)).toBe(MEDIA_FALLBACK)
    expect(resolveMediaUrl('/\\evil.example/a.png', '/api/v1', ORIGIN)).toBe(MEDIA_FALLBACK)
    expect(resolveMediaUrl('/\t/evil.example/a.png', '/api/v1', ORIGIN)).toBe(MEDIA_FALLBACK)
  })

  it('baseUrl 畸形时也不抛（降级成 about:blank）', () => {
    // `new URL('http://')` 会抛 ⇒ 走 catch。宁可不显示图，也不要按一个
    // 猜出来的源去取。
    expect(resolveMediaUrl('/media/a.png', 'http://', ORIGIN)).toBe(MEDIA_FALLBACK)
  })
})
