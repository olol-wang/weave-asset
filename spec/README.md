# weave-asset 契约包（spec）

> **状态：草案 v0.1.0** —— 工作名 `weave-asset` 尚未最终确定（仓库路径、npm 包名、Go module path 待定）。
> 本目录是**契约的真相源**：任何语言的实现都照它写，并靠它自证一致。

## 1. 这份 spec 是什么

一套**语言无关**的「资产库（素材库）」契约，描述三件事：

1. **规则**：文件怎么校验、怎么落盘、怎么命名、派生图怎么生成（`rules.md` / `derivatives.md`）。
2. **协议**：HTTP API 的形状与错误语义（`openapi.yaml` / `errors.md`）。
3. **自证**：一组**契约测试向量**（`testdata/`），任何实现跑一遍就知道自己有没有实现对。

## 2. 怎么被消费

```
        ┌─────────────────────────────────────────┐
        │  spec/  ← 唯一真相源（纯文本，无代码）    │
        └───────────────┬─────────────────────────┘
                        │
     ┌──────────────────┼──────────────────┐
     ▼                  ▼                  ▼
 server/ (Go)     server-java/ …      server-dotnet/ …
 「参考实现」        「照 spec 实现」      「照 spec 实现」
     │                  │                  │
     └──────────► testdata/cases.json ◄────┘
                   同一份向量，各自跑
```

**消费方的三条纪律**：

1. **先读 `rules.md`，再写代码** —— 规则带编号（R1…R12），实现里若与 spec 不一致，必须是「spec 错了」，不能是「实现不一样」。
2. **必须跑 `testdata/cases.json`** —— 用例里每条都标了 `covers`（它守哪条规则）与 `decider`（**哪条规则决定了这个结果**）。⚠️ 若一条用例的 `decider` 规则被实现里删掉，用例仍通过 ⇒ **这条规则从未被证伪** ⇒ 必须为每条规则配一条只可能命中它的用例。
3. **不得私自加规则** —— 需要新规则 ⇒ 改 spec（升版本）＋ 加对应向量。

## 3. 与 cms-kny 现有实现的关系

本 spec 的规则**不是新设计**，是从 `cms-kny` 已上线的实现里**原样搬出来的规格**（`internal/http/admin_media.go` / `internal/store/queries/*/admin_media.sql`）：

| spec 规则 | cms-kny 出处 |
| --- | --- |
| R1 落盘名 ULID + `YYYY/MM` | `admin_media.go:54-56` |
| R3 类型从 mime 推导 | `admin_media.sql:15-17` |
| R5 魔数 + 二次解码 | `admin_media.go:594-660`、`743-770` |
| R6 体积上限 | `ContentEditor.vue:83-86`（20 MB） |
| R7 EXIF 剥离 | `admin_media.go:593-660` |
| R9 文件名清洗（仅展示） | `admin_media.go:914-935` |
| R10 权限 0640 / 0750 | `admin_media.go:953-956` |
| R11 关键词扫 filename + alt | `admin_media.sql:28-40` |
| 派生图 320 / 768 / 1600 | `admin_media.go:113-116` |

⇒ 抽取时**行为必须字节级一致**：cms-kny 现有的 `internal/http/admin_media_test.go`（35 KB）继续全绿，是「抽出来没改坏」的硬证据。

## 4. 三份交付物的关系

| 交付物 | 位置 | 语言 | 依赖 spec？ |
| --- | --- | --- | --- |
| **契约包** | `spec/` | 无（文本） | 就是它自己 |
| **选择器面板** | `web/` → npm `@juzee/weave-asset-picker` | TypeScript | 只依赖 HTTP API（读 `openapi.yaml`） |
| **服务端** | `server/`（go.mod 在此） | Go | 实现 `rules.md` ＋ `openapi.yaml` |

⚠️ **面板不依赖内核，也不依赖服务端实现** ⇒ 任何语言的后端都能用；面板与内核之间只有「宿主传一个回调」这一层胶水（详见 weave-editor 侧的 `AssetPickerHandler`）。

## 5. 版本策略

- **单仓单版本**：spec / 面板 / 服务共用一个版本号 ⇒ 不会出现「服务 0.2 对 spec 0.1」的错配。
- 语义化版本：
  - **patch**：措辞澄清、注释修正（不改行为）。
  - **minor**：新增**可选**端点 / 新增错误码 / 新增规则（向后兼容）。
  - **major**：删端点、改字段含义、改规则语义、**改派生图档位或命名**（⚠️ 这会打破已发布内容里已写死的图片地址）。
- 端点路径带 `/api/v1` ⇒ 破坏性变更走 v2，不在 v1 里改语义。

## 6. 本版未决项（要拍板）

| # | 未决 | 现状 | 影响 |
| --- | --- | --- | --- |
| 1 | 仓库名 / 路径 / npm 包名 / Go module path | `weave-asset` 为工作名 | 只影响发布，不影响规则 |
| 2 | 派生图生成时机 | spec 允许 `sync` / `async`，cms-kny 现为 `sync` | 2C2G 机器上 `sync` 会让上传变慢 |
| 3 | 存储选型 | 接口留 `localdisk` / `s3` 两个驱动 | 影响部署形态（自建 MinIO vs 阿里云 OSS） |
| 4 | 对象存储是否需要「不可变 key」 | R1 已定：ULID 命名 ⇒ 天然不可变 | — |
| 5 | 文档类型的深层校验 | v1 **只验魔数**（见 `rules.md` 覆盖边界） | 伪 OLE2/ZIP 会被放过 |

## 7. 目录

```
spec/
├─ README.md        ← 本文
├─ rules.md         ← 校验与存储口径（R1…R12）
├─ errors.md        ← 错误码表 + 响应形状
├─ derivatives.md   ← 派生图规格 + 覆盖边界
├─ auth.md          ← 令牌 / scope / 部署拓扑 / URL 与公开读
├─ openapi.yaml     ← OpenAPI 3.1
└─ testdata/
   ├─ cases.json    ← 契约测试向量（带 covers / decider）
   └─ *.png|jpg|svg|pdf|doc  ← 样本文件
```
