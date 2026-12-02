#!/usr/bin/env bash
set -euo pipefail

GITEE_REPOSITORY="${GITEE_REPOSITORY:-juzee_admin/weave-asset}"
GITEE_REF_TYPE="${GITEE_REF_TYPE:-branch}"
GITEE_REF_NAME="${GITEE_REF_NAME:-main}"
GITEE_DRY_RUN="${GITEE_DRY_RUN:-0}"

case "$GITEE_REF_TYPE" in
  branch)
    if [[ "$GITEE_REF_NAME" != "main" ]]; then
      echo "只有 main 分支会同步到 Gitee，实际为：$GITEE_REF_NAME" >&2
      exit 1
    fi
    source_ref="HEAD"
    target_ref="refs/heads/main"
    ;;
  tag)
    if [[ "$GITEE_REF_NAME" != v* ]]; then
      echo "只有 v* tag 会同步到 Gitee，实际为：$GITEE_REF_NAME" >&2
      exit 1
    fi
    source_ref="refs/tags/$GITEE_REF_NAME"
    target_ref="$source_ref"
    ;;
  *)
    echo "不支持的 GITEE_REF_TYPE：$GITEE_REF_TYPE" >&2
    exit 1
    ;;
esac

if [[ "$GITEE_DRY_RUN" == "1" ]]; then
  echo "Gitee dry-run：git push --force https://gitee.com/$GITEE_REPOSITORY.git $source_ref:$target_ref"
  if [[ "$GITEE_REF_TYPE" == "branch" ]]; then
    echo "Gitee dry-run：git push --force https://gitee.com/$GITEE_REPOSITORY.git refs/tags/v*:refs/tags/v*（存在时）"
  fi
  exit 0
fi

if [[ -z "${GITEE_USERNAME:-}" ]]; then
  echo "缺少 GitHub Actions 变量 GITEE_USERNAME，默认值 juzee_admin 未生效。" >&2
  exit 1
fi
if [[ -z "${GITEE_TOKEN:-}" ]]; then
  echo "缺少 GitHub Actions Secret GITEE_TOKEN：请配置有 Gitee 仓库写权限的私人令牌。" >&2
  exit 1
fi

GITEE_USERNAME="${GITEE_USERNAME//[[:space:]]/}"
GITEE_TOKEN="${GITEE_TOKEN//[[:space:]]/}"
if [[ -z "$GITEE_USERNAME" || -z "$GITEE_TOKEN" ]]; then
  echo "GITEE_USERNAME 或 GITEE_TOKEN 为空；请检查 GitHub 配置。" >&2
  exit 1
fi

remote="https://gitee.com/${GITEE_REPOSITORY}.git"

# 不同 Gitee 账号形态对 PAT 的 Basic Auth 用户名支持不同；只做一次无写入探测。
export GIT_CONFIG_COUNT=1
export GIT_CONFIG_KEY_0="http.https://gitee.com/.extraheader"
export GIT_TERMINAL_PROMPT=0

authenticated=0
for auth_user in "$GITEE_USERNAME" oauth2; do
  auth="$(printf '%s:%s' "$auth_user" "$GITEE_TOKEN" | base64 | tr -d '\n')"
  export GIT_CONFIG_VALUE_0="AUTHORIZATION: basic ${auth}"
  if git ls-remote --refs "$remote" "$target_ref" >/dev/null 2>&1; then
    authenticated=1
    break
  fi
done

if [[ "$authenticated" != "1" ]]; then
  echo "Gitee 认证失败：GITEE_TOKEN 无效、无仓库写权限，或账号不匹配。" >&2
  exit 1
fi

# Gitee 是单向镜像；强制推送用于覆盖镜像侧的分叉和手工修改。
git push --force "$remote" "$source_ref:$target_ref"
if [[ "$GITEE_REF_TYPE" == "branch" ]] && git tag --list 'v*' | grep -q .; then
  git push --force "$remote" 'refs/tags/v*:refs/tags/v*'
fi

local_sha="$(git rev-parse "$source_ref")"
remote_sha="$(git ls-remote --refs "$remote" "$target_ref" | cut -f1)"
if [[ "$remote_sha" != "$local_sha" ]]; then
  echo "Gitee 镜像校验失败：$target_ref 本地 $local_sha，远端 ${remote_sha:-<missing>}。" >&2
  exit 1
fi

echo "Gitee 镜像已同步：$target_ref $local_sha"
