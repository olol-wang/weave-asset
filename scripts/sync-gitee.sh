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

# 公开仓库的读操作会匿名成功，因此先用 Open API 验证 PAT 本身。
if ! api_status="$(
  curl --silent --show-error \
    --connect-timeout 10 \
    --max-time 20 \
    --output /dev/null \
    --write-out '%{http_code}' \
    --user-agent 'weave-asset-github-actions' \
    --header "Authorization: token ${GITEE_TOKEN}" \
    https://gitee.com/api/v5/user
)"; then
  echo "Gitee 令牌预检请求失败；请检查 GitHub Runner 到 gitee.com 的网络。" >&2
  exit 1
fi
if [[ "$api_status" != "200" ]]; then
  echo "Gitee 令牌预检失败：HTTP $api_status。GITEE_TOKEN 无效或已失效。" >&2
  exit 1
fi

# 不同 Gitee 账号形态对 PAT 的 Basic Auth 用户名支持不同，写入时逐一尝试。
export GIT_CONFIG_COUNT=1
export GIT_CONFIG_KEY_0="http.https://gitee.com/.extraheader"
export GIT_TERMINAL_PROMPT=0

auth_users=("$GITEE_USERNAME")
if [[ "$GITEE_USERNAME" != "oauth2" ]]; then
  auth_users+=(oauth2)
fi

authenticated_user=""
for auth_user in "${auth_users[@]}"; do
  auth="$(printf '%s:%s' "$auth_user" "$GITEE_TOKEN" | base64 | tr -d '\n')"
  export GIT_CONFIG_VALUE_0="AUTHORIZATION: basic ${auth}"
  if git push --force "$remote" "$source_ref:$target_ref"; then
    authenticated_user="$auth_user"
    break
  fi
done

if [[ -z "$authenticated_user" ]]; then
  echo "Gitee 写入失败：令牌有效，但账号没有 ${GITEE_REPOSITORY} 的推送权限。" >&2
  exit 1
fi

# Gitee 是单向镜像；强制推送用于覆盖镜像侧的分叉和手工修改。
if [[ "$GITEE_REF_TYPE" == "branch" ]] && git tag --list 'v*' | grep -q .; then
  auth="$(printf '%s:%s' "$authenticated_user" "$GITEE_TOKEN" | base64 | tr -d '\n')"
  export GIT_CONFIG_VALUE_0="AUTHORIZATION: basic ${auth}"
  git push --force "$remote" 'refs/tags/v*:refs/tags/v*'
fi

local_sha="$(git rev-parse "$source_ref")"
remote_sha="$(git ls-remote --refs "$remote" "$target_ref" | cut -f1)"
if [[ "$remote_sha" != "$local_sha" ]]; then
  echo "Gitee 镜像校验失败：$target_ref 本地 $local_sha，远端 ${remote_sha:-<missing>}。" >&2
  exit 1
fi

echo "Gitee 镜像已同步：$target_ref $local_sha"
