/**
 * 门禁的公共执行器（pre-push 与 check-release 共用）。
 *
 * ⚠️ Windows 上必须过 shell：本机 `pnpm` 是 `pnpm.CMD`，而 Node 20+ 拒绝无 shell 直接
 * spawn `.cmd`（`EINVAL`）；写成无扩展名的 `pnpm` 又会 `ENOENT`（CreateProcess 不做 PATHEXT 展开）。
 *
 * ⚠️ 但**不要**写成 `spawnSync('pnpm', [...args], { shell: true })` —— Node 24 会为此报
 * `DEP0190`（「args 与 shell 同用时未转义、只做拼接」）。这里把整条命令作为**单个字符串**
 * 交给 shell，且全部是 `steps.mjs` 里写死的字面量、不拼接任何外部输入 ⇒
 * 既没有注入面，也没有该告警。
 */
import { spawnSync } from 'node:child_process'

/** 仓库根（钩子可能从任意子目录被调起）。首次解析后缓存 —— 每次步骤都 spawn 一次 git 是白费。 */
let root
export function repoRoot() {
  if (root) return root
  const out = spawnSync('git', ['rev-parse', '--show-toplevel'], { encoding: 'utf8' })
  if (out.status !== 0) {
    console.error('✗ 取不到仓库根目录，门禁中止')
    process.exit(1)
  }
  root = out.stdout.trim()
  return root
}

function run(commandLine) {
  return spawnSync(commandLine, { stdio: 'inherit', cwd: repoRoot(), shell: true })
}

/**
 * 前置检查：某个工具必须在 PATH 上。**不静默跳过** —— 跳过等于「看起来跑过了」。
 *
 * @param {string} command  探针命令（如 `pnpm --version`）
 * @param {string} tool     展示名
 * @param {string} hint     缺失时的安装提示
 */
export function requireTool(command, tool, hint) {
  const probe = spawnSync(command, { encoding: 'utf8', shell: true })
  if (probe.status !== 0 || !String(probe.stdout).trim()) {
    console.error(`✗ 门禁找不到可用的 ${tool}；本仓门禁需要它。`)
    console.error(`  ${hint}`)
    console.error('  或 `git push --no-verify` 绕过（绕过要自己说明理由）。')
    process.exit(1)
  }
}

/**
 * 门禁的前置检查：pnpm 与 Go 都要在 PATH 上。两个入口共用这一份，加工具只改这里。
 */
export function preflight() {
  requireTool('pnpm --version', '`pnpm`', '装好 pnpm（面板的依赖与构建都靠它）。')
  requireTool('go version', '`go`', '装好 Go 工具链（server/ 的 build/vet/test 靠它）。')
}

/**
 * 顺序跑一组步骤，第一个失败就退出。
 *
 * @param {Array<[string, string]>} steps  [标签, 命令]
 * @param {string} title  成功时的收尾说明
 */
export function runSteps(steps, title) {
  for (const [label, commandLine] of steps) {
    console.log(`\n▶ ${label}`)
    const result = run(commandLine)
    if (result.status !== 0) {
      console.error('')
      console.error(`✗ 门禁失败：${label}`)
      console.error('  修完再跑；确认是无关问题时可 `git push --no-verify` 绕过（绕过要自己说明理由）。')
      process.exit(1)
    }
  }
  console.log(`\n✓ ${title}`)
}
