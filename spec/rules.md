# 规则：校验与存储口径（R1–R12）

> 每条规则带编号。实现里若与本文不一致，**默认是 spec 错了**，而不是「实现不一样」。
> `testdata/cases.json` 的每条用例标注 `covers`（守哪条）与 `decider`（哪条规则决定结果）。

---

## R1 落盘名与目录

- 落盘名 = **`<ULID><扩展名>`**，ULID 为 26 位 Crockford Base32（大写字母与数字，排除 I/L/O/U）。
- 目录 = **`YYYY/MM`**（**UTC**，按落盘时刻计算）。
- ⚠️ **绝不使用用户给的文件名参与路径拼接** —— 文件名只作展示（R2）。
- 扩展名归一：`.jpeg` → `.jpg`；其余保持原样。
- 扩展名**由 R4/R5 判定出的真实类型决定**，不由客户端的 `Content-Type` 决定。

## R2 展示名与寻址分离

- `filename` 是**展示用**字段：清洗后入库（R9），长度上限 255。
- 展示名**不参与寻址** ⇒ 改名不影响已发布内容里的 URL。

## R3 类型判定（不是表里的列）

类型**不作为列存储**，由 `mime` 推导：

| 条件 | kind |
| --- | --- |
| mime 以 `image/` 开头 | `image` |
| mime 非空且不以 `image/` 开头 | `document` |
| mime 为空 | `other`（只在「不限」筛选下可见） |

⚠️ 推论：**上传时必须先定出 mime**（R4/R5 的判定结果），不能留空 —— 留空会让它在管理列表里「消失」（只有不限筛选能看到）。

## R4 类型白名单（v1）

**图片**：`image/jpeg`、`image/png`、`image/gif`、`image/webp`
**文档**：`application/pdf`、`application/msword`、`application/vnd.openxmlformats-officedocument.wordprocessingml.document`、`application/vnd.ms-excel`、`application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`

- **SVG 一律拒绝** ⇒ `svg_not_allowed`。理由：SVG 是能携带脚本的矢量格式，与其它图片的信任级别不同。
- 不在白名单内 ⇒ `unsupported_type`。

## R5 真实类型判定（魔数 → 二次解码）

**客户端的 `Content-Type` 与扩展名都不可信。** 判定顺序固定：

1. **魔数比对**（R5.1）：读文件头比对。
   - 不匹配 ⇒ `unsupported_type`（注意：**不是** `corrupt_image` —— 判据是「这个类型不被支持」）。
2. **图片必须二次解码**（R5.2）：用实现语言的图像解码器打开该字节流。
   - 解不开 ⇒ `corrupt_image`。
   - 这一步同时挡住 **polyglot**（PNG 魔数 + HTML 体：过了第 1 步、倒在第 2 步）。
3. **文档**（R5.3）：PDF / OLE2 / ZIP 三种魔数。

⇒ 落库的 `mime` 取**判定结果**，不是客户端声明。

### R5.1 魔数表

| 类别 | 字节（前缀） |
| --- | --- |
| JPEG | `FF D8 FF` |
| PNG | `89 50 4E 47 0D 0A 1A 0A` |
| GIF | `GIF87a` / `GIF89a` |
| WebP | `RIFF` ???? `WEBP`（第 9–12 字节） |
| PDF | `%PDF-` |
| OLE2（DOC / XLS） | `D0 CF 11 E0 A1 B1 1A E1` |
| ZIP（DOCX / XLSX） | `50 4B 03 04` |

### R5.2 图片二次解码

- **必须**用真实的图像解码器打开（不是看扩展名、不是看 `Content-Type`）。
- Go：`image/png`、`image/jpeg`、`image/gif` ＋ `golang.org/x/image/webp`（只读）。
- .NET：`SixLabors.ImageSharp`；Java：`ImageIO` ＋ `TwelveMonkeys`；Node：`sharp`。
- ⚠️ 解码器能力不同 ⇒ **派生图档位里没有 WebP 编码能力时**，按 `derivatives.md` 的例外规则处理。

### R5.3 文档判定

- PDF ⇒ 魔数 `%PDF-` 即可。
- OLE2 ⇒ 魔数 `D0 CF 11 E0 A1 B1 1A E1` 即可。
- ZIP ⇒ 魔数 `50 4B 03 04` 即可。
- ⚠️ **覆盖边界（已知弱点，v1 接受）**：v1 **不校验压缩包内部结构** ⇒ 一个只带 ZIP 魔数的垃圾文件会被判为 docx。收紧需要解包校验，属 major 变更。

## R6 体积上限

- v1 默认 **20 MiB**（`20 * 1024 * 1024`）。
- 超限 ⇒ `too_large`，**在写盘之前**拒绝。
- 上限由部署方配置；spec 只要求「超限有稳定错误码 `too_large`」。

## R7 EXIF 剥离

- 图片入库前**必须剥离 EXIF**（含 GPS 定位信息）。
- ⚠️ **剥离后图像数据一个字节都不改** —— 不重新编码、不重采样。
  - 文件本来就没有 EXIF ⇒ **原样返回**（避免画质损失与体积变化）。
- **WebP 是特例**：EXIF 位于 RIFF 的 `EXIF` 私有块，不是 JPEG 的 APP1 段 ⇒ 需单独处理。
- 派生图是**另一条链**（会重新编码），见 `derivatives.md`。

## R8 sha256

- 入库时计算 sha256，**对「剥离 EXIF 之后、生成派生图之前」的字节**计算。
- v1：**只记录，不去重**（避免「同一张图两条记录」的语义争议）。
- 用 sha256 做秒传/查重属**未来能力**，不在 v1。

## R9 文件名清洗（仅展示用）

顺序固定：

1. `\` 统一替换为 `/`。
2. 取**最后一段**（basename）⇒ `"../../evil.png"` ⇒ `"evil.png"`。
3. 去掉控制字符与零宽字符（`U+200B`–`U+200D`、`U+FEFF`）。
4. 去掉首尾空白与首尾的点。
5. 空 ⇒ 用 ULID 兜底。
6. 截断到 **255 个 rune**（按字符截断，不截断 UTF-8 序列）。

## R10 落盘权限与暴露面

- 文件 **0640**，目录 **0750**（POSIX）。
- 存储根**不在 web 根之下**，由服务端挂静态路由。
- ⚠️ **目录列表一律 404**：请求目录 ⇒ 404，不返回任何列表。
- 上传目录**不得**被 Web 服务器解析为脚本（PHP/ASPX 等一律禁）。

## R11 关键词检索

- 扫 `filename` 与 `alt` 两列，**不归一化**（媒体名不是检索文本，不做分词、不去标点）。
- 匹配方式 `LIKE '%词%'`，**大小写不敏感**。
- ⚠️ 通配符 `%` / `_` **不转义** —— ULID 与 `YYYY/MM` 路径里都不含这两个字符，命中无歧义。

## R12 URL 形态

- 服务返回**相对路径**（如 `/media/2026/11/01J8ZQ....jpg`）＋ 可选 `base_url`。
- ⚠️ **资产记录里不存绝对域名** ⇒ 服务换域名 / 换 CDN 不影响已发布内容。
- 拼接责任在调用方（宿主页面 / 面板）。

---

## 规则 → 契约测试向量对照

`testdata/cases.json` 里每条用例都带 `covers` 与 `decider`。**每条规则至少有一条用例，其 `decider` 就是这条规则**：

| 规则 | 探针（用例 id） | 断言要点 |
| --- | --- | --- |
| R1 落盘名 / 目录 / 扩展名归一 | `ok-png` ＋ `storage-name-normalizes-ext` | 落盘名形状 `<ULID>.<ext>`、目录 `YYYY/MM`、`.jpeg` 归一成 `.jpg` |
| R2 展示名与寻址分离 | `rename-keeps-url` | 改展示名后 `url` 不变 |
| R3 类型从 mime 推导 | `ok-png`（image）＋ `ok-pdf`（document） | `kind` 与 `mime` 一致 |
| R4 白名单（含 SVG 显式拒） | `ok-png`（放行）＋ `evil-svg`（`svg_not_allowed`） | 同一条规则、相反结论 ⇒ 证明有分辨力 |
| R5.1 魔数 | `fake-png` ＋ `empty-png` | `unsupported_type`（**不是** `corrupt_image`） |
| R5.2 二次解码 / polyglot | `polyglot-png` | `corrupt_image`（魔数过、解码败） |
| R5.3 文档魔数 | `fake-pdf` ＋ `fake-doc` | `unsupported_type` |
| R6 体积 | `too-large` | 用 `max_bytes` 覆盖阈值，不带 20 MB 大文件 |
| R7 EXIF 剥离 | `exif-gps-jpeg` | 输出**不含** EXIF、GPS 消失、仍可解码 |
| R8 sha256 | `ok-png` | `sha256_present` |
| R9 文件名清洗 | `dirty-filename` | `../../evil.png` ⇒ `evil.png`；控制字符被删 |
| R11 关键词检索 | `keyword-search` | 大小写不敏感 ＋ alt 列参与 |
| R12 URL 相对化 | `ok-png` | `url` 以 `/` 开头、不含域名 |
| **R10 落盘权限 / 目录 404** | ⚠️ **部署期检查**（`cases.json` 的 `deployment_checks`） | API 看不到文件权限 ⇒ 不在 API 用例内 |

⚠️ **两条纪律**：

1. **每个用例在干净环境里独立跑**（空库 + 空存储）—— 否则 `total` 之类的断言会互相污染。
2. **反向控制**：删掉某条规则后，**恰好**只有以它为 `decider` 的用例会红。
   若删掉某条规则却没有用例变红 ⇒ 那条规则**从未被证伪** ⇒ 探针失效，必须补。

