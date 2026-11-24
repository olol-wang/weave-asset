# 规则：校验与存储口径（R1–R17）

> 每条规则带编号。实现里若与本文不一致，**默认是 spec 错了**，而不是「实现不一样」。
> `testdata/cases.json` 的每条用例标注 `covers`（守哪条）与 `decider`（哪条规则决定结果）。
>
> **v0.6.0 变更**：**R15 扩展出可选排序** —— 新增 `sort`（字段白名单）与 `order`（方向），
> 缺省仍是 `created_at desc`（0.5.0 的行为**一个字都没动**，旧客户端与旧向量照旧）。
> ⚠️ 排序**只用 `sort`/`order` 两个参数**，不开放任意列名、不开放多键、不接受 locale collation。
>
> **v0.5.0 变更**：新增 **R13 素材文件夹路径** / **R14 文件夹操作** / **R15 分页与排序** / **R16 文件夹列表**，
> 以及错误码 `folder_not_empty`。⚠️ **落盘口径一个字都没动** —— 文件夹是**逻辑路径**，
> 不进存储路径（R1 的 `YYYY/MM` 照旧），因此已发布内容的 URL 不受影响。动机见
> [`docs/adr/0005-asset-folder-is-metadata.md`](../docs/adr/0005-asset-folder-is-metadata.md)。
>
> **v0.4.0 变更**：类型从 3 档扩到 **5 档**（新增 `video` / `audio`）——
> R3 推导表、R4 白名单、R5.1 魔数表、R6 体积分档同步扩；R5.2 / R7 / 派生图
> 明确「**只对图片**生效」，视频与音频**只验魔数、不二次解码、不剥元数据、不出派生图**（已知弱点，见 R5.4）。
>
> **v0.2.0 变更**：R7 明确「按格式分叉」的剥离口径（容器手术，不重新编码）；
> R5.3 明确文档魔数到 mime 的固定映射；对照表补齐 R3/R8/R12 与派生图规则的探针。
> 与 cms-kny 的逐条差异见 [`provenance.md`](provenance.md)。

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
| mime 以 `video/` 开头 | `video` |
| mime 以 `audio/` 开头 | `audio` |
| mime 非空且不属于以上三类 | `document` |
| mime 为空 | `other`（只在「不限」筛选下可见） |

⚠️ 判定顺序固定：`image` → `video` → `audio` → `document`。
`other` 只在「mime 为空」时出现 ⇒ **正常上传永远不会落进 `other`**。

**筛选口径（v0.4.0）**：`kind` 查询参数**可多值**（逗号分隔），多值之间是「或」。

- `kind=video,audio` ⇒ 同时返回视频与音频（编辑器的「插入视频/音频」是**一个**入口）。
- 任一分量不认识 ⇒ `invalid_request`，**不静默忽略**。
- 筛选按 **mime 前缀**做，不依赖记录里的 `kind` 字段
  （⚠️ `kind` 不是列，见本节开头 ⇒ 这个字段只用于响应，不用于查询）。

⚠️ 推论：**上传时必须先定出 mime**（R4/R5 的判定结果），不能留空 —— 留空会让它在管理列表里「消失」（只有不限筛选能看到）。

## R4 类型白名单（v1）

**图片**：`image/jpeg`、`image/png`、`image/gif`、`image/webp`
**文档**：`application/pdf`、`application/msword`、`application/vnd.openxmlformats-officedocument.wordprocessingml.document`、`application/vnd.ms-excel`、`application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`
**视频**：`video/mp4`、`video/webm`
**音频**：`audio/mpeg`（mp3）、`audio/wav`、`audio/ogg`

- **SVG 一律拒绝** ⇒ `svg_not_allowed`。理由：SVG 是能携带脚本的矢量格式，与其它图片的信任级别不同。
- 不在白名单内 ⇒ `unsupported_type`。

⚠️ **v1 明确不收录**（不是遗漏，是有意排除）：

| 格式 | mime | 为什么不是 v1 |
| --- | --- | --- |
| `.mov` | `video/quicktime` | 浏览器播放支持差；ftyp brand `qt  ` 与 mp4 混在同一个魔数里，v1 不解容器就分不出来 |
| `.m4a` | `audio/mp4` | 与 `video/mp4` **共用 ftyp 魔数** ⇒ 只验魔数无法区分音频/视频，会给出错误的 `kind` |
| `.mkv` | `video/x-matroska` | 与 `video/webm` **共用 EBML 头**；v1 用 DocType 收紧（R5.1），不额外放行 MKV |

⇒ 要收录它们，需要实现引入**容器解析**（读 `ftyp` brand / EBML DocType / 轨道信息）⇒ 属 major 变更。

## R5 真实类型判定（魔数 → 二次解码）

**客户端的 `Content-Type` 与扩展名都不可信。** 判定顺序固定：

1. **魔数比对**（R5.1）：读文件头比对。
   - 不匹配 ⇒ `unsupported_type`（注意：**不是** `corrupt_image` —— 判据是「这个类型不被支持」）。
2. **图片必须二次解码**（R5.2）：用实现语言的图像解码器打开该字节流。
   - 解不开 ⇒ `corrupt_image`。
   - 这一步同时挡住 **polyglot**（PNG 魔数 + HTML 体：过了第 1 步、倒在第 2 步）。
   - ⚠️ **只对 `image/*` 生效**；视频 / 音频见 R5.4。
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
| MP4 | 第 **5–8** 字节 = `66 74 79 70`（`ftyp`） |
| WebM | `1A 45 DF A3`（EBML）**且头 64 字节内出现 `webm`** |
| MP3 | `ID3`，或首字节 `FF` 且第二字节 `E0` 掩码后为 `E0`（帧同步 `FF Ex` / `FF Fx`） |
| WAV | `RIFF` ???? `WAVE`（第 9–12 字节） |
| OGG | `OggS`（第 5 字节为 `00`） |

⚠️ **两处前缀冲突，判定顺序有意义**：

1. `RIFF` 被 WebP 与 WAV 共用 ⇒ **必须先看第 9–12 字节**（`WEBP` / `WAVE`），不能只看前 4 字节。
2. `1A 45 DF A3` 被 WebM 与 MKV 共用 ⇒ v1 在头 64 字节里找 `webm` 字样；
   找不到 ⇒ `unsupported_type`（MKV 因此被拒，见 R4 的不收录表）。

### R5.2 图片二次解码

- **必须**用真实的图像解码器打开（不是看扩展名、不是看 `Content-Type`）。
- Go：`image/png`、`image/jpeg`、`image/gif` ＋ `golang.org/x/image/webp`（只读）。
- .NET：`SixLabors.ImageSharp`；Java：`ImageIO` ＋ `TwelveMonkeys`；Node：`sharp`。
- ⚠️ 解码器能力不同 ⇒ **派生图档位里没有 WebP 编码能力时**，按 `derivatives.md` 的例外规则处理。

### R5.4 视频 / 音频：只验魔数（v0.4.0 新增，已知弱点）

- 视频 / 音频**不做二次解码** —— 纯标准库没有 mp4/webm/mp3/wav/ogg 的解码器。
- 后果：**只要魔数对，内容坏的也能入库**（一个 12 字节的假 mp4 会被接受）。
- ⇒ 与「文档只验魔数」（R5.3）是同一档信任级别，不是疏漏。
- 收紧路径：引入外部解码器 / 容器解析（`ffprobe`、`ebml-go`）⇒ 属 **major** 变更。
- ⚠️ 契约向量里 `ok.mp4` / `ok.webm` 等样本**是能过魔数检查的最小字节，不是可播放文件** ——
  它们证明的是「魔数分支被正确识别」，不是「播放器能放」。别拿它们当素材测试播放。

### R5.3 文档判定

- PDF ⇒ 魔数 `%PDF-` 即可。
- OLE2 ⇒ 魔数 `D0 CF 11 E0 A1 B1 1A E1` 即可。
- ZIP ⇒ 魔数 `50 4B 03 04` 即可。
- ⚠️ **v1 的 mime 映射（固定表）**：OLE2 ⇒ `application/msword`；ZIP ⇒ `application/vnd.openxmlformats-officedocument.wordprocessingml.document`。
  （魔数**无法**区分 doc/xls、docx/xlsx ⇒ v1 不解析容器内部结构，属下文的已知弱点。）
- ⚠️ **覆盖边界（已知弱点，v1 接受）**：v1 **不校验压缩包内部结构** ⇒ 一个只带 ZIP 魔数的垃圾文件会被判为 docx。收紧需要解包校验，属 major 变更。

## R6 体积上限

- **按 kind 分档**（v0.4.0 从「单一 20 MiB」改成档位；理由：视频比图片大一个数量级，
  用同一个阈值要么挡死视频、要么把图片的闸放到没有意义）：

  | kind | 默认上限 |
  | --- | --- |
  | `image` | 20 MiB |
  | `document` | 20 MiB |
  | `video` | **50 MiB** |
  | `audio` | 20 MiB |

- 超限 ⇒ `too_large`，**在写盘之前**拒绝。
- 上限由部署方配置；spec 只要求「（a）超限有稳定错误码 `too_large`；（b）**按 kind 分档**」。
- ⚠️ **实现必须默认给出分档**（哪怕部署方什么都没配）。部署方可以**显式**用一个全局上限
  覆盖掉全部分档（本项目 Go 实现的 `WEAVE_ASSET_MAX_BYTES` 就是这种「显式覆盖」），
  但**默认路径不许退化成单一阈值** —— 那会让视频在默认部署里根本传不上去。
  上表的数值是**默认值**，不是契约常量。
- ⚠️ **判定时机**：体积检查排在类型判定**之后**（顺序见 R5 开头）⇒ 这时 `kind` 已确定，
  才能选中正确的档位。**不要**把体积检查提前到魔数之前 —— 那会让所有类型共用一个上限。
- ⚠️ 实现若还有「请求体硬上限」这一层（HTTP 层），它**必须 ≥ 最高档位**；
  否则视频会先被 413 挡住，永远走不到 `too_large`（那是另一条错误路径，客户端会读错码）。

## R7 EXIF 剥离

- 图片入库前**必须剥离 EXIF**（含 GPS 定位信息）。
  ⚠️ **只对 `image/*` 生效**：视频 / 音频**原样存储、不剥元数据**
  （mp4 的 `moov`/`udta`、mp3 的 `ID3` 都可能含设备与定位信息）。
  这是 v0.4.0 明确接受的**已知弱点** —— 剥离它们需要容器级重写，且
  「改过的视频还能不能播」比图片脆弱得多。要收紧 ⇒ 属 **major** 变更。
- ⚠️ **剥离后图像数据一个字节都不改** —— 不重新编码、不重采样。
  - 文件本来就没有 EXIF ⇒ **原样返回**（避免画质损失与体积变化）。
- ⚠️ **实现口径（按格式分叉，v0.2.0 明确）**：

  | 格式 | EXIF 载体 | 剥离方式 |
  | --- | --- | --- |
  | JPEG | APP1 段（payload 以 `Exif\0\0` 开头） | **只摘掉该段**；其余段与熵编码数据**逐字节原样搬运** |
  | PNG | `eXIf` chunk | **只摘掉该 chunk**；其余 chunk 原样 |
  | WebP | RIFF 容器里的 `EXIF` chunk | **只摘掉该 chunk**，并同步 RIFF 长度字段与 VP8X 的 EXIF 标志位；**VP8/VP8L 图像块不动** |
  | 其它（如 GIF） | 无 | 原样返回 |

- ⚠️ 剥离范围**仅限 EXIF**：JPEG 的 APP1 `Exif\0\0` 段、PNG 的 `eXIf` chunk、WebP 的 `EXIF` chunk。**XMP / IPTC / PNG 的 tEXt / iTXt 等其它元数据不在剥离范围内**；需要连它们一起去掉的部署方应在上传前自行处理。
- ⚠️ **这不是「重新编码后再比较」**：实现必须做**容器手术**（只搬字节，不解码再编码）。
  标准库的 `Encode` 会重排量化表 / 哈夫曼表 / 色度采样 ⇒ **必然改字节**，不满足本规则。
- **验收**：契约向量 `exif-gps-jpeg` 断言 `pixel_bytes_identical` ——
  剥离后文件的「图像数据段」（JPEG 的 SOS 之后 / PNG 的 IDAT / WebP 的 VP8·VP8L 块）
  必须与原始文件**逐字节相同**。
  （只断言「不含 EXIF」是**证伪不了**「是否重新编码」的 —— 那条弱断言会被重编码的实现蒙混过关。）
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

> **适用范围（v0.10.0 明确）**：下面四条只约束**本地盘驱动**。对象存储驱动**没有权限位、也没有目录**，
> 拿这四条去要求它是不可能的义务；它的等价要求见本节末尾。

- 文件 **0640**，目录 **0750**（POSIX）。
- 存储根**不在 web 根之下**，由服务端挂静态路由。
- ⚠️ **目录列表一律 404**：请求目录 ⇒ 404，不返回任何列表。
- 上传目录**不得**被 Web 服务器解析为脚本（PHP/ASPX 等一律禁）。

**对象存储驱动的等价要求**：

- 凭据只授予**该桶**的读写权限，且只出现在服务端配置里（不进仓库、不下发到浏览器）。
  ⚠️ **这条无法由服务自查**（服务不知道自己的 AK 还有别的什么权限）⇒ 属部署方核对项，不进 `deployment_checks`。
- 桶的访问策略与防盗链（Referer 白名单）由**部署方**配置；⚠️ **白名单为空等于桶完全公开**。
  ⇒ 落 `dc-bucket-acl` / `dc-bucket-referer` 两条部署期检查；另由 `dc-storage-roundtrip`
  （写入 → 读回 → 删除探针对象）与 `dc-storage-config`（按当前配置构造驱动）覆盖「这个部署真的可用」，
  `dc-bucket-audit` 兜底「自检本身没跑成」。
- 媒体字节不经服务时，`Content-Type`、文档类的 `Content-Disposition`、`Cache-Control` 必须在
  **写入对象时**固化 —— 302 之后服务不再经手字节，运行时补不了这几个头。
  ⇒ 由驱动的一致性测试覆盖（`Content-Type` / 附件头），不进 `deployment_checks`。

## R11 关键词检索

- 扫 `filename` 与 `alt` 两列，**不归一化**（媒体名不是检索文本，不做分词、不去标点）。
- 匹配方式 `LIKE '%词%'`，**大小写不敏感**。
- ⚠️ 通配符 `%` / `_` **不转义** —— ULID 与 `YYYY/MM` 路径里都不含这两个字符，命中无歧义。

## R12 URL 形态

- 服务返回**相对路径**（如 `/media/2026/11/01J8ZQ....jpg`）＋ 可选 `base_url`。
- ⚠️ **资产记录里不存绝对域名** ⇒ 服务换域名 / 换 CDN 不影响已发布内容。
- 拼接责任在调用方（宿主页面 / 面板）。

## R13 素材文件夹路径

- `folder` 是资产的**逻辑归类路径**，**不参与寻址** —— 落盘位置仍只由 R1 决定（`YYYY/MM/<ULID>.<ext>`）。
  改文件夹**不改** `url` ⇒ 已发布内容不会失效（与 R2 同一条理由）。
- 规范化顺序固定（一条链上做完，不许各实现自己发明顺序）：
  1. `\` 统一替换为 `/`；
  2. 去掉首尾 `/`；
  3. 按 `/` 切片后**丢弃空段**（`a//b` ⇒ `a/b`）；
  4. 每段去掉首尾空白，再去掉首尾的点；**去掉后为空的段一并丢弃**
     （因此 `./`、`..` 会**消失**而不是报错 —— 文件夹不参与寻址，丢掉比报错更省事；
     例如 `\a//b/./c/` ⇒ `a/b/c`）；
  5. 校验：段内**含控制字符或零宽字符**（`U+200B`–`U+200D`、`U+FEFF`）⇒ `invalid_request`；
  6. 段数 **≤ 8** 段、每段 **≤ 64 rune**（规范化之后按段数）。
- 空串 = **根**（不属于任何文件夹）。
- **大小写敏感**：`Photos` 与 `photos` 是两个不同的文件夹。
- 不合法 ⇒ `invalid_request`，`detail.reason` 取：
  `invalid_folder_path`（含控制字符 / 零宽字符）、`folder_too_deep`（超段数）、`folder_segment_too_long`（超段长）。
- ⚠️ **文件夹不进存储路径**：换本地盘 / S3 / OSS 都不改变这一条（对象存储本来也没有目录，
  key 是扁平字符串，`/` 只是字符）。

## R14 文件夹操作

- **创建**：`POST /folders`，body `{ "path": "a/b" }`，返回 `{ path, created }`，状态码 `200`。
  - **幂等**：已存在 ⇒ `created: false`，**不是** 409 —— 宿主的上传流程会把「目录已存在」当正常路径。
  - **隐式建祖先**（`mkdir -p`）：创建 `a/b` 时若 `a` 不存在，一并创建。
- **上传时带 `folder`**：目标文件夹不存在 ⇒ **隐式创建**（与创建同一条 `mkdir -p` 口径）。
- **删除**：`DELETE /folders?path=a/b`，**只允许删空文件夹** ——
  有直属资产、或有任何子文件夹 ⇒ `409 folder_not_empty`。
  ⚠️ **不做级联删除**：一次点击删掉 N 个可能正被正文引用的资产，而**引用检查属宿主**
  （`auth.md` §6 / D8），服务看不见引用。
- **移动资产**：`PATCH /assets/{id}` 的 `folder` 字段。
  - 只改 `folder`：**不动** `storage_path`、**不动** `url`（R2 / R12）。
  - 目标文件夹不存在 ⇒ `invalid_request`（`detail.reason = folder_not_found`）——
    ⚠️ 与上传的「隐式创建」刻意不同：上传是一次新写入，移动是改既有记录，
    移动到一个拼错的目录应当报错而不是悄悄造一个空目录。
- **改名 / 移动文件夹本身**：v1 **不做**（要批量改所有后代路径），属后续版本。
- **授权**：目录前缀授权（令牌 claim `folder`）**按 `storage_path` 判**，与资产的 `folder` 无关。
  - 移动本身**不改** `storage_path` ⇒ 移动不能把资产挪出（或挪进）授权范围，判定结果不变。
  - ⚠️ 但「移动 / 改名 / 删除」这些**写操作本身**同样要求资产在授权目录内 —— 判定口径见 `auth.md` §6.1（v0.6.1：此前写路径完全没有判）。

## R15 分页与排序

- `limit` ＋ **二选一**：`cursor`（游标）或 `offset`（偏移）。
  - 两者**同时出现** ⇒ `invalid_request`（`detail.reason = cursor_offset_conflict`）。
  - `offset` 必须是 `>= 0` 的整数。
- **排序由两个白名单参数决定**（v0.6.0），**不接受任意列名**：
  - `sort ∈ {created_at, filename, byte_size}`，缺省 `created_at`；
  - `order ∈ {asc, desc}`，缺省 `desc`；
  - 只给 `order` 不给 `sort` ⇒ 对缺省字段 `created_at` 生效（`created_at asc`）。
  - **白名单外 ⇒ `invalid_request`**（`detail.field = "sort"` / `"order"`）。
    ⚠️ 不静默回退默认值 —— 拼错 `sort=sise` 却拿到「看起来正常」的列表，比报错更难查。
- `filename` 一律按 **UTF-8 编码字节序**比较（等价 SQLite `COLLATE BINARY`）：
  - 大小写敏感（`A` < `a`）；
  - 中文按码点字节序，**不是拼音序**；
  - 空 `filename` 按空串参与排序（排在最前）。
  ⚠️ 不许用 locale collation / 拼音 / 大小写折叠：同一条向量在不同语言实现上会给出不同顺序，
  契约就不可复现了。
- **排序必须确定**：`<排序列> <order>, id <order>`（同值行靠 `id` 同向定序）。
  ⚠️ 不加 `id` 兜底 ⇒ 同纳秒入库 / 同体积的两条会在翻页时**重复或漏掉**。
  缺省排序即 `created_at DESC, id DESC`（0.5.0 行为，不变）。
- **`cursor` 只适用于缺省排序**：游标编码的是 `created_at DESC` 下的位置。
  - `cursor` ＋ `sort` 或 `order` **偏离缺省**（即 `sort` 存在且 ≠ `created_at`，或
    `order` 存在且 ≠ `desc`）⇒ `invalid_request`（`detail.reason = sort_cursor_conflict`）。
  - 显式给 `sort=created_at&order=desc` 配 `cursor` ⇒ **合法**（与缺省等价，不报错）。
  - 自定义排序请用 `offset`。
- `total` = **同一组筛选**下的资产总数（**文件夹不计入**）。排序与分页都不改变 `total`。
- `offset` 超出总数 ⇒ 返回空 `items`，`total` 照常。

## R16 文件夹列表

- `GET /folders?parent=&kind=`：返回 **parent 的直接子级**（不含更深层，也不含 parent 自己）；
  `parent` 缺省 = 根。
- `kind` 与 R3 同口径（可多值、或关系）。给了 `kind` ⇒
  - 只返回**子树内存在匹配资产**的文件夹（即 `asset_count > 0`）；
  - `asset_count` = 该文件夹**子树内**匹配 `kind` 的资产数（**不是**直属数）。
    ⚠️ 算直属数会让「图片全在子文件夹里」的父目录显示 0 并被误藏 —— 这是刻意的取舍。
- 未给 `kind` ⇒ 返回全部直接子级，`asset_count` = 子树内资产总数。
- 每项还带 `folder_count`（直接子文件夹数），界面用它判断「能不能删」。
- 排序：`path` 升序（字节序）。
- v1 **不分页**：`limit` 默认 200、上限 500，超出时按顺序截断并返回 `truncated: true`（不静默）。

## R17 alt 长度上限

- `alt`（替代文本）最多 **1000 个 rune**（Unicode 码点，**不是字节**）：
  1000 个汉字（3000 字节）合法；1001 个 rune（不论是什么字符）超限。
- 超限 ⇒ `invalid_request`，`detail.field = "alt"`、`detail.max_length = 1000`、
  `detail.actual_length` = 实际 rune 数。
- 适用：`POST /assets` 的 multipart `alt` 与 `PATCH /assets/{id}` 的 JSON `alt`。
- 缺省 / 空串不受影响；展示名 `filename` 的长度口径见 R9（255 rune），两者互不替代。
- ⚠️ **`PATCH` 的 `null` 不等于清除**（v0.8.1 写清）：`{"alt": null}` 与「不提供 `alt`」等价 ——
  保持原值、也不报错。要清空必须传**空串** `""`（空串会原样落库；`null` 会被 `COALESCE` 跳过）。
- ⚠️ 判定必须在**副作用之前**：上传在隐式建目录 / 写盘之前、改库在动库之前 ——
  超长请求不留任何痕迹。
- ⚠️ 1000 是**契约常量**：改这个数等于改判定语义（`README.md` §5 ⇒ major）。

---

## 规则 → 契约测试向量对照

`testdata/cases.json` 里每条用例都带 `covers` 与 `decider`。**每条规则至少有一条用例，其 `decider` 就是这条规则**：

| 规则 | 探针（用例 id） | 断言要点 |
| --- | --- | --- |
| R1 落盘名 / 目录 / 扩展名归一 | `storage-name-normalizes-ext`（ULID ＋ `.jpeg`⇒`.jpg`）＋ `storage-dir-is-utc-ym`（`YYYY/MM`） | 落盘名形状 `<ULID>.<ext>`、目录 `YYYY/MM`、`.jpeg` 归一成 `.jpg` |
| R2 展示名与寻址分离 | `rename-keeps-url` | 改展示名后 `url` 不变 |
| R3 类型从 mime 推导 | `kind-derived-from-mime` ＋ `kind-video-from-mime` ＋ `kind-audio-from-mime` | 图片⇒`image`、文档⇒`document`、mp4⇒`video`、mp3⇒`audio` |
| R3 筛选可多值（「或」） | `list-kinds-union` | `kind=video,audio` ⇒ 两类都返回；`image`/`document`/空 各自的 total 也一起锁 |
| R4 白名单（含 SVG 显式拒） | `ok-png` / `ok-jpeg` / `ok-pdf` / `ok-mp4` / `ok-webm` / `ok-mp3` / `ok-wav` / `ok-ogg`（放行）＋ `evil-svg`（`svg_not_allowed`） | 同一条规则、相反结论 ⇒ 证明有分辨力 |
| R5.1 魔数 | `fake-png` ＋ `empty-png` ＋ `fake-mp4` ＋ `mkv-as-webm` | `unsupported_type`（**不是** `corrupt_image`） |
| R5.2 二次解码 / polyglot | `polyglot-png` | `corrupt_image`（魔数过、解码败） |
| R5.3 文档魔数 | `fake-pdf` ＋ `fake-doc` | `unsupported_type` |
| R5.4 视频/音频只验魔数 | `video-not-decoded` | 只有魔数、**不可播放**的 mp4 也被接受（这就是规则语义） |
| R6 体积 | `too-large` ＋ `video-too-large` | 用 `max_bytes` 覆盖阈值；图片与视频**两个档位分别**验证 |
| R6 按 kind 分档 | `video-too-large` ＋ `too-large` 的对偶 | 同一个 `max_bytes` 下，图片被拒而视频放行 ⇒ 证明选对了档位 |
| R7 EXIF 剥离 | `exif-gps-jpeg` ＋ `webp-no-exif-kept` ＋ `webp-exif-stripped` | 输出**不含** EXIF、GPS 消失、仍可解码，且 **`pixel_bytes_identical`＝图像数据逐字节未变** |
| R8 sha256 | `sha256-recorded` | `sha256_present` |
| R9 文件名清洗 | `dirty-filename` | `../../evil.png` ⇒ `evil.png`；控制字符被删 |
| R11 关键词检索 | `keyword-search` | 大小写不敏感 ＋ alt 列参与 |
| R12 URL 相对化 | `relative-url-only` | `url` 以 `/` 开头、不含域名 |
| **R13 文件夹路径规范化** | `folder-path-normalized` | `"\a//b/./c"` ⇒ `a/b/c`；超段数 / 非法段 ⇒ `invalid_request` ＋ `detail.reason` |
| **R14 文件夹操作** | `folder-create-idempotent` ＋ `folder-delete-nonempty` ＋ `asset-move-keeps-url` ＋ `folder-implicit-on-upload` | 幂等创建（`created` 两次不同）、非空拒删（409）、移动后 `url` / `storage_path` 不变 |
| **R15 分页** | `list-offset-pagination` ＋ `list-offset-cursor-conflict` | offset 切片与 `total` 对得上；`offset`＋`cursor` 同时给 ⇒ `invalid_request` |
| **R15 排序**（v0.6.0） | `list-sort-default-created-desc` ＋ `list-sort-filename-bytes` ＋ `list-sort-byte-size` ＋ `list-sort-invalid` ＋ `list-order-invalid` ＋ `list-sort-cursor-conflict` | 缺省序不变；`filename` 按**字节序**（`A` < `a`、中文非拼音）；`byte_size` 序；白名单外 ⇒ `invalid_request{field}`；自定义排序配 `cursor` ⇒ `sort_cursor_conflict` |
| **R16 文件夹列表** | `folders-list-kind-aware` | 只返直接子级；`kind` 感知的**子树**计数；`folder_count` |
| **R17 alt 长度上限**（v0.7.0） | `alt-at-limit`（1000 rune 多字节 ⇒ 接受）＋ `alt-too-long`（1001 rune ⇒ 拒） | 按 **rune** 计（1000 个汉字＝3000 字节也合法）；超限 ⇒ `invalid_request{field:alt, max_length:1000}`；被拒后库里无记录 |
| **R10 落盘权限 / 目录 404** | ⚠️ **部署期检查**（`cases.json` 的 `deployment_checks`） | API 看不到文件权限 ⇒ 不在 API 用例内；由实现提供的自检命令覆盖 |
| **auth.md §6.1 目录前缀（读写）**（v0.6.1） | ⚠️ **实现测试**（不是向量）：`server/pathscope`、`server/auth` 的边界用例 ＋ `server/httpapi/authz_test.go` | 越界读 / 改名 / 删除 ⇒ 404 且资产未变；越界上传 ⇒ 403 `outside_scope`；`2026/1` 不放行 `2026/11/…`。⚠️ 向量 runner 是白盒的（ADR-0001），没有令牌概念 ⇒ 这条无法表达成向量 |
| **D1 派生图档位与命名** | `derivative-naming-and-tiers` | 同目录同词干 `<词干>_<宽度>.<扩展名>` |
| **D2 只缩小不放大** | `derivative-not-upscaled` | 源图比最小档位还小 ⇒ 一档都不生成 |
| **D3 转码例外（WebP⇒PNG）** | `webp-derivatives-are-png` | WebP 原图的派生图输出 PNG（纯 Go 编不出 WebP） |
| **D4 派生图只对图片** | `video-no-derivatives` | 视频入库后 `derivatives` 为空、`state=ready`、无 `derivative_error` |
| **R7 的 WebP 一半** | `webp-no-exif-kept` ＋ `webp-exif-stripped` | 没有 EXIF ⇒ 原样返回；有 EXIF ⇒ 剥掉 EXIF 块且 **VP8 图像块逐字节不变** |

⚠️ **三条纪律**：

1. **每个用例在干净环境里独立跑**（空库 + 空存储）—— 否则 `total` 之类的断言会互相污染。
2. **反向控制**：删掉某条规则后，**它自己的探针**必须变红。
   若删掉某条规则却没有用例变红 ⇒ 那条规则**从未被证伪** ⇒ 探针失效，必须补。
   ⚠️ 「恰好只有它红」在**结构性依赖**下不成立（如 R4 白名单是所有接受路径的必经关卡 ⇒ 关掉它会让所有被接受的用例都红）——
   这属于**耦合**，不是探针失效；但每条规则**必须有一条专属探针**（`decider` 指向它）。
3. **改动样本 ⇒ 重跑 `gen` ＋ `verify`**（哈希不变才是可复现）；改了 `cases.json` ⇒ 同步本表（文档与向量不许脱节）。

