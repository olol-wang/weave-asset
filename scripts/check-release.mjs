/**
 * 发版 / 改 spec 时的**全量**门禁。
 *
 * 与 pre-push 的区别只有一组：再加上契约向量（53 用例）与反向控制（36 变异）。
 * 两者都是「每个用例一套干净环境」＋「关掉一条规则看它自己的探针会不会红」，
 * 分钟级 ⇒ 不进每次推送（见 scripts/pre-push.mjs 的说明）。
 *
 * 什么时候跑：
 *   · 改 `spec/`（规则 / 向量 / 样本）之后；
 *   · 动 `media.Rules` 里的任何开关之后；
 *   · 发布面板或服务之前。
 */
import { requireTool, runSteps } from './gate.mjs'
import { CONTRACT_STEPS, GO_STEPS, PANEL_STEPS } from './steps.mjs'

requireTool('pnpm --version', '`pnpm`', '装好 pnpm 再跑。')
requireTool('go version', '`go`', '装好 Go 工具链再跑。')

runSteps(
  [...PANEL_STEPS, ...GO_STEPS, ...CONTRACT_STEPS],
  '全量门禁通过（面板三条 ＋ Go 三条 ＋ 契约 53 ／ 变异 36）',
)
