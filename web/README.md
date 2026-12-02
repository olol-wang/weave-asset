# `@juzee/weave-asset-picker` —— 选择器面板

框架无关的素材选择器：宿主写一个标签就能用，**不需要任何框架运行时**。

它**只依赖 HTTP 契约**（[`../../spec/openapi.yaml`](../../spec/openapi.yaml)）——
不依赖 weave-editor、不依赖 Go 实现的内部结构、不持有凭据。

## 两种用法

### 一、内联（页面里常驻一块）

```html
<weave-asset-picker base-url="/api/v1" allow-upload></weave-asset-picker>
<script src=".../index.iife.js"></script>
<script>
  WeaveAssetPicker.defineAssetPicker()
  const picker = document.querySelector('weave-asset-picker')
  picker.getToken = () => myTokenProvider() // ⚠️ 面板不存凭据
  picker.addEventListener('pick', (e) => insert(e.detail.url))
</script>
```

#### 内联时的高度契约（v0.6.1）

**宿主给多高，面板就撑满多高**；不给你高度时，面板按内容自适应。

```css
/* 想要一块固定高度的区域（侧栏 / 抽屉 / 页面分栏）—— 必须明确给高度： */
weave-asset-picker { display: block; height: 640px; }   /* 或 100% / 100dvh / flex: 1 */
```

⚠️ 这里踩过一个坑：`.layout` 以前被 `max-height: 72vh` 钉死，宿主把元素设成 1000px 时
面板只画到 608px，**下面 392px 是元素内部的空白**（看起来像「面板塌了半截」）。
现在改成「撑满宿主给的盒子」，空白只剩「没有更多文件」的画布区域，底部分类条会贴到底。

### 二、模态（宿主点「从素材库选」时临时打开）

```ts
const picked = await picker.pickAsset() // 取消 ⇒ null（不是 reject）
```

⚠️ 返回值与 weave-editor 的 `AssetPickerHandler` **刻意同形** ⇒ 一行接上：

```vue
<template>
  <TiptapPro v-model="html" :pick-asset="() => picker?.pickAsset()" />
  <weave-asset-picker ref="picker" base-url="/api/v1" />
</template>
<script setup lang="ts">
import { useTemplateRef } from 'vue'
import { defineAssetPicker } from '@juzee/weave-asset-picker'

defineAssetPicker()
const picker = useTemplateRef<{
  getToken: (fn: () => string) => void
  pickAsset: () => Promise<unknown>
}>('picker')
// 挂载后：picker.value.getToken = () => myTokenProvider()
</script>
```

## 属性

| 属性 / 属性名 | 类型 | 默认 | 说明 |
| --- | --- | --- | --- |
| `base-url` | `string` | `/api/v1` | API 基址。⚠️ 面板**不猜**部署域名 —— 拓扑 A（前端直连）与 B（宿主代理）形状相同，只是基址不同 |
| `kind` | `'' \| AssetKind \| "video,audio"` | `''` | 按类型筛选。**非空 ⇒ 锁定**：左侧栏只列这些分类（只剩一项就整栏隐藏）。面板里的分类只改**用户自己的筛选**，不会写回这个属性 ⇒ 不传 `kind` 的入口（如“插入链接”）永远是五个分类，当前项高亮。**支持多值**（逗号分隔、「或」关系）—— 编辑器的「插入视频/音频」是一个入口，传 `video,audio` |
| `theme` | `'auto' \| 'light' \| 'dark'` | `'auto'` | 主题。⚠️ 宿主应传**自己实际生效**的那个值（编辑器把 auto 解析成 light/dark 之后别再传 auto，否则两边可能一个跟系统、一个跟宿主） |
| `prefix` | `string` | `''` | 存储目录前缀过滤（如 `2026/11`）。⚠️ 与**素材文件夹**不是一回事（`folder` 是逻辑归类，不进存储路径） |
| `limit` | `number` | `24` | 每页条数（契约上限 200） |
| `allow-upload` | `boolean` | `false` | 是否显示「上传」入口（**文件上传 / 文件夹上传**），并接管**拖拽 / 粘贴**上传（**宿主给了写权限才开**） |
| `allow-manage` | `boolean` | `false` | 是否显示**管理**动作：新建/删除文件夹、改名、移动、删除资产。⚠️ 默认关 ⇒ 内容编辑者看到的仍是纯选择器（ADR-0006） |
| `canDelete` | `(asset) => boolean \| Promise<boolean>` | — | **删除前的引用检查**（宿主负责，`auth.md` §6 / D8）。返回 `false` 或抛错 ⇒ 面板只给一句提示；**不提供这个回调 ⇒ 根本不渲染删除按钮**（不是渲染出来点了报错） |
| `sidebar` | `'auto' \| 'expanded' \| 'collapsed'` | `'auto'` | 侧栏。`auto` ＝ 不强制，由容器查询决定（**≤ 560px 收成 52px 图标轨，≤ 520px 改底部图标条**）；另两档强制。⚠️ 用户在面板里点收起**只影响本次**（不写 localStorage） |
| `multiple` | `boolean` | `false` | 多选：点卡片**切换**选中，点「选用」派 `pick-many`。⚠️ 模态 `pickAsset()` 仍是单选 |
| `locale` | `'zh' \| 'en'` | `'zh'` | 内置语言包 |
| `messages` | `PickerMessagesOverrides` | — | 文案**部分覆盖**（`tabs` / `errors` 是按键深合并，不用写全）。⚠️ 换文案请**赋新对象**（面板按引用侦测变化；原地改同一个对象不会被发现） |
| `getToken` | `() => string \| Promise<string>` | — | 取令牌的回调。**面板不存令牌**，每次请求前现取 |
| `fetchImpl` | `typeof fetch` | 全局 `fetch` | 传输实现。测试注入假后端走这里（这也是 A4 的证明手段） |

## 方法

| 方法 | 返回 | 说明 |
| --- | --- | --- |
| `pickAsset()` | `Promise<PickedAsset \| null>` | **模态**打开并等用户选一张；选中 ⇒ `PickedAsset`，**取消 / Esc ⇒ `null`**。⚠️ 每次打开都回到「根 + 全部 + 无搜索」 |
| `reload()` | `Promise<void>` | 回到第一页，重新拉**资产 ＋ 当前层文件夹** |
| `ready`（getter） | `Promise<void>` | 等当前这一轮加载结束（⚠️ 只等 `updateComplete` 会拿到空列表） |

⚠️ **0.5.0 的选中语义变了**：**单击 = 选中**（露出头部动作条），**双击 = 直接选用**；
模态里也可以选中后点头部「选择」。0.4.x 是「单击即选用」—— 不改就没法在选中后提供管理动作。

## 媒体地址（R12 的落点）

- 资产的 `url` 是**相对路径**（如 `/media/2026/11/x.png`）。
- 面板显示图片时会**按 `base-url` 的源解析**后再塞进 `<img src>`
  —— 否则浏览器按**页面**的源去取，跨源部署（拓扑 A）时缩略图会全裂（真机踩到过）。
- ⚠️ 但 `pick` 事件回传的**仍是相对路径**：拼成什么域名由宿主决定
  （部署方换域名 / 换 CDN 时，面板不该替它记着）。

## 事件

| 事件 | `detail` | 说明 |
| --- | --- | --- |
| `pick` | `PickedAsset`（`url` / `width?` / `height?` / `alt?` / `id?`） | 单选：选中一张 |
| `pick-many` | `PickedAsset[]`（按列表顺序） | 多选：点「选用」后派发（`multiple` 开时） |
| `error` | `{ code, message }` | 契约错误（`code` 见 `spec/errors.md` §2） |

两个事件都**冒泡且能穿过 shadow 边界**（`composed: true`）⇒ 宿主在 `document` 上也能接。

## 界面能力

- **三栏布局**：左侧栏（分类 / 可收起）＋ 主区（搜索栏 / 面包屑 / 网格 / 页脚分页）。**≤ 560px 收成 52px 图标轨、≤ 520px 改底部图标条**（容器查询，不靠 JS 量宽度）；561–700 用 148px 紧凑侧栏，把宽度让给网格
- **分类**：全部 / 图片 / 视频 / 音频 / 文档；宿主 `kind` 锁定时只列允许项，只剩一项就整栏隐藏
- **素材文件夹**（逻辑路径，不进存储路径）：网格里的文件夹块先于资产；面包屑可逐级返回；
  `allow-manage` 时可**新建**（路径拼在当前目录下）与**删除**（只能删空文件夹 —— 非空由服务端 409 `folder_not_empty` 拒掉）
- **分页**：`offset` ＋ `total`。页脚是**居中的一小组** `« ‹ [页码] / N › »`，页码框预填当前页（回车跳页、离开还原）；**只有一页时整条不渲染**（不留一排禁用按钮）；搜索时**全局搜**（不传 `folder`）并隐藏文件夹块；**横屏紧凑档去掉首末页**（只留 `‹ [页码] / N ›`）
- **排序**（v0.6.0）：顶栏下拉，六个选项 = 契约的两个参数 `sort`（`created_at` / `filename` / `byte_size`）× `order`（`asc` / `desc`），默认「最新优先」
  - **始终显式发 `sort` ＋ `order`**：下拉上写着什么就发什么。不发等于在猜服务端默认值 —— 默认一变，屏幕上的顺序会悄悄跟着变而界面还说「最新优先」
  - **只在服务端排**，面板不本地重排（本地排会让「服务端分页顺序」与「屏幕上的顺序」变成两套，翻页后就会重复或漏项）
  - 切排序会**回第 1 页**（`offset` 是按旧顺序算的），但**保留已选**（选中按 id 记，与顺序无关）
  - 自定义排序**不能配 `cursor`**（游标编码的是 `created_at` 序）⇒ 服务端回 `sort_cursor_conflict`；面板本来就用 `offset`，碰不到这条
- **列表**：缩略图优先用 **320 档派生图**；卡片角标显示扩展名；选中给对勾（不只靠颜色）
- **大图预览**：卡片右下角打开；预览里「选用」才真正选中（避免误插一张图）。图片可**缩放**（50%–400%，100% = 适应窗口；中间百分比是重置键，放大后靠舞台滚动查看；视频/音频不显示缩放）
  - 三种操作 **按钮 / `Ctrl` + 滚轮 / 双击** 都支持：滚轮每格一档 25%（**不按 Ctrl 的滚轮留给舞台滚动**，放大后正是靠它平移）；双击在 **100% ↔ 200%** 之间切换（其它比例先回 100%）
  - 手势**有可见提示文案**（不是只挂 `title` —— 悬停一张大图等原生 tooltip 等于没有）；光标是 `zoom-in` / `zoom-out`
  - **切图**：`←` / `→` 或工具栏的「上一张 / 下一张」在**当前页的图片**之间走（带 `2 / 5` 位置计数）。**首尾停住、不循环** —— 循环会让「到头了」这个信息消失；视频/音频预览**不抢**左右键（那是播放器的快进 / 快退）
- **单选动作条**：选中一张后出现在**内容区底部**（与多选共用同一条 sticky 条），不再插在面包屑下方 —— 面板高度不随选中跳动
- **触屏**（`pointer: coarse`）：预览里单指左右**滑动切图**、双击在 100% ↔ 200% 之间切换（提示文案换成触屏版）；触控目标分级 44 / 40 / 36 px。**横屏**（视口高 ≤ 480px）切紧凑外壳：模态撑满 `100dvh`、顶栏强制一行
- **上传**（`allow-upload` 时）：菜单二选一
  - **文件上传**：多选文件，**串行**上传；
  - **文件夹上传**：保留本地子目录结构（`photos/2024/a.png` ⇒ 库里 `photos/2024/`），同样串行，带 `已传 n / N` 进度；
  - **拖拽文件到面板** 或 **粘贴带文件的剪贴板** 也会上传；单个失败**不打断整批**，结束时给一份**可复制**的失败清单
- **管理动作**（`allow-manage` 时）：头部动作条按选中项出现 —— 选择 / 查看 / 下载 / 改名 / 移动 / 删除
  - 改名走 `PATCH filename`（**不动地址**）；移动走 `PATCH folder`（**不动 `storage_path` 与 `url`**）；
  - 删除**必须**宿主提供 `canDelete`，且确认框是 `role="alertdialog"`；
  - ⚠️ 下载走公开读 URL：**跨源时 `download` 属性无效**，只会新开标签页（规范行为）
- **多选**（`multiple` 且非模态）：点卡片切换选中，底部「已选 N 张 / 清除 / 选用」；批量改名/删除**不在本版**
- **弹窗只能显式关闭**：选择器模态 / 大图预览 / 各类对话框都**不接受「点遮罩关闭」**，出口只有 关闭·取消·× 与 `Esc`
  （实测：误触时点偏一点就整层消失，已翻的页、已进的文件夹、已勾的选中全丢 —— 见 D18）
- **撑满 / 退出全屏**（模态标题栏的按钮）：把面板铺满视口，适合「一屏多选」
  - 是 **CSS 撑满**，不是 Fullscreen API：面板常被嵌进宿主 iframe（`requestFullscreen()` 没有
    `allowfullscreen` 会直接失败），而且真全屏下浏览器先接管 `Esc`，用户会以为「按了没关掉」
  - ⚠️ 遮罩的 16px 内边距与模态的 `padding` 必须一起处理（`box-sizing: border-box`）——
    否则「满屏」实际会**溢出 12px 并被裁掉**（真机验收抓到的）
  - **关掉即还原**：撑满是会话内状态，下次打开回到正常尺寸（不是满屏，否则用户以为坏了）
- **键盘**：`Tab` 进出面板；方向键在网格里移动（上下按实际列数）、`Home`/`End` 到首末；
  `Enter`/`Space` 走原生按钮语义；`Esc` 关弹层并把焦点**归还**（roving tabindex：只有当前块是 0，其余 -1）
- **焦点不越出弹层**：选择器模态 / 预览 / 对话框各自把 `Tab` / `Shift+Tab` **圈在自己里面**
  （`aria-modal` 只是语义，浏览器不会真挡 `Tab`）；点遮罩空白处也**不夺走焦点**
  （否则焦点落到 `body`，下一次 `Tab` 就从宿主页面从头走，弹层里的 `Esc` 也收不到）。
  拦截挂在 **`document` 的捕获阶段**、只在有层打开时生效，并 `stopPropagation()` —— 宿主（编辑器 / cms-kny）常有**自己的** document 级弹层焦点逻辑，挂在遮罩冒泡阶段会被它后手抢走（实测 weave-editor 的演示页就是这样，面板已经绕回第一个控件、宿主随后又抢到自己的关闭按钮上）。
  打开对话框 ⇒ 焦点进对话框（改名/新建落输入框，**删除类落「取消」**：回车不该顺手把东西删掉）；关掉 ⇒ 还给触发它的按钮
- **i18n**：`locale` 切内置包（zh / en），`messages` 做部分覆盖（`tabs` / `kinds` / `reasons` / `errors` 按键深合并）
- **暗色**：`light-dark()` ＋ `color-scheme`，色值照抄编辑器那套**已过对比度门禁**的令牌；宿主可用 CSS 变量覆盖

## 主题

shadow DOM 的样式进不来 ⇒ 用 CSS 变量（暗/亮两套值由 `light-dark()` 按 `color-scheme` 解析；变量优先级更高）：

```css
weave-asset-picker {
  --wa-accent: #7c3aed;
  --wa-accent-weak: #f5f3ff;
  --wa-bg: #fff;
  --wa-fg: #1f2328;
  --wa-muted: #6b7280;
  --wa-border: #e5e7eb;
  --wa-danger: #b91c1c;
}
```

## 开发

```bash
pnpm install
pnpm test        # 203 passed ｜ 1 skipped（9 个文件；跳过的那个是打真 Go 服务的联调，未设环境变量就**跳过**，不假装通过）
pnpm typecheck   # 0 错误
pnpm build       # ESM + IIFE + d.ts
```

`examples/no-vue/index.html` 是「脱离框架也能用」的验收页（用 IIFE 产物，无任何构建工具）。
⚠️ 它要在**有后端**的环境里打开才看得到素材；没有后端时面板会显示契约错误（那也是正确行为）。

## 产物与体积

| 产物 | 大小 | gzip |
| --- | --- | --- |
| `dist/index.js`（ESM，含 lit） | 205.1 kB | **64.7 kB** |
| `dist/index.iife.js`（`<script>` 直接用） | 155.2 kB | **48.2 kB** |

（0.9.0 实测，`pnpm build` 的输出。要点是**自包含** —— lit 已打进产物，宿主不必再装依赖。）

（两个 `.map` 也会一起发布，合计 ≈ 760 kB —— 出问题能定位到源码；不想发就加 `"sourcemap": false`。）

🔒 **零外部 CDN**（N9）：产物里没有任何 `http(s)://` 外链；图标是**内联 SVG**（不是 emoji、也不是图标字体），不引任何字体或 sprite。

## 发布记录

**已发布**：`@juzee/weave-asset-picker@0.10.0`（2026-11-28，`latest`，MIT，见下节）；上一版 `0.5.0`（2026-11-21，曾为 `latest`）是选择器 ＋ 素材管理器的第一个正式版。
更早的 `0.4.0` 仍是可用的历史版本（**不含** 0.4.1 / 0.4.2 的缺陷修复 —— 那两个版本从未上线）。
⚠️ `0.6.0` / `0.6.1` / `0.7.0` / `0.8.0` / `0.8.1` / `0.8.2` / `0.9.0` **从未单独发布**：它们的改动随 `0.10.0` 一次性出厂（registry 上由 0.5.0 直跳 0.10.0）。

**0.10.1（代码就绪，未发布）**：面板运行时代码无改动，只跟随单仓版本同步 OpenAPI 多值 `kind` schema、远程 CI、版本同步门禁与契约样本行尾修复；包元数据已指向 GitHub 主仓。

**0.10.0（已发布 2026-11-28，`latest`）**：面板代码**零改动**，只是跟随**单仓单版本**升号（同期服务端加了阿里 OSS / 华为 OBS 驱动与 302 媒体托管）。
发布物核验：`npm pack` 的 `shasum` `14d76fa9…0ba5` 与 registry 上 `0.10.0` 的 `dist.shasum` 一致；从 registry 装进**干净目录**后 `dist/` 下 **17 个文件**与本地构建 **SHA256 逐个相同** ⇒ 用上的就是验过的那份（2026-11-28 实跑）。
⚠️ 这一发把 `latest` 从 **0.5.0 直跳 0.10.0**：0.6.0–0.9.0 积压的面板改动 —— 排序、撑满视口、无障碍（`role=grid` / `gridcell`、roving tabindex、`pending` 不再拉原图）、媒体 URL 白名单（挡 `javascript:` 与协议相对地址）、多设备密度与手感 —— **首次**经此版出厂 ⇒ 升级方要按 **0.5.0 → 0.10.0** 读 changelog，别只看 0.10.0 这一条。
**0.9.0（代码就绪，未发布）**：多设备密度与手感（P0 五项 ＋ 收尾两项）。
① 网格轨道的 `cqi` 参照从含侧栏的 `.shell` 改到 `.content`（具名容器 `gridbox`），561–700 的带文字侧栏 176 → 148
⇒ 列数不再「越宽越少」（320→1440 扫描 2/3/3/4/4/4/4/4/4/4/5/7；768 从 3 列 150px 变 4 列 117px，640 从 3 列变 4 列）。
② 横屏（视口高 ≤480）改紧凑外壳：模态撑满 `100dvh`、顶栏强制一行、分页去掉首末页
⇒ 内容区 844×390 **105 → 223**、667×375 **92.5 → 208.5**（触屏 177 / 162）。
③ 单选动作条从面包屑行搬到底部 sticky 的 `.selection-bar`（与多选共用）：选中前后列表**不移动**（原 390 实测 −62px）；
≤560 隐藏「已选：xxx」，≤400 主按钮 36 ＋ 间距 2，六个动作保持一行。
④ 触控目标分级：主 44 / 次 40 / 密集角标 36（原统一 38）；动作条图标 36 以保证一行。
⑤ 预览舞台加 `touch-action: manipulation`，新增单指左右滑动切图（≥40px、横向 1.5 倍、700ms、100% 缩放时生效）
与触屏文案（`zoomHintTouch` / `previewNavHintTouch`）；桌面文案不变。
⑥ 顶栏单行化（收尾）：搜索的换行基准 180 → 120（＝它的 `min-width`，而换行按基准算）、
删掉 561–604 的「搜索独占一行」、计数隐藏档 605 → 561 起、紧凑档上限 720 → 799
⇒ 容器 521–1024 恒为一行（原 561–604 与 721–759 是两行，窗口变宽反而多 36px 顶栏）；
两种指针各扫 259 个宽度：顶栏 `scrollWidth == clientWidth`、内容区高度恒定（728 / 699）。
⑦ 文件夹卡内容垂直居中（原来贴顶，127×155 的卡下面空 45px → 上下各 36px）。

**0.8.2（代码就绪，未发布）**：窄屏「选中动作条压住第一排卡片」的遮挡修复（390×780 真机复现）。
`.main` 是 flex 列，列表一长 `.content` 的 flex-basis 就很大 ⇒ 收缩量按比例也分给顶栏 / 面包屑 / 分页；
而 `.crumbs` 自带的 `min-height: 40px` 顶掉了「自动最小尺寸 = 内容高度」⇒ 它被压到 65px（内容需要 95px），
换行后的「已选：xxx」与动作条溢出到内容区上。改为 `.topbar` / `.crumbs` / `.pager` 一律 `flex: 0 0 auto`，
收缩只由 `.content`（`overflow: auto`）吸收；`styles.spec.ts` 加了三条文本级不变量盯着。
同一环境还修了两处长文件名撑破布局：①`.actions` 作为 flex 项的自动最小尺寸是 `min-content`，
而「已选：{文件名}」是 `nowrap` ⇒ 被撑到 648px（模态内宽只有 317px），6 个动作按钮整个顶出模态，
补 `min-width: 0` 后才轮到 `.crumbs__note` 的省略号生效；②卡片文件名改成 `.name`（外层，裁掉溢出）＋
`.name__text`（内层，`-webkit-line-clamp: 2`）两层 —— 单层 clamp 时被截掉的行仍会被绘制并**穿过**
`overflow: hidden`，长 CJK 名会漏到卡片外面。
③预览层：`.modal--preview` 有 `max-height: 86dvh`，内容一超子项就按比例被压扁，而被压扁的只是 `.preview`
这个盒子（内部仍是块布局）⇒ 行按原高排布、溢出到彼此身上，提示语折两行时正好压住下面的 meta。
改成 `.preview` 变 flex 列 ＋ 舞台 `flex: 0 1 auto` ＋ 工具条 / 提示 / meta `flex: 0 0 auto`：高度不够时
先压图片，文字行与「取消 / 选用」始终完整；提示语另加 `text-wrap: balance`，别落单成一个字。

**0.8.1（代码就绪，未发布）**：契约同步到 **spec 0.8.1** —— 只有一条**措辞澄清**
（`PATCH /assets/{id}` 的 `alt` 传 `null` 等于「未提供」，要清空请传空串），面板代码无改动。

**0.8.0（代码就绪，未发布）**：契约同步到 **spec 0.8.0**（`upload-url` 语义澄清 ＋ 令牌 TTL 上限），
外加面板自身的无障碍 / 性能修复（审计 F-16 / F-17 / F-24）：

- **选中态对读屏可见**：网格从 `role=list` + `<button>` 改成 **`role=grid` + `gridcell`**
  （`aria-selected` / `aria-multiselectable` 只对这类角色生效）；`gridcell` 的
  Enter / Space 也能选中；预览入口变成真正的 `<button>`，且 roving tabindex
  保证整张网格只有一个预览按钮在 Tab 顺序里。
- **不再拿原图当缩略图**：`state=pending`（派生图还在生成）且没有 320 缩略图时渲染
  「处理中」占位，只有 ready / 历史数据才回落到原图；`derivative_error` 显示失败角标。
  对 3M 带宽 + 4000px JPEG 的组合，这是首屏实打实的差别。
- **可访问名干净**：`gridcell` 用 `aria-label`（资产名 ＋ 状态后缀）而不是「名字由内容派生」——
  旧形态会把子按钮的「预览 xxx」拼进格子名，读屏念成「处理中… 预览 pending.png pending.png」。
- **上传菜单可键盘操作**：菜单项从 `<label>` 包透明 input 改成 `menuitem` 按钮
  （焦点可见），补 `Esc` 收起并把焦点还给触发按钮、点面板外收起。

⚠️ `role=grid` 是**行为契约之外**的 DOM 结构变化：宿主若用 `.cell` / `.grid` 做样式
钩子不受影响，但不要依赖旧的 `role=list` / `button` 语义。

同一轮的服务端修复（不在面板产物里）：访问日志接线（每个请求一行，带 `request_id`）、
SQLite 开 WAL（同机并发基准约 40×）、供应链版本下限门禁。

**0.7.0（代码就绪，未发布）**：契约同步到 **spec 0.7.0**（新增 R17：`alt` ≤ 1000 rune）。
面板**没有行为变化** —— 它上传时不发 `alt`、改名对话框也只发 `filename`，所以这条只影响直接调
API 的宿主；版本号跟 spec 走是 D11「单仓单版本」的要求。

**0.6.1（代码就绪，未发布）**：契约同步到 **spec 0.6.1**，面板与实现各收口一处：

- **弹层层序显式化**：三处遮罩带 `data-layer`（`modal` / `preview` / `dialog`），最上面那一层由 `src/focus.ts` 的 `LAYER_ORDER` 排名决定，**不再靠 DOM 顺序**。新增弹层必须在那里登记，且有一条测试断言「渲染出来的每一层都带登记过的层名」。
- **焦点环绕变成纯函数**：`trapTarget(items, active, shiftKey)` 无 DOM 依赖 ⇒ 首尾环绕、焦点已跑出圈外这些情形由 `test/focus.spec.ts` 直接打中，不用先渲染整个面板。
- **样式表独立**（`src/styles.ts`，约 1650 行）：`element.ts` 从 4486 行降到 2839 行，只剩行为。CSS 内容搬运前后**逐字节相同**（sha256 一致），真浏览器四面（1280 / 768 / 375 / 320）＋ 模态 ＋ 预览逐像素比对：三面零差异、768 差 8 个像素（0.0012%，卡片描边抗锯齿），全部度量一致。
- **响应式顺序变成门禁**：D20 那条「`@container` / `@media` 必须留在末尾」以前只是注释，现在 `test/styles.spec.ts` 会解析样式表，末尾之后再出现基础规则就红。同一份测试还盯着「CSS 内容里不许有反引号」——注释里写反引号会静默闭合模板，报错位置与真因无关（这个坑踩过三次）。
- **高度契约**：宿主给高度就撑满（`1000px` 的盒子不再只画 608px），不给就按内容自适应；底部分类条贴底。
- **滚动条**：细（10px）＋ 跟随主题（`--wa-scroll-thumb`）；**触屏与 ≤560 的窄容器里不画** —— 10px 的常驻条在手机形态下比卡片间距还显眼，而且没有鼠标，它连拖拽都用不上（滚轮 / 触摸 / 键盘照样能滚）。
- ⚠️ **公开 API 没变**：属性 / 事件 / 方法 / 默认值一个字都没动 ⇒ 属 patch。

**0.6.0（代码就绪，**未发布**）**：契约同步到 **spec 0.6.0**，面板侧三件事：
- **排序**：顶栏下拉（`sort` × `order`，六个组合），只发请求不本地重排；
- **撑满 / 退出全屏**：模态标题栏的按钮，CSS 撑满视口（**不是** Fullscreen API ——
  iframe 里也能用、Esc 仍归面板）；关模态即还原，不会留给下一次；
- ⚠️ **文案口径变更**：「素材」→ **「文件 / 文件管理」**（对话框标题改为独立的
  `dialogTitle`，不再借用搜索框标签）。新增 i18n 键 `dialogTitle` / `fullscreen` /
  `exitFullscreen`；`PickerMessagesOverrides` 是 `Partial` ⇒ 宿主已有覆盖表**不受影响**，
  但自建完整语言包需要补这三个键。

**0.5.0（已发布 2026-11-21，曾为 `latest`）**：从「选择器」长成「选择器 ＋ 素材管理器」（ADR-0006）。契约同步到 **spec 0.5.0**：
- **三栏布局**：左侧栏分类（可收起）＋ 面包屑 ＋ 页脚**页码分页**（`offset`）；
- **素材文件夹**：逻辑路径（`folder`），网格里的文件夹块先于资产，支持新建 / 删除空的 / 移动到；
- **上传拆两种**：文件上传 / **文件夹上传（保留子目录结构）**，带进度与可复制的失败清单；
- **管理动作**（`allow-manage`）：改名 / 移动 / 删除（删除必须宿主给 `canDelete`）；下载；
- **图标全部换内联 SVG**（去 emoji）、色值改**编辑器那套已过对比度门禁的令牌**、`light-dark()` 主题；
- ⚠️ **行为变更**：单击 = 选中，双击 = 直接选用（0.4.x 是单击即选用）。

产物随之变大（ESM 55.2→133.3 kB / gzip 18.2→39.0 kB）：新增的三栏布局、图标集、两类上传与弹层焦点陷阱占了大部分。

发布物核验：`npm pack` 的 `shasum` 与 registry 上的一致（`a046c9c5…`）；从 registry 装进**干净目录**后，
`dist/` 下 9 个文件与本地构建 **SHA256 逐个相同** ⇒ 用上的就是验过的那份。

**0.4.2（未发布，作废）**：曾 stage 修 0.4.1 的「点一下筛选 tab 整排消失」缺陷；0.5.0 用侧栏替掉了那排 tab，
该缺陷自然消失 ⇒ 按计划**不再批准 0.4.2**。⚠️ 0.4.1 也在 registry 上被 stage 过、内容带缺陷，**不要批准它**。

✅ **两条记录已于 2026-11-21 `npm stage reject` 掉**（`npm stage list` 现在返回 `No staged packages found`），
registry 上的版本表没有变化 ⇒ 拒绝动作只清了队列，没有发布任何东西。
⚠️ `npm stage reject` 需要一次性口令（实测令牌报 `EOTP`）⇒ 只能由人在浏览器完成；下次再遇到同样情况别指望令牌。

发布前检查：

1. `pnpm typecheck`（0 错误）＋ `pnpm build`＋ `pnpm test`（203 passed ｜ 1 skipped；带上联调环境变量则 204）
2. `npm pack --dry-run` 检查内容：`dist/` ＋ `README.md` ＋ `package.json`（`files: ["dist"]`，
   `LICENSE` 若存在会自动带上 —— 它不受 `files` 白名单限制）
3. 包名 `@juzee/weave-asset-picker`，面板版本 **0.10.1**（＝ spec **0.10.1** —— **单仓单版本**：
   纯面板改动也升这个共用版本号、spec 随后跟上，见 `spec/README.md` §5 与 v0.9.0 记录）
4. ⚠️ `<script>` 分发要**自托管**产物（走 unpkg/jsdelivr 会违反 N9）

⚠️ **直发是不行的**（实测），本包走的是「暂存 → 浏览器批准」两步：

```bash
npm stage publish --tag latest     # 令牌是 Read and write (stage only) ⇒ 直发报 E_STAGE_REQUIRED
# 状态 validating → staged（约 4 分钟）
npm stage approve <stage-id>       # 报 EOTP：按提示打开 npmjs.com/auth/cli/… 认证后才真正上线
```

发布凭据放在**未入库**的 `web/.npmrc.local`（`NPM_TOKEN=` 一行，已被 `.gitignore` 忽略），
发版前读进 `$env:NPM_TOKEN`（用户级 `.npmrc` 里是 `${NPM_TOKEN}` 插值）。
换成直接 `npm publish` 需要「能直发」的令牌 —— npm 正在收窄那类 bypass-2FA 令牌，暂不推荐。

⚠️ **无 DOM 环境不能直接 `import`**：产物把 lit 打进来了（宿主不必装 lit），所以在
Node / SSR 服务端 / vitest 默认 `node` 环境里导入会抛 `HTMLElement is not defined`
（实测；对照：`lit` 自身有 `node` 条件能导入，`lit-html` 直接导入报 `document is not defined`）。
SSR 场景请在**客户端侧**动态导入。验证证据：装进干净目录后 `dist/index.js`、`index.iife.js`、
`index.d.ts`、`i18n.d.ts` 与本地构建 **SHA256 完全一致** ⇒ 验过的就是发出去的那份。

## 覆盖边界（诚实登记）

| 已做 | 未做 |
| --- | --- |
| 列表 / 类型 / 关键词 / 前缀 / **文件夹** / **页码分页** / **排序（`sort`/`order`）** / **撑满视口** / 缩略图 / 大图预览（**缩放 ＋ 跨页切图**）/ 上传（**文件＋文件夹 ＋ 取消 ＋ 失败重试**）/ 模态选择 / **多选（`pick-many`）** / **弹层焦点陷阱** | **跨源下载文件名**（服务端暂不发 `Content-Disposition`） |
| 按 `code` 判断错误（401 与 403 文案不同） | **拖拽移动资产**（移动走对话框）、**文件夹改名/移动**、**批量删除/移动** |
| **`Tab` ＋ 方向键网格导航（含 `Home`/`End`、roving tabindex）** ＋ ARIA（`role="grid"`/`gridcell`、`aria-selected`/`aria-multiselectable`、`aria-current`、`aria-live`）| **自动化 E2E**（真浏览器验收是人工跑的脚本，没进 CI）|
| **拖拽 / 粘贴上传**、**i18n 插槽（zh/en ＋ `messages` 深度覆盖）** | 语言包只做 zh/en（其它语言靠 `messages` 覆盖整表）|
| 暗/亮主题（`light-dark`）＋ CSS 变量覆盖、**零外部 CDN、内联 SVG 图标** | 跨源下载的 `download` 属性无效（只会新开标签页，规范行为） |
| 双产物 ＋ 类型声明 ＋ 零外链 | |
