# `@juzee/weave-asset-picker` —— 选择器面板

框架无关的素材选择器：宿主写一个标签就能用，**不需要任何框架运行时**。

它**只依赖 HTTP 契约**（[`../../spec/openapi.yaml`](../../spec/openapi.yaml)）——
不依赖 weave-editor、不依赖 Go 实现的内部结构、不持有凭据。

## 用法

### 纯 HTML（无框架、无构建）

```html
<weave-asset-picker base-url="/api/v1" limit="12"></weave-asset-picker>
<script src=".../index.iife.js"></script>
<script>
  WeaveAssetPicker.defineAssetPicker()

  const picker = document.querySelector('weave-asset-picker')
  // ⚠️ 令牌由宿主注入 —— 面板自己**不存**凭据（N3）
  picker.getToken = () => myTokenProvider()
  picker.addEventListener('pick', (event) => {
    console.log(event.detail.url) // 相对路径（R12），拼前缀是宿主的事
  })
</script>
```

### ESM

```ts
import { defineAssetPicker, TAG_NAME } from '@juzee/weave-asset-picker'

defineAssetPicker()

const picker = document.createElement(TAG_NAME) as WeaveAssetPickerElement
picker.baseUrl = '/api/v1'
picker.getToken = () => myTokenProvider()
picker.addEventListener('pick', (event) => {
  const { url, width, height, alt } = (event as CustomEvent<PickedAsset>).detail
  // ...原样转给 weave-editor 的 pickAsset 即可（形状刻意一致）
})
document.body.append(picker)
```

### Vue 宿主

自定义元素在 Vue 3 里直接写标签即可（Vue 会把非 prop 的属性透传成特性／属性）：

```vue
<template>
  <weave-asset-picker ref="picker" base-url="/api/v1" />
</template>
<script setup lang="ts">
import { onMounted, useTemplateRef } from 'vue'
import { defineAssetPicker } from '@juzee/weave-asset-picker'

defineAssetPicker()
const picker = useTemplateRef('picker')
onMounted(() => {
  picker.value.getToken = () => myTokenProvider()
  picker.value.addEventListener('pick', (e) => onPicked(e.detail))
})
</script>
```

⚠️ Vue 会尝试把 `pick` 当组件事件，但自定义元素派发的是**原生 CustomEvent** ⇒
用 `addEventListener` 接最稳（这也是「面板不依赖任何框架」的必然结果）。

## 属性

| 属性 / 属性名 | 类型 | 默认 | 说明 |
| --- | --- | --- | --- |
| `base-url` | `string` | `/api/v1` | API 基址。⚠️ 面板**不猜**部署域名 —— 拓扑 A（前端直连）与 B（宿主代理）形状相同，只是基址不同 |
| `kind` | `'' \| 'image' \| 'document' \| 'other'` | `''` | 按类型筛选；空 = 不限 |
| `limit` | `number` | `24` | 每页条数（契约上限 200） |
| `getToken` | `() => string \| Promise<string>` | — | 取令牌的回调。**面板不存令牌**，每次请求前现取 |
| `fetchImpl` | `typeof fetch` | 全局 `fetch` | 传输实现。测试注入假后端走这里（这也是 A4 的证明手段） |

## 事件

| 事件 | `detail` | 说明 |
| --- | --- | --- |
| `pick` | `PickedAsset`（`url` / `width?` / `height?` / `alt?` / `id?`） | 选中一张。⚠️ 形状与 weave-editor 的 `pickAsset` **刻意一致** ⇒ 宿主可以原样转交 |
| `error` | `{ code, message }` | 契约错误（`code` 见 `spec/errors.md` §2） |

两个事件都**冒泡且能穿过 shadow 边界**（`composed: true`）⇒ 宿主在 `document` 上也能接。

## 主题

shadow DOM 的样式进不来 ⇒ 用 CSS 变量：

```css
weave-asset-picker {
  --wa-accent: #7c3aed;
  --wa-accent-weak: #f5f3ff;
  --wa-bg: #fff;
  --wa-fg: #1f2328;
  --wa-muted: #6b7280;
  --wa-border: #e5e7eb;
}
```

## 开发

```bash
pnpm install
pnpm test        # 契约测试（全程只打假后端 ⇒ 这就是 A4 的机器可读版本）
pnpm typecheck
pnpm build       # 出 ESM + IIFE + d.ts
```

`examples/no-vue/index.html` 是「脱离框架也能用」的验收页（用 IIFE 产物，无任何构建工具）。
⚠️ 它要在**有后端**的环境里打开才看得到素材；没有后端时面板会显示契约错误（那也是正确行为）。

## 当前覆盖边界（诚实登记）

| 已做 | 未做 |
| --- | --- |
| 列表 / 类型筛选 / 游标分页（加载更多）/ 缩略图 / 选中回传 | 上传、关键词搜索、目录前缀筛选、多选、预览大图 |
| 按 `code` 判断错误（含 401 与 403 不混用文案） | 面板自身的 i18n 插槽（现在只有中文文案） |
| 令牌现取（不落面板） | 键盘导航 / 焦点陷阱 / `role="grid"` 完整无障碍 |
| 双产物 ＋ 类型声明 | 真浏览器 E2E（现在只有 happy-dom 单测）|
