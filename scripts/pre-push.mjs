/**
 * pre-push 门禁：推之前跑**面板的三条自检**。
 *
 * 为什么逻辑在这里而不是在钩子里（照兄弟仓 weave-editor 的 ADR-0115）：
 * - 钩子文件必须是 LF 且被 `sh` 解释；CRLF 会让 `sh` 报 `bad interpreter: /bin/sh^M`，
 *   钩子**静默失效**（推送时什么都没跑，而看起来一切正常）。
 * - 逻辑写成 `.mjs` ⇒ 能直接 `node scripts/pre-push.mjs` 手动跑、能单独验，
 *   不用为了改一行去动一个「必须保持特定行尾」的文件。
 *
 * 跑什么：`pnpm -C web` 的 `typecheck` / `test` / `build`。
 * ⚠️ 不含 Go 侧 —— 契约向量（24 用例）与反向控制（19 变异）太重，属于发版前/改 spec 时的动作，
 *    不该放在每次推送的路径上。见 `AGENTS.md` 的命令表。
 *
 * 绕过：`git push --no-verify`（例如推一个纯文档提交、或已经手动跑过）。
 */
import { spawnSync } from 'node:child_process'

/**
 * ⚠️ Windows 上必须过 shell：本机 `pnpm` 是 `pnpm.CMD`，而 Node 20+ 拒绝无 shell 直接
 * spawn `.cmd`（`EINVAL`）；写成无扩展名的 `pnpm` 又会 `ENOENT`（CreateProcess 不做 PATHEXT 展开）。
 *
 * ⚠️ 但**不要**写成 `spawnSync('pnpm', [...args], { shell: true })` —— Node 24 会为此报
 * `DEP0190`（「args 与 shell 同用时未转义、只做拼接」）。这里把整条命令作为**单个字符串**
 * 交给 shell，且全部是写死的字面量、不拼接任何外部输入 ⇒ 既没有注入面，也没有该告警。
 */
const STEPS = [
  ['面板 · 类型检查（tsc --noEmit）', 'pnpm -C web typecheck'],
  ['面板 · 测试（vitest run）', 'pnpm -C web test'],
  ['面板 · 构建（ESM + IIFE + d.ts）', 'pnpm -C web build'],
]

function run(commandLine) {
  return spawnSync(commandLine, { stdio: 'inherit', cwd: repoRoot(), shell: true })
}

/** 仓库根（钩子可能从任意子目录被调起）。 */
function repoRoot() {
  const out = spawnSync('git', ['rev-parse', '--show-toplevel'], { encoding: 'utf8' })
  if (out.status !== 0) {
    console.error('✗ 取不到仓库根目录，pre-push 中止')
    process.exit(1)
  }
  return out.stdout.trim()
}

function fail(step) {
  console.error('')
  console.error(`✗ pre-push 门禁失败：${step}`)
  console.error('  修完再推；确认是无关问题时可 `git push --no-verify` 绕过（绕过要自己说明理由）。')
  process.exit(1)
}

// 前置：pnpm 必须在 PATH 上。**不静默跳过** —— 跳过等于「看起来跑过了」。
const probe = spawnSync('pnpm --version', { encoding: 'utf8', shell: true })
if (probe.status !== 0 || !String(probe.stdout).trim()) {
  console.error('✗ pre-push 找不到可用的 `pnpm`；本仓推送门禁需要它。')
  console.error('  装好 pnpm 再推，或 `git push --no-verify` 绕过。')
  process.exit(1)
}

for (const [label, commandLine] of STEPS) {
  console.log(`\n▶ ${label}`)
  const result = run(commandLine)
  if (result.status !== 0) fail(label)
}

console.log('\n✓ pre-push 门禁通过（面板 typecheck / test / build）')
