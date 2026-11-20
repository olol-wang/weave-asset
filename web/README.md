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
| `kind` | `'' \| 'image' \| 'document' \| 'other'` | `''` | 按类型筛选；空 = 不限 |
| `prefix` | `string` | `''` | 目录前缀过滤（如 `2026/11`） |
| `limit` | `number` | `24` | 每页条数（契约上限 200） |
| `allow-upload` | `boolean` | `false` | 是否显示「上传」入口（**宿主给了写权限才开**） |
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
| `pick` | `PickedAsset`（`url` / `width?` / `height?` / `alt?` / `id?`） | 选中一张 |
| `error` | `{ code, message }` | 契约错误（`code` 见 `spec/errors.md` §2） |

两个事件都**冒泡且能穿过 shadow 边界**（`composed: true`）⇒ 宿主在 `document` 上也能接。

## 界面能力（v1）

- 列表（缩略图优先用 **320 档派生图**）、类型筛选、**关键词搜索**（防抖 300ms）、**目录前缀**、游标分页（加载更多）
- **大图预览**：卡片右下角 `⤢` 打开；预览里「选用」才真正选中（避免误插一张图）
- **上传**（`allow-upload` 时）：`POST /assets` multipart；失败按 `code` 给提示（`too_large` 用 `detail.max_bytes` 说清上限）
- **键盘**：`Tab` 在面板内移动（单元格是真 `<button>`）、`Enter`/`Space` 选中、`Esc` 关弹层并把焦点**归还**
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
pnpm test        # 31 条：契约（假后端）＋ 产物（真 IIFE）＋ Vue 宿主（真 createApp）
pnpm typecheck   # 0 错误
pnpm build       # ESM + IIFE + d.ts
```

`examples/no-vue/index.html` 是「脱离框架也能用」的验收页（用 IIFE 产物，无任何构建工具）。
⚠️ 它要在**有后端**的环境里打开才看得到素材；没有后端时面板会显示契约错误（那也是正确行为）。

## 产物与体积

| 产物 | 大小 | gzip |
| --- | --- | --- |
| `dist/index.js`（ESM，含 lit） | 42.9 kB | **14.2 kB** |
| `dist/index.iife.js`（`<script>` 直接用） | 31.6 kB | **11.3 kB** |

🔒 **零外部 CDN**（N9）：产物里没有任何 `http(s)://` 外链；图标是字符/内联样式，不引字体。

## 发布前检查清单（**尚未发布**）

1. `pnpm typecheck`（0 错误）＋ `pnpm test`（全绿）＋ `pnpm build`
2. `npm pack --dry-run` 检查内容：只应有 `dist/`（`files: ["dist"]`）
3. 包名 `@juzee/weave-asset-picker`，版本跟 spec 走（当前 **0.3.0**）
4. ⚠️ **发布凭据**：npm 的 OIDC（trusted publishing）只支持 GitHub/GitLab/CircleCI ⇒ 本仓在 Gitee
   ⇒ 只能「网页建带 `bypass 2fa` 的 GAT」或把仓镜像到 GitHub
5. ⚠️ `<script>` 分发要**自托管**产物（走 unpkg/jsdelivr 会违反 N9）

## 覆盖边界（诚实登记）

| 已做 | 未做 |
| --- | --- |
| 列表 / 类型 / 关键词 / 前缀 / 游标分页 / 缩略图 / 大图预览 / 上传 / 模态选择 | 多选、拖拽粘贴上传 |
| 按 `code` 判断错误（401 与 403 文案不同） | 面板自身 i18n 插槽（v1 只出中文，文案集中在 `ERROR_COPY`） |
| `Tab`/`Enter`/`Esc` ＋ ARIA（`role="list"`、`aria-live`） | 方向键网格导航、完整焦点陷阱 |
| 暗色跟随系统 ＋ CSS 变量覆盖 | 真实浏览器 E2E（现在只有 happy-dom ＋ 产物级 ＋ 真 Vue 挂载）|
| 双产物 ＋ 类型声明 ＋ 零外链 | 编辑/删除资产（那是**管理**能力，选择器不做）|
