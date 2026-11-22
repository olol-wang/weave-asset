/**
 * 发版 / 改 spec 时的**全量**门禁。
 *
 * 与 pre-push 的区别只有一组：再加上契约向量（55 用例）与反向控制（37 变异）。
 * 两者都是「每个用例一套干净环境」＋「关掉一条规则看它自己的探针会不会红」，
 * 分钟级 ⇒ 不进每次推送（见 scripts/pre-push.mjs 的说明）。
 *
 * 什么时候跑：
 *   · 改 `spec/`（规则 / 向量 / 样本）之后；
 *   · 动 `media.Rules` 里的任何开关之后；
 *   · 发布面板或服务之前（**还要额外手动跑一次 govulncheck**，见 AGENTS.md 的命令表 ——
 *     它要联网查 vuln DB，进自动门禁会随数据库更新随机变红）。
 */
import { requireTool, runSteps } from './gate.mjs'
import { CONTRACT_STEPS, GO_STEPS, PANEL_STEPS, SUPPLY_CHAIN_STEPS } from './steps.mjs'

requireTool('pnpm --version', '`pnpm`', '装好 pnpm 再跑。')
requireTool('go version', '`go`', '装好 Go 工具链再跑。')

runSteps(
  [...SUPPLY_CHAIN_STEPS, ...PANEL_STEPS, ...GO_STEPS, ...CONTRACT_STEPS],
  '全量门禁通过（供应链一条 ＋ 面板三条 ＋ Go 三条 ＋ 契约 55 ／ 变异 37）',
)
