/**
 * 供应链版本门禁 —— 把「已知受影响的最低版本」写成可执行断言。
 *
 * 为什么需要它：
 *   CVE 的修复落点分散在三处（本机工具链 / Dockerfile 的构建镜像 / 面板的 devDeps），
 *   而这三处**都不会因为代码改动而变红**：依赖被回退、镜像 tag 改回浮动的 `1.27`、
 *   go.mod 的 toolchain 行被删掉 —— `pnpm test` 与 `go test` 照样全绿。
 *   于是「修过」会在某次无关提交里悄悄失效，下一次审计又发现同一条。
 *
 * 口径：
 *   · 纯本地文件解析；默认另跑一次 `go env GOVERSION` 探针，Node-only CI 可传
 *     `--skip-live-go` 把实际 Go 版本检查留给 Go 阶段。**不联网**。
 *     不查 vuln DB 是故意的：数据库一更新就随机变红，人会开始习惯 --no-verify。
 *   · 每个下限都挂一条 advisory id —— 改数字先改依据，别凭感觉。
 *   · 只断言「不低于安全版本」，不钉死具体版本（升级永远被鼓励）。
 *
 * 与 govulncheck 的分工：
 *   这里管「已知下限不许回退」（确定、每次推送跑）；
 *   `govulncheck` 管「当前依赖树有没有新公布的漏洞」（要网络，发版前手动跑，
 *   命令见 AGENTS.md 的命令表）。
 */
import { spawnSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { repoRoot } from './gate.mjs'

const ROOT = repoRoot()
const skipLiveGo = process.argv.includes('--skip-live-go')

/** 安全下限表：每行 = 一处落点 ＋ 一条已公告的 advisory。 */
const FLOORS = {
  go: {
    min: '1.27.4',
    advisory: 'GO-2026-6859',
    note: 'net/http 在 MaxBytesReader 超限时置 Connection: close，与 handler 写头存在竞态，可致 panic；<1.26.11 与 1.27.0–1.27.3 受影响。本仓三个写操作 handler 都用 MaxBytesReader',
  },
  vitest: {
    min: '4.1.12',
    advisory: 'GHSA-82fw-gwwq-j7x9 / GHSA-qxg6-89mg-rqv8',
    note: '@vitest/mocker 的 redirect mock 路径穿越、手动 mock 注册可注入代码',
  },
  'happy-dom': {
    min: '21.0.4',
    advisory: 'GHSA-834v-8h66-3h79 / GHSA-c8p4-j97h-3vg8',
    note: 'import alias 未消毒可执行宿主代码；解析不可信 HTML 时 iframe/link stylesheet 走 SSRF',
  },
  tinypool: {
    min: '2.1.2',
    advisory: 'GHSA-5gmw-xhrv-c9v3 / GHSA-85c8-ppgw-ccpr',
    note: 'worker 选项原型污染 → RCE（vitest 的传递依赖；vitest 5 起已不再依赖它）',
  },
}

function read(rel) {
  return readFileSync(join(ROOT, rel), 'utf8')
}

/** `1.2.3` → [1,2,3]；拿不到三段数字返回 null（`latest` / `*` 之类无法断言）。
 *  ⚠️ 预发布版（`1.27.4-rc.1`）返回 null：修复通常只在正式版，rc 未必含补丁，
 *  当成已修复是安全门禁漏报（ocr 全仓扫描 H2）。lockfile 的 `4.1.12(@types/node@…)`
 *  后缀以 `(` 开头，不受影响。 */
function triple(version) {
  const m = /^v?(\d+)\.(\d+)\.(\d+)(.*)$/.exec(String(version ?? '').trim())
  if (!m || m[4].startsWith('-')) return null
  return [Number(m[1]), Number(m[2]), Number(m[3])]
}



function atLeast(actual, floor) {
  const a = triple(actual)
  const b = triple(floor)
  if (!a || !b) return false
  for (let i = 0; i < 3; i++) {
    if (a[i] !== b[i]) return a[i] > b[i]
  }
  return true
}

/** semver 范围里能断言的下限（`^5.1.1` / `~21.0.4` / `=1.27.4`）；`latest` / `*` 返回 null。 */
function floorOfRange(range) {
  const m = /^[\^~=v\s]*(\d+\.\d+\.\d+)/.exec(String(range ?? '').trim())
  return m ? m[1] : null
}

const failures = []
const lines = []

function ok(label, actual, floor) {
  lines.push(`   ✓ ${label}  ${actual} ≥ ${floor.min}（${floor.advisory}）`)
}

function bad(label, actual, why) {
  failures.push(`${label}：${why}`)
  lines.push(`   ✗ ${label}  ${actual ?? '（未找到）'}`)
}

function check(label, actual, floor, hint) {
  if (actual == null) {
    bad(label, null, `没找到，要求 ≥ ${floor.min}（${floor.advisory}）；${hint}`)
    return
  }
  if (!atLeast(actual, floor.min)) {
    bad(label, actual, `低于安全下限 ${floor.min}（${floor.advisory}）—— ${floor.note}；${hint}`)
    return
  }
  ok(label, actual, floor)
}

// ── 1. Go 工具链：go.mod 的 toolchain 行 ─────────────────────────────────────
const gomod = read('server/go.mod')
const lang = /^go\s+(\S+)$/m.exec(gomod)
const toolchain = /^toolchain\s+go(\S+)$/m.exec(gomod)

check(
  'Go 工具链（server/go.mod 的 toolchain 行）',
  toolchain?.[1] ?? null,
  FLOORS.go,
  '补 `toolchain go1.27.4`（`go mod edit -toolchain=go1.27.4`）；本机低于它时 GOTOOLCHAIN=auto 会自动取',
)

// ── 2. 构建镜像：Dockerfile 的 golang tag 必须是具体 patch ───────────────────
const dockerfile = read('server/Dockerfile')
const from = /^FROM\s+golang:([^\s]+)(?:\s+AS\s+\w+)?$/m.exec(dockerfile)
const imageTag = from?.[1] ?? null

if (imageTag == null) {
  bad('构建镜像（server/Dockerfile）', null, '没找到 `FROM golang:<tag>` 形式的构建阶段；构建要可复现，不能依赖隐式基础镜像')
} else if (!/^\d+\.\d+\.\d+/.test(imageTag)) {
  // 浮动 tag（`1.27` / `latest`）会在下次重建时悄悄换工具链 ⇒ 构建不可复现，
  // 且可能把刚修掉的 CVE 又带回来。
  bad(
    `构建镜像（golang:${imageTag}）`,
    imageTag,
    `tag 缺 patch 段（浮动 tag 会在下次重建时漂移）；改成 golang:${FLOORS.go.min}-alpine 这类具体 patch`,
  )
} else {
  // golang tag 约定是 <版本>[-<发行变体>]（如 1.27.4-alpine3.22）：变体不是 semver
  // 预发布，比较前剥掉；但 rc/beta 这类真预发布要拒（ocr 全仓扫描 H2 + 签核 nit）。
  const [ver, variant] = imageTag.split('-')
  if (variant && /^(rc|beta|alpha|pre|preview|dev|snapshot|nightly|canary)([.\d]|$)/i.test(variant)) {
    bad(`构建镜像（golang:${imageTag}）`, imageTag, '预发布 tag 不算已修复（修复通常只在正式版）；改成具体正式 patch')
  } else {
    check(`构建镜像（golang:${imageTag}）`, ver, FLOORS.go, '把 Dockerfile 的 golang tag 改成具体 patch 版本')
  }
}

// ── 3. 本机实际生效的工具链（GOTOOLCHAIN=auto 时会按 go.mod 自动切） ────────
if (skipLiveGo) {
  lines.push('   · 跳过本机 Go 探针（--skip-live-go；由 Go CI 阶段执行）')
} else {
  const probe = spawnSync('go -C server env GOVERSION', { encoding: 'utf8', shell: true, cwd: ROOT })
  if (probe.status !== 0) {
    bad(
      '本机 Go 工具链（go env GOVERSION）',
      null,
      `跑不通 —— 装 Go ≥ ${FLOORS.go.min} 并把 toolchain 行对齐（stdout/stderr: ${String(probe.stderr || probe.stdout).trim().split('\n')[0]}）`,
    )
  } else {
    const goversion = /go(\d+\.\d+\.\d+)/.exec(String(probe.stdout))
    check(
      '本机 Go 工具链（go env GOVERSION）',
      goversion?.[1] ?? null,
      FLOORS.go,
      '升级本机 Go，或让 GOTOOLCHAIN=auto 按 go.mod 取',
    )
  }
}

// ── 4. 面板 devDeps：声明下限 ───────────────────────────────────────────────
const pkg = JSON.parse(read('web/package.json'))
for (const name of ['vitest', 'happy-dom']) {
  const range = pkg.devDependencies?.[name]
  check(
    `面板依赖声明（web/package.json ${name}）`,
    floorOfRange(range),
    FLOORS[name],
    `把 ${name} 的版本范围抬到 ≥ ${FLOORS[name].min}（别写 latest / * 这类无法断言下限的范围）`,
  )
}

// ── 5. 面板 lockfile：实际解析出的版本 ─────────────────────────────────────
const lock = read('web/pnpm-lock.yaml')

/**
 * importers 段里某个直接依赖实际解析到的版本（`version: 5.1.1(peer@…)` 只取数字段）。
 *
 * ⚠️ 行尾必须写成 `\r?\n`：仓库里存 LF，但 `core.autocrlf=true` 的机器上工作副本是 CRLF ——
 *    写成裸 `\n` 会在 CRLF 工作副本上「找不到版本」，看起来像依赖缺失（本机踩过）。
 */
function lockVersion(name) {
  const escaped = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const m = new RegExp(
    `\\r?\\n {6}${escaped}:\\r?\\n {8}specifier: [^\\n]+\\r?\\n {8}version: ([^\\n(\\s]+)`,
  ).exec(lock)
  return m?.[1] ?? null
}

for (const name of ['vitest', 'happy-dom']) {
  check(
    `面板锁文件实际版本（pnpm-lock ${name}）`,
    lockVersion(name),
    FLOORS[name],
    '跑 `pnpm -C web install --lockfile-only` 重算 lockfile（别只改 package.json）',
  )
}

// tinypool 是传递依赖：不在树里最好（vitest 5 起已不带），在就必须 ≥ 下限。
const tinypool = [...lock.matchAll(/tinypool[@:]\s*v?(\d+\.\d+\.\d+)/g)].map((m) => m[1])
if (tinypool.length === 0) {
  lines.push('   ✓ tinypool 不在依赖树里（vitest 5 起改用自带 worker 池）')
} else {
  for (const version of [...new Set(tinypool)]) {
    check(`传递依赖（pnpm-lock tinypool@${version}）`, version, FLOORS.tinypool, '把依赖它的工具升到不带受影响 tinypool 的版本')
  }
}

// ── 自证（进 failures ⇒ 真置退出码；console.assert 不置退出码，锁不住）─────────
if (triple('1.27.4-rc.1') !== null) failures.push('自证失败：triple() 必须拒绝预发布版')
if (triple('4.1.12(@types/node@24)') === null) failures.push('自证失败：lockfile 括号后缀仍要能解析')

// ── 收尾 ───────────────────────────────────────────────────────────────────
console.log(lines.join('\n'))
if (lang?.[1]) console.log(`   · server/go.mod 的 go 指令：${lang[1]}（语言版本，与工具链补丁版本是两件事）`)

if (failures.length > 0) {
  console.error('\n✗ 供应链门禁失败：')
  for (const failure of failures) console.error(`   · ${failure}`)
  console.error('\n  修完再跑；确认是无关问题时才 `git push --no-verify`（绕过要自己说明理由）。')
  process.exit(1)
}

console.log(`\n✓ 供应链版本下限全部满足（Go ${FLOORS.go.min} ＋ 面板 devDeps）`)
