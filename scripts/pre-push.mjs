/**
 * pre-push 门禁：推之前跑**面板三条 ＋ Go 三条**（约 8–10 秒）。
 *
 * 为什么逻辑在这里而不是在钩子里（照兄弟仓 weave-editor 的 ADR-0115）：
 * - 钩子文件必须是 LF 且被 `sh` 解释；CRLF 会让 `sh` 报 `bad interpreter: /bin/sh^M`，
 *   钩子**静默失效**（推送时什么都没跑，而看起来一切正常）。
 * - 逻辑写成 `.mjs` ⇒ 能直接 `node scripts/pre-push.mjs` 手动跑、能单独验，
 *   不用为了改一行去动一个「必须保持特定行尾」的文件。
 *
 * 跑什么（v0.6.1 起）：
 *   · 面板：typecheck / test / build
 *   · Go：build / vet / test
 *
 * ⚠️ **不含**契约向量（53 用例）与反向控制（36 变异）：那些要跑几十遍全量用例，
 *    分钟级 ⇒ 放进入每次推送只会让人开始习惯 `--no-verify`。
 *    它们在发版/改 spec 时跑：`node scripts/check-release.mjs`。
 *
 * 绕过：`git push --no-verify`（例如推一个纯文档提交、或已经手动跑过）。
 */
import { requireTool, runSteps } from './gate.mjs'
import { GO_STEPS, PANEL_STEPS } from './steps.mjs'

requireTool('pnpm --version', '`pnpm`', '装好 pnpm（面板的依赖与构建都靠它）再推。')
requireTool('go version', '`go`', '装好 Go 工具链（server/ 的 build/vet/test 靠它）再推。')

runSteps([...PANEL_STEPS, ...GO_STEPS], 'pre-push 门禁通过（面板三条 ＋ Go 三条）')
