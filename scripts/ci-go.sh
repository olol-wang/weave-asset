#!/usr/bin/env bash
set -euo pipefail

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$ROOT"

export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
go version
go -C server env GOVERSION

if [[ "${WA_CI:-0}" == "1" ]]; then
  # 干净 checkout 下生成结果必须与原样本逐字节一致；Windows/autocrlf 回归会在这里变红。
  go -C spec/testdata/tools run ./gen ../
  git diff --exit-code -- spec/testdata \
    ':(exclude)spec/testdata/cases.json' \
    ':(exclude)spec/testdata/README.md' \
    ':(exclude)spec/testdata/tools'
else
  echo '本地模式：跳过 gen 重生成；远程 CI 用 WA_CI=1 执行逐字节复现检查'
fi
go -C spec/testdata/tools run ./verify ../

go -C server build ./...
go -C server vet ./...
go -C server test ./...
go -C server run ./cmd/contract
go -C server run ./cmd/contract -mutations

doctor_dir="$(mktemp -d)"
trap 'rm -rf "$doctor_dir"' EXIT
WEAVE_ASSET_STORAGE=local \
WEAVE_ASSET_SECRET=ci-secret-0123456789-abcdefghij \
WEAVE_ASSET_MEDIA_ROOT="$doctor_dir/media" \
WEAVE_ASSET_DB="$doctor_dir/assets.db" \
  go -C server run ./cmd/weave-asset doctor

echo 'CI Go 侧通过：样本 / verify / build / vet / test / 契约 / 变异 / doctor'
