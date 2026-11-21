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
| `kind` | `'' \| AssetKind \| "video,audio"` | `''` | 按类型筛选。**非空 ⇒ 锁定**：不渲染切类 tab（宿主指定类型就是「这个入口只能选这类」；否则用户点「全部」就能把 mp4 填进 `<img>`）。面板内部的切类 tab 只改**用户自己的筛选**，不会写回这个属性 ⇒ 不传 `kind` 的入口（如“插入链接”）永远是五个 tab，选中项高亮。**支持多值**（逗号分隔、「或」关系）—— 编辑器的「插入视频/音频」是一个入口，传 `video,audio` |
| `theme` | `'auto' \| 'light' \| 'dark'` | `'auto'` | 主题。⚠️ 宿主应传**自己实际生效**的那个值（编辑器把 auto 解析成 light/dark 之后别再传 auto，否则两边可能一个跟系统、一个跟宿主） |
| `prefix` | `string` | `''` | 目录前缀过滤（如 `2026/11`） |
| `limit` | `number` | `24` | 每页条数（契约上限 200） |
| `allow-upload` | `boolean` | `false` | 是否显示「上传」入口，并接管**拖拽 / 粘贴**上传（**宿主给了写权限才开**） |
| `multiple` | `boolean` | `false` | 多选：点卡片**切换**选中，点「选用」派 `pick-many`。⚠️ 模态 `pickAsset()` 仍是单选 |
| `locale` | `'zh' \| 'en'` | `'zh'` | 内置语言包 |
| `messages` | `PickerMessagesOverrides` | — | 文案**部分覆盖**（`tabs` / `errors` 是按键深合并，不用写全） |
| `getToken` | `() => string \| Promise<string>` | — | 取令牌的回调。**面板不存令牌**，每次请求前现取 |
| `fetchImpl` | `typeof fetch` | 全局 `fetch` | 传输实现。测试注入假后端走这里（这也是 A4 的证明手段） |

## 方法

| 方法 | 返回 | 说明 |
| --- | --- | --- |
| `pickAsset()` | `Promise<PickedAsset \| null>` | **模态**打开并等用户选一张；选中 ⇒ `PickedAsset`，**取消 / Esc ⇒ `null`** |
| `reload()` | `Promise<void>` | 重新拉第一页 |
| `ready`（getter） | `Promise<void>` | 等当前这一轮加载结束（⚠️ 只等 `updateComplete` 会拿到空列表） |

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

## 界面能力（v1）

- 列表（缩略图优先用 **320 档派生图**）、类型筛选、**关键词搜索**（防抖 300ms）、**目录前缀**、游标分页（加载更多）
- **大图预览**：卡片右下角 `⤢` 打开；预览里「选用」才真正选中（避免误插一张图）
- **上传**（`allow-upload` 时）：`POST /assets` multipart（可多选文件，**串行**上传）；
  **拖拽文件到面板** 或 **粘贴带文件的剪贴板** 也会上传；失败按 `code` 给提示
  （`too_large` 用 `detail.max_bytes` 说清上限）
- **多选**（`multiple` 时）：点卡片切换选中，底部出现「已选 N 张 / 清除 / 选用」，
  点选用派 `pick-many`；扫码窗格用 `aria-selected`，单选用 `aria-current`（语义不混用）
- **键盘**：`Tab` 进出面板；**方向键**在网格里移动（上下按实际列数）、`Home`/`End` 到首末；
  `Enter`/`Space` 选中；`Esc` 关弹层并把焦点**归还**（roving tabindex：只有当前格是 0，其余 -1）
- **i18n**：`locale` 切内置包（zh / en），`messages` 做部分覆盖；**错误文案也走同一张表**
  （`too_large` 的上限提示同样是模板）
- **暗色**：跟随 `prefers-color-scheme` 给默认值，宿主可用 CSS 变量覆盖

## 主题

shadow DOM 的样式进不来 ⇒ 用 CSS 变量（暗色由媒体查询提供默认值，变量优先级更高）：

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
pnpm test        # 67 条：契约（假后端 63）＋ 产物（真 IIFE 1）＋ Vue 宿主（真 createApp 2）＋ 联调（1，默认跳过）
                 # 另有 1 条打真 Go 服务的联调，未设环境变量时**跳过**（不假装通过）
pnpm typecheck   # 0 错误
pnpm build       # ESM + IIFE + d.ts
```

`examples/no-vue/index.html` 是「脱离框架也能用」的验收页（用 IIFE 产物，无任何构建工具）。
⚠️ 它要在**有后端**的环境里打开才看得到素材；没有后端时面板会显示契约错误（那也是正确行为）。

## 产物与体积

| 产物 | 大小 | gzip |
| --- | --- | --- |
| `dist/index.js`（ESM，含 lit） | 55.2 kB | **18.2 kB** |
| `dist/index.iife.js`（`<script>` 直接用） | 38.7 kB | **13.4 kB** |

（两个 `.map` 也会一起发布 ≈ 220 kB —— 出问题能定位到源码；不想发就加 `"sourcemap": false`。）

🔒 **零外部 CDN**（N9）：产物里没有任何 `http(s)://` 外链；图标是字符/内联样式，不引字体。

## 发布记录

**已发布**：`@juzee/weave-asset-picker@0.4.0`（2026-11-21，`latest`，MIT；新增五类资产、多值 kind、theme 属性）。上一版 0.3.0 仍是可用的历史版本。

**0.4.2（待批准）**：修 0.4.1 引入的真机缺陷 —— 用户点一下切类 tab，`kind` 就被写非空 ⇒ 「锁定」判据成立 ⇒ 整排 tab 消失（「插入链接」入口只能显示成“筛选条件没了、只剩某一类素材”）。现在把**宿主意图**（`kind` 属性）与**用户筛选**（内部 `filter`）拆开；同时模态每次打开都从「全部」开始，不残留上一轮的筛选。

⚠️ 0.4.1 已在 registry 上被 stage 但**未批准**，内容带上述缺陷 ⇒ 不要批准它，直接发 0.4.2。

发布前检查：

1. `pnpm typecheck`（0 错误）＋ `pnpm test`（66 passed ｜ 1 skipped；带上联调环境变量则 67）＋ `pnpm build`
2. `npm pack --dry-run` 检查内容：`dist/` ＋ `README.md` ＋ `package.json`（`files: ["dist"]`，
   `LICENSE` 若存在会自动带上 —— 它不受 `files` 白名单限制）
3. 包名 `@juzee/weave-asset-picker`，面板版本（当前 **0.4.2**；spec 仍是 **0.4.0** —— 0.4.1/0.4.2 都只改实现，契约没变）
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
| 列表 / 类型 / 关键词 / 前缀 / 游标分页 / 缩略图 / 大图预览 / 上传 / 模态选择 / **多选（`pick-many`）** | **完整焦点陷阱**（模态内 `Tab` 不会绕回，只保证 `Esc` 归还焦点）|
| 按 `code` 判断错误（401 与 403 文案不同） | 编辑 / 删除资产（那是**管理**能力，选择器不做）|
| **`Tab` ＋ 方向键网格导航（含 `Home`/`End`、roving tabindex）** ＋ ARIA（`role="list"`、`aria-selected`/`aria-current`、`aria-live`）| **自动化 E2E**（真浏览器验收是人工跑的脚本，没进 CI）|
| **拖拽 / 粘贴上传**、**i18n 插槽（zh/en ＋ `messages` 深度覆盖）** | 语言包只做 zh/en（其它语言靠 `messages` 覆盖整表）|
| 暗色跟随系统 ＋ CSS 变量覆盖 | |
| 双产物 ＋ 类型声明 ＋ 零外链 | |
