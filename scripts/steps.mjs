/**
 * 门禁的步骤定义 —— pre-push（快）与 release（全）共用同一份。
 *
 * ⚠️ 为什么把「快」与「全」分开：
 *   - 每次推送跑「快」：面板三条 ＋ Go 的 build/vet/test。约 8–10 秒。
 *   - 发版 / 改 spec 跑「全」：再加契约向量（53）与反向控制（36 变异）。
 *     变异要跑 36 遍全量用例，分钟级 —— 放进入每次推送只会让人开始用 --no-verify。
 *
 * ⚠️ 两侧都**不静默跳过**：缺工具就报错退出。跳过等于「看起来跑过了」。
 */

/** 面板（web/）的三条。 */
export const PANEL_STEPS = [
  ['面板 · 类型检查（tsc --noEmit）', 'pnpm -C web typecheck'],
  ['面板 · 测试（vitest run）', 'pnpm -C web test'],
  ['面板 · 构建（ESM + IIFE + d.ts）', 'pnpm -C web build'],
]

/**
 * Go 侧的三条。
 *
 * ⚠️ 这三个以前**不在门禁里**：pre-push 只跑面板，Go 全靠人记得 ⇒
 *    契约/实现被改坏时，推送依然「绿」。现在 build/vet/test 进每次推送；
 *    契约向量与变异留给 release（见 RELEASE_ONLY_STEPS）。
 */
export const GO_STEPS = [
  ['Go · 构建（go build ./...）', 'go -C server build ./...'],
  ['Go · 静态检查（go vet ./...）', 'go -C server vet ./...'],
  ['Go · 测试（go test ./...）', 'go -C server test ./...'],
]

/**
 * 只有 release 才跑的：契约自证。
 *
 * ⚠️ 契约向量是**每个用例一套干净环境**（空库 ＋ 空存储），变异要跑 36 遍 ⇒
 *    它们是「改 spec / 发版 / 动规则开关」时的动作，不是每次推送。
 */
export const CONTRACT_STEPS = [
  ['契约 · 向量（53 用例）', 'go -C server run ./cmd/contract'],
  ['契约 · 反向控制（36 变异）', 'go -C server run ./cmd/contract -mutations'],
]
