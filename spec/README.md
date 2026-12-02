# weave-asset 契约包（spec）

> **状态：v0.10.1** —— 工作名 `weave-asset`；Go module path 已定（`github.com/olol-wang/weave-asset/server`），
> npm 包名 `@juzee/weave-asset-picker`、公开主仓 `github.com/olol-wang/weave-asset`、
> Gitee 镜像 `gitee.com/juzee_admin/weave-asset`（由 GitHub Actions 自动同步，只影响发布命令，不影响规则）。
> 本目录是**契约的真相源**：任何语言的实现都照它写，并靠它自证一致。

> **v0.10.1 变更（patch：OpenAPI schema 修正）**：`GET /assets` 与 `GET /folders` 的 `kind` 查询参数
> 从**单值 `enum`** 改为**可表达逗号多值的 `pattern`**。服务端行为一个字都没变，修正的是标准 OpenAPI
> 生成器会把 `video,audio` 误判成非法值的问题。55 条向量、37 条变异、错误码与端点形状全部不变。
>
> 同批只改工程门禁：契约样本固定 LF、增加版本同步检查，并把公开主仓迁到 GitHub、
> 接入 GitHub Actions；Gitee 保留为国内镜像，并由 Actions 自动同步。

> **v0.10.0 变更（R10 收窄 ＋ 五条部署期检查）**：规则语义没有变，只是把 R10 的**适用范围**说清。
>
> R10 那四条（文件 0640 / 目录 0750、存储根不在 web 根下、目录列表 404、上传目录不得被解析为脚本）
> **只约束本地盘驱动** —— 对象存储没有权限位也没有目录，拿它去要求对象存储是不可能的义务。等价要求另列三条
> （凭据只授该桶、桶侧 ACL/防盗链由部署方配、三个响应头在写入时固化）：
> **新增**落 `deployment_checks` 的四条（`dc-bucket-acl` / `dc-bucket-referer` / `dc-storage-roundtrip` /
> `dc-storage-config`）＋ 一条自检兜底（`dc-bucket-audit`，只在「自检本身没跑成」时报红）；
> 登记表因此从 3 条变 8 条。「凭据范围」无法由服务自查（属部署方核对项），「响应头固化」由驱动一致性测试覆盖。
>
> ⇒ 属 **minor**：新增规则口径。API 形状、错误码、URL 形态（R12）与向量用例一条没改，
> 55 条向量与 37 条反向控制全部照旧。
> **v0.9.0 变更（版本对齐，契约零改动）**：只是把 spec 的版本号对齐到面板的 0.9.0。
>
> 面板在 0.8.1 之后出了两个**纯 UI** 版本 —— 0.8.2（窄屏选中动作条遮挡修复）、
> 0.9.0（多设备密度与手感）—— 当时只升了 `web/package.json`，spec 停在 0.8.1，
> 与 §5「单仓单版本」不符。现在 spec 跟到 **0.9.0**：本目录的规则（R1–R17）、错误码表、
> 契约向量（`testdata/cases.json` **55 用例**）、派生图口径与 v0.8.1 **逐字相同**，
> Go 实现与面板代码**无需任何改动**。
>
> - 判级依据：§5 的 patch / minor / major 判的是**契约语义**变化；本次契约侧零变化。
>   版本号往前走是因为「spec / 面板 / 服务共用一个版本号」—— 面板那两个版本里有用户可见的新行为，属 minor 级。
> - `0.8.2` **不再单独在 spec 里出现**（它没有契约改动，已并入本版记录）。
> - 反向控制：没有新增规则 ⇒ 不新增向量；样本未改动 ⇒ 重跑 `gen` / `verify` 的产物应逐字节不变。
> - 顺带修 `openapi.yaml` 的 `info.version`：它一直停在 `0.8.0`，v0.8.1 改了 `PATCH` 描述却漏升。
> - 同批订正两处过期清单：§6 第 1 项（包名 / 仓库早已确定，0.5.0 就发布过）、§7 目录（样本扩展名与实际不符，且漏了 `tools/`）。

> **v0.8.1 变更（patch）**：措辞澄清，**不改行为**。
>
> ⑤ **`PATCH /assets/{id}` 的 `alt` 不能用 `null` 清除**（审计 F-22）。
> 这一直是既成事实（`*string` 解出 `null` ⇒ nil ⇒ 视为「未提供」），但 spec 从没写，
> 于是集成方按直觉发 `{"alt": null}` 以为能清空 —— 结果是静默不改，而且没有任何报错。
> 现在在 `openapi.yaml` 的 `PATCH` 请求体里写明：`null` 与「不提供该字段」等价（保持原值、不报错），
> **要清空请传空串 `""`**（存储层的 `COALESCE(?, alt)` 会把空串原样写入，`null` 才会被跳过）。
>
> - 判级依据：§5「patch = 措辞澄清、注释修正（不改行为）」。schema 仍是 `type: string`（`null` 从来不是合法值）。
> - 该端点不进 `cases.json`（runner 白盒），行为由 `server/httpapi` 的 `TestPatchAltNullKeepsValue` 覆盖。
> - 反向控制：把实现改成「null ⇒ 报 400」或「null ⇒ 清空」⇒ 那条测试变红。

> **v0.8.0 变更（minor）**：两处「名不副实」的修补。
>
> ① **`upload-url` 不再自称直传**（审计 F-07）。`POST /assets/{id}/upload-url`
> 在 v1 **没有任何写入口**（服务端没有接收对该 URL 的 PUT/POST 的路由），
> 原描述「用于替换该文件 / 预签名直传地址（有效期有限）」是错的。现在：
> - 响应新增**可选**字段 `mode: "read-only"`（`UploadTarget.mode`）；
> - `url` 的描述改成「公开媒体地址（与 `Asset.url` 相同）」；
> - `expires_at` 明确为**提示值**（服务端不校验、URL 不过期）；
> - 授权**仍是 `asset:read`** —— 它确实只返回公开地址，改成 `asset:write` 只是把
>   一种误导换成另一种。
> 纯直传 / 替换留待 v2（§6）。
>
> ② **令牌有效期上限**（审计 F-09）。`auth.md` §2.1 新增规范性要求
> **`exp - iat ≤ 900s`**，并新增建议字段 `iat`。服务端对超长 TTL **只 warn 不拒绝**
> （存量令牌可能没有 `iat`；签发策略属宿主）。
>
> ③ **`state=failed` 的语义写清**（复审）。它是**预留值**：v1 没有任何路径会产生它
> （派生图失败仍是 `ready` ＋ `derivative_error`）；客户端按「状态未知」处理，
> 不要据此丢弃资产或播报「派生图失败」。`openapi.yaml` 的 `state` 描述已补。
>
> ④ **`folder` 声明改名 `storage_prefix`**（审计 F-08）。它约束的是**存储目录前缀**
> （`YYYY/MM`），与产品里的「素材文件夹」（R13 的逻辑路径）**同名不同义** ——
> 宿主按直觉签发 `folder=a/b` 以为隔离了素材文件夹，实际 `/folders` 的枚举、创建、
> 删除完全不受它约束。现在 `storage_prefix` 是正式名，`folder` 降级为**兼容别名**
> （两者同时出现时以新名为准，不做交集）；`cmd/token` 的 `-folder` 会打印废弃警告。
>
> - 判级依据：**新增可选声明 ＋ 保留旧名** ⇒ 存量令牌行为一个字都没变；这是命名修正，
>   不是语义变更（该字段一直只约束存储目录）⇒ **minor**。
> - 影响面：`auth.md` §2 / §2.0 / §3 / §6 / §6.1、`server/auth`（取值优先级）、`server/cmd/token`。
> - 覆盖方式：`auth` 包 3 条单元测试（新名生效 / 旧名兼容 / 新名优先）＋ `httpapi` 1 条端到端
>   （新名真的参与路径判定）；反向控制：退回「只读旧名」⇒ 3 条红。
>
> - 影响面：`openapi.yaml`（`UploadTarget` ＋ 两处描述 ＋ `state` 的 `failed` 说明）、`auth.md` §2 / §2.1 / §3 / §5 / §6.1。
> - 判级依据：`mode` 是**新增可选响应字段**（老客户端忽略它、老服务端不返回它都不破坏现有语义）；
>   TTL 上限只加告警、不改任何 API 结果。两者都不改已有字段的含义或判定 ⇒ 不是 major。
> - ⚠️ 兼容性：**按旧描述实现了「拿 URL 去替换」的集成方**本来就会失败 ——
>   这次是把契约改成与实现一致，不是把一个能用的能力拿掉。
> - 该端点**不进** `cases.json`（runner 白盒、无令牌），行为由 `server/httpapi` 的实现测试覆盖。
> - 升级要跑：`go -C server run ./cmd/contract`（55）＋ `-mutations`（37）。

> **v0.7.0 变更（minor）**：新增 **R17 `alt` 长度上限** —— 最多 **1000 个 rune**
> （Unicode 码点，不是字节）；超限 ⇒ `invalid_request{field:"alt", max_length:1000}`。
> 适用 `POST /assets` 的 multipart `alt` 与 `PATCH /assets/{id}` 的 JSON `alt`，
> 判定在**副作用之前**（上传在隐式建目录 / 写盘之前、改名在动库之前）。
> - 影响面：`rules.md` R17 ＋ 对照表、`openapi.yaml` 两个请求体的 `maxLength`、
>   新向量 `alt-at-limit`（1000 个汉字 ⇒ 接受）＋ `alt-too-long`（1001 rune ⇒ 拒）。
> - 判级依据：**新增一条带编号的规则**（§5「新增带编号的规则 ⇒ minor」）；
>   不传 `alt` / 传合法长度的客户端行为一个字都没变。
> - ⚠️ 兼容性：**发送超长 `alt` 的客户端**从此前「被接受」变成 `400` —— 这是新规则的
>   边界，不是旧规则语义改变。历史上没有任何契约承诺过 `alt` 无限长。
> - 升级要跑：`go -C server run ./cmd/contract`（55）＋ `-mutations`（37）。

> **v0.6.1 变更（patch）**：把 `auth.md` §6「目录 ACL」的判定口径**写明**（新增 §6.1），
> 修正参考实现的读写不一致。
> - 规则本身没变：`auth.md` §1 一直说「按 scope 与**目录前缀**放行或拒绝」。
> - 变的是参考实现：此前只有读路径执行前缀，**写路径（上传 / 改名 / 删除）把声明丢掉了** ——
>   一个只授权 `2026/11` 的令牌能删改 `2026/12` 的资产。这属实现缺口，不属契约取舍。
> - 顺带收口三份重复实现（`auth.AllowsFolder` 死代码、`httpapi.combinePrefix`、`httpapi.visible` 裸前缀 fail-open）
>   ⇒ 一处判定（`server/pathscope` ＋ `auth.Scope`）。
> - 判级依据：**没有新增参数、没有改字段含义、没有改任何成功响应的形状**。
>   受影响的是「越界请求」：从「被放行」变成 `404` / `403`。安全修复按 patch 处理（§5 的判例表里
>   「收紧判定属 major」说的是**契约语义**变化；这里语义一直是这个，只是实现没做到）。
> - ⚠️ 验证方式：这条**不进** `cases.json`（runner 白盒、无令牌），由实现测试覆盖，见 `rules.md` 对照表。
>
> 同一版还补了两条**实现侧要求**（不改契约行为，只是把「本来该这么做」写下来）：
> - `derivatives.md` §7.1：派生图必须在**解码之前**判像素上限，且闸要放在派生这一层
>   （补扫 / 历史数据 / 宿主直接调库都不经过上传校验）。
> - `rules.md` R15：`next_cursor` 只在**缺省排序**下出现 —— 自定义排序下客户端把它送回来会被
>   `sort_cursor_conflict` 拒，发一个自己会拒的值比不发更难查。

> **v0.6.0 变更（minor）**：`GET /assets` 新增**可选排序** ——
> `sort`（`created_at` / `filename` / `byte_size`）＋ `order`（`asc` / `desc`），
> 缺省仍是 `created_at DESC, id DESC`。影响面：**R15 扩展**（白名单、UTF-8 字节序、
> 稳定 tie-break、`cursor` 与自定义排序互斥）、新 reason `sort_cursor_conflict`。
> 判级依据：**只新增可选参数；不给时行为一个字都没变** ⇒ 旧客户端与已发布内容不受影响，属 minor。
> ⚠️ 排序白名单**不开放任意列名**，也不接受 locale collation —— 见 R15。

> **v0.5.0 变更（minor）**：新增**素材文件夹**与**偏移分页**。
> 影响面：`Asset.folder`（**可选**字段）、`PATCH /assets/{id}` 接受 `folder`（移动）、
> `POST /assets` 的 multipart 接受 `folder`、`GET /assets` 新增 `folder` / `offset` 参数、
> 新增 `GET/POST/DELETE /folders`、新错误码 `folder_not_empty`、
> 新规则 R13（路径规范化）/ R14（文件夹操作）/ R15（分页与排序）/ R16（文件夹列表）。
> 判级依据：**落盘名、`YYYY/MM` 目录、派生图档位与命名、URL 形态全部未变** ⇒
> 已发布内容不受影响，属 minor（见 §5 与判例）。⚠️ 文件夹是**逻辑路径**，
> 不进入存储路径 —— 见 [`docs/adr/0005-asset-folder-is-metadata.md`](../docs/adr/0005-asset-folder-is-metadata.md)。
> ⚠️ 兼容性：`folder` 是**可选**字段，老服务端不返回它；老客户端不传新参数时行为不变。
> 升级要跑：`gen` → `verify` → `cmd/contract`（含 `-mutations`）。

> **v0.4.0 变更（minor）**：类型从 3 档扩到 **5 档**，新增 `video` / `audio`。
> 影响面：R3 推导表、R4 白名单（`video/mp4`、`video/webm`、`audio/mpeg`、`audio/wav`、`audio/ogg`）、
> R5.1 魔数表、R6 体积**按 kind 分档**（视频默认 50 MiB，其余 20 MiB）、R5.4 新增
> 「视频/音频只验魔数」、R7 与派生图明确「只对图片」。
> 判级依据：**已发布内容的寻址与派生图档位完全不变** ⇒ 不是 major（见 §5.1 判例）。
> ⚠️ 兼容性提醒：老客户端若对 `kind` 做**穷举分支**（`switch` 覆盖 image/document/other），
> 现在可能遇到 `video` / `audio` ⇒ 必须有兜底分支。这是新增取值，不是改语义。
> 升级要跑：`gen` → `verify` → `cmd/contract`（含 `-mutations`）。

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

1. **先读 `rules.md`，再写代码** —— 规则带编号（R1–R17，派生图另有 D1–D4），实现里若与 spec 不一致，必须是「spec 错了」，不能是「实现不一样」。
2. **必须跑 `testdata/cases.json`** —— 用例里每条都标了 `covers`（它守哪条规则）与 `decider`（**哪条规则决定了这个结果**）。⚠️ 若一条用例的 `decider` 规则被实现里删掉，用例仍通过 ⇒ **这条规则从未被证伪** ⇒ 必须为每条规则配一条只可能命中它的用例。
3. **不得私自加规则** —— 需要新规则 ⇒ 改 spec（升版本）＋ 加对应向量。
4. **与 cms-kny 的差异必须显式登记** —— 见 [`provenance.md`](provenance.md)。差异不是 bug，但**没登记的差异就是 bug**。

## 3. 与 cms-kny 现有实现的关系

本 spec 的规则**以 cms-kny 已上线的实现为原型**（`internal/http/admin_media.go` / `internal/store/queries/*/admin_media.sql`）。

⚠️ **但它不是「原样搬出」**：2026-11-20 逐条核对后发现 **15 处出入**，其中 3 处高危
（R7 的「字节一个都不改」在 cms-kny 上只对 WebP 成立、mime 判定口径不同、错误码未细分）。
**逐条差异与裁定见 [`provenance.md`](provenance.md)** —— 那是本节的真相源。

| spec 规则 | cms-kny 出处 | 是否有出入 |
| --- | --- | --- |
| R1 落盘名 ULID + `YYYY/MM` | `admin_media.go:54-56` | 相符（另：`.jpeg`→`.jpg` 归一亦相符） |
| R2 展示名与寻址分离 | 结构上成立（URL 恒为 ULID 派生） | ⚠️ cms-kny **没有改名接口**，无用例 |
| R3 类型从 mime 推导 | `admin_media.sql:15-17` | ⚠️ cms-kny 只有**两值**，spec 是三值 |
| R4 白名单 / R5 判定 | `admin_media.go:594-660`、`743-770` | ⚠️ mime 来源、错误码细分均不同 |
| R6 体积上限 | `ContentEditor.vue:83-86`（20 MB） | 相符 |
| R7 EXIF 剥离 | `admin_media.go:593-660` | ⚠️ **高危**：cms-kny 对 JPEG/PNG/GIF 是**重编码** |
| R8 sha256 | — | 相符 |
| R9 文件名清洗（仅展示） | `admin_media.go:914-935` | ⚠️ cms-kny 不去零宽字符、不去首尾的点 |
| R10 权限 0640 / 0750、目录 404 | `admin_media.go:953-956`、`media.go:220` | 相符 |
| R11 关键词扫 filename + alt | `admin_media.sql:28-40` | 相符 |
| 派生图 320 / 768 / 1600 | `admin_media.go:113-116` | 档位/命名相符；**缩放算法不写进契约** |

⇒ 抽取时的硬证据是：**cms-kny 现有的 `internal/http/admin_media_test.go`（35 KB）继续全绿**
（weave-asset 不改 cms-kny 的任何文件）。
⚠️ 「与 cms-kny **字节级一致**」这个说法在 v0.2.0 已被**撤回**（R7 口径不同 ⇒ JPEG/PNG/GIF 必然不同），
改为「**有意差异已登记**（`provenance.md`）＋ cms-kny 测试继续全绿」。

## 4. 三份交付物的关系

| 交付物 | 位置 | 语言 | 依赖 spec？ |
| --- | --- | --- | --- |
| **契约包** | `spec/` | 无（文本） | 就是它自己 |
| **选择器面板** | `web/` → npm `@juzee/weave-asset-picker` | TypeScript | 只依赖 HTTP API（读 `openapi.yaml`） |
| **服务端** | `server/`（go.mod 在此） | Go | 实现 `rules.md` ＋ `openapi.yaml` |

⚠️ **面板不依赖内核，也不依赖服务端实现** ⇒ 任何语言的后端都能用；面板与内核之间只有「宿主传一个回调」这一层胶水（详见 weave-editor 侧的 `AssetPickerHandler`）。

## 5. 版本策略

- **单仓单版本**：spec / 面板 / 服务共用一个版本号 ⇒ 不会出现「服务 0.2 对 spec 0.1」的错配。
  - **纯面板（或纯服务内部）改动也升这个共用版本号**，spec 随后跟上，哪怕本目录一个字都没改
    —— 判例是 v0.9.0（面板 0.8.2 / 0.9.0 两个纯 UI 版本补齐了对不上的版本号）。
  - 方向只有一个：**共用版本号只增不减**。已发布的版本号不回收、不改写。
- 语义化版本：
  - **patch**：措辞澄清、注释修正（不改行为）。
  - **minor**：新增**可选**端点 / 新增错误码 / 新增规则 / **改可选参数的默认值**（向后兼容）。
  - **major**：删端点、改字段含义、改规则语义、**改派生图档位或命名**（⚠️ 这会打破已发布内容里已写死的图片地址）。
- 端点路径带 `/api/v1` ⇒ 破坏性变更走 v2，不在 v1 里改语义。

### 5.1 判例（v0.2.0 补）

| 情形 | 判级 | 依据 |
| --- | --- | --- |
| 改**可选参数的默认值**（如 `derivatives` 默认 `sync`→`async`） | **minor** | 参数本身可选、两种取值都合法、**产出的文件名与档位完全相同** ⇒ 已发布内容不裂图。⚠️ 但必须在变更记录里写明「老客户端不传参数时行为会变」。 |
| 改**规则的判定顺序**（如把体积检查挪到解码之前） | **major** | 同一份输入可能得到不同错误码 ⇒ 跨语言实现会分叉。 |
| 新增**带编号**的规则（如 D1 / D2） | **minor** | 规则编号只增不改，旧实现缺一条会被向量判红，但不影响已发布内容的寻址与档位。 |
| 收紧一条规则的判定（如错误码细分） | **major** | 同一输入的**结果**变了（错误码不同）⇒ 客户端行为会变。 |

⚠️ **「minor 必须向后兼容」这句话有例外**：改默认值算 minor，但它是**行为不兼容**的 ——
所以规则必须配一条判例，而不是靠直觉。

## 6. 本版未决项（要拍板）

| # | 未决 | 现状 | 影响 |
| --- | --- | --- | --- |
| 1 | 仓库名 / 路径 / npm 包名 / Go module path | ✅ **全部已定**：公开主仓 `github.com/olol-wang/weave-asset`、Gitee 镜像 `gitee.com/juzee_admin/weave-asset`、npm 包 `@juzee/weave-asset-picker`、Go module path `github.com/olol-wang/weave-asset/server` | 只影响发布，不影响规则 |
| 2 | 派生图生成时机 | ✅ **已定**：默认 **`async`**（v0.2.0 改；理由见 `derivatives.md` §4） | 2C2G 机器上上传不再被三档派生图拖住 |
| 3 | 存储选型 | ✅ **已定**：v1 单活三驱动（`local` / `oss` / `obs`），媒体走 302 由桶发字节；`storage.Driver` 五个方法不变，直取地址是可选能力（ADR-0007） | 影响部署形态（阿里 OSS vs 华为 OBS；换驱动要先搬存量） |
| 4 | 对象存储是否需要「不可变 key」 | ✅ R1 已定：ULID 命名 ⇒ 天然不可变 | — |
| 5 | 文档类型的深层校验 | ⬜ v1 **只验魔数**（见 `rules.md` R5.3 覆盖边界） | 伪 OLE2/ZIP 会被放过 |
| 6 | 派生图的**重试**端点 | ⬜ v1 **不加端点**（重试由实现内部触发，见 `derivatives.md` §7） | 想手动重试的宿主暂时没有入口 |
| 7 | WebP 派生图是否要保持 WebP | ⬜ v1 只能出 PNG（纯 Go 无 WebP 编码器）⇒ 体积可能变大 | 将来能编 WebP 时可改（走 minor ＋ 补向量） |
| 8 | 契约向量格式的扩展（跨语言复用） | ✅ **v0.6.1 已写进 `testdata/README.md`**：用例格式 ＋ 断言词汇表 ＋ 执行器的四条纪律 | Go runner 仍是白盒（ADR-0001），但别的语言照文档写执行器即可，不必抄那 900 行；新词汇仍要先改 spec 再改实现 |
| 9 | 视频/音频的深层校验 | ⬜ v1 **只验魔数、不二次解码**（`rules.md` R5.4） | 只带正确魔数的坏文件会被接受 |
| 10 | 视频/音频的元数据剥离 | ⬜ v1 **原样存储**（`rules.md` R7 已知弱点） | mp4/mp3 里的设备与定位信息不会被剥掉 |
| 11 | 视频封面图（poster） | ⬜ v1 **不生成**（派生图只对图片，`derivatives.md` §2） | 列表里视频只能显示类型图标，不是首帧 |

## 7. 目录

```
spec/
├─ README.md        ← 本文
├─ rules.md         ← 校验与存储口径（R1–R17）
├─ errors.md        ← 错误码表 + 响应形状
├─ derivatives.md   ← 派生图规格 + 覆盖边界（D1–D3）
├─ auth.md          ← 令牌 / scope / 部署拓扑 / URL 与公开读
├─ provenance.md    ← 与 cms-kny 的逐条差异（哪些是有意收紧/新增）
├─ openapi.yaml     ← OpenAPI 3.1
└─ testdata/
   ├─ README.md    ← 用例格式 ＋ 断言词汇表（换语言实现读这一份）
   ├─ cases.json    ← 契约测试向量（带 covers / decider）
   ├─ tools/       ← 样本生成器（gen）与验证器（verify）
   └─ *.png|jpg|webp|mp4|mp3|ogg|wav|webm|pdf|svg|bin  ← 样本文件
```
