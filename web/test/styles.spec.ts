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

/**
 * 取**顶层规则**的「选择器组 + 规则体」（跳过 `@container` / `@media` 块）。
 *
 * 与 `topLevelBlocks` 同一个手写扫描器：这个仓库不做 CSS 解析，
 * 目标是「有人删掉那条 flex 时变红」，不是复刻浏览器行为。
 */
function topLevelRules(css: string): Array<{ selectors: string[]; body: string }> {
  const out: Array<{ selectors: string[]; body: string }> = []
  let depth = 0
  let headStart = -1
  let bodyStart = -1
  let head = ''
  for (let i = 0; i < css.length; i++) {
    const ch = css[i]
    if (depth === 0) {
      if (headStart < 0 && !/\s/.test(ch)) headStart = i
      if (ch === '{') {
        head = css.slice(headStart, i).trim()
        depth = 1
        bodyStart = i + 1
        headStart = -1
        continue
      }
      if (ch === ';') {
        // @import / @charset 这类没有块的条件规则，跳过。
        headStart = -1
      }
    } else if (ch === '{') {
      depth++
    } else if (ch === '}') {
      depth--
      if (depth === 0) {
        if (head && !head.startsWith('@')) {
          out.push({ selectors: head.split(',').map((s) => s.trim()), body: css.slice(bodyStart, i) })
        }
        head = ''
        bodyStart = -1
      }
    }
  }
  return out
}

/**
 * ③ 顶栏 / 面包屑 / 分页不许被放大 `.content` 压扁。
 *
 * `.main` 是 flex 列，子项默认 `flex-shrink: 1`。列表很长时 `.content` 的
 * flex-basis 很大 ⇒ 收缩量按比例也分给上面这几行；而 `.crumbs` 自带的
 * `min-height: 40px` 顶掉了「自动最小尺寸 = 内容高度」⇒ 它被压到 40–65px，
 * 换行后的第二、三行**溢出到 `.content` 上，盖住第一排卡片**。
 *
 * 真机（390px 宽 iframe 复现，2026-11-23）：crumbs 内容需要 95px、实拿 65px，
 * 单选动作条压住第一排卡片 23px；`scrollHeight` 95 > `clientHeight` 65 就是证据。
 * 这条是 CSS 级不变量，happy-dom 不做 flex 布局 ⇒ 只能做文本级断言（同上面两条）。
 */
describe('样式表：固定行不许被内容压扁（移动端遮挡）', () => {
  const fixedRows = ['.topbar', '.crumbs', '.pager']

  for (const selector of fixedRows) {
    it(`${selector} 必须 flex: 0 0 auto，且后面没人再改 flex`, () => {
      const rules = topLevelRules(stripComments(readStyles()))
      const hits = rules.filter((r) => r.selectors.includes(selector))
      expect(hits.length, `样式表里应当有 ${selector} 的规则`).toBeGreaterThan(0)

      const at = hits.findIndex((r) => /flex:\s*0\s+0\s+auto/.test(r.body))
      expect(
        at,
        `${selector} 少了 flex: 0 0 auto —— 长列表会把这一行压扁并盖住内容区`,
      ).toBeGreaterThanOrEqual(0)

      // 同特异性下后写的赢：它之后再出现 flex / flex-shrink 就等于把上面那条废掉了。
      const later = hits.slice(at + 1).filter((r) => /(^|[\s;])flex(-shrink)?\s*:/.test(r.body))
      expect(
        later.map((r) => r.body.replace(/\s+/g, ' ').trim()),
        `${selector} 的 flex: 0 0 auto 被后面的规则覆盖了`,
      ).toEqual([])
    })
  }

  it('内容区仍然自己滚（收缩由它吸收）', () => {
    const rules = topLevelRules(stripComments(readStyles()))
    const content = rules.filter((r) => r.selectors.includes('.content'))
    expect(content.length).toBeGreaterThan(0)
    const body = content[content.length - 1].body.replace(/\s+/g, ' ')
    expect(body).toContain('overflow: auto')
  })
})

/**
 * ④ 长文件名不许撑破布局。
 *
 * 两处真机（390px 宽）实测：
 *   · 「已选：{文件名}」是 nowrap，而 .actions 作为 flex 项的自动最小尺寸是
 *     min-content ⇒ 它被撑到 648px（模态内宽只有 317px），6 个动作按钮整个被顶出模态；
 *   · 卡片文件名用单层 -webkit-line-clamp 时，被截掉的行仍会绘制并**穿过**
 *     overflow: hidden（.name 与 .cell 都拦不住）⇒ 文字画到卡片外面。
 *
 * 前者靠 .actions 的 min-width: 0，后者靠 .name（裁切）/ .name__text（clamp）两层。
 * 删掉任意一条，长文件名就会重新撑破或漏出布局。
 */
describe('样式表：长文件名不许撑破布局', () => {
  it('.actions 允许收缩（否则 nowrap 的「已选：…」把按钮顶出模态）', () => {
    const css = stripComments(readStyles())
    expect(css, '.actions 少了 min-width: 0').toMatch(/\.actions\s*\{[^}]*min-width:\s*0\s*;/)
  })

  it('文件名两层：外层裁切、内层 clamp 两行', () => {
    const css = stripComments(readStyles())
    expect(css, '.name 少了 overflow: hidden（外层裁切）').toMatch(/\.name\s*\{[^}]*overflow:\s*hidden\s*;/)
    expect(css, '.name 少了 max-height 兜底').toMatch(
      /\.name\s*\{[^}]*max-height:\s*calc\(2 \* 1\.35em \+ 10px\)/,
    )
    expect(css, '.name__text 少了 overflow: hidden').toMatch(
      /\.name__text\s*\{[^}]*overflow:\s*hidden\s*;/,
    )
    expect(css, '.name__text 少了 -webkit-line-clamp: 2').toMatch(
      /\.name__text\s*\{[^}]*-webkit-line-clamp:\s*2\s*;/,
    )
  })

  it('element.ts 里文件名确实包了内层（只有 CSS 没有包裹等于没修）', () => {
    const el = readFileSync(srcFile('src/element.ts'), 'utf8')
    expect(el).toContain('class="name__text"')
  })
})

/**
 * ⑤ 预览层的高度分配：只有图片舞台让位，文字行不许被压扁。
 *
 * `.modal--preview` 有 max-height: 86dvh ⇒ 内容一超，flex 子项按比例被压扁；
 * 而 `.preview` 原本是普通块，被压扁的只是那个盒子 ⇒ 行按原高排布、溢出到彼此
 * 身上：提示语折成两行时正好压住下面的 meta（390×780 实测：「…切换图」的「片」
 * 盖在 image/jpeg 那一行上）。
 *
 * 修法是 .preview 变 flex 列 ＋ 舞台 flex: 0 1 auto ＋ 其余行 flex: 0 0 auto。
 * 删掉任意一条，超高时又会压到文字。
 */
describe('样式表：预览层只让图片让位', () => {
  const fixedRows = [
    '.modal--preview .preview__tools',
    '.modal--preview .preview__hint',
    '.modal--preview .preview__meta',
  ]

  it('工具条 / 提示 / meta 在同一条规则里 flex: 0 0 auto', () => {
    const rules = topLevelRules(stripComments(readStyles()))
    const hit = rules.find((r) => fixedRows.every((s) => r.selectors.includes(s)))
    expect(hit, '这三行应当在同一条规则里固定高度').toBeTruthy()
    expect(hit!.body.replace(/\s+/g, ' ')).toContain('flex: 0 0 auto')
  })

  it('.preview 是 flex 列（否则上面那条 flex 声明作用不到）', () => {
    const rules = topLevelRules(stripComments(readStyles()))
    const prev = rules.filter((r) => r.selectors.includes('.modal--preview .preview'))
    expect(prev.length).toBeGreaterThan(0)
    const body = prev[prev.length - 1].body.replace(/\s+/g, ' ')
    expect(body).toContain('display: flex')
    expect(body).toContain('flex-direction: column')
  })

  it('.preview__stage 可收缩（高度不够时先压图片）', () => {
    const rules = topLevelRules(stripComments(readStyles()))
    const stage = rules.filter((r) => r.selectors.includes('.preview__stage'))
    expect(stage.length).toBeGreaterThan(0)
    expect(stage[stage.length - 1].body.replace(/\s+/g, ' ')).toContain('flex: 0 1 auto')
  })
})

/**
 * ⑥ 顶栏在容器 ≥ 521 时必须是一行（0.9.0 收尾）。
 *
 * 顶栏是 `flex-wrap: wrap`，而**换行按 flex-basis 算，不按收缩后的宽度算** ⇒
 * 基准本身就是「什么时候换行」的阈值。实测（内联，宿主宽 = 容器宽）：
 *   · 561–604 被「搜索 flex: 1 1 100%」整段钉成两行；基准 180 同样放不下
 *     （422 > 可用 391）⇒ 上传掉到第二行，顶栏 47 → 83；
 *   · 721 起标签回来会加宽 101px（排序 108 → 138、新建 42 → 113，粗指针）⇒
 *     紧凑档只到 720 时 721–759 又是两行（61 → 107、内容区 699 → 653）。
 * 修法是基准 120（= min-width）、删掉整行规则、紧凑档盖到 799、计数从 561 起隐藏；
 * 之后 521–1024 逐像素扫恒为一行（顶栏 scrollWidth == clientWidth）。
 */
describe('样式表：顶栏单行（容器 ≥ 521）', () => {
  it('.search 的换行基准不大于 min-width', () => {
    const rules = topLevelRules(stripComments(readStyles()))
    const search = rules.find((r) => r.selectors.includes('.search'))
    expect(search, '样式表里应当有 .search 的基础规则').toBeTruthy()

    const basis = /flex:\s*1\s+1\s+(\d+)px/.exec(search!.body)
    expect(basis, '.search 少了 flex: 1 1 <n>px').toBeTruthy()
    const minWidth = /min-width:\s*(\d+)px/.exec(search!.body)
    expect(minWidth, '.search 少了 min-width').toBeTruthy()

    expect(
      Number(basis![1]),
      '.search 的换行基准大于 min-width —— 宽一点的容器里会按基准提前换行（561–604 顶栏变两行）',
    ).toBeLessThanOrEqual(Number(minWidth![1]))
  })

  it('不许再把搜索强制成整行（561–604）', () => {
    const css = stripComments(readStyles())
    expect(css, '这段会把 561–604 整段钉成两行').not.toContain(
      'min-width: 561px) and (max-width: 604px',
    )
  })

  it('计数隐藏档从 561 起（不是 605）', () => {
    const css = stripComments(readStyles())
    expect(css, '561–661 这一段放不下计数').toContain('min-width: 561px) and (max-width: 661px')
    expect(css, '旧的 605 起点会让 561–604 多一行').not.toContain(
      'min-width: 605px) and (max-width: 661px',
    )
  })

  it('紧凑档上限 ≥ 780（计数位数变多也放得下）', () => {
    const css = stripComments(readStyles())
    const bands = [
      ...css.matchAll(/container shell \(min-width: 561px\) and \(max-width: (\d+)px\)/g),
    ].map((m) => Number(m[1]))
    expect(
      bands.some((n) => n >= 780),
      `紧凑档结束得太早（${bands.join(' / ')}）：标签回来那一刻顶栏会多一行 —— 满标签 ＋ 4 位计数要 563px，容器 740 只有 542`,
    ).toBe(true)
  })
})

/**
 * ⑦ 文件夹卡的内容垂直居中（0.9.0 收尾）。
 *
 * `.folder` 的 height: 100% 让卡片被同一行的图片卡拉到同样高（127×155 实测），
 * 但内容原来贴顶 ⇒ 卡里下面空 45px，看起来像没画完。修法是 .folder 变 flex 列、
 * .folder__open 吃满并 justify-content: center。
 */
describe('样式表：文件夹卡内容居中', () => {
  it('.folder 是 flex 列，.folder__open 吃满并居中', () => {
    const rules = topLevelRules(stripComments(readStyles()))

    const folder = rules.find((r) => r.selectors.includes('.folder'))
    expect(folder, '样式表里应当有 .folder 的基础规则').toBeTruthy()
    const folderBody = folder!.body.replace(/\s+/g, ' ')
    expect(folderBody, '.folder 不是 flex 列，子项的 flex 声明不起作用').toContain('display: flex')
    expect(folderBody).toContain('flex-direction: column')

    const open = rules.find((r) => r.selectors.includes('.folder__open'))
    expect(open, '样式表里应当有 .folder__open 的规则').toBeTruthy()
    const openBody = open!.body.replace(/\s+/g, ' ')
    expect(openBody, '内容不吃满卡片高度就没法居中').toContain('flex: 1 1 auto')
    expect(openBody, '内容贴顶会让卡下面空 45px').toContain('justify-content: center')
  })
})
