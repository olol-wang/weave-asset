# spec 与 cms-kny 的逐条差异

> 这张表回答「**weave-asset 的 spec 与 cms-kny 的实现到底哪里不一样**」。
>
> 起因：v0.1.0 的 `README.md` §3 声称规则是「从 cms-kny **原样搬出来的规格**」。
> 2026-11-20 逐条核对 cms-kny 的实现后发现 **15 处出入** —— 那句话**不成立**。
> （v0.7.0 新增的 R17 是第 16 条；v0.8.0 的 `upload-url` 只读语义与 TTL 上限是第 17 / 18 条；
> v0.8.0 的 `storage_prefix` 是第 19 条；v0.8.1 的 `PATCH alt: null` 澄清是第 20 条 —— 都登记在表尾。
> 后几条不是「与 cms-kny 的实现出入」，而是审计发现的**契约自身名不副实**，登记在这里是因为本表同时承担「这条口径从哪来」的账本。）
>
> v0.2.0 起本表是**事实陈述**：weave-asset 是**以 cms-kny 为原型、但刻意收紧/新增**的契约。

## 分类

| 类别 | 含义 | 处理 |
| --- | --- | --- |
| **A** | spec **有意收紧 / 有意新增**（cms-kny 没有，或 cms-kny 更宽松） | 保留 spec 口径；本表登记理由 |
| **B** | spec 写错了，应改回 cms-kny 现状 | 本轮无 |
| **C** | spec 漏了实现参数，应补进契约 | 补进契约（0.2.0） |

## 差异表

| # | spec 口径 | cms-kny 实际 | 类别 | 理由 | 落点 |
| --- | --- | --- | --- | --- | --- |
| 1 | **R7：剥离 EXIF 后图像数据一个字节都不改** | JPEG/PNG/GIF 一律 decode→encode **重编码**（JPEG 质量 90）；只有 WebP 走段级摘除 | **A** | 重编码＝上传即降质；契约宁可要求实现做「容器手术」（只搬字节）也不要静默降质 | `rules.md` R7（按格式分叉）＋ 探针 `pixel_bytes_identical` |
| 2 | **R7：本来没有 EXIF ⇒ 原样返回** | 只在 WebP 成立；其余格式无 EXIF 也照样重编码 | **A** | 同上 | `rules.md` R7 |
| 3 | R7 的表述 | cms-kny **从未**做过 JPEG APP1 段级摘除 | **A** | v0.1.0 的表述读起来像 cms-kny 做过 | `rules.md` R7 改成按格式分叉的表述 |
| 4 | **R3：`kind` 三值**（image/document/other） | 只有两值：非 `image/` 前缀一律 `document` | **A** | `other` 覆盖「mime 为空」的情形；契约保留三值 | `rules.md` R3 ＋ 探针 `kind-derived-from-mime` |
| 5 | **R4/R5：mime 取判定结果** | mime **来自扩展名**（`mediaContentTypes[ext]`） | **A** | 契约的核心正是「不信客户端声明」 | `rules.md` R4/R5 |
| 6 | **R5：魔数不过 ⇒ `unsupported_type`；解码失败 ⇒ `corrupt_image`** | 两种失败**都**返回 `invalid_request` 400 | **A** | 细分错误码让前端能分别提示「类型不支持」与「文件是假的」 | `errors.md` §2 ＋ `rules.md` R5 |
| 7 | **R9：去零宽字符、去首尾的点** | 只做 `\`→`/`、`path.Base`、去控制字符、`TrimSpace`、拒绝 `.`/`..`、255 rune 截断 | **A** | 零宽字符是**显示层**的伪装手段（肉眼看不见的文件名） | `rules.md` R9 |
| 8 | **R12：可选 `base_url`** | 媒体响应**无** base_url 字段 | **A** | 契约允许服务侧声明公开前缀；不强制 | `openapi.yaml` Asset |
| 9 | **derivatives：请求参数 `sync`/`async`** | **只有同步**，无该参数 | **A** | 契约新增能力（低配机器需要异步） | `derivatives.md` §4 |
| 10 | **derivatives §7：失败 ⇒ `state=ready` ＋ 错误码 `derivative_failed`** | 只记日志，**无 state 字段、无错误码** | **A** | 契约要求「失败可见、可重试」 | `derivatives.md` §7 ＋ `openapi.yaml` `derivative_error` |
| 11 | **R5.3 文档魔数到 mime 的映射** | spec 未写 | **C** | OLE2/ZIP 的魔数无法区分 doc/xls、docx/xlsx ⇒ 必须有固定映射，否则各语言会各猜各的 | `rules.md` R5.3（v0.2.0 补） |
| 12 | **派生图的缩放算法** | 用 `x/image/draw` 的 `CatmullRom.Scale` ＋ `draw.Over` ＋ `image.NewRGBA` | **C（只补语义，不补算法）** | 写死算法 ⇒ 别的语言必须实现同一滤波核才能「合规」，成本高且未必对得上 ⇒ 变成没人做到的假约束。契约只保证**档位/命名/格式/跳过条件/质量/宽高比** | `derivatives.md` §6（v0.2.0 明确「不写算法」） |
| 13 | **派生图的跳过条件** | `srcWidth <= width`（**等于也跳过**） | **C** | 「等于」是边界，必须写死，否则各语言会差一档 | `derivatives.md` D2（v0.2.0 补） |
| 14 | **原图 JPEG 质量 90 / 派生图 85** | 原图 90、派生图 85 | **C（部分）** | 派生图质量 85 已写死；原图质量只在**重编码**口径下才有意义 —— v0.2.0 选了保字节 ⇒ 原图不重编码 ⇒ 这条参数作废 | `derivatives.md` §5（保字节 ⇒ 原图质量不适用） |
| 15 | **provenance 的来源标注** | spec `README.md` §3 把 `MediaLibraryView.vue` 列为规则来源 | **A** | 那个 Vue 文件**不含任何契约规则**（只用 `item.url`/`item.kind`/`item.alt`，甚至不展示派生图） | 本表取代那段来源标注 |
| 16 | **R17：`alt` ≤ 1000 个 rune**（v0.7.0 新增） | cms-kny 对 `alt` **没有任何长度约束**（长文本直接入库并随列表返回） | **A** | 无上限的展示文本会让元数据与列表响应被单条记录放大（详见审计报告 F-04）；按 **rune** 计以避免多字节文本被误判 | `rules.md` R17 ＋ 探针 `alt-at-limit` / `alt-too-long` |
| 17 | **`upload-url` 的只读语义 ＋ `UploadTarget.mode`**（v0.8.0 新增） | cms-kny **从未使用**该端点；面板也不调用 | **A** | 原描述称「预签名直传地址（有效期有限）」「用于替换文件」，但服务端没有任何接收对该 URL 写请求的路由 ⇒ 契约在描述一个不存在的能力（审计 F-07） | `openapi.yaml` `UploadTarget.mode` ＋ `auth.md` §3 |
| 18 | **令牌 `exp - iat ≤ 900s`**（v0.8.0 新增） | spec 未规定 TTL 上限 | **A** | 无状态鉴权没有吊销路径 ⇒ TTL 就是「降权后仍可写」的窗口；只 warn 不拒绝（存量令牌可能没有 `iat`，拒绝等于单方面判死合法签名的令牌） | `auth.md` §2.1 ＋ `auth.Verify` 的超长 TTL 告警 |
| 19 | **`storage_prefix` 声明名**（v0.8.0，`folder` 为兼容别名） | cms-kny 签发令牌用 **`folder`** | **A** | 旧名与产品「素材文件夹」同名不同义：宿主按直觉以为隔离了素材文件夹，实际只约束存储目录、`/folders` 完全不受限（审计 F-08）。保留旧名 ⇒ 存量令牌不失效 | `auth.md` §2.0 ＋ `auth.Verify` 的取值优先级（新名优先、不做交集） |
| 20 | **`PATCH` 的 `alt: null` 不等于清除**（v0.8.1 措辞澄清） | spec 未写；实现用 `*string`，`null` 解成 nil ⇒ 视为未提供 | **A** | 集成方按直觉发 `{"alt": null}` 以为能清空，结果**静默不改**（既没清、也没报错 —— 最难排查的那种）。写清「要清空传空串」而不是给 `null` 加语义：后者要动 schema（`type: string` → 可空）与三处实现，属 minor，而当前没有这个需求（审计 F-22） | `openapi.yaml` 的 PATCH 请求体 ＋ `rules.md` R17 ＋ `httpapi` 的 `TestPatchAltNullKeepsValue` |

## 与 cms-kny **相符**的部分（不必改）

- R1 落盘名 ULID ＋ **UTC** `YYYY/MM`；扩展名 `.jpeg`→`.jpg` 归一。
- R2 展示名不参与寻址（cms-kny 的 URL 恒为 ULID 派生 ⇒ 结构上成立；⚠️ 但它**没有改名接口**，也没有用例）。
- R6 体积上限 20 MiB。
- R8 sha256 记录。
- R10 文件 0640 / 目录 0750；目录一律 404（`internal/http/media.go:220`）。
- R11 关键词扫 `filename` ＋ `alt` 两列、`LIKE '%词%'`、大小写不敏感、不归一化、通配符不转义。
- 派生图档位 320/768/1600、同目录同词干、WebP⇒PNG、GIF 只取第一帧、只缩小不放大。

## A7 的口径（v0.2.0 改写）

- **v0.1.0 原文**：「迁移自 cms-kny 的规则**行为字节级一致**（cms-kny 现有测试继续全绿）」。
- ⚠️ 这句话有歧义，且「字节级一致」已被本表第 1 条**证伪**（cms-kny 对 JPEG/PNG/GIF 是重编码，
  weave-asset 按 R7 走保字节 ⇒ 两者字节**必然不同**）。
- **v0.2.0 口径**：**「有意差异已登记（见本表）＋ cms-kny 现有测试继续全绿」**。
  - 「cms-kny 现有测试继续全绿」是**可验证**的硬证据（weave-asset 不改 cms-kny 的任何文件）。
  - 「字节级一致」被替换为「**差异必须在 `provenance.md` 里登记**」——
    这才是跨语言契约真正需要的东西：**差异显式化**，而不是假装不存在。
