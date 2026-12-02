/**
 * 版本同步门禁。
 *
 * `version.json` 区分「当前代码版本」与「npm 最新已发布版本」：
 *   · 改 spec / 面板 / 服务时，先升当前版本；
 *   · 真正发布 npm 后，再把 npmLatest 跟到当前版本。
 *
 * 这里不解析 Markdown AST，只锁定几处当前状态行的稳定短语。历史版本的发布记录不会被误判。
 */
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(resolve(root, path), 'utf8')
const semver = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/
const checks = []

function fail(message) {
  console.error(`✗ 版本同步失败：${message}`)
  process.exit(1)
}

function expectEqual(label, actual, expected) {
  if (actual !== expected) fail(`${label} = ${JSON.stringify(actual)}，期望 ${JSON.stringify(expected)}`)
  checks.push(label)
}

function capture(label, text, pattern) {
  const match = pattern.exec(text)
  if (!match) fail(`${label} 找不到可校验的版本声明`)
  return match[1].trim()
}

function compareSemver(a, b) {
  const aa = a.split('.').map(Number)
  const bb = b.split('.').map(Number)
  for (let i = 0; i < 3; i++) {
    if (aa[i] !== bb[i]) return aa[i] - bb[i]
  }
  return a.localeCompare(b)
}

const config = JSON.parse(read('version.json'))
const current = config.version
const npmLatest = config.npmLatest
const released = current === npmLatest
const repository = config.repository ?? {}
if (!semver.test(current)) fail(`version.json version 不是合法 semver: ${current}`)
if (!semver.test(npmLatest)) fail(`version.json npmLatest 不是合法 semver: ${npmLatest}`)
if (compareSemver(npmLatest, current) > 0) fail(`npmLatest ${npmLatest} 不能高于当前版本 ${current}`)
if (!/^\d{4}-\d{2}-\d{2}$/.test(config.npmLatestPublishedAt)) {
  fail(`version.json npmLatestPublishedAt 不是 YYYY-MM-DD：${config.npmLatestPublishedAt}`)
}
for (const key of ['github', 'giteeMirror', 'goModule']) {
  if (!repository[key]) fail(`version.json repository.${key} 缺失`)
}
const githubHost = repository.github.replace(/^https?:\/\//, '').replace(/\/$/, '')
const giteeHost = repository.giteeMirror.replace(/^https?:\/\//, '').replace(/\/$/, '')

const pkg = JSON.parse(read('web/package.json'))
expectEqual('web/package.json version', pkg.version, current)
expectEqual('web/package.json packageManager', pkg.packageManager, 'pnpm@11.25.0')
expectEqual('web/package.json repository.url', pkg.repository?.url, `git+${repository.github}.git`)
expectEqual('web/package.json homepage', pkg.homepage, `${repository.github}#readme`)
expectEqual('web/package.json bugs.url', pkg.bugs?.url, `${repository.github}/issues`)

const gomod = read('server/go.mod')
expectEqual(
  'server/go.mod module',
  capture('server/go.mod module', gomod, /^module\s+(\S+)\s*$/m),
  repository.goModule,
)

const cases = JSON.parse(read('spec/testdata/cases.json'))
expectEqual('spec/testdata/cases.json spec_version', cases.spec_version, current)

const openapi = read('spec/openapi.yaml')
const openapiVersion = capture(
  'spec/openapi.yaml info.version',
  openapi,
  /^info:\s*\r?\n(?:[ \t].*\r?\n)*?[ \t]{2}version:\s*([^\s#]+)/m,
)
expectEqual('spec/openapi.yaml info.version', openapiVersion, current)

const specReadme = read('spec/README.md')
expectEqual(
  'spec/README.md 状态',
  capture('spec/README.md 状态', specReadme, /^> \*\*状态：v([0-9]+\.[0-9]+\.[0-9]+)\*\*/m),
  current,
)

const readme = read('README.md')
const currentFragments = [
  `当前 \`v${current}\``,
  `npm \`latest\` 为 \`${npmLatest}\``,
  repository.github,
  repository.giteeMirror,
  `go get ${repository.goModule}`,
]
if (!released) currentFragments.push(`${current} 未发布`)
for (const fragment of currentFragments) {
  if (!readme.includes(fragment)) fail(`README.md 缺少当前状态片段：${fragment}`)
  checks.push(`README.md 包含 ${fragment}`)
}
if (released && readme.includes(`${current} 未发布`)) fail(`README.md 已发布 ${current}，仍写「未发布」`)

const agents = read('AGENTS.md')
const agentFragments = [
  `当前 v${current}`,
  `npm latest ${npmLatest}`,
  repository.github,
  repository.giteeMirror,
  repository.goModule,
]
if (!released) agentFragments.push(`${current} 未发布`)
for (const fragment of agentFragments) {
  if (!agents.includes(fragment)) fail(`AGENTS.md 缺少当前状态片段：${fragment}`)
  checks.push(`AGENTS.md 包含 ${fragment}`)
}
if (released && agents.includes(`${current} 未发布`)) fail(`AGENTS.md 已发布 ${current}，仍写「未发布」`)

const webReadme = read('web/README.md')
const webFragments = [`@juzee/weave-asset-picker@${npmLatest}`, config.npmLatestPublishedAt, `面板版本 **${current}**`]
if (!released) webFragments.push(`**${current}（代码就绪，未发布）**`)
for (const fragment of webFragments) {
  if (!webReadme.includes(fragment)) fail(`web/README.md 缺少版本片段：${fragment}`)
  checks.push(`web/README.md 包含 ${fragment}`)
}

const requirements = read('docs/requirements.md')
const requirementStatus = `当前代码 \`${current}\`；npm \`latest\` 为 \`${npmLatest}\``
if (!requirements.includes(requirementStatus)) fail(`docs/requirements.md U1 缺少：${requirementStatus}`)
checks.push('docs/requirements.md U1 当前发布状态')
for (const fragment of [githubHost, giteeHost, repository.goModule]) {
  if (!requirements.includes(fragment)) fail(`docs/requirements.md 缺少仓库路径：${fragment}`)
  checks.push(`docs/requirements.md 包含 ${fragment}`)
}

for (const fragment of [githubHost, giteeHost, repository.goModule]) {
  if (!specReadme.includes(fragment)) fail(`spec/README.md 缺少仓库路径：${fragment}`)
  checks.push(`spec/README.md 包含 ${fragment}`)
}

console.log(`版本同步通过：当前 v${current}，npm latest ${npmLatest}`)
console.log(`  已核对 ${checks.length} 处声明`)
