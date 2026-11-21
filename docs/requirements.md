# weave-asset 需求分析

> 这份文档回答「**为什么做、给谁用、做到什么算完、什么不做**」。
> 「**怎么做到**」在 [`spec/`](../spec/) —— 两份不重复：需求说 why/what，spec 说 how。
> ⚠️ 本文是**需求分析**，不是契约。实现细节冲突时，以 `spec/` 为准（见 §12 D2）。

## 0. 一句话

**通用资产库（素材库）** = 一份**语言无关的契约** ＋ 一个**框架无关的选择器面板** ＋ 一个 Go 参考实现（可独立跑成服务）。

## 1. 背景与动机

1. 起因：给 weave-editor（富文本内核）配一个「从素材库选图」的能力。
2. 探查发现：`cms-kny`（Go CMS）**已有一套成熟媒体库** —— 魔数校验、图片二次解码、EXIF 剥离、三档派生图、引用检查（5 处）、双数据库方言 sqlc、本地磁盘驱动。⇒ **不需要从零重写**。
3. 但用户明确**不想在 cms-kny 内部开发** —— 那是站点本体，不是通用库。
4. 且后续项目后端可能是 **.NET / Java / Node.js** ⇒ 一份 Go 代码无法直接复用。

⇒ **结论**：把 cms-kny 那套实现里的**规格**抽出来，做成独立、跨语言的库。cms-kny 降级为「第一个消费方」。

## 2. 目标与成功标准

| # | 目标 | 可验证的成功标准 |
| --- | --- | --- |
| G1 | 其他项目能**直接引用** | Go 项目 `go get` 即可用；前端 `npm i` 即可用面板 |
| G2 | 换后端语言**不用重写**面板与协议 | 面板只依赖 HTTP API；`.NET` 实现能靠同一份 spec 自证一致 |
| G3 | 规则只有**一份**口径 | `spec/testdata/cases.json` 的用例被实现跑绿；删规则 ⇒ 恰有用例变红 |
| G4 | 不绑技术栈 | 库不绑数据库 / web 框架 / 对象存储（都走接口） |
| G5 | 能被内核消费而不污染内核 | weave-editor 只多**一个 prop**（`pickAsset`），内核不引入素材库概念 |

## 3. 用户与场景

**用户**：① CMS / 门户的**编辑人员**；② **集成方开发者**。

| 场景 | 描述 | 涉及能力 |
| --- | --- | --- |
| A | 编辑正文 → 「插入图片」→ 从素材库挑一张**已有图** → 填 alt / 尺寸 / 图注 → 插入 | 列表、选中、回传 URL、插入链路 |
| B | 编辑 → 弹层里选**本地文件** → 上传 → 填 alt → 插入 | 上传、校验、派生图 |
| C | 开发者 → 装面板 → 接**自己语言的后端**（.NET / Java / Node） | 面板 + spec |
| D | 开发者 → 装 Go 服务 → 直接跑（自带 localdisk 驱动） | Go 实现 + 配置 |
| E | 管理员 → 管理素材（列表、改名、删） | 管理接口 |

## 4. 功能需求

### P0（v1 必须）

| # | 功能 | 备注 |
| --- | --- | --- |
| F1 | 上传（multipart 中转） | 校验顺序固定，见 spec/rules.md R5 |
| F2 | 列表 | 类型 / 关键词 / 文件夹 / 分页（游标或 `offset`） |
| F3 | 详情、改展示名、改 alt | ⚠️ 改名**不改 URL**（R2） |
| F4 | 删除 | 原图 + 派生图一并收掉；**引用检查由宿主先做** |
| F5 | 派生图三档（320 / 768 / 1600） | 不转码；WebP 原图 ⇒ 派生图输出 PNG |
| F6 | 校验链 | 魔数 → 二次解码 → 体积 → EXIF 剥离 |
| F7 | 鉴权 | 宿主签发 HS256 令牌；scope + 目录前缀 |
| F8 | 选择器面板 | 浏览 + 选中 + 回传 URL；**框架无关**；0.5.0 起兼管理器（属性开门，默认仍是纯选择器） |
| F12 | 素材文件夹 | **逻辑路径**（R13），不进存储路径；幂等新建 / 只删空 / 移动资产（R14） |
| F13 | 管理能力 | 侧栏分类 + 页码分页 + 文件/文件夹上传 + 改名 / 删除（必须宿主钩子）/ 移动 / 下载 |

### P1

| # | 功能 |
| --- | --- |
| F9 | 直传（presign）—— 绕开宿主带宽 |
| F10 | S3 / OSS 存储驱动 |
| F11 | 异步派生图（低配机器必需） |

### P2 —— **明确不做**（或留给以后）

病毒扫描、在线编辑图片、版本管理、多租户与配额、CDN 自动刷新、移动端 App、**文件夹改名 / 移动文件夹本身**（R14：要批量改后代路径）、**回收站（软删除）**、**复制 / 覆盖资产**、图片去重（sha256 只记录）。

## 5. 非功能需求

| # | 要求 | 理由 |
| --- | --- | --- |
| N1 | **语言无关** | 边界在协议层，不在代码层 |
| N2 | **可自证** | 契约测试向量是跨语言一致性的唯一保证 |
| N3 | **不持凭据** | 编辑器与服务都不持有用户凭据；密钥只在宿主与共享密钥之间 |
| N4 | **URL 相对化** | 资产记录不存域名 ⇒ 服务换域名 / 换 CDN 不影响已发布内容 |
| N5 | **档位不可变** | 派生图档位与命名已写进已发布内容，改动属 major |
| N6 | **低配可跑** | 目标机 2 核 2G（可用内存约 1.6 GiB）+ 3M 带宽 ⇒ 派生图默认异步、大文件直传 |
| N7 | **样本可复现** | 契约样本字节级固定（生成器产出，重跑哈希不变） |
| N8 | **单仓单版本** | spec / 面板 / 服务共版本号 ⇒ 不会「服务 0.2 对 spec 0.1」 |
| N9 | **零外部 CDN** | 资源全部本地自托管（国内审核口径） |

## 6. 系统边界（谁不管什么）

| 主体 | **不**负责 |
| --- | --- |
| 资产服务 | 不管理用户与角色（只验签）；**不提供引用检查**；不决定派生图是否可改 |
| 选择器面板 | 不依赖 weave-editor；不依赖任何后端实现（只说 HTTP） |
| weave-editor 内核 | 不知道素材库存在，只有一个注入点（`pickAsset`） |
| 库本身 | 不绑数据库、web 框架、对象存储 |
| cms-kny | 存量媒体不动（见 §12 D12） |

## 7. 架构

```
┌───────────────────────────── weave-asset 仓 ─────────────────────────────┐
│  spec/   ← 真相源：rules / errors / derivatives / auth / openapi / testdata│
│    ▲                    ▲                          ▲                     │
│    │ 实现它              │ 照它写                    │ 只依赖它              │
│  server/ (Go)      server-java/ …          web/ (面板 → npm)        │
│  = 参考实现/独立服务   = 以后照 spec 写        框架无关                  │
└──────────────────────────────────────────────────────────────────────────┘
        │ HTTP（JWT）
        ▼
   宿主应用（cms-kny / 其它）── 注入 pickAsset 回调 ──> weave-editor 内核
```

**两种部署拓扑**（API 形状完全相同，面板无感知）：
- **A 前端直连**（推荐）：浏览器带令牌直连服务 ⇒ 上传不占宿主带宽。
- **B 宿主代理**：浏览器 → 宿主 → 服务 ⇒ 便于统一审计。

**存储驱动接口**（唯一值得抽象的地方）：`put / get / delete / list / createPresignedPut` ⇒ LocalDisk 与 S3 各一份，业务代码只认接口。

## 8. 数据模型（要点）

| 字段 | 说明 |
| --- | --- |
| `id` | ULID（26 位 Crockford Base32），应用侧生成 |
| `storage_path` | `YYYY/MM/<ULID>.<ext>`，**不存域名** |
| `filename` | 展示名（清洗后），**不参与寻址** |
| `mime` | 由**判定结果**得出，不是客户端声明 |
| `kind` | 由 mime 推导：image / document / other（**不是表里的列**） |
| `byte_size` / `width` / `height` / `sha256` / `alt` | sha256 对「剥离 EXIF 后、派生前」的字节计算 |
| `folder` | 素材文件夹**逻辑路径**（R13），空串 = 根；**不参与寻址**，不进 `storage_path` |
| `state` | pending / ready / failed（`ready` **不代表**派生图已就绪） |

派生图**不入库**，只在存储里存在。

## 9. 验收标准（怎么算做完）

| # | 判据 |
| --- | --- |
| A1 | Go 实现跑绿 `spec/testdata/cases.json` **全部用例**（每用例独立干净环境） |
| A2 | **反向控制通过**：删掉任一规则 ⇒ 恰有以它为 `decider` 的用例变红 |
| A3 | 面板在 Vue 里能选图并回传 URL；且**脱离 Vue 也能用** · ✅ Vue 宿主 2 条（`vue-host.spec.ts`，假后端）＋ 脱离 Vue 走 IIFE（`iife.spec.ts` ＋ 纯 HTML 演示页）＋ 真浏览器跨源验收（多选 / 方向键 / 英文包） |
| A4 | 面板只依赖 HTTP API —— 换一个假后端也能工作 · ✅ 假后端跑 87 条 DOM 断言；另有 `integration.spec.ts` 打**真 Go 服务**（上传 → 列表 → 选中 → 按回传的相对路径取到媒体字节 200，51 passed） |
| A5 | weave-editor 带 `pickAsset` prop，内核里能选到素材库里的图 · ✅ **已完成**：内核接缝（`b039948`）＋ 面板 0.4.0（`af6d8d5`）＋ weave-editor 的 `/asset-picker` 演示页真浏览器验收 —— 图片入口只列图片、媒体入口只列视频/音频、面板主题跟随编辑器、选中后回填并插入 `<img>` / `<video>` |
| A6 | cms-kny 接入后，编辑器里能选到素材库图，且存量媒体不受影响 |
| A7 | **与 cms-kny 的差异已显式登记**（`spec/provenance.md`）**且 cms-kny 现有测试继续全绿**（v0.2.0 改写：原「字节级一致」已被证伪 —— cms-kny 对 JPEG/PNG/GIF 是重编码，weave-asset 按 R7 走保字节） |
| A8 | **R10 的三条部署期检查在 Linux 上全部通过**（落盘文件 0640 / 目录 0750、请求目录 404、上传目录不被当脚本执行）—— 由实现提供的自检命令执行（`weave-asset doctor`），**Windows 上必须显式 SKIP 而非假绿** |

## 10. 里程碑

| 阶段 | 内容 | 状态 |
| --- | --- | --- |
| S0 | `spec/` 契约包（含契约测试向量） | ✅ 已完成并推送（v0.1.0 → **v0.5.0**） |
| S1 | Go 实现（对照 spec 写，跑 testdata 自证） | ✅ **完成** · A1 **47/47 绿** ＋ A2 **32 变异全证伪**（Windows 与 Linux 一致）· R10 三条部署期检查在 **Linux 全过** · **已在阿里云 ECS 真机部署并跑通真实上传**（容器内 doctor 3/3）· spec **v0.5.0** |
| S2 | 选择器面板 | ✅ **已落地并发布**（20 张票全 resolved：`web/` 自定义元素 + lit 3，ESM ＋ IIFE ＋ `.d.ts`）· 假后端 87 条 ＋ 真后端联调 1 条 ＋ 真浏览器跨源验收 · npm **`@juzee/weave-asset-picker@0.4.0`**（`npm stage publish` → 浏览器批准；直发被 `E_STAGE_REQUIRED` 挡） |
| S3 | weave-editor 加 `AssetPickerHandler` / `pickAsset` prop（**另一个仓**） | ✅ **内核侧完成并推送**（`b039948`，门禁全绿：types 0 错误 / 563 条 DOM 断言 / locale 12+6 条 / theme / print）· 未发版 |
| S4 | cms-kny 接入（第一个消费方） | ⬜ |
| S5 | 素材管理器（**0.5.0**）：逻辑文件夹 + 页码分页 + 文件/文件夹上传 + 管理动作 | ✅ **代码完成**（47 向量 / 32 变异 / 87 面板断言全绿 ＋ 真浏览器逐项验收）· 待 npm 发布 |

## 11. 风险与已知弱点

| 风险 | 说明 | 缓解 |
| --- | --- | --- |
| **spec 零实现验证** | 规则是从 cms-kny 实现反推的，逻辑自洽但没被任何实现跑过 | S1 把它当假设去撞；撞出不一致 ⇒ 改 spec 升版本 或 改实现 |
| **跨语言漂移** | 各语言图像库能力不同（Go 编不出 WebP、Java 要拼插件） | 共享契约测试向量；派生图格式规则写死进 spec |
| **同步派生图慢** | 一次上传出 3 档图，低配机器上传变慢 | spec 允许 `sync`/`async`；N6 要求默认异步 |
| **文档只验魔数** | 伪 docx（只带 ZIP 魔数）能过 | v1 已知弱点，写进 spec 覆盖边界；收紧属 major |
| **媒体默认公开读** | 正文 `<img src>` 不带令牌 ⇒ 入库即公开可取 | 刻意取舍（auth.md §5）；要私有由部署方在 CDN 层做 |
| **双仓版本耦合** | 面板要内核有 `pickAsset` 才接得上 | 面板**本身不依赖内核**（耦合只在宿主那一层）⇒ 两者**分别发版**即可，不必同期；本仓 spec 已 0.4.0，weave-editor 已 0.4.2 |
| **2C2G 内存** | 图片处理吃内存 | 限并发 + 限输入像素 + 异步 |

## 12. 决策记录（**已定，别推翻**）

| # | 决策 | 依据 |
| --- | --- | --- |
| D1 | 独立仓 `weave-asset`，不放进 weave-editor 或 cms-kny | weave-editor 定位「只剩内核」；cms-kny 是站点本体 |
| D2 | **spec 是真相源**，实现与 spec 冲突时先改 spec + 补向量 | 跨语言要靠契约而非代码复用 |
| D3 | 派生图三档 320/768/1600、同目录同词干、**不转码**（WebP⇒PNG） | 抄 cms-kny 现状（`admin_media.go:113-116`） |
| D4 | 落盘名 = ULID + `YYYY/MM`；原名只作展示 | 抄 cms-kny 现状（`admin_media.go:54-56`） |
| D5 | URL 一律相对路径，资产记录不存域名 | 服务可换域名 / 换 CDN |
| D6 | 媒体**读取默认公开**（写需令牌） | 正文 img 不带令牌，否则历史内容全裂 |
| D7 | 服务**不管理用户**，只验签 + scope + 目录前缀 | 服务不该知道站点角色 |
| D8 | **引用检查属宿主**，服务不提供 `/references`、不接受 `force` | 引用是宿主的内容领域知识 |
| D9 | 面板**框架无关**（非纯 Vue 组件） | 否则 .NET/Java 项目全都用不了 |
| D10 | **公开仓**（`gitee.com/juzee_admin/weave-asset`） | 公开才能 `go get` 零凭据 + npm 直接装 |
| D11 | 单仓单版本（spec / 面板 / 服务） | 避免「服务 0.2 对 spec 0.1」 |
| D12 | cms-kny **不迁存量**，新旧 URL 混排 | media 表还有 `legacy_wp_id`（ETL 幂等）、5 处引用检查 |
| D13 | 契约测试向量**每条规则配一条只能命中它的探针**（带 `decider`） | 否则探针恒假，规则从未被证伪 |
| D14 | **素材文件夹是逻辑路径**，不进存储路径（`YYYY/MM` 不动） | 物理目录会让已发布 URL 全裂（major），并把「换存储驱动」与「素材怎么归类」绑死；见 ADR-0005 |
| D15 | **管理操作留在同一个面板元素**，`allow-manage` 开门；删除**必须**宿主提供 `canDelete` | 两套 UI 90% 相同；引用检查属宿主（D8）⇒ 没有钩子就不渲染删除按钮；见 ADR-0006 |
| D16 | **分页用页码（`offset`）**；游标保留给已有消费方，两者互斥 | 界面要页码；`total` 本来就在契约里；纯游标无法跳页 |
| D17 | 文件夹**支持多级路径**（≤8 段 × 64 rune），但 **v1 不做改名 / 移动文件夹本身** | 多级让「文件夹上传保结构」成立；改名要批量改后代路径，收益低 |

## 13. 未决项

> **2026-11-20 更新**：S1 相关的未决项已拍板（见「结论」列）；S2 起的未决项留给后续 effort。

| # | 未决 | 结论 | 影响 |
| --- | --- | --- | --- |
| U1 | npm 包名（`@juzee/weave-asset-picker`？）、Go module path | ✅ Go module path = `gitee.com/juzee_admin/weave-asset/server`；npm 包名待定 | 只影响发布命令 |
| U2 | 派生图默认 `sync` 还是 `async` | ✅ **`async`**（N6：2C2G 机器上传不能卡）⇒ spec 升 v0.2.0 改默认值 | 影响上传延迟与实现复杂度 |
| U3 | 存储选型：localdisk / S3 / 阿里云 OSS | ✅ 先 **localdisk**，Store / Driver 两个接口留 S3 口子 | 影响部署形态 |
| U4 | 面板形态：Web Component（自定义元素）还是 iframe + postMessage | ✅ **Web Component（lit 3）** —— 天然满足 A3/A4；⚠️ iframe 路线与 N3「面板不持凭据」冲突 | 影响非 Vue 项目的接法 |
| U5 | 直传（v2）的具体形状：`/assets/{id}/upload-url` + `complete`？ | ✅ v1 保留现契约（服务端已落盘，端点只给「可覆盖上传」的地址）；**纯直传留 v2** | 影响 v2 是否要做 |
| U6 | HS256 JWT 手写还是引库 | ✅ 引成熟库（`golang-jwt/jwt/v5`）—— ⚠️ v5 默认放过缺 `exp` 的令牌，**必须** `WithExpirationRequired()` | 安全相关 |
| U7 | 面板 UI：vanilla TS 自写 vs Vue 组件 + 框架无关出口 | ✅ **lit 3 自定义元素**（票 04）：自带 ESM 产物、体量小（IIFE 38.7 kB / gzip 13.4），且不把 Vue 运行时绑给使用方 | 决定 S2 的技术栈 |
| U8 | 是否要「文件夹树」实体（现在只有目录前缀） | ✅ **0.5.0 做逻辑文件夹**（路径字段 + `folders` 表，≤8 段）；**不做**物理目录、不做文件夹改名 | 数据模型 + minor 契约变更 |
| U9 | 「与 cms-kny 字节级一致」是否还能作为验收口径 | ✅ **不能**（已被证伪）⇒ 改为「**差异已登记**（`spec/provenance.md`）＋ cms-kny 测试继续全绿」 | 影响 A7 的表述 |

## 14. 相关文件索引

**本仓**：`spec/README.md`（spec 包总览）、`spec/rules.md`（R1–R16）、`spec/errors.md`（错误码表）、`spec/derivatives.md`（D1–D2）、`spec/auth.md`、`spec/openapi.yaml`、`spec/provenance.md`（**与 cms-kny 的逐条差异**）、`spec/testdata/cases.json`（**47 用例**）、`spec/testdata/tools/`（样本生成器 + 验证器）、`server/`（**Go 参考实现**：契约 runner ＋ HTTP 层 ＋ 存储 ＋ 派生图）。

**cms-kny**（规则来源）：`internal/http/admin_media.go`（校验 / 派生图 / 路径规则）、`internal/store/queries/{postgres,mysql}/admin_media.sql`（查询口径）、`internal/http/media.go`（公开静态）、`web/src/views/MediaLibraryView.vue`（**管理页**，不是选择器）。

**weave-editor**（另一个仓，S3 要改）：`src/components/editor/tiptap-pro/types.ts`（加 `AssetPickerHandler`）、`features/media/use-image-overlay.ts`（加 `pick()`，复用 upload 填回地址那一行）、`features/media/ImageDialog.vue` / `MediaPanel.vue`（加按钮 ＋ `canPick`）、`index.vue`（透 prop 进 `deps.env()`）、`docs-site/guide/api.md`（prop 表）。

## 15. 新会话建议的第一步

1. 跑 `setup-matt-pocock-skills`（tracker = **local markdown**，与 weave-editor 同款；否则 `to-tickets` 会发去 Gitee Issues —— 你不用那个）。
2. 用 `grill-with-docs` **只**追问 §13 的未决项，产出 ADR + GLOSSARY（⚠️ 不要重开 §12 已定的决策，那些有 cms-kny 的实现背书）。
3. `to-tickets` 拆成 tracer-bullet 票（每个票是一个端到端窄切片，声明 blocking edges）。
4. S1：Go 实现，**第一件事是让 `spec/testdata/cases.json` 跑绿** —— 这是「spec 能不能实现」的唯一验证。
