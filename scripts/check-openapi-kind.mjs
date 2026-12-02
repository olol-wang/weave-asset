/**
 * OpenAPI `kind` 多值 schema 回归守卫。
 *
 * 旧的单值 enum 会让标准生成器把合法值 `video,audio` 判成非法。
 * 服务端行为不变，schema 必须是逗号分隔整串的 pattern。
 */
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const path = resolve(root, 'spec/openapi.yaml')
const text = readFileSync(path, 'utf8')
const pattern = "pattern: '^(image|video|audio|document|other)(,(image|video|audio|document|other))*$'"
const lines = text.split(/\r?\n/)
const blocks = []
for (let i = 0; i < lines.length; i++) {
  if (!/^\s*- name: kind\s*$/.test(lines[i])) continue
  const indent = lines[i].match(/^\s*/)[0].length
  const block = [lines[i]]
  for (let j = i + 1; j < lines.length; j++) {
    const nextIndent = lines[j].match(/^\s*/)[0].length
    if (/^\s*- name:/.test(lines[j]) && nextIndent === indent) break
    block.push(lines[j])
  }
  blocks.push(block.join('\n'))
}

if (blocks.length !== 2) {
  console.error(`✗ 期望 OpenAPI 有 2 个 kind 查询参数，实际 ${blocks.length} 个`)
  process.exit(1)
}

const occurrences = blocks.filter((block) => block.includes(pattern)).length
if (occurrences !== blocks.length) {
  console.error(`✗ /assets 与 /folders 的 kind schema 必须各有 1 条多值 pattern；实际 ${occurrences} 条`)
  process.exit(1)
}

const oldEnum = /enum:\s*\[image,\s*video,\s*audio,\s*document,\s*other\]/
for (const [index, block] of blocks.entries()) {
  if (oldEnum.test(block)) {
    console.error(`✗ OpenAPI 第 ${index + 1} 个查询参数 kind 仍是单值 enum；逗号多值会再次被生成器误判`)
    process.exit(1)
  }
}

if (blocks.some((block) => !block.includes('example: video,audio'))) {
  console.error('✗ kind 参数或 video,audio 示例数量不符，无法确认两处 schema 都覆盖')
  process.exit(1)
}

console.log('OpenAPI kind 多值 schema 通过：/assets 与 /folders 均为逗号分隔 pattern')
