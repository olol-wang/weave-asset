/**
 * 预览缩放的**纯数学** —— 从 `element.ts` 里分出来的第三块（审计 F-15）。
 *
 * ⚠️ 为什么这一块**不**像上传 / 列表那样搬进 `ReactiveController`：
 *    预览的状态只有四个字段，而它的每个动作（开层 / 切图 / 量尺寸 / 还焦点）
 *    都要读 `shadowRoot` 里的舞台、`tiles` 与 `goPage()` —— 搬出去要把这些
 *    全部变成 host 接口，耦合面比留在元素里更大，收益为负。
 *    真正能独立的是**数学**，而它恰好是原来唯一没被测到的部分
 *    （happy-dom 里 `clientWidth` 恒为 0 ⇒ `measurePreview` 每次都早退）。
 */

/**
 * 预览缩放的**上下限**（100% = 适应窗口）。
 *
 * ⚠️ 为什么基准是「适应窗口」而不是自然像素：素材里既有 8×8 的占位图，
 * 也有 4000px 的原图 —— 以自然像素为 100% 时，前者永远是个点、后者一开就巨大。
 * 以「适应窗口」为 100% 对两者都合理；放大后用容器滚动查看（不引入拖拽，
 * 滚动条本身就是键盘可达的平移手段）。
 */
export const PREVIEW_ZOOM_MIN = 0.5
export const PREVIEW_ZOOM_MAX = 4
export const PREVIEW_ZOOM_STEP = 0.25

/** 小图放大的**长边上限**（避免把 8×8 的图标糊成半屏）。 */
export const PREVIEW_UPSCALE_MAX_PX = 240

/** 「100% ＝ 适应窗口」时图片的像素尺寸。 */
export interface PreviewBase {
  w: number
  h: number
}

/**
 * 把任意缩放值夹进上下限。
 *
 * ⚠️ 走**整数百分比**：`1 + 0.25 - 0.25` 这类步进会留下 0.9999999 的残差，
 *    显示成「100%」却让 `zoom !== 1` 成立（模板据此加 `zoomed` 类，视觉上就是
 *    一次没来由的跳变）。
 */
export function clampZoom(next: number): number {
  const percent = Math.round(next * 100)
  const clamped = Math.min(PREVIEW_ZOOM_MAX * 100, Math.max(PREVIEW_ZOOM_MIN * 100, percent))
  return clamped / 100
}

/**
 * 算出「100% ＝ 适应窗口」的基准尺寸。
 *
 * - 大图：按 `min(boxW/naturalW, boxH/naturalH)` 缩到能放进舞台；
 * - 小图：最多放大到长边 `PREVIEW_UPSCALE_MAX_PX`（8×8 占位图不该糊成半屏）；
 * - 任一边量不到（0 或缺失）⇒ `null`，此时模板不带内联尺寸，交给 CSS 的
 *   `max-width` / `max-height` 自适应。
 */
export function fitPreviewSize(input: {
  naturalW: number
  naturalH: number
  boxW: number
  boxH: number
}): PreviewBase | null {
  const { naturalW, naturalH, boxW, boxH } = input
  if (!naturalW || !naturalH || !boxW || !boxH) return null
  const fit = Math.min(boxW / naturalW, boxH / naturalH)
  const upscaleCap = Math.max(1, PREVIEW_UPSCALE_MAX_PX / Math.max(naturalW, naturalH))
  const scale = Math.min(fit, upscaleCap)
  return {
    w: Math.max(1, Math.round(naturalW * scale)),
    h: Math.max(1, Math.round(naturalH * scale)),
  }
}

/**
 * 预览图的内联尺寸（没量到基准 ⇒ 空串，交给 CSS）。
 *
 * ⚠️ `max-width` / `max-height` 必须显式 `none`：舞台的 CSS 给图片加了上限，
 *    放大时那两条会把内联宽高再压回去（表现为「点了放大但图没变大」）。
 */
export function previewImgStyle(base: PreviewBase | null, zoom: number): string {
  if (!base) return ''
  const width = Math.round(base.w * zoom)
  const height = Math.round(base.h * zoom)
  return `width:${width}px;height:${height}px;max-width:none;max-height:none;`
}
