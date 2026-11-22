/**
 * **真后端联调**（可选，默认跳过）。
 *
 * 面板的其它测试全打假后端（那是 A4 的要求）；这一条的作用不同：
 * 它验证**面板与 Go 参考实现真的能对上** —— 两边是照同一份 `spec/openapi.yaml`
 * 各自实现的，从没一起跑过的话，「契约一致」只是信念。
 *
 * 跑法（先起服务）：
 *
 * ```bash
 * # 1) 起 Go 服务（另开一个终端）
 * cd server && WEAVE_ASSET_SECRET=dev-secret \
 *   WEAVE_ASSET_MEDIA_ROOT=/tmp/wa-media WEAVE_ASSET_DB=/tmp/wa.db \
 *   WEAVE_ASSET_LISTEN=:18081 go run ./cmd/weave-asset serve
 *
 * # 2) 跑这条测试
 * WA_INTEGRATION_BASE=http://127.0.0.1:18081/api/v1 \
 * WA_INTEGRATION_SECRET=dev-secret \
 *   pnpm test -- test/integration.spec.ts
 * ```
 *
 * ⚠️ 没有这两个环境变量时会**跳过**（不假装通过）。
 */
// @vitest-environment-options {"settings":{"fetch":{"disableSameOriginPolicy":true}}}

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { defineAssetPicker, PICK_EVENT } from '../src/index.ts'
import type { PickedAsset, WeaveAssetPickerElement } from '../src/index.ts'

const BASE = process.env.WA_INTEGRATION_BASE
const SECRET = process.env.WA_INTEGRATION_SECRET

/** 手写 HS256 令牌（不引依赖）：面板本身不签令牌，这里只是在扮演「宿主」。 */
async function signToken(secret: string): Promise<string> {
  const enc = new TextEncoder()
  const b64url = (bytes: Uint8Array): string => {
    let binary = ''
    for (const byte of bytes) binary += String.fromCharCode(byte)
    return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  }
  const header = b64url(enc.encode(JSON.stringify({ alg: 'HS256', typ: 'JWT' })))
  const payload = b64url(
    enc.encode(
      JSON.stringify({
        sub: 'u_integration',
        scope: ['asset:read', 'asset:write'],
        exp: Math.floor(Date.now() / 1000) + 600,
      }),
    ),
  )
  const key = await crypto.subtle.importKey(
    'raw',
    enc.encode(secret),
    { name: 'HMAC', hash: 'SHA-256' },
    false,
    ['sign'],
  )
  const signature = await crypto.subtle.sign('HMAC', key, enc.encode(`${header}.${payload}`))
  return `${header}.${payload}.${b64url(new Uint8Array(signature))}`
}

/**
 * 仓库里的真样本（`spec/testdata/ok.png`，8×8 合法 PNG）。
 *
 * ⚠️ 不手搓 PNG 字节 —— 我搓过一次，CRC 不对 ⇒ 服务端按 R5.2 判 `corrupt_image`
 * （那是**服务端正确**，不是面板的错）。样本复用仓库的那一份，顺便少一处漂移。
 */
function samplePNG(): ArrayBuffer {
  const buf = readFileSync(resolve(process.cwd(), '../spec/testdata/ok.png'))
  // ⚠️ 显式切出「只属于这份 buffer 的 ArrayBuffer」—— 直接给 `Uint8Array` 会被
  //    TS 5.9 判成 `Uint8Array<ArrayBufferLike>`，而 `BlobPart` 只接受 `ArrayBuffer`。
  return buf.buffer.slice(buf.byteOffset, buf.byteOffset + buf.byteLength) as ArrayBuffer
}

describe.skipIf(!BASE || !SECRET)('真后端联调（面板 ↔ Go 参考实现）', () => {
  it('上传 → 列表 → 选中：面板与 Go 实现能对上', async () => {
    defineAssetPicker()
    const token = await signToken(SECRET as string)

    // ⓪ 先验令牌本身（把「令牌签错」与「面板错」分开 —— 否则失败信息会混在一起）
    const probe = await fetch(`${BASE}/assets?limit=1`, { headers: { Authorization: `Bearer ${token}` } })
    expect(probe.status, `令牌被拒：${probe.status} ${await probe.clone().text()}`).toBe(200)

    const el = document.createElement('weave-asset-picker') as WeaveAssetPickerElement
    el.baseUrl = BASE as string
    el.getToken = () => token
    el.allowUpload = true
    // 不注入 fetchImpl ⇒ 用全局 fetch ⇒ 打的是**真的** Go 服务
    document.body.append(el)
    await el.ready
    await el.updateComplete

    // ① 上传（服务端会做魔数/二次解码/EXIF/派生图那一整条链）
    //
    // ⚠️ `.upload input` **只在菜单展开后**才存在（renderUpload 里的 `uploadMenuOpen`）。
    //    直接 querySelector 会拿到 null，而本文件默认被 `describe.skipIf` 跳过 ⇒
    //    一旦有人配上联调环境变量，它会以 TypeError 崩掉，而不是给出有用的失败信息
    //    （审计 F-18：一条「有联调覆盖」却启用即崩的用例）。
    const uploadButton = el.shadowRoot?.querySelector(
      '.upload button[aria-haspopup="menu"]',
    ) as HTMLButtonElement | null
    expect(uploadButton, '上传按钮不存在（.upload button[aria-haspopup="menu"]）').toBeTruthy()
    uploadButton!.click()
    await el.updateComplete

    const input = el.shadowRoot?.querySelector('.upload input') as HTMLInputElement | null
    expect(input, '展开上传菜单后仍找不到 .upload input').toBeTruthy()
    const file = new File([samplePNG()], 'integration.png', { type: 'image/png' })
    Object.defineProperty(input!, 'files', { value: [file], configurable: true })
    input!.dispatchEvent(new Event('change'))

    // 上传后有一次 reload（async 派生图还在后台跑，但列表项已经在了）
    await new Promise((resolve) => setTimeout(resolve, 800))
    await el.ready
    await el.updateComplete

    const shownError = el.shadowRoot?.querySelector('.error')?.textContent ?? ''
    expect(shownError, `面板报错了：${shownError}`).toBe('')
    expect(el.shadowRoot?.querySelectorAll('.cell').length).toBeGreaterThan(0)
    expect(el.shadowRoot?.textContent).toContain('integration.png')

    // ② 选中 ⇒ detail 是相对路径（R12：面板不拼域名）
    const picked = new Promise<PickedAsset>((resolve) => {
      el.addEventListener(PICK_EVENT, (event) => resolve((event as CustomEvent<PickedAsset>).detail), { once: true })
    })
    const cell = el.shadowRoot?.querySelector('.cell') as HTMLButtonElement | null
    expect(cell, '列表里没有 .cell').toBeTruthy()
    // ⚠️ 单击只做**选中/高亮**（0.5.0 起）；派 `pick` 的是**双击**（或卡片/预览里的「选择」按钮）。
    //    旧用例用单击后 `await picked` —— 那条 promise 永远不 resolve ⇒ 30s 超时
    //    （审计 F-18 的第二处：修好上传 input 之后才暴露出来）。
    cell!.dispatchEvent(new MouseEvent('dblclick', { bubbles: true, composed: true }))
    const detail = await picked
    expect(detail.url.startsWith('/media/')).toBe(true)
    expect(detail.url).not.toContain('://')

    // ③ 那个 URL 真能取到字节（公开读，不带令牌 —— auth.md §5）
    const mediaResponse = await fetch(new URL(detail.url, BASE as string).toString())
    expect(mediaResponse.status).toBe(200)
  }, 30_000)
})
