/**
 * 预览缩放的**纯数学**（`src/preview-zoom.ts`）。
 *
 * ⚠️ 这个文件存在的理由与 `focus.spec.ts` 同：拟合公式以前埋在 `measurePreview`
 *    里，而 happy-dom 的 `clientWidth` 恒为 0 ⇒ 那条路径每次都早退，
 *    整个公式在自动测试里**一行都没跑过**（只有真浏览器截图能看出对错）。
 *    抽成纯函数后，小图放大上限、超高图的取小值、量不到返回 null 都能三行一测。
 */
import { describe, expect, it } from 'vitest'
import {
  clampZoom,
  fitPreviewSize,
  previewImgStyle,
  PREVIEW_ZOOM_MAX,
  PREVIEW_ZOOM_MIN,
  PREVIEW_UPSCALE_MAX_PX,
} from '../src/preview-zoom.ts'

describe('预览缩放 · 夹取（clampZoom）', () => {
  it('低于下限 / 高于上限都被夹住', () => {
    expect(clampZoom(0.1)).toBe(PREVIEW_ZOOM_MIN)
    expect(clampZoom(9)).toBe(PREVIEW_ZOOM_MAX)
  })

  it('区间内原样通过', () => {
    expect(clampZoom(1)).toBe(1)
    expect(clampZoom(1.25)).toBe(1.25)
    expect(clampZoom(2)).toBe(2)
  })

  it('按**整数百分比**取整（模板显示与「是不是 100%」的比较都靠它）', () => {
    // 不取整时 `zoom * 100` 会长出 123.39999999999999 这样的小数。
    expect(clampZoom(1.234)).toBe(1.23)
    expect(clampZoom(1.236)).toBe(1.24)
  })
})

describe('预览缩放 · 适应窗口的基准尺寸（fitPreviewSize）', () => {
  it('大图按「能放进舞台」缩小', () => {
    // 4000×3000 放进 800×600：两边都是 0.2 ⇒ 800×600。
    expect(fitPreviewSize({ naturalW: 4000, naturalH: 3000, boxW: 800, boxH: 600 })).toEqual({
      w: 800,
      h: 600,
    })
  })

  it('小图放大有长边上限（8×8 不该糊成半屏）', () => {
    const size = fitPreviewSize({ naturalW: 8, naturalH: 8, boxW: 800, boxH: 600 })
    expect(size).toEqual({ w: PREVIEW_UPSCALE_MAX_PX, h: PREVIEW_UPSCALE_MAX_PX })
  })

  it('超高图取**较小**的那个比例（先贴住高，不会横向溢出）', () => {
    // 100×1000 放进 800×600：fit = min(8, 0.6) = 0.6 ⇒ 60×600。
    // 放大上限是 240/1000 = 0.24 —— 但 `Math.max(1, …)` 把上限抬到 1，
    // 所以这里生效的是 fit（图比上限还小）。
    expect(fitPreviewSize({ naturalW: 100, naturalH: 1000, boxW: 800, boxH: 600 })).toEqual({
      w: 60,
      h: 600,
    })
  })

  it('任一边量不到 ⇒ null（交给 CSS 自适应，不猜尺寸）', () => {
    expect(fitPreviewSize({ naturalW: 0, naturalH: 10, boxW: 800, boxH: 600 })).toBeNull()
    expect(fitPreviewSize({ naturalW: 10, naturalH: 10, boxW: 0, boxH: 600 })).toBeNull()
    expect(fitPreviewSize({ naturalW: 10, naturalH: 0, boxW: 800, boxH: 600 })).toBeNull()
    expect(fitPreviewSize({ naturalW: 10, naturalH: 10, boxW: 800, boxH: 0 })).toBeNull()
  })

  it('结果取整（内联尺寸带小数会引发布局抖动）', () => {
    // 1000×1000 放进 333×333：fit = 0.333 ⇒ 333×333。
    const size = fitPreviewSize({ naturalW: 1000, naturalH: 1000, boxW: 333, boxH: 333 })
    expect(size).toEqual({ w: 333, h: 333 })
    expect(Number.isInteger(size?.w)).toBe(true)
    expect(Number.isInteger(size?.h)).toBe(true)
  })
})

describe('预览缩放 · 内联尺寸（previewImgStyle）', () => {
  it('没量到基准 ⇒ 空串（模板据此不写 style，交给 CSS）', () => {
    expect(previewImgStyle(null, 1)).toBe('')
  })

  it('按缩放倍数算，并显式清掉 max-width / max-height', () => {
    // 舞台的 CSS 给图片加了上限；不清掉的话放大等于没放大。
    expect(previewImgStyle({ w: 100, h: 50 }, 2)).toBe(
      'width:200px;height:100px;max-width:none;max-height:none;',
    )
    expect(previewImgStyle({ w: 100, h: 50 }, 1)).toBe(
      'width:100px;height:50px;max-width:none;max-height:none;',
    )
  })
})
