#!/usr/bin/env bash
set -euo pipefail

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$ROOT"

node scripts/check-version-sync.mjs
node scripts/check-openapi-kind.mjs
node scripts/check-supply-chain.mjs --skip-live-go

if [[ "${WA_CI:-0}" == "1" ]]; then
  if ! command -v pnpm >/dev/null 2>&1; then
    corepack enable
    corepack prepare pnpm@11.25.0 --activate
  fi
  pnpm --version
  pnpm -C web install --frozen-lockfile
else
  echo '本地模式：复用现有 node_modules；远程 CI 用 WA_CI=1 强制 frozen install'
fi

pnpm -C web typecheck
pnpm -C web build
pnpm -C web test

# 发布包内容与入口必须能在构建后真实入包。
(cd web && npm pack --dry-run --json >/dev/null)

echo 'CI Node 侧通过：版本 / OpenAPI / 供应链 / 面板 / npm pack'
