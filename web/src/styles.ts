/**
 * 面板的样式表 —— 从 element.ts 原样搬出来（C4，v0.6.1）。
 *
 * 为什么单独一个 module：它占 element.ts 一半以上（约 1650 行），
 * 而每次改逻辑都要在它上面滚过去。搬出来之后 element.ts 只剩行为，样式只在这里。
 *
 * ⚠️ **顺序是语义**：响应式规则（`@container` / `@media`）必须留在样式表末尾 ——
 * `@container` / `@media` **不增加特异性**，写在基础规则前面会被后面的基础规则静默盖掉
 * （0.6.0 的 `.search` flex 与 `.sort__select` max-width 就这么失效过，无报错）。
 * 这条不变量由 `test/styles.spec.ts` 盯着：基础段里一旦出现条件块就红。
 *
 * ⚠️ 在 JS 模板字符串里写 CSS 时，**注释里不许出现反引号** —— 会静默闭合字符串，
 * 报错位置与真因完全无关（这一条踩过三次）。
 */
import { css } from 'lit'

export const pickerStyles = css`
    :host {
      /*
       * 主题（v0.5.0）：一份色值 ＋ color-scheme。
       *
       * ⚠️ 取值**照抄编辑器那套已审计的 --tpe-* 令牌**（light/dark 成对）：
       *    宿主要求「面板看起来像我们自己的组件」，而这些值是被对比度门禁钉过的
       *    （正文 4.5:1、非文字 3:1），随手挑色号迟早不达标。
       *
       * ⚠️ 别退回「@media (prefers-color-scheme: dark) + 再抄一份暗色值」：
       *    那样 theme="light" 压不过系统暗色（媒体查询的优先级高于普通选择器）。
       */
      color-scheme: light dark;
      --wa-bg: light-dark(#ffffff, #111827);
      --wa-surface: light-dark(#f9fafb, #1f2937);
      --wa-surface-2: light-dark(#f3f4f6, #374151);
      --wa-hover: light-dark(#f3f4f6, #374151);
      --wa-border: light-dark(#d1d5db, #374151);
      --wa-separator: light-dark(#e5e7eb, #374151);
      --wa-fg: light-dark(#374151, #e5e7eb);
      --wa-muted: light-dark(#616a78, #a8b0ba);
      --wa-accent: light-dark(#1d4ed8, #93c5fd);
      --wa-accent-solid: #2563eb;
      --wa-accent-weak: light-dark(#dbeafe, #1e3a8a);
      --wa-on-accent: #ffffff;
      --wa-danger: light-dark(#b91c1c, #f87171);
      --wa-danger-weak: light-dark(#fee2e2, #450a0a);
      --wa-selected-bg: #006ce7;
      /* 滚动条拇指（light/dark 成对）：只在不隐藏滚动条的场合用到。 */
      --wa-scroll-thumb: light-dark(rgb(17 24 39 / 20%), rgb(248 250 252 / 24%));
      --wa-scroll-thumb-hover: light-dark(rgb(17 24 39 / 36%), rgb(248 250 252 / 40%));
      --wa-radius: 6px;
      --wa-shadow: light-dark(0 4px 12px rgb(0 0 0 / 12%), 0 4px 12px rgb(0 0 0 / 45%));
      --wa-shadow-lg: light-dark(0 12px 32px rgb(0 0 0 / 18%), 0 12px 32px rgb(0 0 0 / 55%));
      --wa-ease: cubic-bezier(0.2, 0, 0.2, 1);
      --wa-dur: 140ms;

      position: relative;
      display: block;
      color: var(--wa-fg);
      font: 13px/1.5 system-ui, -apple-system, 'Segoe UI', 'Microsoft YaHei', sans-serif;
    }

    /* 显式主题：只改 color-scheme，色值仍是上面那一份。 */
    :host([theme='light']) {
      color-scheme: light;
    }
    :host([theme='dark']) {
      color-scheme: dark;
    }

    :host([hidden]) {
      display: none;
    }

    /* ── 盒模型基线 ───────────────────────────────────────── */
    /*
     * ⚠️ 必须显式给 border-box（本组件的样式里没有全局重置）。
     *
     *    content-box 下「宽/高 + padding + border」是相加的，于是：
     *      · .modal  width: 92vw ＋ padding 24 ⇒ 375 的屏上实测 369px 宽、
     *        右缘 385（视口 375）⇒ 被裁掉 10px（真机可复现）；
     *      · .dialog 同样 92vw ＋ 32 ⇒ 377px，右缘 393，裁掉 18px；
     *      · .overlay height: 100dvh ＋ padding 32 ⇒ 699 > 667。
     *    这类缺陷靠「哪坏补哪」会一直漏，所以统一给一份基线。
     *    作用域仅限本 shadow root，不影响宿主页面。
     */
    *,
    *::before,
    *::after {
      box-sizing: border-box;
    }

    /* ── 滚动条 ───────────────────────────────────────────── */
    /*
     * 细、跟主题走。
     *
     * Windows 的原生条是 16px 的灰色方块（实测 .content 的 offsetWidth − clientWidth
     * = 16），放进 320–480 宽的面板里比内容还抢眼，还会让网格少一排的宽度。
     * 触屏与窄容器里在响应式一节里**不画** —— 移动端本来就是覆盖式滚动条。
     */
    * {
      scrollbar-width: thin;
      scrollbar-color: var(--wa-scroll-thumb) transparent;
    }
    *::-webkit-scrollbar {
      width: 10px;
      height: 10px;
    }
    *::-webkit-scrollbar-track {
      background: transparent;
    }
    *::-webkit-scrollbar-thumb {
      background: var(--wa-scroll-thumb);
      /* 内缩 2px 让拇指比轨道细一圈，圆角才看得出来。 */
      border: 2px solid transparent;
      background-clip: content-box;
      border-radius: 999px;
    }
    *::-webkit-scrollbar-thumb:hover {
      background: var(--wa-scroll-thumb-hover);
      background-clip: content-box;
    }

    /* ── 骨架 ─────────────────────────────────────────────── */
    .shell {
      display: flex;
      flex-direction: column;
      min-height: 0;
      /*
       * ⚠️ 高度契约：**宿主给多少就撑满多少**（v0.6.1）。
       *
       *    之前这里没有 height，.layout 又被 max-height: 72vh 管着 ⇒
       *    宿主把元素设成 1000px 高时，面板只画到 608px，下面 392px 是**元素内部**
       *    的空白（看起来像「面板塌了半截」）。实测：picker 1000 / shell 608 /
       *    layout 608（max-height 607.68 = 72vh of 844）。
       *
       *    现在：height: 100% 在宿主没给高度时按 auto 处理（百分比对 auto 父级无效）
       *    ⇒ 行内默认仍是「内容多高就多高」；宿主给了高度就一路撑到底。
       */
      height: 100%;
      /*
       * 容器查询的定位锚点：窄了就自动收起侧栏（不靠 JS 量宽度）。
       *
       * ⚠️ 必须**具名**（shell）：0.9.0 起 .content 也是一个容器（gridbox），
       *    无名查询会改锚到最近的那个 ⇒ 侧栏 / 底栏那套阈值会静默失效
       *    （与 D20 同族的坑，只是换了个触发方式）。
       */
      container: shell / inline-size;
    }
    .layout {
      display: grid;
      grid-template-columns: 176px minmax(0, 1fr);
      /* 把宿主多给的高度吃掉；内容更多时由 .content 自己滚。 */
      flex: 1 1 auto;
      /*
       * 360 是「内容太少时别塌成一条」的兜底，但它**不能硬过宿主给的盒子**。
       *
       * ⚠️ 之前是死值 360：视口 900、宿主只给 280 时，.layout 仍然是 360
       *    ⇒ 溢出 80px，压住下面的内容（或被父级 overflow 裁掉、滚不回来）。
       *    当时只有 @media (max-height: 480px) 兜底，而那条看的是**视口**高度 ——
       *    「高窗口里的矮侧栏」正好漏掉。
       *
       * 现在 min(360px, 100%)：宿主给了高度就按它夹（280 ⇒ 280），
       * 没给高度时百分比无解 ⇒ 退回按内容（不会反向把面板拉高）。
       */
      min-height: min(360px, 100%);
      /* 上限交给宿主：它给 1000 就 1000，没给就按内容（百分比对 auto 父级 = none）。 */
      max-height: 100%;
      border: 1px solid var(--wa-border);
      border-radius: 8px;
      overflow: hidden;
      background: var(--wa-bg);
    }
    .layout[data-collapsed='true'] {
      grid-template-columns: 52px minmax(0, 1fr);
    }
    /*
     * 收起后必须把文字一起藏掉 —— 52px 的列里塞「展开侧栏」会竖着折成一列字
     * （真浏览器验收时看到的就是这个）。
     */
    .layout[data-collapsed='true'] .sidebar__label,
    .layout[data-collapsed='true'] .sidebar__toggle-label {
      display: none;
    }
    /*
     * ⚠️ 侧栏隐藏时必须把第一列一起收掉。
     *    只让 renderSidebar() 返回 nothing 是不够的：grid 仍占着 176px 的第一列，
     *    主区会被挤进那条窄列（真浏览器验收时整块内容只剩 176px 宽，页码竖着折行）。
     */
    .layout[data-sidebar='false'] {
      grid-template-columns: minmax(0, 1fr);
    }
    /*
     * ⚠️ 响应式规则（@container / @media）统一放在本样式表**末尾**的
     *    「响应式与适配」一节 —— 原因见那里的说明，别在中间再插一条。
     */
    .main {
      display: flex;
      flex-direction: column;
      min-width: 0;
      min-height: 0;
    }
    /*
     * ⚠️ 固定行不许被内容压扁。
     *
     * .main 是 flex 列，子项默认 flex-shrink: 1。列表很长时 .content 的
     * flex-basis 很大 ⇒ 收缩量按比例也分给顶栏 / 面包屑 / 分页；而被压掉的高度
     * 不会消失：.crumbs 的 min-height: 40px 顶掉了「自动最小尺寸 = 内容高度」
     * ⇒ 它缩到 40–65px，换行后的第二、三行直接溢出到 .content 上，盖住第一排
     * 卡片（390px 宽实测：crumbs 需要 95px、实拿 65px，动作条压住第一行 23px）。
     *
     * ⇒ 这三条固定行 flex: 0 0 auto，收缩全部交给 .content（它有 overflow: auto）。
     */
    .topbar,
    .crumbs,
    .pager {
      flex: 0 0 auto;
    }

    /* ── 侧栏 ─────────────────────────────────────────────── */
    .sidebar {
      display: flex;
      flex-direction: column;
      gap: 2px;
      padding: 8px;
      overflow: auto;
      overscroll-behavior: contain;
      background: var(--wa-surface);
      border-right: 1px solid var(--wa-separator);
    }
    .sidebar__nav {
      display: flex;
      flex-direction: column;
      gap: 2px;
    }
    .nav-item {
      display: flex;
      align-items: center;
      gap: 8px;
      width: 100%;
      /* 32px 高 ≥ WCAG 2.2 的 24×24 最小指针目标。 */
      min-height: 32px;
      padding: 6px 8px;
      border: 0;
      border-radius: var(--wa-radius);
      background: transparent;
      color: var(--wa-fg);
      font: inherit;
      text-align: left;
      cursor: pointer;
    }
    .nav-item:hover {
      background: var(--wa-hover);
    }
    .nav-item[aria-current='page'] {
      background: var(--wa-accent-weak);
      color: var(--wa-accent);
      font-weight: 600;
    }
    .nav-item:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 2px;
    }
    .nav-item svg {
      flex: none;
    }
    .sidebar__label {
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
    }
    .sidebar__spacer {
      flex: 1 1 auto;
    }
    .sidebar__toggle {
      display: flex;
      align-items: center;
      gap: 6px;
      min-height: 30px;
      padding: 4px 8px;
      border: 1px solid transparent;
      border-radius: var(--wa-radius);
      background: transparent;
      color: var(--wa-muted);
      font: inherit;
      cursor: pointer;
    }
    .sidebar__toggle:hover {
      background: var(--wa-hover);
      color: var(--wa-fg);
    }

    /* ── 按钮 ─────────────────────────────────────────────── */
    .btn {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      gap: 6px;
      min-height: 30px;
      padding: 0 10px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
      /*
       * ⚠️ 按钮里的文字**不折行**：中文没有空格，浏览器可以在任意字间断行 ——
       *    被 flex 压窄时「新建文件夹」会变成竖排单列（真机截图见过）。
       *    宁可让按钮变宽、由容器换行，也不要让文案碎成一列。
       */
      white-space: nowrap;
      cursor: pointer;
      transition: background var(--wa-dur) var(--wa-ease), border-color var(--wa-dur) var(--wa-ease);
    }
    /* 顶栏的按钮不参与压缩：宁可换行，不要压扁（见 .topbar 的说明）。 */
    .topbar .btn {
      flex: 0 0 auto;
    }
    .btn:hover:not([disabled]) {
      background: var(--wa-hover);
    }
    .btn:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 2px;
    }
    .btn[disabled] {
      opacity: 0.5;
      cursor: default;
    }
    .btn--icon {
      width: 30px;
      padding: 0;
    }
    .btn--primary {
      border-color: var(--wa-accent-solid);
      background: var(--wa-accent-solid);
      color: var(--wa-on-accent);
    }
    .btn--primary:hover:not([disabled]) {
      border-color: var(--wa-accent-solid);
      background: var(--wa-accent-solid);
      filter: brightness(1.06);
    }
    .btn--danger {
      border-color: var(--wa-danger);
      color: var(--wa-danger);
    }
    .btn--danger:hover:not([disabled]) {
      background: var(--wa-danger-weak);
    }

    /* ── 顶部：搜索 / 计数 / 上传 / 新建 ───────────────────── */
    /*
     * 顶部：搜索 / 排序 / 计数 / 新建 / 上传。
     *
     * ⚠️ 必须允许换行：窄容器（手机、编辑器侧栏）里这一行放不下五个东西，
     *    不换行时 flex 会把每个按钮压到「一个字宽」——
     *    真机实测「新建文件夹」被压成竖排单列、「上传」直接被挤出可视区。
     *    换行后放不下的元素整块掉到下一行，比压扁可读得多。
     */
    .topbar {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 8px;
      row-gap: 6px;
      padding: 8px 10px;
      border-bottom: 1px solid var(--wa-separator);
      background: var(--wa-surface);
    }
    .search {
      /*
       * 换行按 **flex-basis** 算，不按收缩后的宽度算 ⇒ 基准本身就是「顶栏什么时候
       * 换行」的阈值，必须贴住 min-width(120)，不能凭感觉给大。
       *
       * 0.9.0 收尾实测（内联，宿主宽 = 容器宽）：
       *   · 基准 180 时 561–604 放不下 ——「搜索 180 ＋ 排序 90 ＋ 新建 38 ＋ 上传 90
       *     ＋ 间距 24」＝422 > 可用的 391 ⇒ 上传掉到第二行（47 → 83）；
       *   · 改成 120（＝min-width）后这一行只要 362，561 处仍余 29 ⇒ 恒定一行。
       * 粗指针那一档靠 ≤799 的紧凑顶栏兜住（见那条的说明）。
       */
      flex: 1 1 120px;
      min-width: 120px;
      min-height: 30px;
      padding: 0 10px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
    }
    .search:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }
    .count {
      color: var(--wa-muted);
      font-size: 12px;
      white-space: nowrap;
    }
    /*
     * 排序（R15 / v0.6.0）：窄容器下只留下拉，把文字标签藏掉 ——
     * 搜索框要留住宽度（它带 min-width），排序本身靠 select 的
     * aria-label 仍有可访问名称。
     */
    .sort {
      display: flex;
      flex: 0 0 auto;
      align-items: center;
      gap: 6px;
    }
    .sort__label {
      color: var(--wa-muted);
      font-size: 12px;
      white-space: nowrap;
    }
    .sort__select {
      max-width: 132px;
      min-height: 30px;
      padding: 0 6px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
      font-size: 12px;
    }
    .sort__select:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }

    /* 上传：菜单按钮 + 两个隐藏 file input */
    .upload {
      position: relative;
    }
    .menu {
      position: absolute;
      top: calc(100% + 4px);
      right: 0;
      z-index: 20;
      display: flex;
      flex-direction: column;
      min-width: 148px;
      padding: 4px;
      border: 1px solid var(--wa-border);
      border-radius: 8px;
      background: var(--wa-bg);
      box-shadow: var(--wa-shadow);
    }
    .menu__item {
      position: relative;
      display: flex;
      align-items: center;
      gap: 8px;
      /* menu__item 是 <button>（可聚焦）⇒ 要重置 UA 外观，否则会画出灰底边框。 */
      width: 100%;
      padding: 7px 8px;
      border: 0;
      border-radius: var(--wa-radius);
      background: transparent;
      color: var(--wa-fg);
      font: inherit;
      text-align: left;
      cursor: pointer;
    }
    .menu__item:hover:not(:disabled) {
      background: var(--wa-hover);
    }
    /*
     * 键盘焦点必须看得见：旧的 menu__item 是 <label>，唯一可聚焦的是里面那个
     * 透明 input，Tab 进来完全没有反馈（审计 F-24）。
     */
    .menu__item:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: -2px;
    }
    .menu__item:disabled {
      cursor: default;
      opacity: 0.6;
    }
    /* 隐藏的 file input：由菜单项按钮 click() 触发（display:none 仍可程序化点击）。 */
    .menu__file {
      display: none;
    }

    /* ── 面包屑 / 头部动作条 ──────────────────────────────── */
    .crumbs {
      display: flex;
      align-items: center;
      gap: 8px;
      flex-wrap: wrap;
      min-height: 40px;
      padding: 6px 10px;
      border-bottom: 1px solid var(--wa-separator);
    }
    .crumbs__path {
      display: flex;
      align-items: center;
      gap: 2px;
      flex-wrap: wrap;
      min-width: 0;
    }
    .crumb {
      padding: 3px 6px;
      border: 0;
      border-radius: 4px;
      background: transparent;
      color: var(--wa-muted);
      font: inherit;
      cursor: pointer;
    }
    .crumb:hover {
      background: var(--wa-hover);
      color: var(--wa-fg);
    }
    .crumb[aria-current='page'] {
      color: var(--wa-fg);
      font-weight: 600;
    }
    .crumb:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }
    .crumbs__sep {
      color: var(--wa-muted);
      font-size: 11px;
    }
    .crumbs__note {
      color: var(--wa-fg);
      font-weight: 600;
      /* ⚠️ min-width: 0 不能省（v0.9.0）：nowrap 文本作为 flex 项的自动最小尺寸
       * 等于整串文件名 ⇒ 它会拒绝收缩，把后面的按钮顶到下一行（667×375 实测：
       * 六个按钮里的最后一个单独落到第二行，动作条 61 → 103）。 */
      min-width: 0;
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
      max-width: 46%;
    }
    .actions {
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
      margin-left: auto;
      /*
       * ⚠️ min-width: 0 不能省。
       *
       * flex 项的自动最小尺寸是 min-content；而「已选：{文件名}」是 nowrap
       * ⇒ min-content 就等于那串文字的整宽，.actions 会被撑到 648px
       * （390px 的模态内宽只有 317px），6 个动作按钮被整个顶到模态外面看不见。
       * 允许收缩之后，.crumbs__note 的 overflow: hidden + ellipsis 才真正生效。
       */
      min-width: 0;
    }
    /*
     * 单选动作条**不折行**（v0.9.0）：已选文件名的自动最小尺寸是整串文本，
     * 开了 wrap 就会把最后一个按钮挤到第二行（700px 容器实测：动作条
     * 61 → 103，粘在底部时盖掉大半个列表）。让 note 自己省略，按钮保位。
     * 窄屏的兜底折行在响应式一节重新打开。
     */
    .actions--selection {
      flex-wrap: nowrap;
    }

    /* ── 内容区 ───────────────────────────────────────────── */
    .content {
      flex: 1 1 auto;
      min-height: 220px;
      overflow: auto;
      /* 滚到底别把背后的宿主页面一起带着滚（触屏上是真的会一路滚走）。 */
      overscroll-behavior: contain;
      /*
       * 网格轨道的参照容器（v0.9.0）。
       *
       * ⚠️ 别把网格的 cqi 留在 .shell 上：.shell 含 176px 侧栏，而侧栏在
       *    561 / 521 两个断点各跳一档 ⇒ 17cqi 算出来的「最小轨宽」会突然变大，
       *    表现为「窗口变宽，列数反而变少」（实测 560 → 5 列 87px，640 → 3 列 111px）。
       *    锚到内容区之后，轨道跟着**真正可用的宽度**连续变化。
       */
      container: gridbox / inline-size;
    }
    .grid {
      display: grid;
      /*
       * 两行是同一件事的降级写法：
       *  - 第一行兜底（不支持 cqi 的浏览器拿到固定 118px 轨道）；
       *  - 第二行按**内容区**宽度连续缩放（v0.9.0 起锚点是 .content 的 gridbox，
       *    不再是含侧栏的 .shell）：20cqi 让「一行能放几个」随可用宽度平滑变化，
       *    下限 84px（手机上再小就点不准），上限 118px（再大就稀疏）。
       *
       * ⚠️ 别退回「固定 92 / 118 两档」：那个做法在 520 / 521 的断点处
       *    会从 5 列直接掉到 3 列（真机量到过：520→5 列 93px，560→3 列 154px，
       *    宽度变大反而更稀疏）。
       * ⚠️ 也别再把 cqi 挂回 .shell：侧栏一跳档，同样会「变宽反而少一列」。
       */
      grid-template-columns: repeat(auto-fill, minmax(118px, 1fr));
      grid-template-columns: repeat(auto-fill, minmax(clamp(84px, 20cqi, 118px), 1fr));
      gap: 10px;
      margin: 0;
      padding: 12px;
      list-style: none;
      align-content: start;
    }
    .tile {
      min-width: 0;
    }

    /* 文件夹块：**打开**与**删除**是两个兄弟按钮（button 不能嵌套 button）。 */
    .folder {
      position: relative;
      /* 让 .folder__open 能吃掉卡片高度（下面靠它做垂直居中）。 */
      display: flex;
      flex-direction: column;
      height: 100%;
      border: 1px solid var(--wa-border);
      border-radius: 8px;
      background: var(--wa-bg);
      overflow: hidden;
    }
    .folder:hover {
      border-color: var(--wa-accent);
      background: var(--wa-hover);
    }
    .folder__open {
      display: flex;
      /*
       * 卡片高度被同一行的图片卡拉到 ~155（.folder 的 height: 100%）。
       * 内容原来贴顶 ⇒ 127×155 的卡里下面空 45px，看着像没画完；
       * 居中后上下各 36px。padding 也顺手取对称（原 16 / 12 会让居中偏下 2px）。
       */
      flex: 1 1 auto;
      flex-direction: column;
      align-items: center;
      justify-content: center;
      gap: 6px;
      width: 100%;
      padding: 12px 8px;
      border: 0;
      background: transparent;
      color: inherit;
      font: inherit;
      cursor: pointer;
    }
    .folder__open:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: -2px;
    }
    .folder__open svg {
      color: var(--wa-accent);
    }
    .folder__name {
      max-width: 100%;
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
      font-size: 12px;
    }
    .folder__count {
      color: var(--wa-muted);
      font-size: 11px;
    }
    .folder__del {
      position: absolute;
      top: 4px;
      right: 4px;
      display: grid;
      place-items: center;
      width: 24px;
      height: 24px;
      padding: 0;
      border: 1px solid transparent;
      border-radius: 4px;
      background: transparent;
      color: var(--wa-muted);
      cursor: pointer;
      /*
       * ⚠️ 不能用 display:none —— 那会把按钮移出 Tab 序列（键盘用户点不到）。
       *     0.72 是「安静」与「看得见」的分界：再淡就跌破非文字对比 3:1
       *     （--wa-muted #616a78 在 0.72 时约 3.0:1），这里是**下限**，别往下调。
       */
      opacity: 0.72;
    }
    .folder__del:hover,
    .folder__del:focus-visible,
    .folder__del:active {
      opacity: 1;
      color: var(--wa-danger);
      background: var(--wa-danger-weak);
      border-color: var(--wa-danger);
    }
    /*
     * 焦点环单独写一条：上面那条只改配色，outline 会落回 UA 默认
     * （真机实测 0.67px auto 黑），与其余控件的 2px accent 不一致 ——
     * 键盘用户扫一眼就能看出这个按钮「不像同一套」。
     */
    .folder__del:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }

    /* 资产卡 */
    .cell {
      position: relative;
      display: block;
      width: 100%;
      height: 100%;
      padding: 0;
      border: 1px solid var(--wa-border);
      border-radius: 8px;
      background: var(--wa-bg);
      color: inherit;
      text-align: left;
      overflow: hidden;
      cursor: pointer;
      transition: border-color var(--wa-dur) var(--wa-ease), box-shadow var(--wa-dur) var(--wa-ease);
    }
    .cell:hover {
      border-color: var(--wa-accent);
    }
    .cell[aria-selected='true'] {
      border-color: var(--wa-selected-bg);
      /* 边框之外再给一圈柔光：不靠颜色**单独**表达选中（另有对勾）。 */
      box-shadow: 0 0 0 2px var(--wa-accent-weak);
    }
    .cell:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 2px;
    }
    .thumb {
      position: relative;
      display: block;
    }
    .thumb img {
      display: block;
      width: 100%;
      aspect-ratio: 1;
      object-fit: cover;
      background: var(--wa-surface-2);
    }
    .placeholder {
      display: grid;
      place-items: center;
      align-content: center;
      gap: 6px;
      width: 100%;
      aspect-ratio: 1;
      background: var(--wa-surface-2);
      color: var(--wa-muted);
      font-size: 12px;
    }
    .placeholder svg {
      color: var(--wa-accent);
    }
    /*
     * 派生图还在生成（state=pending）：这里刻意**不加载原图**。
     * 4000px 的原图在 3M 带宽上会把首屏拖死，而用户等的只是缩略图（审计 F-17）。
     */
    .placeholder--pending {
      color: var(--wa-muted);
      opacity: 0.85;
    }
    .placeholder--pending svg {
      color: var(--wa-muted);
    }
    /* 派生图生成失败：左下角的静态角标（对勾占右上、扩展名占左上、预览占右下）。 */
    .warn {
      position: absolute;
      left: 4px;
      bottom: 4px;
      display: grid;
      place-items: center;
      width: 18px;
      height: 18px;
      border-radius: 50%;
      /*
       * ⚠️ 用主题的 danger 变量，不要硬编码红：亮/暗两套色下 --wa-danger 会切换
       * （亮 #b91c1c / 暗 #f87171），而前景取 --wa-bg 正好反向 ⇒ 两边都有足够对比度。
       */
      background: var(--wa-danger);
      color: var(--wa-bg);
    }
    .badge {
      position: absolute;
      top: 4px;
      left: 4px;
      padding: 1px 5px;
      border-radius: 4px;
      background: rgb(0 0 0 / 58%);
      color: #fff;
      font-size: 10px;
      letter-spacing: 0.02em;
    }
    .check {
      position: absolute;
      top: 4px;
      right: 4px;
      display: grid;
      place-items: center;
      width: 20px;
      height: 20px;
      border-radius: 50%;
      background: var(--wa-selected-bg);
      color: #fff;
    }
    .zoom {
      position: absolute;
      right: 4px;
      bottom: 4px;
      display: grid;
      place-items: center;
      width: 24px;
      height: 24px;
      border: 1px solid var(--wa-border);
      border-radius: 4px;
      background: var(--wa-bg);
      color: var(--wa-fg);
      cursor: zoom-in;
    }
    .zoom:hover {
      border-color: var(--wa-accent);
      color: var(--wa-accent);
    }
    /*
     * 文件名分两层：外层 .name 只负责**裁切**，内层 .name__text 负责省略号。
     *
     * ⚠️ 为什么不能只用一层：窄屏用 -webkit-line-clamp 截到 2 行时，被截掉的行
     *    仍会被绘制，而且**穿过** overflow: hidden（.name 与 .cell 都拦不住 ——
     *    390px 宽实测：文字画到卡片外面，elementFromPoint 在那个位置只命中 ul.grid，
     *    属于合成层漏画）。外层是一个普通 block 的 overflow: hidden，裁切可靠；
     *    内层才挂 clamp（省略号）。改回单层 ⇒ 长 CJK 文件名又会漏出卡片。
     */
    .name {
      display: block;
      padding: 5px 6px;
      color: var(--wa-muted);
      font-size: 12px;
      overflow: hidden;
    }
    .name__text {
      display: block;
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
    }

    /* ── 空态 / 错误 / 提示 / 上传清单 ────────────────────── */
    .empty,
    .status {
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 8px;
      margin: 36px 16px;
      color: var(--wa-muted);
      text-align: center;
    }
    /*
     * 空态里的上传按钮：label 包着一个透明 file input（与顶栏菜单同一套写法）。
     * ⚠️ 焦点可见性要挂在 :focus-within 上 —— 真正拿到焦点的是那个透明 input，
     *    只在 label 上画 focus 会什么都看不到。
     */
    .empty__action {
      position: relative;
      margin-top: 4px;
      overflow: hidden;
    }
    .empty__action input {
      position: absolute;
      inset: 0;
      opacity: 0;
      cursor: pointer;
    }
    .empty__action:focus-within {
      outline: 2px solid var(--wa-accent);
      outline-offset: 2px;
    }
    /*
     * 空态图标是「这里什么都没有」，不是可交互图形 ⇒ 用弱色。
     * ⚠️ 必须限定**直接子级**：写成 .empty svg 会连上传按钮里的图标一起染成灰的
     *    （按钮是主色底 + 白字，灰图标等于看不见）。
     */
    .empty > svg {
      color: var(--wa-border);
    }
    .error,
    .notice {
      margin: 10px 12px;
      padding: 8px 10px;
      border-radius: var(--wa-radius);
      font-size: 12px;
    }
    .error {
      border: 1px solid var(--wa-danger);
      background: var(--wa-danger-weak);
      color: var(--wa-danger);
    }
    .notice {
      border: 1px solid var(--wa-accent);
      background: var(--wa-accent-weak);
      color: var(--wa-accent);
    }
    .report {
      margin: 10px 12px;
      padding: 8px 10px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-surface);
      font-size: 12px;
    }
    .report__head {
      display: flex;
      align-items: center;
      gap: 8px;
      color: var(--wa-danger);
    }
    .report__head .btn {
      margin-left: auto;
    }
    .report pre {
      max-height: 96px;
      margin: 8px 0 0;
      overflow: auto;
      color: var(--wa-fg);
      font: 11px/1.5 ui-monospace, SFMono-Regular, Menlo, monospace;
      white-space: pre-wrap;
      /* 长路径 / 长文件名要能断开，但别用 break-all —— 那会连正常单词一起劈开。 */
      overflow-wrap: anywhere;
    }

    /* ── 页脚分页 ─────────────────────────────────────────── */
    .pager {
      display: flex;
      /* 窄屏放不下一整条时就换行 —— 压扁会把页码输入框挤到 0 宽。 */
      flex-wrap: wrap;
      row-gap: 6px;
      align-items: center;
      justify-content: center;
      gap: 8px;
      min-height: 42px;
      padding: 6px 10px;
      border-top: 1px solid var(--wa-separator);
      background: var(--wa-surface);
    }
    .pager__group {
      display: inline-flex;
      align-items: center;
      gap: 4px;
    }
    .pager__page {
      width: 46px;
      min-height: 26px;
      padding: 0 4px;
      border: 1px solid var(--wa-border);
      border-radius: 4px;
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
      text-align: center;
    }
    .pager__page:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }
    .pager__total {
      color: var(--wa-muted);
      font-size: 12px;
    }
    /* 只给读屏用的文本（页码变化的播报）。 */
    .visually-hidden {
      position: absolute;
      width: 1px;
      height: 1px;
      margin: -1px;
      padding: 0;
      overflow: hidden;
      clip: rect(0 0 0 0);
      white-space: nowrap;
      border: 0;
    }

    /* ── 选择动作条（单选 / 多选共用，v0.9.0） ─────────────── */
    /*
     * 粘在内容区底部、**不参与列表排版**：选中一张卡时列表顶部不会移动
     * （旧写法把单选动作条插进面包屑行，390px 宽实测内容区 331 → 269，
     * 整个网格向下跳 62px —— 第二下点击就落到别的卡片上了）。
     *
     * ⚠️ 因此它是 sticky 而不是普通块：sticky 在流里只占末尾一格，
     *    滚动时覆盖在列表上，不会改变网格起点。
     */
    .selection-bar {
      position: sticky;
      bottom: 0;
      display: flex;
      align-items: center;
      flex-wrap: wrap;
      row-gap: 6px;
      gap: 8px;
      padding: 8px 10px;
      border-top: 1px solid var(--wa-accent);
      background: var(--wa-accent-weak);
    }
    .selection-bar .count {
      margin-left: 0;
      color: inherit;
    }
    .selection-bar .spacer {
      margin-left: auto;
    }

    /* ── 拖拽悬停层 ───────────────────────────────────────── */
    .dropzone {
      position: absolute;
      inset: 0;
      z-index: 30;
      display: grid;
      place-items: center;
      border: 2px dashed var(--wa-accent);
      border-radius: 8px;
      background: var(--wa-accent-weak);
      color: var(--wa-accent);
      font-size: 14px;
      pointer-events: none;
    }

    /* ── 遮罩层（预览 / 模态 / 对话框共用） ───────────────── */
    .overlay {
      position: fixed;
      inset: 0;
      /*
       * ⚠️ 必须显式给高度：inset: 0 撑开的是**布局视口**，移动端浏览器收起地址栏
       *    时它不变 ⇒ 撑满态（.modal--full）的底部会藏到地址栏 / 手势条后面。
       *    dvh 是动态视口；不认 dvh 的浏览器丢掉这行，退回 inset: 0。
       */
      height: 100dvh;
      /* z-index 分层：遮罩 2147483000；预览/对话框再高一层（见 .overlay--front）。 */
      z-index: 2147483000;
      display: grid;
      /*
       * safe：内容比视口高时退回 start。普通 center 会把顶部顶到视口外，
       * 而且滚不回来（同 .preview__stage 的理由）。
       */
      place-items: safe center;
      padding: 16px;
      /* 刘海／手势条：内边距至少让开安全区（不认 env() 的浏览器保留上一条）。 */
      padding: max(16px, env(safe-area-inset-top)) max(16px, env(safe-area-inset-right))
        max(16px, env(safe-area-inset-bottom)) max(16px, env(safe-area-inset-left));
      background: rgb(0 0 0 / 55%);
    }
    /*
     * 预览层与对话框层：必须**高于**选择器模态。
     * 同 z-index 时靠 DOM 顺序也能赢（render 里已把它们排在模态之后），
     * 但显式分层更不容易被后来的改动破坏。
     */
    .overlay--front {
      z-index: 2147483100;
    }
    .modal {
      display: flex;
      flex-direction: column;
      /* Q4：截图那套是一个「够大」的模态 —— 侧栏 + 页码都要地方。 */
      /*
       * 92vw 是「视口百分比」，而这里的可用宽度是**遮罩的内容盒**（视口 − 32
       * 内边距 − 15 滚动条）⇒ 手机上 92vw 反而更大。实测 375 下模态 345 宽、
       * 右缘 361，比可视区宽 1px；320 下宽 5px（右侧被裁）。
       * 第三个参数 100% 指的是网格区（遮罩内容盒），由它兜住。
       */
      width: min(1200px, 92vw, 100%);
      /* 两行是同一件事的降级写法：不认 dvh 的浏览器保留第一行。 */
      height: min(86vh, 860px);
      height: min(86dvh, 860px);
      max-height: 86vh;
      max-height: 86dvh;
      padding: 12px;
      border-radius: 10px;
      background: var(--wa-bg);
      box-shadow: var(--wa-shadow-lg);
      overflow: hidden;
    }
    .modal .shell {
      flex: 1 1 auto;
      min-height: 0;
      /* 模态的高度由 .modal 的 flex 决定，别再叠一个 100%（会顶出标题栏）。 */
      height: auto;
    }
    /*
     * ⚠️ 模态里的 .layout 必须把 min-height 清零。
     *    .layout 有 360px 的兜底，而模态在横屏手机（667×375）里自己只有
     *    ~322px 高 ⇒ 兜底赢过 height: 100%，分页与网格底部被 .modal 的
     *    overflow: hidden 直接裁掉，而且滚不回来（真机验收可复现）。
     */
    .modal .layout {
      height: 100%;
      min-height: 0;
      max-height: none;
    }
    .modal .content {
      min-height: 0;
    }
    /*
     * 预览是**按内容自适应**的：选择器模态需要固定高度（三栏要地方），
     * 但预览如果也 860px 高，看一张小图时整块面板都是空的（真机验收看到过）。
     */
    .modal--preview {
      width: min(920px, 92vw, 100%);
      height: auto;
      max-height: 86vh;
      max-height: 86dvh;
      overflow: auto;
    }
    .modal__head {
      display: flex;
      align-items: center;
      gap: 8px;
      margin-bottom: 8px;
    }
    .modal__title {
      flex: 1 1 auto;
      /*
       * ⚠️ 预览标题是**文件名**（用户可控、无空格）。没有 min-width: 0 时
       *    flex 项的最小尺寸是内容的 min-content ⇒ 一个长文件名会把右侧
       *    工具栏整个挤出弹层（溢出被 .modal 裁掉，按钮就点不到了）。
       */
      min-width: 0;
      overflow: hidden;
      white-space: nowrap;
      text-overflow: ellipsis;
      font-weight: 600;
    }
    /*
     * 标题栏里的图标按钮（关闭 / 撑满共用一个样式）。
     *
     * ⚠️ 撑满按钮**不能**复用 .modal__close：那是「关闭」的选择器 ——
     *    测试与宿主都靠它找出口按钮，混进来一个顺序更靠前的同 class 按钮，
     *    就会「点关闭却只是切了全屏」（真机验收时表现为：模态关不掉）。
     */
    .modal__btn {
      display: grid;
      place-items: center;
      width: 30px;
      height: 30px;
      padding: 0;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      cursor: pointer;
    }
    .modal__btn:hover {
      background: var(--wa-hover);
    }
    /* 关闭按钮保留 .modal__close 这个选择器（测试与宿主都靠它找出口），样式全来自 .modal__btn。 */
    /*
     * 撑满视口（v0.6.0）。
     *
     * 遮罩本来有 16px 内边距 ⇒ 必须一起归零，否则模态 100% 仍会溢出 32px，
     * 右侧与底部会被裁掉（真机验收最容易漏的就是这一处）。
     */
    .overlay--full {
      padding: 0;
    }
    .modal--full {
      /*
       * ⚠️ 显式 border-box（样式表顶部已有全局基线，这里保留是为了就地可读）：
       *    光写 width: 100% ＋ padding 12px 会变成「视口宽 ＋ 24px」，
       *    真机上实测溢出、右下被裁掉。
       */
      box-sizing: border-box;
      width: 100%;
      height: 100%;
      max-height: none;
      border-radius: 0;
      /*
       * 撑满态下遮罩的内边距已经归零（.overlay--full），12px 的留白只能记在这里；
       * 再叠上安全区，否则 iPhone 的刘海与手势条会压住标题和页脚按钮。
       */
      padding: calc(12px + env(safe-area-inset-top)) calc(12px + env(safe-area-inset-right))
        calc(12px + env(safe-area-inset-bottom)) calc(12px + env(safe-area-inset-left));
    }

    /* ── 预览 ─────────────────────────────────────────────── */
    /*
     * 缩放舞台：固定视口 + 滚动条。
     * ⚠️ 用 place-items: safe center —— 普通 center 在内容大于容器时会把上/左边裁掉，
     *    滚动条也拉不回来（safe 关键字让溢出时退回 start）。
     */
    /*
     * 预览里的「舞台 ＋ 工具条 ＋ 提示 ＋ meta」是一个整体块，但 .modal 是 flex 列、
     * .modal--preview 又有 max-height: 86dvh ⇒ 内容一超，子项就按 flex-shrink 比例
     * 被压扁。被压扁的只是 .preview 这个**盒子**，它内部仍是普通块布局 ⇒ 行按原高
     * 排布、溢出到彼此身上：提示语换到第二行时会压住下面的 meta（390px 宽实测：
     * 「…切换图」的「片」正好盖在 image/jpeg 那一行上）。
     *
     * ⇒ .preview 也变成 flex 列，**只有舞台**参与收缩（图片让位），其余几行固定。
     */
    .modal--preview .preview {
      display: flex;
      flex-direction: column;
      flex: 1 1 auto;
      min-height: 0;
    }
    .modal--preview > .modal__head,
    .modal--preview > .modal__foot,
    .modal--preview .preview__tools,
    .modal--preview .preview__hint,
    .modal--preview .preview__meta {
      flex: 0 0 auto;
    }
    .preview__stage {
      /* 高度不够时优先压图片（它自带 overflow 与 min-height 兜底），别压文字。 */
      flex: 0 1 auto;
      display: grid;
      place-items: safe center;
      width: 100%;
      height: min(60vh, 560px);
      height: min(60dvh, 560px);
      min-height: 220px;
      overflow: auto;
      overscroll-behavior: contain;
      border-radius: 8px;
      background: var(--wa-surface-2);
      /* 可缩放的操作暗示：未放大时是放大镜，放大后是缩小镜。 */
      cursor: zoom-in;
      /*
       * 舞台的双击是**业务手势**（放大 / 还原）。不加这一条，iOS Safari 会先把
       * 双击当成页面缩放、吞掉 dblclick（真机表现：双击什么都没发生，页面却放大了）。
       */
      touch-action: manipulation;
    }
    .preview__stage[data-zoomed='true'] {
      cursor: zoom-out;
    }
    .preview__img {
      display: block;
      max-width: 100%;
      max-height: 100%;
      object-fit: contain;
    }
    /*
     * 预览工具条：图片下方一行（导航 ＋ 缩放），居中 ——
     * 它两边挨着的就是居中的图和居中的提示文字。
     */
    .preview__tools {
      display: flex;
      align-items: center;
      justify-content: center;
      flex-wrap: wrap;
      gap: 8px;
      row-gap: 6px;
      margin-top: 8px;
    }
    .preview__zoom {
      display: inline-flex;
      align-items: center;
      gap: 4px;
    }
    /*
     * 切图控件：位置计数用等宽数字 —— 否则 9/10 跳到 10/10 时工具栏会左右抖。
     */
    .preview__nav {
      display: inline-flex;
      align-items: center;
      gap: 2px;
    }
    .preview__pos {
      min-width: 44px;
      color: var(--wa-muted);
      font-size: 12px;
      font-variant-numeric: tabular-nums;
      text-align: center;
    }
    .preview__zoom-value {
      min-width: 56px;
      font-variant-numeric: tabular-nums;
    }
    .preview video {
      display: block;
      max-width: 100%;
      max-height: 62vh;
      max-height: 62dvh;
      margin: 0 auto;
      background: #000;
    }
    .preview audio {
      display: block;
      width: 100%;
      margin: 0 auto;
    }
    .preview .preview__doc {
      margin: 0;
      padding: 16px;
      border: 1px dashed var(--wa-border);
      border-radius: 8px;
      color: var(--wa-muted);
      text-align: center;
    }
    .preview .preview__doc a {
      color: var(--wa-accent);
    }
    .preview__meta {
      margin: 8px 0 0;
      color: var(--wa-muted);
      font-size: 12px;
      word-break: break-all;
    }
    /*
     * 缩放操作提示。⚠️ 必须有**可见**文案：滚轮 + Ctrl 与双击都不是能猜出来的手势，
     * 只挂 title（原生 tooltip）等于没有 —— 用户不会去悬停一张大图等提示。
     */
    .preview__hint {
      margin: 8px 0 0;
      color: var(--wa-muted);
      font-size: 12px;
      text-align: center;
      /*
       * 窄屏上这行会折成两行；balance 让两行长度接近，别落单成一个「片」字
       * （不支持 text-wrap 的浏览器只是按普通折行，无害）。
       */
      text-wrap: balance;
    }
    .modal__foot {
      display: flex;
      flex-wrap: wrap;
      justify-content: flex-end;
      gap: 8px;
      margin-top: 12px;
    }

    /* ── 对话框（改名 / 删除 / 移动 / 新建文件夹） ────────── */
    .dialog {
      display: flex;
      flex-direction: column;
      /* 同上：100% 兜住遮罩内容盒，别让 92vw 在手机上溢出。 */
      width: min(460px, 92vw, 100%);
      max-height: 80vh;
      max-height: 80dvh;
      padding: 16px;
      border-radius: 10px;
      background: var(--wa-bg);
      box-shadow: var(--wa-shadow-lg);
      overflow: auto;
      overscroll-behavior: contain;
    }
    .dialog__title {
      margin: 0 0 10px;
      font-size: 14px;
      font-weight: 600;
    }
    .dialog__body {
      display: flex;
      flex-direction: column;
      gap: 8px;
      min-height: 0;
    }
    .dialog__field {
      display: flex;
      flex-direction: column;
      gap: 4px;
      font-size: 12px;
      color: var(--wa-muted);
    }
    .dialog__field input {
      min-height: 32px;
      padding: 0 8px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
    }
    .dialog__field input:focus-visible {
      outline: 2px solid var(--wa-accent);
      outline-offset: 1px;
    }
    .dialog__error {
      margin: 0;
      padding: 6px 8px;
      border: 1px solid var(--wa-danger);
      border-radius: var(--wa-radius);
      background: var(--wa-danger-weak);
      color: var(--wa-danger);
      font-size: 12px;
    }
    .dialog__foot {
      display: flex;
      justify-content: flex-end;
      gap: 8px;
      margin-top: 12px;
    }
    .move {
      display: flex;
      flex-direction: column;
      gap: 8px;
      min-height: 0;
    }
    .move__bar {
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
    }
    .move__list {
      max-height: 260px;
      margin: 0;
      padding: 4px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      list-style: none;
      overflow: auto;
      overscroll-behavior: contain;
    }
    .move__item {
      display: flex;
      align-items: center;
      gap: 8px;
      width: 100%;
      min-height: 32px;
      padding: 4px 8px;
      border: 0;
      border-radius: 4px;
      background: transparent;
      color: var(--wa-fg);
      font: inherit;
      text-align: left;
      cursor: pointer;
    }
    .move__item:hover {
      background: var(--wa-hover);
    }
    .move__item svg {
      color: var(--wa-accent);
    }
    .move__create {
      display: flex;
      gap: 6px;
    }
    .move__create input {
      flex: 1 1 auto;
      min-height: 30px;
      padding: 0 8px;
      border: 1px solid var(--wa-border);
      border-radius: var(--wa-radius);
      background: var(--wa-bg);
      color: var(--wa-fg);
      font: inherit;
    }

    /*
     * 触屏上「双击缩放」会带来 300ms 的点击延迟 —— 按钮类元素统一交给浏览器
     * 优化（桌面端无副作用）。输入框不加：那边双击是选词。
     *
     * ⚠️ 预览舞台自己单独在 .preview__stage 规则里加（v0.9.0）：它的双击是
     *    「放大 / 还原」的**业务手势**，不加那条 iOS Safari 会先把双击当成
     *    页面缩放，dblclick 被吞掉。别把它塞进这里 —— 会盖掉那条规则上的
     *    flex 声明（styles.spec 的「只让图片让位」正好盯着它）。
     */
    .btn,
    .nav-item,
    .cell,
    .crumb,
    .menu__item,
    .move__item,
    .modal__btn,
    .folder__open,
    .folder__del,
    .zoom,
    .pager__page {
      touch-action: manipulation;
    }

    /* ═══════════════════════════════════════════════════════════
     * 响应式与适配（v0.6.1）
     *
     * ⚠️ 这一整段必须留在样式表**最后**。
     *
     *    CSS 级联里同特异性只看先后，而 @container / @media **不增加特异性** ——
     *    写在基础规则前面的那条会被后面的基础规则直接盖掉，且不报错。
     *    上一版就是把 .search 的 flex 与 .sort__select 的 max-width 写在
     *    .search / .sort__select 基础规则之前，两条全静默失效（真机只表现为
     *    「窄屏怎么没按预期收」）。新增适配规则一律追加到这里。
     * ═══════════════════════════════════════════════════════════ */

    /*
     * ── 容器 ≤ 799px：紧凑顶栏（排序只留下拉、按钮只留图标）──────
     *
     * ⚠️ 上限是 **799**（＝800 起恢复标签），不是 720。
     *
     * 「标签回来」这一下会把顶栏加宽 101px（排序 108 → 138、新建 42 → 113，
     * 实测粗指针）；而顶栏换行按 flex-basis 算 ⇒ 一旦放不下就整块掉到第二行。
     * 粗指针的完整一行需要
     *   搜索 120 ＋ 排序 138 ＋ 计数 45 ＋ 新建 113 ＋ 上传 94 ＋ 间距 32 ＝ 542，
     * 对应容器 ≥ 760（可用 = 容器 − 198）。取 800 是因为计数会随位数变宽
     * （「共 12345 项」比「共 61 项」多 ~33px）：800 处可用 602，满标签 ＋
     * 5 位计数需要 575 ⇒ 仍余 27px（搜索 159，仍在 min-width 120 之上）。
     *
     * 0.9.0 收尾实测：上限 720 时 721–759 这一段顶栏是两行（61 → 107、
     * 内容区 699 → 653），窗口越宽反而越矮。
     */
    @container shell (max-width: 799px) {
      /* 排序：窄容器只留下拉（可访问名称靠 select 的 aria-label） */
      .sort__label {
        display: none;
      }
      .sort__select {
        max-width: 112px;
      }
    }

    /*
     * ── 容器 ≤ 560px：侧栏收成 52px 图标列 ─────────────────
     *
     * ⚠️ 阈值是 **560**，不是 720。
     *
     * 真机实测（2026-11-22，768×1024 的模态宽 707）：图标轨下
     * 侧栏标签与折叠按钮都是 display:none
     * ⇒ 561–720 这一整段既没有文字标签、也没有展开入口；而触屏没有悬停，
     *   nav-item 的 title 提示等于不存在，用户只能靠图标猜。
     *   这一档其实放得下：176px 带文字侧栏 ＋ 内容区 ~500（够 4 列）。
     *
     * ⇒ 图标轨只在真正没地方的时候用；≤520 还会再降级成底部图标条。
     */
    @container shell (max-width: 560px) {
      .layout {
        grid-template-columns: 52px minmax(0, 1fr);
      }
      .layout[data-sidebar='false'] {
        grid-template-columns: minmax(0, 1fr);
      }
      .sidebar__label,
      .sidebar__toggle-label {
        display: none;
      }
      /*
       * 收成固定 52px 之后，「收起 / 展开」点了不会有任何变化（宽度已被本查询
       * 钉死）—— 留着就是一个能点、但什么都不做的控件。直接收掉。
       */
      .sidebar__toggle {
        display: none;
      }
    }

    /*
     * ── 容器 561–799px：顶栏按钮只留图标 ───────────────────
     *
     * 带文字的「新建文件夹」要 113px（粗指针）；这一段放不下它就换行。
     * 搜索的换行基准已收在 .search 的基础规则里（120 = 它的 min-width），
     * 这里只负责收掉按钮文字；上限与紧凑档一致（见上面那条）。
     *
     * ⚠️ 不要并进上面的 max-width: 799px 块（虽然渲染等价）：
     *    test/styles.spec.ts 靠这条 min-width: 561px … max-width: 799px
     *    断言「紧凑档上限 ≥ 780」，并掉之后回归测试就看不见这个档位了。
     */
    @container shell (min-width: 561px) and (max-width: 799px) {
      .topbar .btn__label {
        display: none;
      }
    }
    /*
     * ── 容器 561–700px：侧栏 176 → 148 ─────────────────────
     *
     * 这一段是「平板竖屏 / 小笔记本」。176px 的侧栏把内容区压到 386px
     * （640 视口实测）⇒ 网格只能放 3 列；而它在 560 那侧（底部条、整宽）
     * 是 4 列 —— 窗口变宽反而少一列。收到 148 之后内容区 414，回到 4 列，
     * 与两侧接上。
     *
     * 文案可用宽度仍有约 90px（6 个汉字），默认分类与常见自定义名都放得下；
     * 更长的名字本来就走 ellipsis + title。
     */
    @container shell (min-width: 561px) and (max-width: 700px) {
      .layout {
        grid-template-columns: 148px minmax(0, 1fr);
      }
    }
    /*
     * 561–661：顶栏必须一行，但这一段的宽度放不下计数。
     *
     * 561 的顶栏可用 391：搜索 120（= min-width）＋ 排序 90 ＋ 新建 38 ＋ 上传 90
     *   ＋ 间距 24 ＝ 362 ⇒ 一行还余 29；
     * 带上计数（45 ＋ 间距 8）＝ 415 ⇒ 超 24，上传掉到第二行（47 → 83）。
     * 662 起可用 ≥492，带上计数仍余 ~77，照常显示。
     */
    @container shell (min-width: 561px) and (max-width: 661px) {
      .count {
        display: none;
      }
    }

    /* ── 容器 ≤ 560px：搜索独占一行，计数让位 ─────────────── */
    @container shell (max-width: 560px) {
      /*
       * 顶栏压一档：把「新建文件夹」收成纯图标。
       *
       * 带文字时这一项占 112px。320 视口的模态里第二行是「排序 96 ＋ 新建 112 ＋
       * 上传 93 ＋ 间距 12 = 313」，而可用宽度只有 303 —— 差 10px 就把上传挤到第三行；
       * 收成图标只占 41px，整行 242，从三行回到两行。481–560 这一段也因此能并成一行。
       * 可访问名称靠 aria-label，视觉提示靠 title。
       */
      .topbar .btn__label {
        display: none;
      }
      /*
       * 用 visually-hidden 而不是 display:none —— 它是 role="status" 的 live
       * region，从 DOM 里藏掉会让读屏用户彻底听不到「共 N 项」。这里只是视觉让位。
       */
      .count {
        position: absolute;
        width: 1px;
        height: 1px;
        margin: -1px;
        overflow: hidden;
        clip-path: inset(50%);
        white-space: nowrap;
      }
      /*
       * 单选动作条（v0.9.0 起在**底部**的 .selection-bar 里，不再插进面包屑行）。
       *
       * 屏窄时「已选：{文件名}」会把六个按钮挤到第二行；而它本身就是
       * 指纹级别的信息 —— 卡片上有选中对勾、名称也在卡片上，全名可以进预览看。
       * ⇒ 手机形态只留按钮，整条压成一行，粘在内容区底部，不占列表高度。
       *
       * ⚠️ 只作用于**单选动作条**（.actions--selection）。搜索态的 .actions 里只有
       *    一个「清除搜索」，同样套用会把一行拆成两行，纯属浪费。
       */
      .selection-bar--one .crumbs__note {
        display: none;
      }
      .actions--selection {
        flex: 1 1 100%;
        margin-left: 0;
        justify-content: flex-end;
        /* 窄屏允许折行兜底（正常一档已经能排下，见 ≤400 的紧凑口径）。 */
        flex-wrap: wrap;
      }
      .actions--selection .crumbs__note {
        flex: 1 1 100%;
        min-width: 0;
        max-width: none;
      }
      /* 危险动作拉开一点（触屏更容易误点）。 */
      .actions--selection .btn--danger {
        margin-left: 4px;
      }
    }

    /* ── 容器 ≤ 480px：搜索独占一行 ───────────────────────── */
    /*
     * 阈值放在 480 而不是 560：图标化之后，481–560 这一段「搜索 ＋ 排序 ＋ 新建 ＋
     * 上传」是 408px，塞进 465px 的内容宽仍有一行；再窄下去就会把上传挤成孤零零
     * 一行（比搜索窄一点难看得多），所以从 480 以下改成两行。
     */
    @container shell (max-width: 480px) {
      /* 搜索框是最常用的入口，窄容器里值得一整行 */
      .search {
        flex: 1 1 100%;
      }
    }

    /* ── 容器 ≤ 520px（手机竖屏）：分类列改底部图标条 ─────── */
    @container shell (max-width: 520px) {
      /*
       * 52px 的图标列在 320 宽的屏上吃掉近 1/5 的内容宽度，网格只能排一列
       * （真机：320px 下每格 245px，一张图占满整行）。改成底部一条图标条，
       * 整宽还给网格 —— 顺带落在手机上拇指够得着的位置。
       */
      .layout,
      .layout[data-collapsed='true'] {
        grid-template-columns: minmax(0, 1fr);
        grid-template-rows: minmax(0, 1fr) auto;
      }
      .layout[data-sidebar='false'] {
        grid-template-rows: minmax(0, 1fr);
      }
      .main {
        order: 1;
      }
      .sidebar {
        order: 2;
        flex-direction: row;
        align-items: center;
        gap: 6px;
        padding: 4px 8px;
        overflow-x: auto;
        overflow-y: hidden;
        border-right: 0;
        border-top: 1px solid var(--wa-separator);
      }
      .sidebar__nav {
        flex: 1 1 auto;
        flex-direction: row;
        /* 居中而不是撑满：分类数是宿主配的，只有 2 项时撑满会变成两个巨块。 */
        justify-content: center;
        gap: 6px;
      }
      .sidebar__spacer {
        display: none;
      }
      /* 固定 48px 一档（命中区 48×32，触屏再涨），条数多了一整条横向滚动。 */
      .nav-item {
        flex: 0 0 auto;
        width: 48px;
        min-width: 48px;
        justify-content: center;
        padding: 6px;
      }
      /* 轨道由 .grid 里的 cqi 规则连续缩放，这里只收紧留白。 */
      .grid {
        gap: 8px;
        padding: 10px;
      }
      .topbar {
        padding: 8px;
      }
      .crumbs {
        padding: 6px 8px;
      }
      .pager {
        gap: 6px;
        padding: 6px 8px;
      }
      /*
       * 文件名在 ~92px 的格子里一行只放得下 6–7 个字，而触屏没有悬停可以看全名
       * ⇒ 手机上放成两行，同样的格宽多看一倍信息。
       */
      .name {
        /*
         * 兜底高度：2 行 ＝ 2 × 1.35em（16.2px）＋ 上下 padding 10px（border-box）。
         * 内层 clamp 万一不生效（或将来被换掉），卡片也不会被长文件名撑高。
         */
        max-height: calc(2 * 1.35em + 10px);
      }
      .name__text {
        /*
         * 两行 + 省略号。挂在内层：外层的 overflow: hidden 才能可靠裁掉多出来的行
         * （见 .name 规则的说明 —— 单层 clamp 会把文字漏到卡片外面）。
         */
        display: -webkit-box;
        -webkit-box-orient: vertical;
        -webkit-line-clamp: 2;
        white-space: normal;
        overflow-wrap: anywhere;
        line-height: 1.35;
      }
      /* 扩展名角标在缩略图上本来就小，10px 在手机上几乎看不清。 */
      .badge {
        padding: 1px 6px;
        font-size: 11px;
      }
    }

    /* ── 容器 ≤ 400px（窄手机 / 分栏里的窄侧栏）──────────── */
    @container shell (max-width: 400px) {
      .grid {
        gap: 6px;
        padding: 8px;
      }
      .sort__select {
        max-width: 96px;
      }
      /*
       * 间距从 8 收到 6：顶栏在这样的宽度上本来就差几像素就能少占一行
       * （375 屏的模态里 8px ⇒ 上传单独一行，6px ⇒ 与排序/新建并排）。
       */
      .topbar {
        gap: 6px;
        row-gap: 4px;
        padding: 6px 8px;
      }
      /*
       * 最窄的一档要把外壳再压 14px（触屏实测 320×568：内容区 153px，
       * 连一行 120px 的瓦片都差 9px 显示不全）：
       * 顶栏上下内边距 8→6、标题栏下边距 8→4、分页上下 6→4。
       */
      .modal__head {
        margin-bottom: 4px;
      }
      .pager {
        padding: 4px 8px;
      }
      /*
       * 六个动作在最窄一档统一 36 高、间距 2：否则 44px 的主按钮＋五个 36px
       * 图标按钮（实测 242px 内容宽）必然折成两行，动作条 53 → 103。
       * 主操作在主内容区（卡片）本身仍是整卡命中，这里让位给可见行数。
       */
      .selection-bar .actions {
        /* 2px：40 + 5 × 36 ＋ 5 × 2 ＝ 230，塞进 242 的内容宽（320 屏）。 */
        gap: 2px;
      }
      .selection-bar .btn--primary {
        min-height: 36px;
        padding: 0 6px;
      }
      /* 最窄一档只留文字（图标让出 20px），六个动作才排得进一行。 */
      .selection-bar .btn--primary svg {
        display: none;
      }
      .crumbs__note {
        max-width: 100%;
      }
    }

    /* ── 视口 ≤ 640px：标题栏保持一行，舞台收一档 ─────────── */
    /*
     * 导航与缩放已经挪到图片下方（见 .preview__tools），标题栏只剩
     * 「标题 ＋ 关闭」——标题自己会省略，不用再强制独占一行。
     */
    @media (max-width: 640px) {
      /*
       * 舞台若仍是 60dvh，页脚按钮会被顶到弹层外
       * （实测 320×568 下要滚才看得到「取消 / 使用」）⇒ 手机上收到 44dvh。
       */
      .preview__stage {
        height: min(44vh, 420px);
        height: min(44dvh, 420px);
      }
    }

    /* ── 视口高度 ≤ 480px（横屏手机 / 被压扁的窗口）──────── */
    /*
     * 横屏手机的稀缺资源是**高度**：844×390 实测面板只有 335px，而顶栏 83
     * ＋面包屑 40 ＋分页 43 就吃掉 166px，内容区只剩 105px —— 连一行 128px
     * 的瓦片都放不全（文件夹卡被分页条截断）。
     *
     * ⇒ 矮视口改用「紧凑外壳」：撑满视口、顶栏压回一行、分页去掉首末页。
     *    实测 844×390 内容区 105 → 约 230（两行 128px 瓦片）。
     *
     * ⚠️ 只改外壳，不动网格轨道：高度换来的空间要全部给列表。
     */
    @media (max-height: 480px) {
      /*
       * 360 / 220 的兜底在矮视口里会把内容顶出容器（.layout 有 overflow: hidden，
       * 分页与网格底部直接被裁掉，且滚不回来）。
       */
      .layout {
        min-height: 0;
      }
      .content {
        min-height: 0;
      }
      /* 遮罩归零对两种形态都成立；撑满态的安全区由 .modal--full 自己让。 */
      .overlay {
        padding: 0;
      }
      /*
       * 选择器模态铺满视口：86dvh 在 390 高的屏上只给 335px，
       * 而横屏根本没有「上下留白」的价值。
       */
      .modal {
        width: 100%;
        height: 100dvh;
        max-height: 100dvh;
        padding: calc(8px + env(safe-area-inset-top)) calc(8px + env(safe-area-inset-right))
          calc(8px + env(safe-area-inset-bottom)) calc(8px + env(safe-area-inset-left));
        border-radius: 0;
      }
      /* 预览按内容自适应（上一条 .modal 的 100dvh 会压掉基础规则）。 */
      .modal--preview {
        height: auto;
        max-height: 100dvh;
      }
      /* 对话框不铺满：留 8px 呼吸（遮罩内边距已归零，改由 margin 让）。 */
      .dialog {
        margin: 8px;
        max-height: calc(100dvh - 16px);
      }
      .modal__head {
        margin-bottom: 4px;
      }
      /* 顶栏强制一行：横屏宽度富裕、高度稀缺。 */
      .topbar {
        padding: 6px 8px;
        row-gap: 4px;
      }
      .search {
        flex: 1 1 120px;
      }
      .topbar .btn__label,
      .sort__label {
        display: none;
      }
      .crumbs {
        min-height: 32px;
        padding: 4px 8px;
      }
      .crumb {
        padding: 2px 6px;
      }
      /* 首末页按钮在矮屏上先用不着：保留上一页 / 页码 / 下一页。 */
      .pager__first,
      .pager__last {
        display: none;
      }
      .pager {
        min-height: 34px;
        padding: 4px 8px;
        row-gap: 4px;
      }
      .preview__stage {
        min-height: 120px;
      }
    }

    /* ── 触控设备（手机 / 平板 / 触屏本）───────────────────── */
    /*
     * 判据用 pointer（**主**输入）而不是 any-pointer：带触摸屏的 Windows 本
     * 很常见，any-pointer 会让「用鼠标的人」也拿到 38px 的按钮 —— 那是拿
     * 桌面密度去换一个他用不到的好处。主输入是手指时才放大。
     */
    @media (pointer: coarse) {
      /*
       * 手指尺寸（v0.9.0）：主操作 44、次级 40、密集角标 36。
       *
       * WCAG 2.2 的下限是 24×24，但那是「允许的最小值」，不是「好点的值」；
       * iOS HIG 是 44pt。上一版统一 38 —— 比下限高，却仍不够稳。
       *
       * ⚠️ 动作条（.selection-bar）里的图标按钮例外：六个按钮挤一行时 44 会
       *    溢出，那里用 36；主操作「选择」仍是 44（最窄一档 400 以下压到 36，
       *    否则六个按钮排不进一行）。
       */
      .btn {
        min-height: 40px;
        padding: 0 12px;
      }
      .btn--primary,
      .btn--danger {
        min-height: 44px;
      }
      .btn--icon {
        width: 40px;
        min-height: 40px;
        /*
         * ⚠️ 必须重申 padding: 0。本块前面的 .btn 设了 0 12px，同特异性下
         *    它排在基础规则 .btn--icon 之后 ⇒ 图标按钮会被撑成 40+24px。
         */
        padding: 0;
      }
      .nav-item {
        min-height: 44px;
      }
      .search,
      .sort__select {
        min-height: 40px;
      }
      .modal__btn {
        width: 44px;
        height: 44px;
      }
      .pager .btn--icon {
        width: 36px;
        min-height: 36px;
      }
      .pager__page {
        min-height: 36px;
      }
      .move__item {
        min-height: 44px;
      }
      .dialog__field input,
      .move__create input {
        min-height: 44px;
      }
      .menu__item {
        min-height: 44px;
        padding: 12px 10px;
      }
      .crumb {
        min-height: 36px;
        padding: 6px 8px;
      }
      /*
       * 动作条：主操作 44，其余 36 —— 六个按钮（含「选择」）要挤进 390 宽的一行。
       * 更窄的一档（≤400）由响应式一节再压到 36 并收紧间距，见那里。
       */
      .selection-bar .btn {
        padding: 0 8px;
      }
      .selection-bar .btn--icon {
        width: 36px;
        min-height: 36px;
      }
      /*
       * 触屏没有 hover：删除不能等悬停才显形，命中区也要够大。
       * 但不给满不透明度 —— 满值是「这格最抢眼的东西」，而它只是次要动作；
       * 0.85 仍在 3:1 之上（约 3.9:1），按下（:active）才升到满值。
       */
      .folder__del {
        top: 2px;
        right: 2px;
        width: 36px;
        height: 36px;
        opacity: 0.85;
      }
      .zoom {
        width: 36px;
        height: 36px;
      }
      /*
       * 窄格里的类型标签会被上面那个预览按钮压住。
       *
       * 真机实测（390 视口、89px 格、4 列）：label 与按钮相交 2×15px，
       * 音频 / 文档 / 视频三种占位卡全部中招 —— 标签右缘被按钮边框切掉，
       * 而「这个文件到底是什么类型」正是用户扫这排格子时最需要读的字。
       *
       * 把内容整体上移（gap 6→4、底部留 40px），实测清出 3px。
       *
       * ⚠️ 只上移还不够：图标会顶到左上角的 WAV/PDF/MP4 徽标底下（实测新重叠
       *    18px）。那枚徽标在触屏占位卡上是第三份重复信息 —— 文件名自带扩展名
       *    （demo-doc.pdf），类型标签也写了「文档」⇒ 这里直接不显示它。
       *    图片卡不在此列：徽标压在缩略图上，不与任何文字抢位置。
       */
      .placeholder {
        gap: 4px;
        padding-bottom: 40px;
      }
      .thumb:has(.placeholder) .badge {
        display: none;
      }
      /*
       * iOS Safari 的输入框字号 < 16px 会在聚焦时把整页放大，而且退不回去
       * （桌面用的 13px 在触屏上必须抬到 16px，这不是美观问题）。
       */
      .search,
      .sort__select,
      .pager__page,
      .dialog__field input,
      .move__create input {
        font-size: 16px;
      }
    }

    /*
     * 强制颜色（Windows 高对比 / forced-colors: active）。
     *
     * 系统会把 color / background-color / border-color 一律改写成系统色 ⇒
     * 选中态原本靠「蓝边 + 淡蓝柔光 + 蓝底对勾」表达，真机实测三项全被吞掉：
     * 选中卡与未选中卡的 border/bg 计算值完全相同（rgb(0,0,0) / 白），
     * box-shadow 直接变 none，只剩一枚 20px 的对勾。当前分类
     * .nav-item[aria-current] 同样失去标记（底色没了，与别的分类一模一样）。
     *
     * ⇒ 用系统色 SelectedItem 画内轮廓，把「哪个被选中 / 现在在哪一类」补回来。
     *   不改任何色值：forced-colors 下作者色值本来就是无效的。
     *   面包屑末级不用管 —— 它靠 font-weight 600 区分，字重不会被系统色吞掉。
     */
    @media (forced-colors: active) {
      .cell[aria-selected='true'],
      .nav-item[aria-current='page'] {
        outline: 2px solid SelectedItem;
        outline-offset: -2px;
      }
      /* 蓝底会被强制成 Canvas ⇒ 对勾悬空；补一圈系统色描边把它兜住。 */
      .check {
        border: 1px solid CanvasText;
      }
    }

    /* 尊重系统的「减少动态效果」。 */
    @media (prefers-reduced-motion: reduce) {
      .btn,
      .cell {
        transition: none;
      }
    }

    /*
     * 滚动条：触屏与窄容器里**不画**。
     *
     * ⚠️ 必须留在末尾（D20）：这两条要覆盖基础段里的 * 规则。
     *   · 触屏：移动端本来就是覆盖式滚动条，常驻一条只占宽度；
     *   · 窄容器（≤560 已是手机形态：图标轨 / 底部条）：10px 的条比一列卡片间距
     *     还显眼，而且没有鼠标，它连拖拽都用不上。滚轮 / 触摸 / 键盘照样能滚。
     */
    @media (pointer: coarse) {
      * {
        scrollbar-width: none;
      }
      *::-webkit-scrollbar {
        width: 0;
        height: 0;
      }
    }
    @container shell (max-width: 560px) {
      * {
        scrollbar-width: none;
      }
      *::-webkit-scrollbar {
        width: 0;
        height: 0;
      }
    }`
