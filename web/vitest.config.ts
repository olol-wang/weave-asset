import { defineConfig } from 'vitest/config'

export default defineConfig({
  test: {
    // ⚠️ 用 happy-dom 跑「逻辑层」断言（custom elements / shadow DOM 它都支持）。
    //    真浏览器的验收（A3 两种宿主）在 examples/ 里用真实页面跑 —— 见 README。
    environment: 'happy-dom',
    include: ['test/**/*.spec.ts'],
  },
})
