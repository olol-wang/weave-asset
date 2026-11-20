import { defineConfig } from 'vite'

/**
 * 双产物：ESM（`import`）＋ IIFE（`<script>` 标签直接用）。
 *
 * ⚠️ 两个产物**同一份源码**、同一套行为 —— 这不是两份实现。
 * 先例：`@googleworkspace/drive-picker-element` 的 `exports` 就是
 * `{ types, import: index.js, browser: index.iife.min.js }`。
 */
export default defineConfig(({ mode }) => {
  const iife = mode === 'iife'
  return {
    build: {
      lib: {
        entry: 'src/index.ts',
        name: 'WeaveAssetPicker',
        formats: [iife ? 'iife' : 'es'],
        fileName: () => (iife ? 'index.iife.js' : 'index.js'),
      },
      // 面板要能直接丢进任意页面 ⇒ 把 lit 打进来（宿主机不必装它）。
      rollupOptions: { external: [] },
      target: 'es2022',
      sourcemap: true,
      emptyOutDir: !iife,
    },
  }
})
