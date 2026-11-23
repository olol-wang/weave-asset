#!/usr/bin/env node
// 把项目级 .env 注入到某个命令的环境里，**不落进系统/用户环境变量**。
//
// 用法：
//   node scripts/run-with-env.mjs -- go -C server run ./cmd/weave-asset doctor
//   node scripts/run-with-env.mjs deploy/.env.test -- go -C server test ./storage/oss/ -run TestIntegration -v
//
// 约定：
//   · 默认读仓库根的 `.env`（`.gitignore` 已覆盖）；
//   · 第一个参数不含 `--` 时当作 env 文件路径，其余参数是命令；
//   · 文件里的键**覆盖**当前进程的同名变量（你想让文件说了算），
//     但只覆盖文件里出现的键 —— 别的变量原样继承；
//   · 只打印「载入了哪些键名」，**绝不打印值**（值里可能有 AK / SK）。
import { readFileSync, existsSync } from 'node:fs'
import { spawn } from 'node:child_process'
import { resolve, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..')

const argv = process.argv.slice(2)
const sep = argv.indexOf('--')
if (sep < 0 || sep === argv.length - 1) {
  console.error('用法: node scripts/run-with-env.mjs [envfile] -- <command...>')
  process.exit(2)
}
const envPath = resolve(repoRoot, sep === 0 ? '.env' : argv[0])
const command = argv.slice(sep + 1)

if (!existsSync(envPath)) {
  console.error(`找不到 env 文件: ${envPath}`)
  console.error('提示: cp deploy/.env.example .env  然后按需填')
  process.exit(2)
}

/** 解析最简单的 KEY=VALUE（不支持插值 / 多行 / 数组）。 */
function parse(raw) {
  const out = new Map()
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim()
    if (trimmed === '' || trimmed.startsWith('#')) continue
    const body = trimmed.startsWith('export ') ? trimmed.slice(7).trim() : trimmed
    const eq = body.indexOf('=')
    if (eq <= 0) continue
    const key = body.slice(0, eq).trim()
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) continue
    let value = body.slice(eq + 1).trim()
    // 去掉成对引号（值里有空格或 # 时必须引起来）。
    if (value.length >= 2) {
      const first = value[0]
      const last = value[value.length - 1]
      if ((first === '"' || first === "'") && last === first) value = value.slice(1, -1)
    }
    out.set(key, value)
  }
  return out
}

const vars = parse(readFileSync(envPath, 'utf8'))
const env = { ...process.env }
for (const [k, v] of vars) env[k] = v

// 只报键名，不报值。
const names = [...vars.keys()]
const hasSecret = names.some((n) => /(SECRET|KEY|TOKEN|PASSWORD)/i.test(n))
console.log(
  `载入 ${names.length} 个变量（来自 ${envPath.replace(repoRoot, '.')}${hasSecret ? '，含密钥，值不打印' : ''}）`
)

const child = spawn(command[0], command.slice(1), { stdio: 'inherit', env, shell: false })
child.on('error', (err) => {
  console.error(`启动失败: ${command[0]}: ${err.message}`)
  process.exit(1)
})
child.on('exit', (code, signal) => {
  if (signal) {
    console.error(`子进程被信号终止: ${signal}`)
    process.exit(1)
  }
  process.exit(code ?? 0)
})
