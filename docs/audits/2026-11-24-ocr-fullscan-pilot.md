# 2026-11-24 ocr 全仓扫描试点 审计

- 范围：全仓 166 跟踪文件 → 67 进入审查（ocr v1.14.2 native，cc-proxy → DeepSeek V4.1 Flash）；
  补扫 `server/store/sqlite.go` + `web/src/element.ts`（首轮因默认超时/上下文闸缺失）。含工作树改动：否
- 轮次：1（扫描 + 逐条核验 + 修复批）；工具评估底稿 `.scratch/ocr-pilot-report.md`
- 门禁：standard 全绿（供应链 9 + 面板 202 + Go 3 + 契约 55 / 变异 37），日志 `.scratch/gate-ocrfix.log`
- 结论：已收敛（修复批门禁全绿 + 定向断言锁住）；待拍板 0（4 项均按默认批准销账）；已知不改 1；误报登记 3（已批准）
- 运行统计：首轮 10.35M tokens（72% 缓存）/ 44m49s / 604 工具调用；补扫 1.05M / 13m47s

## 第 1 轮：全仓扫描 + 核验

160 条发现（3 critical / 19 high / 95 medium / 43 low）+ 补扫 13 条（1 high / 6 medium / 6 low）。
核验 10 条样本（3 critical 全核 + 7 high 抽样）：**6 真 / 1 spec 已知 / 3 误报**。

| # | 轴 | 严重度 | 发现 | 证据 | 处置 |
|---|---|---|---|---|---|
| C1 | 正确性 | critical | 派生目标尺寸无像素闸，细长图 OOM | `server/derive/derive.go:132`（源闸 :108 用 int64，目标无闸） | 已修 |
| C2 | 隐私契约 | critical | walkPNG 步进漏 CRC ⇒ PNG eXIf 永不剥离；无夹具故门禁绿 | `server/media/exif.go:168`；testdata 无 PNG EXIF | 已修 + 夹具 |
| C3 | 安全 | critical | 白名单绕过：`/\evil…`、`/<tab>/evil…` 经 WHATWG URL 到第三方域 | `web/src/media-url.ts:34`；node 实测两例 → https://evil.example | 已修（用户选定默认） |
| H1 | 正确性 | high | 提前 EOF 透传 io.EOF ⇒ 截断对象被当完整 | `server/storage/objectstream.go:47-51` | 已修 |
| H2 | 门禁漏报 | high | triple() 把 rc 预发布当已修复 | `scripts/check-supply-chain.mjs:57-60` | 已修 |
| H4 | 正确性 | high | OBS V1 分页 NextMarker 空 ⇒ 静默部分列表 | `server/storage/obs/obs.go:176` | 已修 |
| H5 | 契约 | high | isMP4Box 只验 ftyp ⇒ MOV/M4A 落 video/mp4 | `spec/rules.md` R4 自认已知限制（解容器属 major） | 记录不改 |
| H3 | — | high | 兜底前缀误删他资产派生图 | **不可达**：落盘名 26 位定长 ULID（`name.go` R1） | 误报候选 |
| H6 | — | high | 「allowBuilds 非法」 | pnpm v11 迁移文档：已合并为 allowBuilds；本机 11.25.0 | 误报候选 |
| H7 | — | high | 「alpine 无证书包 ⇒ TLS 失败」 | alpine 基础镜像自带 ca-certificates-bundle | 误报候选 |
| H8 | 正确性 | high | migrate 不拒更新 schema（降级保护缺失） | `server/store/sqlite.go:190-199`（补扫） | 待拍板 |

未逐条核验：其余 12 high / 101 medium / 49 low —— 进积压，下轮按同法抽样分派。

## 修复与提交

| # | 改了什么 | 提交 |
|---|---|---|
| C1、C2、C3、H1、H2、H4 | 六处修复各带定向断言（含 PNG EXIF 夹具、URL 绕过用例、分页续标用例、预发布自证） | `e363136` |
| 签核 6 nit | 自证进 failures 真置退出码；Dockerfile 轴拒 rc/beta 变体；obs marker 进展检查 + 测试；错误文案；原切片断言；\r 用例 | `f7a3d8f` |
| A1（H8） | migrate 拒绝 user_version > schemaVersion 的库 + 回归测试 | `efe3c09` |

## 独立签核（flow-review）

- 子代理 ocrfix-review，base `33394b3`，只读；**VERDICT: APPROVE**，6 nit 无 blocker（已全修，`f7a3d8f`）。
- ENGINE: `code=fallback security=security-manual`（unattended 环境拒批 go/pnpm/node 实跑，按规范语义推理）——如实标注，不冒充命令实跑。
- 证据落盘 `.scratch/flow-ocrfix.md`；nit 修复后定向 + 全量门禁复绿（`.scratch/gate-ocrfix-nits.log`）。

修复批插曲：H2 首版误伤 golang tag 的 `-alpine` 发行变体（门禁红），已在调用处剥变体修正，
`triple()` 保持 semver 预发布严格拒绝 —— 定向 + 全量门禁复绿后提交。

## 待拍板（2026-11-24 全部按默认批准，已销账）

- [x] A1 H8 sqlite migrate 拒更新 schema — 已修 `efe3c09`（拒绝打开 + 明确报错 + 回归测试，门禁绿）
- [x] A2 误报登记批准（H3/H6/H7）— 已写入 `.dsh/state/review-fp.json`（approvedBy: user，expiresAt 2027-02-24）
- [x] A3 积压分派（12 high / 101 medium / 49 low 未核验）— 留待下轮 flow-audit 增量锚定后分批过，不现在自动启动
- [x] A4 ocr 接入技能契约 — dsh-skills `0ec792c`：REVIEW-BACKBONE §4 命令与调参、flow-audit §3 扫描轴、FLOW-USAGE 全量盘点配方与坑 10

## 已知不改

- H5 容器解析（ftyp brand / EBML DocType）— spec R4 明确延后的 major 变更，维持取舍

## 决策

- 2026-11-24：用户批准修复批（C1/C2/H1-H4 自动修 + C3 按默认拒反斜杠/控制字符）；H3 核验为误报不修。
- 2026-11-24：A1-A4 全部按默认批准（A1 修 efe3c09 / A2 登记 / A3 留待下轮 / A4 dsh-skills 0ec792c）。