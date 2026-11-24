/**
 * 媒体 URL 的**白名单解析** —— 从 `element.ts` 的 `mediaUrl()` 里分出来的纯函数。
 *
 * 为什么单独成文件：这条规则以前是 `if (!path.startsWith('/')) return path`，
 * 也就是「不认识的形态**原样放行**」。而这个返回值会同时进
 * `<img src>`、`<video src>`、`<a href>`，以及下载按钮的**程序化 click** ——
 * 最后那个等于一次可执行的跳转（审计 F-19）。规则本身是纯判定，
 * 放在这里才能逐条测。
 */

/**
 * 拒绝时返回的占位值。
 *
 * ⚠️ 为什么不是空串：`<img src="">` 会去请求**当前页面**（多发一次请求、
 *    还可能被当成 HTML 去解析），而 `<a href="">` 点下去就是刷新。
 *    `about:blank` 两者都不会发生。
 */
export const MEDIA_FALLBACK = 'about:blank'

/**
 * 入参是否可接受。只放两种形态：
 *
 * 1. **站内绝对路径** `/media/...`（契约里 `Asset.url` 的正常形态）；
 * 2. **显式 `http(s)://`**（宿主接了 CDN 时）。
 *
 * ⚠️ `//host/x` 虽然也以 `/` 开头，但它是**协议相对** URL ⇒ 会解析成
 *    `https://host/x`，把请求（连同 Referer）打到第三方域。必须单独挡掉。
 * ⚠️ 其余一律拒：`javascript:`（可在 `href` 上执行）、`data:`（可绕过后端
 *    直接内联内容）、`blob:` / `file:` 同理。
 */
export function isAcceptableMediaPath(path: string): boolean {
  if (!path) return false
  // ⚠️ WHATWG URL 对 special scheme 把 `\` 当 `/`、并直接删除 tab/换行 ⇒
  //    `/\evil.example/a.png`、`/<tab>/evil.example/...` 会解析成协议相对 URL
  //    打到第三方域（ocr 全仓扫描 C3，node 实证）。先拒这些字符再判形态。
  if (/[\\\t\n\r]/.test(path)) return false
  if (/^https?:\/\//i.test(path)) return true
  return path.startsWith('/') && !path.startsWith('//')
}

/**
 * 解析成可直接放进 `src` / `href` 的字符串。
 *
 * @param path   契约给的 `Asset.url` / 派生图 URL。
 * @param baseUrl 面板的 `baseUrl`（相对路径按它解析）。
 * @param origin  页面 origin（测试里显式传入；不传则用 `globalThis.location`）。
 */
export function resolveMediaUrl(path: string, baseUrl: string, origin?: string): string {
  if (!isAcceptableMediaPath(path)) return MEDIA_FALLBACK
  try {
    const href = origin ?? globalThis.location?.href
    const base = new URL(baseUrl || '/', href)
    return new URL(path, base).toString()
  } catch {
    return MEDIA_FALLBACK
  }
}
