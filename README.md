# weave-asset

**资产库（素材库）的通用库** —— 一份**语言无关的契约** ＋ 一个**框架无关的选择器面板** ＋ 一个 Go 参考实现（可独立跑成服务）。

> **v0.10.0 变更（对象存储：三家驱动可切换）**：服务端新增阿里 OSS 与华为 OBS 驱动
> （都用厂商官方 SDK），媒体字节改走 **302** 让浏览器直接从桶或 CDN 取，服务只回一次跳转。
> 契约侧只做了一件小事：**R10 收窄为本地盘口径**，并新增五条部署期检查
> （`dc-storage-config` 配置、`dc-storage-roundtrip` 往返探针、`dc-bucket-acl` 桶 ACL、
> `dc-bucket-referer` 防盗链，＋ `dc-bucket-audit` 自检兜底）；API、错误码、URL 形态与 55 条向量一条没改。
> ⚠️ 两个 SDK 都没有 `go.mod` ⇒ 发版前必须单独跑 `govulncheck ./...`。
>
> **版本状态**：当前 `v0.10.1`，npm `latest` 为 `0.10.0`（0.10.1 未发布）。
>
> **仓库状态**：GitHub `olol-wang/weave-asset` 为公开主仓，Gitee `juzee_admin/weave-asset` 为国内镜像；`main` 与 `v*` tag 由 GitHub Actions 自动同步。
>
> **当前状态**：`spec/` **v0.10.1**（契约向量 55 用例全绿 ＋ 37 变异反向控制）· Go 参考实现 `server/` 已跑通并**在阿里云 ECS 真机部署**（⚠️ 那台上仍是旧二进制，0.5.0 / 0.6.x 与库迁移都还没上线）· 选择器面板 `web/` 当前代码为 **0.10.1（未发布）**，npm `latest` 是 `@juzee/weave-asset-picker@0.10.0` · weave-editor **联调已跑通**（`/asset-picker` 演示页：图片入口只列图片、媒体入口只列视频/音频，主题跟随编辑器）· cms-kny 接入未开始。

## 为什么是「库」而不是「某个项目的功能」

素材库要被**多个项目**引用（CMS、门户、内部工具……），而这些项目的后端语言未必相同。
⇒ 所以边界不在代码层，在**协议层**：

| 交付物 | 位置 | 语言 | 依赖 |
| --- | --- | --- | --- |
| **契约包** | `spec/` | 无（纯文本） | —— 它就是真相源 |
| **选择器面板** | `web/` | TypeScript（lit 3 自定义元素） | 只依赖 HTTP API ⇒ **与后端语言无关** |
| **参考实现 / 独立服务** | `server/` | Go | 实现 `spec/` ＋ `openapi.yaml` |

其它语言（.NET / Java / Node…）来了，是**照 spec 写一份**，不是等 Go 那边支持。
⇒ 长期看，**`spec/` 才是通用资产，Go 实现只是第一个参考实现**。

## 消费方怎么用

| 你是… | 怎么用 |
| --- | --- |
| Go 项目 | `go get github.com/olol-wang/weave-asset/server` |
| Vue 项目 | `npm i @juzee/weave-asset-picker`（面板与内核、与后端都解耦） |
| 其它语言 | 读 `spec/openapi.yaml` 实现，**并用 `spec/testdata/cases.json` 自证一致** |

公开主仓是 `https://github.com/olol-wang/weave-asset`，Gitee 镜像为 `https://gitee.com/juzee_admin/weave-asset`，镜像由 `.github/workflows/sync-gitee.yml` 自动同步。npm 包名与 Go module path 写在 `spec/README.md` 顶部的状态块里。

自动同步需要在 GitHub 仓库配置 Actions Secret `GITEE_TOKEN`，令牌必须对 Gitee 镜像仓库有写权限。默认账号和仓库为 `juzee_admin` / `juzee_admin/weave-asset`；如需覆盖，可设置 Repository variables `GITEE_USERNAME` / `GITEE_REPOSITORY`。

## 与 weave-editor 的关系

- **面板不依赖内核**（它只说 HTTP）⇒ 任何后端语言都能用。
- 内核侧只需**一个注入点**：`AssetPickerHandler` / `pickAsset` prop（该改动在 weave-editor 仓，不在本仓）。
- 面板对宿主只暴露一个形状：`pick(): Promise<Asset | null>`。

## 与 cms-kny 的关系

- **规格来源**：本仓 `spec/` 的规则是从 `cms-kny` 已上线的媒体库实现里**原样搬出来的**（不是新设计）。
- **第一个消费方**：cms-kny 保留存量媒体不动，新接入走本库。
- ⚠️ 「与 cms-kny **字节级一致**」**已被证伪、不再是验收口径**（cms-kny 对 JPEG/PNG/GIF 是重编码，本库按 R7 保字节）。
  现在的口径是**差异逐条登记**在 `spec/provenance.md`，且 cms-kny 现有测试继续全绿。

## 目录

```
weave-asset/
├─ .github/workflows/        GitHub Actions 远程门禁与 Gitee 镜像同步
├─ docs/
│  └─ requirements.md        ← 需求分析（why / what / 验收 / 决策 / 未决项）
├─ spec/                     ← 契约（真相源 · how）
│  ├─ README.md              整体说明 / 版本策略 / 未决项
│  ├─ rules.md               校验与存储口径（R1–R17）
│  ├─ errors.md              错误码表
│  ├─ derivatives.md         派生图规格
│  ├─ auth.md                鉴权与权限
│  ├─ openapi.yaml           OpenAPI 3.1
│  └─ testdata/
│     ├─ cases.json          契约测试向量（带 covers / decider）
│     ├─ *.png|jpg|webp|mp4|mp3|pdf|…  样本文件
│     └─ tools/              样本生成器 + 验证器（Go）
├─ web/                      选择器面板（lit 3 自定义元素）→ npm 包 @juzee/weave-asset-picker
├─ server/                   Go 参考实现 / 可独立跑成服务
└─ AGENTS.md
```

## 路线

**S0** `spec/` 契约包 ✅（v0.10.1）· **S1** Go 实现 ✅（55/55 ＋ 37 变异全证伪；已上 ECS 真机·旧二进制）·
**S2** 选择器面板 ✅（npm 0.5.0 ＋ 真浏览器验收）· **S3** weave-editor 加 `pickAsset` prop ✅（另一个仓）·
**S4** cms-kny 接入 **⬜ 唯一未完成项**。

S5–S24 每一轮做了什么、拿什么证据验收，见 `docs/requirements.md` §10 的账本 —— 那里是唯一权威列表，这里不再抄一份。

## 样本从哪来

`spec/testdata/` 里的样本是**生成**的，不是手搓的：

```bash
cd spec/testdata/tools
go run ./gen   ../          # 生成样本（可复现：重跑哈希不变）
go run ./verify ../        # 验样本本身具备期望性质（逐条断言，全部通过才退出 0）
```

⚠️ `verify` 不是装饰 —— 它保证「造出来的文件确实能区分各条规则」
（例如 polyglot 样本**必须**有 PNG 魔数、**必须**解不开，否则它就测不到二次解码那条规则）。

## License

MIT —— 见 [LICENSE](./LICENSE)。
