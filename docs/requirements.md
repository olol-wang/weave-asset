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
| F10 | 存储驱动单活切换（本地盘 / 阿里 OSS / 华为 OBS；托管走 302，见 ADR-0007） |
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

**存储驱动接口**（唯一值得抽象的地方）：`put / open / delete / stat / list` ⇒ 本地盘与两家对象存储各一份，
业务代码只认接口；对象存储额外实现一个**可选能力**「直取地址」（302 的目标），本地盘不实现。
⚠️ `createPresignedPut`（客户端直传）**不在**这个接口里，属 v2 —— 直传会把「校验前字节已落盘」变成新问题。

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
| A4 | 面板只依赖 HTTP API —— 换一个假后端也能工作 · ✅ 假后端跑 108 条 DOM 断言；另有 `integration.spec.ts` 打**真 Go 服务**（上传 → 列表 → 选中 → 按回传的相对路径取到媒体字节 200，51 passed） |
| A5 | weave-editor 带 `pickAsset` prop，内核里能选到素材库里的图 · ✅ **已完成**：内核接缝（`b039948`）＋ 面板 0.4.0（`af6d8d5`）＋ weave-editor 的 `/asset-picker` 演示页真浏览器验收 —— 图片入口只列图片、媒体入口只列视频/音频、面板主题跟随编辑器、选中后回填并插入 `<img>` / `<video>` |
| A6 | cms-kny 接入后，编辑器里能选到素材库图，且存量媒体不受影响 |
| A7 | **与 cms-kny 的差异已显式登记**（`spec/provenance.md`）**且 cms-kny 现有测试继续全绿**（v0.2.0 改写：原「字节级一致」已被证伪 —— cms-kny 对 JPEG/PNG/GIF 是重编码，weave-asset 按 R7 走保字节） |
| A8 | **R10 的三条部署期检查在 Linux 上全部通过**（落盘文件 0640 / 目录 0750、请求目录 404、上传目录不被当脚本执行）—— 由实现提供的自检命令执行（`weave-asset doctor`），**Windows 上必须显式 SKIP 而非假绿** |

## 10. 里程碑

| 阶段 | 内容 | 状态 |
| --- | --- | --- |
| S0 | `spec/` 契约包（含契约测试向量） | ✅ 已完成并推送（v0.1.0 → **v0.6.0**） |
| S1 | Go 实现（对照 spec 写，跑 testdata 自证） | ✅ **完成** · A1 **53/53 绿** ＋ A2 **36 变异全证伪**（Windows 与 Linux 一致）· R10 三条部署期检查在 **Linux 全过** · **已在阿里云 ECS 真机部署并跑通真实上传**（容器内 doctor 3/3）· spec **v0.5.0** |
| S2 | 选择器面板 | ✅ **已落地并发布**（20 张票全 resolved：`web/` 自定义元素 + lit 3，ESM ＋ IIFE ＋ `.d.ts`）· 假后端 87 条 ＋ 真后端联调 1 条 ＋ 真浏览器跨源验收 · npm **`@juzee/weave-asset-picker@0.4.0`**（`npm stage publish` → 浏览器批准；直发被 `E_STAGE_REQUIRED` 挡）· 后续版本见 S5 |
| S3 | weave-editor 加 `AssetPickerHandler` / `pickAsset` prop（**另一个仓**） | ✅ **内核侧完成并推送**（`b039948`，门禁全绿：types 0 错误 / 563 条 DOM 断言 / locale 12+6 条 / theme / print）· 未发版 |
| S4 | cms-kny 接入（第一个消费方） | ⬜ |
| S5 | 素材管理器（**0.5.0**）：逻辑文件夹 + 页码分页 + 文件/文件夹上传 + 管理动作 | ✅ **代码完成**（47 向量 / 32 变异 —— **0.5.0 时点**的数字，当前 **55 / 37** 见 §14 / **108** 面板断言全绿 ＋ 真浏览器逐项验收）· **已发布 `@juzee/weave-asset-picker@0.5.0`**（当时为 `latest`，干净目录安装逐文件 SHA256 一致） |
| S6 | 面板收尾：跨页切图 / 上传取消与重试 / **排序（0.6.0）** / **撑满视口 ＋ 文案口径改「文件管理」** | ✅ 前三项已提交（`c355898` / `02bfdca`）；**撑满与文案完成**（**118** 面板断言全绿 ＋ 真浏览器验收：满屏 1299×1259 贴边、退出精确还原、关掉重开不残留）· 跨源下载文件名留待 0.7.0 |
| S7 | **多设备适配**：盒模型基线 / `dvh` ＋ 安全区 / 触控目标 / 连续网格轨道 / 窄屏分类条 / 长文件名不挤爆工具栏 → 后续按同一标准继续收：**已选动作条分行** / **顶栏图标化**（≤560）＋ 搜索独占行收到 ≤480 / **预览工具条挪到图下** / **空态给上传入口** / 删除按钮减重（非文字对比 3:1 是下限） | ✅ **完成**（**118** 面板断言全绿 ＋ 真浏览器矩阵：容器 320→1440 十档、模态 320×568 / 375×667 / **667×375 横屏** / 1280×900、触控分支用 `hasTouch` 独立上下文复核；横向/纵向溢出全为 0，横屏下分页不再被裁。顶栏行数：320/375/430 两行、481–560 **一行**；预览标题栏 96 → **38** 且内部滚动 0。**第三轮取证审计**（Playwright 真改视口 ＋ `emulateMedia`，非纸面推断）再补三处：**forced-colors 下选中态与当前分类**（原选中卡与未选中的 border/bg 计算值**完全相同**，只剩 20px 对勾；现补 `SelectedItem` 2px 内轮廓）／**`.folder__del` 焦点环**（原落回 UA `0.67px auto`，现 2px accent，与其余控件一致）／**触屏类型标签被 30px 预览按钮压住**（实测相交 2×15px，音频/文档/视频三卡全中 → 现清出 3px；占位卡在触屏上不再显示重复的扩展名徽标）。**待决**：宿主给足高度时 `.shell` 仍只 360px 高（`min-height` 决定，实测 1440×900 下下半屏留白）—— 改它等于改宿主布局契约，未动。**图标轨阈值 720 → 560**（2026-11-22 定位）：原规则下 561–720 这一档的侧栏标签与折叠按钮**同时**是 `display:none` ⇒ 既没有文字、也没有展开入口（触屏没有悬停，`title` 等于不存在）；而 768 的模态宽 707，放 176px 带文字侧栏后内容区仍有 ~500。改后实测：容器 576 → 176 带文字 ＋ 可折叠 ＋ 搜索独占一行（顶栏 83）；616 / 636 → 顶栏回到一行 47（计数让位）；683 → 一行 47 且计数保留；≤560 仍是 52px 图标轨、≤520 仍是底部图标条；各档横向溢出 0） |
| S8 | **架构评审收口（spec 0.6.1）**：① 目录前缀授权收成 `pathscope` ＋ `auth.Scope`，**写路径也判**（越界删改 ⇒ 404、越界上传 ⇒ 403）；② 媒体托管改流式（`Driver.Open` ＋ `http.ServeContent`，Range / 304 / `immutable` 缓存）；③ 弹层层序显式化（`data-layer` ＋ `LAYER_ORDER`）与焦点环绕纯函数化；④ 派生图队列补停机语义（drain 不丢、幂等 Stop、补扫 pending）；⑤ 面板样式表独立成 `src/styles.ts`（element.ts 4486 → 2839 行），并把 D20 的「响应式必须留在末尾」从注释变成测试 | ✅ **完成** · Go 5 包绿 ＋ **契约 53/53** ＋ **反向控制 36/36** · 面板 **134 passed ｜ 1 skipped** ＋ typecheck / build 绿。四处都做了**反向对照**：拆掉校验 ⇒ 恰好那一组红；退回裸前缀 ⇒ 边界用例红；忘了 `data-layer` ⇒ 层标记断言红；不 drain ⇒ 停机测试红（`pending`）。C4 另做**真浏览器逐像素比对**：1280 / 375 / 320 / 预览零差异，768 差 8 个像素（0.0012%，卡片描边抗锯齿），度量全等 |
| S9 | **派生图自己守内存（spec 0.6.1 补 §7.1）**：`derive.Generate` 加 ctx ＋ 解码前的像素闸（`DecodeConfig` → 超限直接拒）；`media` 的上限改为引用 `derive.DefaultMaxPixels`（两处不再各写一份）；补扫路径（不经过上传校验）也有闸 | ✅ **完成** · `derive` 覆盖率 **0% → 69.1%**（8 条用例）。反向对照：关掉闸 ⇒ 巨图测试报 `png: invalid format` 而非 `ErrTooManyPixels`；删掉解码前的 ctx 检查 ⇒ 取消信号被像素闸先撞上（测试红）。`media` 侧新增「存储里直接躺一张 20000×20000 的头」的补扫用例：记 `derivative_failed`、不产出派生图、不崩 |
| S10 | **窄屏两处观感问题（v0.6.1）**：① 宿主给高度时面板不撑满（元素 1000px，只画到 608px，**392px 是元素内部空白**，底部分类条悬在半空）；② `.content` 的 **16px 原生滚动条**在手机形态下比卡片间距还显眼 | ✅ 完成 · 高度改成「宿主给就撑满、不给就按内容」（`.shell` height:100% ＋ `.layout` flex:1 ＋ max-height:100%）；滚动条 10px ＋ 主题色，**触屏与 ≤560 不画**。实测：宿主 1000 ⇒ 空白 0（原 392）；390 / 484 宽 scrollbar 0；1280 可滚时 10px（原 16）。`styles.spec` 另加「CSS 内容里不许有反引号」守卫（注释写反引号会静默闭合模板，这个坑踩过三次） |
| S11 | **评审剩余项收口（v0.6.1）**：① JWT 两个加固开关补探针；② 矮容器不再溢出；③ Go 纳入推送门禁；④ `api.ts` 补直接单测 | ✅ 完成 · ① 摘掉 `WithValidMethods` 后 `TestVerifyRejectsOtherHMACAlgorithms` 红（HS512 同密钥被放行），摘掉 `WithExpirationRequired` 后 `TestVerifyRequiresExp` 红（缺 exp 通过）—— 改前这两行同时摘掉 7 个包仍全绿；`auth` 覆盖率 **23.8% → 81.0%**。② `.layout` 的 `min-height: 360px` 改 `min(360px, 100%)`：视口 900 / 宿主 280 时原溢出 **80px**，现 280–1000 全等于宿主、溢出 0，`auto` 仍按内容。③ `scripts/steps.mjs` ＋ `gate.mjs`：pre-push 从 3 步变 6 步（＋Go build/vet/test），另加 `check-release.mjs` 跑契约 53 ／ 变异 36。④ `api.spec.ts` 14 条；反向对照把 `folder !== undefined` 改回真值判断 ⇒ 恰好 2 条红 |
| S12 | **供应链收口（审计 F-05 / F-06）**：Go 工具链钉到 1.27.4、面板 devDeps 清掉全部 advisory、版本下限进推送门禁 | ✅ 完成 · `go.mod` 加 `toolchain go1.27.4`（本机低于它时 GOTOOLCHAIN=auto 自动取），Dockerfile `golang:1.27-alpine` → **`golang:1.27.4-alpine`**（浮动 tag 会在重建时漂移）。`govulncheck` 结果 **1 vulnerability → No vulnerabilities found**。面板 vitest 3.2.7 → **5.1.1**、happy-dom 20.14.6 → **21.0.4**：`pnpm -C web audit` **7 条（2 critical / 2 high / 3 moderate）→ 0**，tinypool 已出树，**152 断言无 breaking**。新增 `scripts/check-supply-chain.mjs`（纯本地、毫秒级）⇒ pre-push **7 步**；四条反向控制（浮动 tag ／ 缺 toolchain 行 ／ 声明回退 ／ 锁文件回退）各自恰好变红，「声明」与「锁文件」互不连带 |
| S14 | **面板无障碍与 state 消费（审计 F-16 / F-17 / F-24）**：选中态对读屏可见、pending 不用原图、上传菜单可键盘操作 | ✅ 完成 · 网格改 **`role=grid` ＋ `gridcell`**（`aria-selected` / `aria-multiselectable` 只在 grid/listbox 这类角色上生效，挂在 `<button>` 上读屏听不到）；`gridcell` 补 Enter/Space 选中；预览入口改真 `<button>` ＋ roving tabindex（整张网格只有一个在 Tab 顺序里）。`state=pending` 且无 320 缩略图 ⇒ 「处理中」占位、**不拉原图**（3M 带宽下这是首屏差别）；`derivative_error` 显示失败角标。上传菜单项改 `menuitem` 按钮（`:focus-visible`），补 **Esc 收起并还焦点** 与**点外收起**（document capture）。反向控制：退回 `role=list` ⇒ 2 条红；退回旧 `thumbnailOf` ⇒ 1 条红；去掉 Esc/点外 ⇒ 2 条红。面板 152 → **164 passed ｜ 1 skipped** |
| S13 | **审计 Tier-2 收口（F-07 / F-09 / F-10 / F-12 / F-13）**：契约语义、令牌 TTL、访问日志、TLS 示例、SQLite WAL | ✅ 完成 · spec 升 **v0.8.0（minor）**：`upload-url` 响应加 `mode:"read-only"`、`auth.md` §2.1 规定 `exp-iat ≤ 900s`。实现：`Verify` 对超长 TTL warn（同主体只警一次）、访问日志每请求一行且与 `asset audit` 共用 `request_id`（`X-Real-IP` 需 `WEAVE_ASSET_TRUST_PROXY` 显式开启）、SQLite 开 **WAL ＋ `synchronous=NORMAL`** 且连接池 8 —— 同机基准 **DELETE ≈1.4 ms/op → WAL ≈34 µs/op（约 40×）**。部署：nginx 补 443/HSTS/301 注释块 ＋「备案前只在内网用 :80」、备份口径补 `-wal`/`-shm`。⚠️ 顺带修掉执行器缺陷：`list-sort-default-created-desc` 依赖真实时钟 ⇒ 开 WAL 后连带红在 14/16 摇摆；执行器改注入严格递增时钟，连跑 3 次稳定 14（与 HEAD 一致） |
| S15 | **面板 `element.ts` 拆分（审计 F-15）**：2839 行的单文件按「上传队列 / 列表数据源 / 预览」三块搬进 `ReactiveController` | ✅ 完成 · 三步各自跑门禁：① `upload-controller.ts`（上传队列 ＋ `folders.ts` 路径工具）② `list-controller.ts`（资产列表 ＋ 文件夹子级 ＋ 代际号防竞态）③ **预览收窄成 `preview-zoom.ts` 纯数学**（`clampZoom` / `fitPreviewSize` / `previewImgStyle`）—— 预览的状态只有四个字段，却每个动作都要读 `shadowRoot`、`tiles`、`goPage()` ⇒ 搬进 controller 会把耦合面做得更大，负收益；能独立的是数学，而它正好是唯一没被测到的部分（happy-dom 的 `clientWidth` 恒为 0，`measurePreview` 每次都早退）。状态搬进 controller 后用**同名 getter 薄代理**，模板一字未改（原估 ~70 处改名，实际 0）。⚠️ 拆分顺带撞出 **4 处探针失效**并补齐：删掉 `.then` 的过期响应判断、`finally` 的代际判断、文件夹块的代际判断、搜索态早退分支 —— 改前**全都照样绿**。根因：假后端只有「统一延迟」，先发的必然先回，「旧响应后到」这个真正危险的时序构造不出来。新增 `listDelayPlan`（逐次延迟，后发更短）＋ `settleAfter()`，四条反向控制现在各自恰好 1–2 条红；预览数学另有 4 条反向控制（去掉放大上限 / 去掉上限的下限保护 / 去掉 `max-*:none` / 去掉夹取）各自恰好变红。面板 164 → **177 passed ｜ 1 skipped**；真浏览器复验：进文件夹、reload、预览 150% 时内联尺寸 = 基准 733×550 × 1.5 |
| S16 | **审计 LOW 批次一（F-19 / F-20 / F-21 / F-25）**：媒体 URL 白名单、`io.ReaderFrom`、HTTP 超时、宿主取令牌失败的口径 | ✅ 完成 · ① `mediaUrl()` 以前是「不以 `/` 开头就**原样放行**」，而返回值会进 `<a href>` ＋ 程序化 `click()`（下载）⇒ 一条 `javascript:` 的 `Asset.url` 就是一次可执行跳转；白名单抽成 `src/media-url.ts`（只放行站内绝对路径与 `http(s)`，**单独挡 `//host/x`** 这个协议相对形态），拒绝时降级成 `about:blank`（空串会让 `<img src="">` 去请求当前页）。② `statusRecorder` 补 `io.ReaderFrom` —— 包一层 writer 会静默丢掉 sendfile，每个媒体请求多一次用户态拷贝。③ `http.Server` 补 `ReadTimeout` / `WriteTimeout`（5 分钟，媒体流）、`IdleTimeout`（60s）、`MaxHeaderBytes`（1 MiB，与默认值相同但显式化），抽成 `newServer()` 便于断言。④ 宿主 `getToken()` 抛错不再被兜底成 `storage_error`，改报 401 `unauthenticated`（排障方向）。反向控制：退回「非空即放行」⇒ 3 条红；不挡协议相对 ⇒ 2 条红；去掉 `ReadFrom` ⇒ 1 条红；删两条上限 ⇒ `TestNewServerLimits` 红（行为测试另有分辨力：上限调到 64 KiB 时 16 KiB 头不再被挡）；去掉 `unauthenticated` 翻译 ⇒ 2 条红。面板 177 → **187 passed ｜ 1 skipped** |
| S17 | **`PATCH alt` 的清除口径写清（审计 F-22）**：`null` 不等于清除 | ✅ 完成 · spec 升 **v0.8.1（patch，措辞澄清）**：`openapi.yaml` 的 PATCH 请求体与 `rules.md` R17 都写明 `{"alt": null}` 与「不提供」等价（保持原值、不报错），**要清空传空串 `""`**。判级依据：schema 仍是 `type: string`，`null` 从来不是合法值（§5「patch = 措辞澄清，不改行为」）。覆盖：`server/httpapi` 的 `TestPatchAltNullKeepsValue` 走完「null 不改 → 空串清空 → 重读确认落库」三步；反向控制：把实现改成「null ⇒ 清空」⇒ 该测试红。面板版本随 spec 到 **0.8.1**（面板代码无改动） |
| S18 | **审计 LOW 收尾（F-23 / F-27）**：密钥卫生加固、死代码清理 | ✅ 完成 · **F-23**（用户拍板「先不轮换，只加固」）：新增 `server/.dockerignore`（排除测试 / 文档 / 本地产物 / **任何 `.env`·`*.pem`·`*.key`** —— `server/` 下当前没有密钥文件，这一层是给「以后有人放进来」的）；`cmd/token -secret` 保留但打警告（用 `flag.Visit` 判断是否显式传；会进 shell history 与 `ps`），`deploy/README` 的示例改成只靠 `WEAVE_ASSET_SECRET`，并补「轮换密钥」四步。⚠️ **密钥本身没有轮换**（会让存量令牌立即 401，用户决定暂不执行）；`.env` 在宿主机、`chmod 600`、未入库（`.gitignore` 的 `.env*` 覆盖）。**F-27**：删掉 4 个**零调用**的包装 —— `ensureDir`、`newVerifier`、`(*SQLite).hasColumn`、`(*SQLite).execAll`（保留事务内真正在用的 `hasColumnOn` / `execAllOn`）；`errInvalidCursor` / `Options.BaseURL` / `Options.RequestLog` 经确认**不是**死代码（F-03 / F-10 已接线）⇒ 不动 |
| S19 | **面板 0.9.0 · 多设备密度与手感（P0 五项 ＋ 收尾两项，2026-11-23）**：① 网格 cqi 参照从含侧栏的 `.shell` 改到 `.content`（具名容器 `shell` / `gridbox`），容器 561–700 的带文字侧栏 176 → 148；② 横屏（视口高 ≤480）紧凑外壳：模态撑满 `100dvh`、顶栏强制一行、分页去掉首末页、对话框改 margin；③ 单选动作条从面包屑行移到内容区底部的 sticky `.selection-bar`（与多选共用）；④ 触控目标分级 44 / 40 / 36（动作条图标 36、≤400 主按钮 36 ＋ 间距 2）；⑤ 预览舞台加 `touch-action: manipulation`，新增单指左右滑动切图与触屏文案（`zoomHintTouch` / `previewNavHintTouch`）；⑥ **顶栏单行化**：`.search` 换行基准 180 → 120（＝ min-width，换行按基准算）、删掉 561–604 的「搜索独占一行」、计数隐藏档 605 → 561 起、紧凑档上限 720 → 799 ⇒ 容器 521–1024 两种指针各扫 259 个宽度：顶栏恒为一行、无横向溢出、内容区高度恒定（细指针 728 / 粗指针 699）；⑦ **文件夹卡内容居中**（原贴顶，127×155 的卡下面空 45px → 上下各 36px） | ✅ 完成 · **列数不再「越宽越少」**：320→1440 扫描 2/3/3/4/4/4/4/4/4/4/5/7（原 560→5、600→4、640→3、768→3）；**横屏内容区** 844×390 **105 → 223**、667×375 **92.5 → 208.5**（触屏 177 / 162），顶栏 3→1 行；**选中不再跳动**：390 / 320 / 1024 选中前后 `.content` 的 top 与高度位移 **0**（原 390 实测 −62px）；触屏实测导航 48×44、上传 94×44、模态按钮 44、眼睛 / 删除 / 分页 36，动作条在 320 宽下六键一行 53px；预览滑动实测 1/15 → 2/15、纵滑不动、触屏文案正确（Playwright `hasTouch` 上下文，`pointer: coarse` 为真）。面板 **202 passed ｜ 1 skipped** ＋ typecheck / build / pre-push 全绿。**遗留**：640 附近瓦片随侧栏出现从 ~110 收到 ~88（列数不掉；52 → 148 的侧栏切换本身要 96px，属取舍不是缺陷）、加载骨架 / 弹层动效 / 手机分类条标签 / 滚动条按指针区分 / 计数回分页等 P1–P2 未动；**只改面板，无 spec / API 变更** |
| S20 | **版本口径对齐（2026-11-23）**：spec 从 0.8.1 跟到 **0.9.0**，契约零改动 | ✅ 完成 · `spec/README.md` §5 写着「**单仓单版本**：spec / 面板 / 服务共用一个版本号」，但面板的 **0.8.2**（窄屏选中动作条遮挡修复）与 **0.9.0**（多设备密度与手感）两个**纯 UI** 版本只升了 `web/package.json`，spec 停在 0.8.1 ⇒ 策略被绕了两次。处理方式：**不在 §5 开例外，而是让 spec 跟上** —— 状态行改 v0.9.0 ＋ 一条「契约零改动」记录（R1–R17 / 错误码表 / 55 用例 / 派生图口径与 v0.8.1 **逐字相同**）＋ §5 补一句「纯面板（或纯服务内部）改动也升共用版本号，spec 随后跟上；共用版本号**只增不减**」。`0.8.2` 不单独在 spec 里出现（无契约改动，已并入本版记录）。顺带修四处过期：`spec/openapi.yaml` 的 `info.version`（一直停在 **0.8.0** —— v0.8.1 改了 `PATCH` 描述却漏升）、`web/README.md` 发布前检查第 3 条「面板版本 **0.8.1**（与 spec 同步）」、根 `README.md` 的状态行（还漏列 0.8.2 / 0.9.0 未发布）与 `AGENTS.md` 的版本号。**代码零改动**：`server/` 与 `web/src/` 一个字没动 ⇒ 门禁数字不变（面板 202 passed ｜ 1 skipped、契约 55 ＋ 变异 37） |
| S21 | **全仓质量清理（`/simplify` 产出的 `refactor/quality-cleanup`，2026-11-23）**：重复的文案、分派与请求控制收口 | ✅ 完成 · 外部工具产出的分支（3 个提交、25 文件 ＋729/−602）经复核后**快进合并**，全量门禁绿（面板 **202 passed ｜ 1 skipped**、契约 55/55、变异 37 全证伪；IIFE 155.75 → **155.15 kB**）。行为面只有三处，都已核实：① **WebP 越界 EXIF 截断**是**恢复基线行为**（`091f5a6` 的旧实现按声明长度重建、尾随字节本来就被丢弃；分支中段的 exif 重写把它弄丢了），第 3 个提交补回并加 `exif_test.go` 回归测试 ⇒ 与 R7 不冲突、**不需要改 spec**；② `messages` 改成**按引用缓存**（宿主原地改同一个对象不再生效，README 已写明这条用法收窄）；③ Go 公开面收紧 —— 删 `storage.Driver.Exists` 与 `LocalDisk.Root()`，0.9.0 未发布、无外部消费者，代价为零。测试没有被放宽：`web/test/*` 一字未改，Go 侧只把公共搭建抽成 `newTestService` ＋ 新增 `TestMediaContentType`（钉住 png/mp4/webm/mp3/wav/ogg 的 Content-Type 与 pdf 强制下载） |
| S22 | **P0 发布工程收口（2026-12-02）**：样本行尾、OpenAPI 多值 schema、远程 CI、版本同步 | ✅ 完成 · spec 升 **v0.10.1（patch）**：`kind` 从单值 `enum` 改成逗号多值 `pattern`，API 行为不变。新增 `version.json` 与 `check-version-sync.mjs`，根文档/OpenAPI/cases/package 共用版本可机器校验；补 Linux CI 脚本与 Gitee Go 配置（Gitee Go 未开通，随后由 S23 的 GitHub Actions 取代）。`.gitattributes` 显式固定所有已用样本类型，干净 Windows clone 下 `gen` 不再产生行尾 diff |
| S23 | **公开主仓迁 GitHub（2026-12-02）**：module path、Actions、远端拓扑 | ✅ 完成 · 公开主仓改为 `github.com/olol-wang/weave-asset`，Go module path 改为 `github.com/olol-wang/weave-asset/server`；Gitee 保留为国内镜像。新增 `.github/workflows/ci.yml`，Node / Go 两个 job 复用 `ci-node.sh` / `ci-go.sh`，push main、PR main 与 `v*` tag 自动触发；删除未开通的 Gitee Go 工作流 |
| S24 | **Gitee 镜像自动同步（2026-12-02）**：GitHub Actions 单向推送 | ✅ 完成 · 新增 `.github/workflows/sync-gitee.yml` 与 `scripts/sync-gitee.sh`：`main` 与 `v*` tag 推送后自动同步，GitHub 是唯一日常写入口；Gitee 侧分叉会被强制覆盖，推送后再用 `git ls-remote` 校验 SHA。认证只通过仓库 Secret `GITEE_TOKEN` 注入临时 Git HTTP header；支持手动 workflow dispatch 补同步 |

## 11. 风险与已知弱点

| 风险 | 说明 | 缓解 |
| --- | --- | --- |
| **spec 零实现验证** | 规则是从 cms-kny 实现反推的，逻辑自洽但没被任何实现跑过 | S1 把它当假设去撞；撞出不一致 ⇒ 改 spec 升版本 或 改实现 |
| **跨语言漂移** | 各语言图像库能力不同（Go 编不出 WebP、Java 要拼插件） | 共享契约测试向量；派生图格式规则写死进 spec |
| **同步派生图慢** | 一次上传出 3 档图，低配机器上传变慢 | spec 允许 `sync`/`async`；N6 要求默认异步 |
| **文档只验魔数** | 伪 docx（只带 ZIP 魔数）能过 | v1 已知弱点，写进 spec 覆盖边界；收紧属 major |
| **媒体默认公开读** | 正文 `<img src>` 不带令牌 ⇒ 入库即公开可取 | 刻意取舍（auth.md §5）；要私有由部署方在 CDN 层做 |
| **双仓版本耦合** | 面板要内核有 `pickAsset` 才接得上 | 面板**本身不依赖内核**（耦合只在宿主那一层）⇒ 两者**分别发版**即可，不必同期；本仓 spec 已 **v0.10.1**，weave-editor 按**自身发布轨**走（不在此写死版本号，避免再过期） |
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
| D10 | **公开主仓 GitHub**（`github.com/olol-wang/weave-asset`），Gitee 仅镜像 | 公开才能 `go get` 零凭据 + npm 直接装；GitHub Actions 承接远程 CI 与 Gitee 单向同步 |
| D11 | 单仓单版本（spec / 面板 / 服务） | 避免「服务 0.2 对 spec 0.1」 |
| D12 | cms-kny **不迁存量**，新旧 URL 混排 | media 表还有 `legacy_wp_id`（ETL 幂等）、5 处引用检查 |
| D13 | 契约测试向量**每条规则配一条只能命中它的探针**（带 `decider`） | 否则探针恒假，规则从未被证伪 |
| D14 | **素材文件夹是逻辑路径**，不进存储路径（`YYYY/MM` 不动） | 物理目录会让已发布 URL 全裂（major），并把「换存储驱动」与「素材怎么归类」绑死；见 ADR-0005 |
| D15 | **管理操作留在同一个面板元素**，`allow-manage` 开门；删除**必须**宿主提供 `canDelete` | 两套 UI 90% 相同；引用检查属宿主（D8）⇒ 没有钩子就不渲染删除按钮；见 ADR-0006 |
| D16 | **分页用页码（`offset`）**；游标保留给已有消费方，两者互斥 | 界面要页码；`total` 本来就在契约里；纯游标无法跳页 |
| D17 | 文件夹**支持多级路径**（≤8 段 × 64 rune），但 **v1 不做改名 / 移动文件夹本身** | 多级让「文件夹上传保结构」成立；改名要批量改后代路径，收益低 |
| D18 | 弹窗**不能靠点遮罩关掉**（选择器模态 / 预览 / 对话框口径一致），出口只有 关闭·取消·× 与 `Esc` | 实测误触点偏一点就整层消失：已翻的页、已进的文件夹、已勾的选中全丢；「点背景省事」抵不过这个代价 |
| D19 | 焦点陷阱挂在 **`document` 捕获阶段**（只在有层打开时）、覆盖层取**最上面那一层**；预览切图只在**当前页内**、**首尾不循环** | `aria-modal` 只是语义、浏览器不会真挡 `Tab`，焦点一跑出去连 `Esc` 都收不到（关不掉的墙）。挂遮罩冒泡阶段会被宿主的 document 级处理器后手抢走（实测 weave-editor 演示页）。循环切图会让「已经到头了」的信息消失；跨页切图要连带翻页并换 `total`，留 v2 |
| D20 | 面板按**容器宽度**适配（`@container`，锚点 `.shell`），不按视口；且**响应式规则一律放在样式表末尾** | 同一个面板既要当整屏模态、又要嵌进编辑器侧栏，视口宽度不代表它有地方。`@container` **不增加特异性** ⇒ 写在基础规则前面会被后面的基础规则静默盖掉：0.6.0 的 `.search` flex 与 `.sort__select` max-width 就这么失效过（无报错、只有真机才能看出「怎么没收」） |
| D21 | shadow root 内统一 `box-sizing: border-box`；高度用 `dvh`、留白让 `env(safe-area-inset-*)` | content-box 下「92vw ＋ padding」是相加的 ⇒ 375 屏上模态宽 369（右缘 +1）、对话框 377（+18）直接被裁；上一轮只给 `.modal--full` 补过一次，属「哪坏补哪」，漏是必然的。`vh` 不含地址栏/手势条 ⇒ 撑满态底部被压住 |
| D22 | 触控放大只在 `pointer: coarse` 生效；网格轨道用 `clamp(84px, 17cqi, 118px)` **连续**缩放；容器 ≤520 时分类列改**底部图标条** | `any-pointer: coarse` 会让带触摸屏的 Windows 本也放大（用鼠标的人白吃亏，WCAG 2.2 的 24px 底线上 30px 已达标）。固定 92/118 两档在断点处「变宽反而更疏」（实测 520→5 列、560→3 列）；52px 图标列在 320 屏上吃掉 1/5 宽度，网格只剩 1 列 |
| D23 | 对象存储只换**驱动**与**托管**：URL 仍是相对路径（R12），`/media/…` 回 **302** 到桶 / CDN（**不是** 301）；托管口径 = **公有桶 ＋ 桶侧 Referer 白名单**，私有桶签名只作备选 | 记录里存绝对域名属 major、代理字节受限于部署机上行；签名地址每次都变 ⇒ 302 不可缓存（每张图回源一次），稳定地址才能上 CDN；⚠️ 防盗链挡的是盗链、不是未授权访问；见 ADR-0007 |
| D24 | 存储驱动**单活**（`local` / `oss` / `obs` 三选一，用**厂商官方 SDK**）；换驱动 = 先手工搬存量再改配置，**不写** `migrate` 子命令 | 并存要在每条资产上记驱动，派生图写回 / 删除 / 补扫都得先查驱动，`/media` 还要每请求查库；换驱动是低频作业，`ossutil cp -r` ＋ sha256 对账就够（`deploy/object-storage.md` §4） |

## 13. 未决项

> **2026-11-20 更新**：S1 相关的未决项已拍板（见「结论」列）；S2 起的未决项留给后续 effort。

| # | 未决 | 结论 | 影响 |
| --- | --- | --- | --- |
| U1 | npm 包名（`@juzee/weave-asset-picker`？）、Go module path | ✅ 公开主仓 = `github.com/olol-wang/weave-asset`；Gitee 镜像 = `gitee.com/juzee_admin/weave-asset`；Go module path = `github.com/olol-wang/weave-asset/server`；npm 包名 = **`@juzee/weave-asset-picker`**。当前代码 `0.10.1`；npm `latest` 为 `0.10.0`，0.10.1 未发布 | 只影响发布命令 |
| U2 | 派生图默认 `sync` 还是 `async` | ✅ **`async`**（N6：2C2G 机器上传不能卡）⇒ spec 升 v0.2.0 改默认值 | 影响上传延迟与实现复杂度 |
| U3 | 存储选型：localdisk / S3 / 阿里云 OSS | ✅ 先 **localdisk**，Store / Driver 两个接口留 S3 口子；对象存储 = 换驱动 ＋ 302 托管（ADR-0007），直传仍留 v2；三驱动单活，换驱动靠手工搬（D24） | 影响部署形态 |
| U4 | 面板形态：Web Component（自定义元素）还是 iframe + postMessage | ✅ **Web Component（lit 3）** —— 天然满足 A3/A4；⚠️ iframe 路线与 N3「面板不持凭据」冲突 | 影响非 Vue 项目的接法 |
| U5 | 直传（v2）的具体形状：`/assets/{id}/upload-url` + `complete`？ | ✅ v1 保留端点但**只读**：返回公开媒体地址 ＋ `mode:"read-only"`（v0.8.0 起，原先「可覆盖上传」的描述已被证伪 —— 服务端没有写入口）；**纯直传留 v2** | 影响 v2 是否要做 |
| U6 | HS256 JWT 手写还是引库 | ✅ 引成熟库（`golang-jwt/jwt/v5`）—— ⚠️ v5 默认放过缺 `exp` 的令牌，**必须** `WithExpirationRequired()` | 安全相关 |
| U7 | 面板 UI：vanilla TS 自写 vs Vue 组件 + 框架无关出口 | ✅ **lit 3 自定义元素**（票 04）：自带 ESM 产物、体量小（IIFE 38.7 kB / gzip 13.4），且不把 Vue 运行时绑给使用方 | 决定 S2 的技术栈 |
| U8 | 是否要「文件夹树」实体（现在只有目录前缀） | ✅ **0.5.0 做逻辑文件夹**（路径字段 + `folders` 表，≤8 段）；**不做**物理目录、不做文件夹改名 | 数据模型 + minor 契约变更 |
| U9 | 「与 cms-kny 字节级一致」是否还能作为验收口径 | ✅ **不能**（已被证伪）⇒ 改为「**差异已登记**（`spec/provenance.md`）＋ cms-kny 测试继续全绿」 | 影响 A7 的表述 |

## 14. 相关文件索引

**本仓**：`spec/README.md`（spec 包总览）、`spec/rules.md`（R1–R17）、`spec/errors.md`（错误码表）、`spec/derivatives.md`（D1–D4）、`spec/auth.md`、`spec/openapi.yaml`、`spec/provenance.md`（**与 cms-kny 的逐条差异**）、`spec/testdata/cases.json`（**55 用例**）、`spec/testdata/tools/`（样本生成器 + 验证器）、`server/`（**Go 参考实现**：契约 runner ＋ HTTP 层 ＋ 存储 ＋ 派生图）。

**cms-kny**（规则来源）：`internal/http/admin_media.go`（校验 / 派生图 / 路径规则）、`internal/store/queries/{postgres,mysql}/admin_media.sql`（查询口径）、`internal/http/media.go`（公开静态）、`web/src/views/MediaLibraryView.vue`（**管理页**，不是选择器）。

**weave-editor**（另一个仓，S3 的落点）：`src/components/editor/tiptap-pro/types.ts`（加 `AssetPickerHandler`）、`features/media/use-image-overlay.ts`（加 `pick()`，复用 upload 填回地址那一行）、`features/media/ImageDialog.vue` / `MediaPanel.vue`（加按钮 ＋ `canPick`）、`index.vue`（透 prop 进 `deps.env()`）、`docs-site/guide/api.md`（prop 表）。
