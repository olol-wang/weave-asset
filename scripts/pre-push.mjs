/**
 * pre-push 门禁：推之前跑**静态三条 ＋ 面板三条 ＋ Go 三条**（约 15–25 秒）。
 *
 * 为什么逻辑在这里而不是在钩子里（照兄弟仓 weave-editor 的 ADR-0115）：
 * - 钩子文件必须是 LF 且被 `sh` 解释；CRLF 会让 `sh` 报 `bad interpreter: /bin/sh^M`，
 *   钩子**静默失效**（推送时什么都没跑，而看起来一切正常）。
 * - 逻辑写成 `.mjs` ⇒ 能直接 `node scripts/pre-push.mjs` 手动跑、能单独验，
 *   不用为了改一行去动一个「必须保持特定行尾」的文件。
 *
 * 跑什么（v0.10.1 起）：
 *   · 静态：版本同步 / OpenAPI kind schema / Go 工具链与依赖下限
 *   · 面板：typecheck / build / test
 *   · Go：build / vet / test
 *
 * ⚠️ **不含**契约向量（55 用例）与反向控制（37 变异）：那些要跑几十遍全量用例，
 *    分钟级 ⇒ 放进入每次推送只会让人开始习惯 `--no-verify`。
 *    它们在发版/改 spec 时跑：`node scripts/check-release.mjs`。
 *
 * 绕过：`git push --no-verify`（例如推一个纯文档提交、或已经手动跑过）。
 */
import { preflight, runSteps } from './gate.mjs'
import { GO_STEPS, PANEL_STEPS, STATIC_STEPS } from './steps.mjs'

preflight()

runSteps([...STATIC_STEPS, ...PANEL_STEPS, ...GO_STEPS], 'pre-push 门禁通过（静态三条 ＋ 面板三条 ＋ Go 三条）')
