/**
 * 样式表的两条不变量（C4）。
 *
 * ① **响应式规则必须留在末尾**。`@container` / `@media` **不增加特异性** ⇒ 写在基础规则
 *    前面会被后面的基础规则静默盖掉：0.6.0 的 `.search` flex 与 `.sort__select`
 *    max-width 就这么失效过 —— 没有报错、构建也绿，只有真机能看出「怎么没收」。
 *    这条约束以前只写在注释里（D20），现在有测试盯着。
 *
 * ② 样式表必须**真的**是那一份（锚点还在）。否则文件被清空、测试照样绿。
 *
 * ⚠️ 这是文本级检查，不做 CSS 解析：目标是「有人往末尾之后追加基础规则」时变红，
 *    不是复刻浏览器行为。所以它读源码而不是渲染结果。
 */
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

/**
 * 找源文件：vitest 里 `import.meta.url` 可能被改写成非 file 协议，
 * 所以从 cwd 往上找 —— `pnpm -C web test`（cwd=web）与仓库根直接跑都成立。
 */
function srcFile(rel: string): string {
  let dir = process.cwd()
  for (let i = 0; i < 5; i++) {
    const candidate = resolve(dir, rel)
    if (existsSync(candidate)) return candidate
    dir = resolve(dir, '..')
  }
  throw new Error(`找不到 ${rel}（从 ${process.cwd()} 往上找了 5 层）`)
}

function readStyles(): string {
  const raw = readFileSync(srcFile('src/styles.ts'), 'utf8')
  const start = raw.indexOf('css`')
  if (start < 0) throw new Error('styles.ts 里找不到 css` 模板')
  const end = raw.lastIndexOf('`')
  if (end <= start) throw new Error('styles.ts 的 css 模板没有收尾反引号')
  // 归一化行尾，免得 CRLF 影响切片。
  return raw.slice(start + 4, end).replace(/\r\n/g, '\n')
}

/** 去注释（注释里可能有 `{` `}`，会干扰深度计数）。 */
function stripComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, '')
}

/**
 * 取**顶层块**的头：每条要么是一条规则的最后一段选择器，要么是 `@container` / `@media`。
 *
 * 返回顺序与源码一致；`at` 表示这一块是不是条件规则。
 */
function topLevelBlocks(css: string): Array<{ head: string; at: boolean }> {
  const out: Array<{ head: string; at: boolean }> = []
  let depth = 0
  let start = -1
  for (let i = 0; i < css.length; i++) {
    const ch = css[i]
    if (depth === 0) {
      if (start < 0 && !/\s/.test(ch)) start = i
      if (ch === '{') {
        const head = css.slice(start, i).trim()
        out.push({ head, at: head.startsWith('@') })
        depth = 1
        start = -1
        continue
      }
      if (ch === ';') {
        // @import / @charset 这类没有块的条件规则。
        if (start >= 0) out.push({ head: css.slice(start, i).trim(), at: true })
        start = -1
      }
    } else if (ch === '{') {
      depth++
    } else if (ch === '}') {
      depth--
    }
  }
  return out
}

describe('样式表：响应式规则必须留在末尾（D20）', () => {
  it('末尾之前不许出现条件块', () => {
    const blocks = topLevelBlocks(stripComments(readStyles()))
    expect(blocks.length).toBeGreaterThan(50)

    const firstAt = blocks.findIndex((b) => b.at)
    expect(firstAt, '样式表里应当有 @container / @media 段').toBeGreaterThan(0)

    const tail = blocks.slice(firstAt)
    const leaked = tail.filter((b) => !b.at)
    if (leaked.length > 0) {
      throw new Error(
        `条件块之后又出现了 ${leaked.length} 条基础规则（会被静默盖掉）：\n` +
          leaked.slice(0, 5).map((b) => '  ' + b.head).join('\n'),
      )
    }

    // 条件块一旦开始就必须一路到底：中间混进基础规则同样算泄漏。
    expect(tail.every((b) => b.at)).toBe(true)
    // 数量锚点：这一版至少有这么多个容器查询。
    expect(tail.filter((b) => b.head.startsWith('@container')).length).toBeGreaterThanOrEqual(8)
  })
})

describe('样式表：确实是被渲染的那一份', () => {
  it('CSS 内容里不许出现反引号（会静默闭合模板字符串）', () => {
    // ⚠️ 这个坑踩过三次：注释里写 `.search` / `box-sizing` 会提前闭合 css`` 模板，
    //    报错位置指向后面的 CSS 中间（Expected ";" but found "margin"），与真因无关。
    //    单测能抓到，构建有时也能，但只有这条会直接说出原因。
    const css = readStyles()
    const tick = String.fromCharCode(96)
    const lines = css.split('\n').map((line, i) => ({ line, no: i + 1 })).filter((x) => x.line.includes(tick))
    if (lines.length > 0) {
      throw new Error(
        `CSS 内容里有 ${lines.length} 处反引号（注释里也不行）：\n` +
          lines.slice(0, 5).map((x) => `  第 ${x.no} 行：${x.line.trim()}`).join('\n'),
      )
    }
  })

  it('关键选择器都在', () => {
    const css = readStyles()
    for (const anchor of [':host', '.shell', '.grid', '.overlay', '.modal', '.preview__stage']) {
      expect(css, `样式表里应当有 ${anchor}`).toContain(anchor)
    }
    // 主题与触控两条硬约束也必须在（它们各自对应一条决策）。
    expect(css).toContain('@media (pointer: coarse)')
    expect(css).toContain('@media (forced-colors: active)')
  })

  it('element.ts 不再自带样式块（只引用 styles.ts）', () => {
    const el = readFileSync(srcFile('src/element.ts'), 'utf8')
    expect(el).toContain("from './styles.ts'")
    expect(el).not.toContain('static override styles = css`')
  })
})
