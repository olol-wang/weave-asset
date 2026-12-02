# AGENTS.md

面向 AI 编码代理的仓库说明。

## 定位

**weave-asset** —— 资产库（素材库）的**通用库**：一份语言无关的契约（`spec/`，v0.10.1）＋ 一个框架无关的选择器面板（`web/`，lit 3 自定义元素）＋ 一个 Go 参考实现（`server/`，已上 ECS 真机）。

⚠️ **版本状态：当前 v0.10.1，npm latest 0.10.0（0.10.1 未发布）。** 面板与服务**都已实现**；当前产品缺口是「cms-kny 未接入」（面板↔编辑器的联调已在 weave-editor 的 `/asset-picker` 演示页跑通，含视频/音频与主题跟随；见 `docs/requirements.md` §10 / §12）。

## 仓库与镜像

- **公开主仓**：`https://github.com/olol-wang/weave-asset`，Issues / PR / Releases / GitHub Actions 以这里为准。
- **国内镜像**：`https://gitee.com/juzee_admin/weave-asset`，只做同步镜像，不承接新的 issue / PR。
- Go module path 是 `github.com/olol-wang/weave-asset/server`；改 module path 属发布接口变更，先按 spec 版本策略处理。
- Gitee 由 `.github/workflows/sync-gitee.yml` 在 `main` 与 `v*` tag 推送后自动同步；日常只推 GitHub，不再手工双推。
- 自动同步要求仓库 Secret `GITEE_TOKEN`；可选 Repository variables `GITEE_USERNAME` / `GITEE_REPOSITORY` 覆盖默认账号与仓库。失败后可在 Actions 的 `Sync Gitee Mirror` 中手动重跑。

## 先读什么

| 你要做的事 | 先读 |
| --- | --- |
| **新接手、不知道这库要解决什么问题** | `docs/requirements.md`（需求分析：目标 / 范围 / 验收 / 决策 / 未决项） |
| 写任何语言的实现 | `spec/rules.md`（校验与存储口径，R1–R17） |
| 写 HTTP 层 | `spec/openapi.yaml` ＋ `spec/errors.md` |
| 自己写一个面板（别的语言 / 框架） | `spec/openapi.yaml` ＋ `spec/errors.md`（面板只依赖这两份） |
| 改本仓面板 / 发版 | `web/README.md`（属性·方法·事件、界面能力、产物体积、发布记录与发布前检查） |
| 改派生图行为 | `spec/derivatives.md` |
| 接鉴权 / 部署 | `spec/auth.md` |
| 知道整体怎么用、版本怎么管 | `spec/README.md` |

## 铁律

1. **spec 是真相源** —— 实现与 spec 冲突时，**先改 spec（升版本）＋ 补契约测试向量**，不要改实现去迁就。
2. **契约测试向量必须跑** —— `spec/testdata/cases.json`；**每个用例在干净环境（空库 + 空存储）里独立跑**。
3. **反向控制** —— 每条规则至少有一条以它为 `decider` 的用例；关掉该规则后**它自己的探针必须变红**。
   没有用例变红 ⇒ 这条规则**从未被证伪** ⇒ 探针失效，必须补。别的用例连带变红属**结构性耦合**
   （例：R4 白名单是所有接受路径的必经关卡），不是探针失效 —— 判定口径见 `spec/rules.md` 末节。
4. **不得私自加规则** —— 新规则 = 改 spec ＋ 加向量。
5. **不得私自改档位 / 派生图命名** —— 它们已写进已发布内容，改动属 major 变更（`spec/README.md` §5）。

## 命令

| 命令 | 说明 |
| --- | --- |
| `cd spec/testdata/tools && go run ./gen ../` | 生成契约测试样本（可复现：重跑哈希不变） |
| `cd spec/testdata/tools && go run ./verify ../` | 验样本本身具备期望性质（逐条断言；任何一条不成立即以非零码退出） |
| `go -C server build ./...` / `vet ./...` / `test ./...` | Go 实现自检 |
| `go -C server run ./cmd/contract` | 跑契约向量（55 用例；`-mutations` 跑 37 变异反向控制） |
| `go -C server run ./cmd/weave-asset doctor` | 部署期自检：本地盘三条 R10 ＋ 配置的驱动（往返探针、桶 ACL / 防盗链）；Windows 上 `dc-file-mode` 显式 SKIP |
| `node scripts/run-with-env.mjs [envfile] -- <cmd>` | 把项目级 `.env`（默认仓库根 `.env`）注入一条命令，**只打印键名、不打印值**；生产用 compose 自动读 `deploy/.env`，本机跑 doctor / 真桶测试用它 |
| `pnpm -C web typecheck` / `build` / `test` | 面板自检（先构建再测试；`test` 期望 203 passed ｜ 1 skipped） |
| `WA_INTEGRATION_BASE=… WA_INTEGRATION_SECRET=… pnpm -C web test -- test/integration.spec.ts` | 面板 ↔ 真 Go 服务的联调（不设变量则**跳过**，不假装通过） |
| `node scripts/check-version-sync.mjs` | 校验 `version.json`、GitHub/Gitee 仓库路径、Go module path、spec/OpenAPI、npm package 与根文档状态 |
| `node scripts/check-openapi-kind.mjs` | 守住 `/assets` 与 `/folders` 的 `kind` 必须使用逗号多值 `pattern`，不得退回单值 `enum` |
| `git config core.hooksPath .githooks` | **启用推送门禁**（每个 clone 做一次；`core.hooksPath` 是本地配置、不入库） |
| `node scripts/pre-push.mjs` | 手动跑**推送门禁**：静态 3 条（版本同步 / OpenAPI schema / 供应链）＋ 面板 3 条（typecheck / build / test）＋ Go 3 条（build / vet / test）；`git push --no-verify` 可绕过 |
| `node scripts/check-release.mjs` | 手动跑**全量门禁**：再加契约向量 55 ＋ 反向控制 37（分钟级）。**改 spec / 动规则开关 / 发版前**必跑 |
| `node scripts/check-supply-chain.mjs` | 单独跑**供应链版本下限**（Go 工具链 ／ Dockerfile 的 golang patch ／ 面板 devDeps；纯本地解析、毫秒级）。CVE 修复落在这类「代码测试照不到」的地方 ⇒ 它进了 pre-push |
| `bash scripts/ci-node.sh` | GitHub Actions 的 Node 侧：版本/仓库路径/OpenAPI/供应链检查、build、test、package dry-run；`WA_CI=1` 时额外执行 frozen install |
| `bash scripts/ci-go.sh` | GitHub Actions 的 Go 侧：verify、build/vet/test、契约/变异、`doctor`；`WA_CI=1` 时额外执行样本重生成零差异 |
| `go -C server run golang.org/x/vuln/cmd/govulncheck@latest ./...` | **已知漏洞扫描**（要联网查 vuln DB ⇒ 不进自动门禁，否则数据库一更新就随机变红）；**发版前手动跑** |
| `docker run --rm -v "${PWD}:/repo:ro" -w /repo/server -e CGO_ENABLED=1 -e GOPROXY=https://goproxy.cn,direct -v wa-race-mod:/go/pkg/mod golang:1.27.4 go test -race ./...` | **数据竞争检查**（`-race` 需要 CGO，本机无 gcc ⇒ 用容器）。⚠️ 必须挂**整个仓库**，`httpapi` 的测试要读 `../../spec/testdata`；不进 pre-push（首次拉镜像 ＋ 编译，分钟级） |

⚠️ 改样本 ⇒ 必须重跑 `gen` ＋ `verify`，并确认样本文件没有 diff；改了 `cases.json` ⇒ 要同步 `spec/rules.md` 的对照表（**文档与向量不许脱节**）。

## 提交规范

- 中文 conventional commits：`feat: …` / `fix: …` / `docs: …` / `refactor: …` / `chore: …` / `test: …`。
- **改 spec ⇒ 版本号按 `spec/README.md` §5 的语义化规则处理**（patch / minor / major 各有明确含义）。
- 行尾跟仓库一致（CRLF），提交信息用 `git commit -F <文件>`（避免 PowerShell 的 BOM 问题）。

## 边界

- **服务端不知道宿主有哪些用户**（`spec/auth.md` §1）—— 角色语义由宿主在签发令牌时收口。
- **引用检查不属于服务**（`spec/auth.md` §6）—— 宿主在调用 DELETE 之前自己查。
- **面板不依赖 weave-editor** —— 两者之间只有宿主那一层胶水。

## Agent skills

### Issue tracker

Issues 以本地 markdown 文件存放在 `.scratch/<feature-slug>/`（不入库、不跨机同步）。见 `docs/agents/issue-tracker.md`。

### Triage labels

沿用五个 canonical triage roles 的同名标签：`needs-triage` / `needs-info` / `ready-for-agent` / `ready-for-human` / `wontfix`，记录在 issue 文件的 `Status:` 行。见 `docs/agents/triage-labels.md`。

### Domain docs

single-context —— 全 repo 一份根目录 `GLOSSARY.md` ＋ `docs/adr/`。见 `docs/agents/domain.md`。
