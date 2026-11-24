# 2026-11-24 对象存储三驱动（6db549d..80c464b）审计

- 范围：`6db549d...80c464b`（13 提交 / 31 文件，+2176 −572；含工作树改动：**否** —— 起审时工作树干净）
- 轮次：**3**（第 1 轮 Standards / Spec 两轴 ＋ 回归自测；第 2 轮只复核第 1 轮修复 delta `80c464b..edf8ad4`；第 3 轮只复核第 2 轮修复 delta `edf8ad4..5df47e0` 的收敛确认）
- 门禁：standard —— 每轮均全绿（`node scripts/check-release.mjs` exit 0：供应链 9 ／ 面板 202 passed + 1 skipped ／ Go build+vet+test ／ 契约 55 ／ 变异 37）。**新增失败 0，基线内失败 0**（本仓首次审计、失败数为 0 ⇒ 无需记基线）
- 结论：**已收敛**（前三轮的高 / 中危全部修复；第 2 轮唯一的 1 条中危是文档矛盾，第 3 轮无新高 / 中危；已达 3 轮上限）—— 待拍板 3；已知不改 9
- 证据底稿：`.scratch/audit-standards.md`、`.scratch/audit-spec.md`（一次性工作底稿，不入库）；本文件的每条发现都自带最小可追溯证据

## 第 1 轮：`6db549d...80c464b`

| # | 轴 | 严重度 | 发现 | 证据 | 处置 |
|---|---|---|---|---|---|
| S1 | Standards | 中 | 部署期检查条数三处不一致：两份 README 写「两条」，`cases.json` 实登记 8 条（新增 5） | `README.md:7`、`spec/README.md:7,12`、`spec/testdata/cases.json` 的 `deployment_checks`；违反 `AGENTS.md`「文档与向量不许脱节」 | 已修（`edf8ad4`＋`5df47e0`） |
| S2 | Standards | 中 | `spec/rules.md` 只列 2 条检查，与 `cases.json` 的新增 5 条脱节；`storage.go` 又自称「不是契约规则」 | `spec/rules.md:221-229`、`server/storage/storage.go:86-96`、`cases.json`（8 条） | 已修（rules.md 补齐 ID 与用途） |
| S3 | Standards | 中 | `doctor` 注释仍写「R10 的三条」；两份 README 的 doctor 样例缺「存储驱动」首行 | `server/cmd/weave-asset/doctor.go:24`、`server/README.md:38,58-64`、`deploy/README.md:77` | 已修 |
| S4 | Standards | 中 | 两家驱动的 `AuditBucket` / `Put` / `Open` / `List` 同构两份，连失败文案都各写一遍 | `server/storage/oss/oss.go:205-272` ↔ `server/storage/obs/obs.go:204-263` | 记录不改（见「已知不改」1） |
| S5 | Standards | 中低 | doctor 的新分支（往返 / 汇总 / 配置失败）没有用例；检查 ID 散在 8 处 | `doctor.go:89-152`；`oss.go:221,249`、`obs.go:221,258` | 部分已修（补 `TestCheckStorageRoundtrip` 三路）；ID 常量分散记录不改 |
| S6 | Standards | 中低 | `ctx` 一家（obs）收而不用、一家（oss）透传并捕获旧 ctx | `obs.go:67-209`、`oss.go:106-123` | 记录不改（见「已知不改」2） |
| S7 | Standards | 低 | 旧 `oss_test` 的 `a//b.png` 断言随重写被删 ⇒ `storage.CleanKey` 的空段分支无人守 | `server/storage/drivertest/drivertest.go:162-172`（不再含 `a//b`）；旧 `TestKeyRejectsTraversal` 见 `git show 6db549d:server/storage/oss/oss_test.go` | 已修（新增 `TestCleanKey`） |
| S8 | Standards | 低 | `ContentTypeFor(name)` / `WantsAttachment(name)` 的参数名与 `GLOSSARY.md` 的「避免文件名」用词冲突 | `server/media/objectheaders.go:7-27`、`GLOSSARY.md:13-15` | 记录不改（见「已知不改」3） |
| S9 | Standards | 低 | `AuditFinding` 用两个 bool 表达三态，零值即 FAIL，`OK && Skip` 组合未定义 | `server/storage/storage.go:86-96` | 记录不改（见「已知不改」4） |
| S10 | Standards | 低 | 提交 `93417ae` 用 `test(storage):`，不在 `AGENTS.md` 列举的五类里 | `git log 93417ae`、`AGENTS.md`「提交规范」 | **待拍板 A2** |
| S11 | Standards | 低 | ADR-0007 留着「本次不动 spec / 触发条件已满足，别忘」；新增脚本未进命令表 | `docs/adr/0007:50-53`、`AGENTS.md` 命令表 | 已修（ADR 回填 ＋ 命令表补行） |
| P1 | Spec | **高** | 公共桶只配 Referer **黑名单**时白名单为空，却判 PASS「白名单已配：」⇒ 桶其实完全公开 | `server/storage/oss/oss.go:263-271`；R10 等价要求「白名单为空等于桶完全公开」；`cases.json` 的 `dc-bucket-referer` 写「为空 ⇒ 失败」 | 已修（反向控制实测红：退回旧判据 ⇒ `TestAuditBucketFlagsRefererBlacklist` 失败） |
| P2 | Spec | 中 | 手册未写 `nosniff`；ADR 同节又说「四个响应头必须在写入时固化」⇒ 一条不可能履行的义务 | `docs/adr/0007:37-42`、`deploy/object-storage.md`（无 nosniff）、`spec/rules.md` R10（三个） | 已修（ADR 改三个 ＋ nosniff 只由 CDN/反代；手册 §2.3 写明） |
| P3 | Spec | 中 | 签名有效期 ≤ 1m 时 `SignedURLCacheAge` 返回 0，HTTP 层把 0 当「公开域名」⇒ 30 秒后失效的签名地址被缓存一年 | `server/storage/object.go:82-87`、`server/httpapi/httpapi.go:769-773`；ADR「缓存时长必须短于有效期」 | 已修（单测 ＋ 反向控制：退回 `return 0` ⇒ `TestSignedURLCacheAge` 失败） |
| P4 | Spec | 中 | 302 前不 `Stat`：不存在的对象先 302 再由桶 404；手册却写「托管的 404 判定走 GetObject」 | `server/httpapi/httpapi.go:764-777`、`deploy/object-storage.md:131`；02 票验收「给 404 而不是 5xx」 | 记录不改（见「已知不改」5）＋ 手册口径已改 |
| P5 | Spec | 中 | `dc-bucket-audit` 的契约文字写「读配置被拒」，实现只在非权限类异常时打印该 ID（权限拒绝由 `dc-bucket-acl` / `referer` 各自报红） | `cases.json` 的 `dc-bucket-audit`；`doctor.go:111-118`；`oss.go:225-229,255-262` | **待拍板 A1** |
| P6 | Spec | 中 | 文档未随批更新：ADR、`server/README`（样例 ＋ 配置表缺 `STORAGE`）、`deploy/README` | `docs/adr/0007:50-55`、`server/README.md:38,58-64,70-80`、`deploy/README.md:77` | 已修 |
| P7 | Spec | 中 | 最小权限只给阿里 RAM；华为侧无策略 ⇒「凭据只授该桶」对第二家没有落地入口 | `deploy/object-storage.md:109-136`、`spec/rules.md` R10 等价要求 | 已修（§2.4 补华为 IAM 策略与资源串） |
| P8 | Spec | 低 | 两份 README 的检查条数与清单不同；`spec/README.md` §6 未决项 #3 仍写「v1 只做 localdisk」 | `README.md:7`、`spec/README.md:12,240` | 已修 |
| P9 | Spec | 低 | 需求表把驱动接口写成 `get`（实现是 `Open`）；F10 只写「S3 / OSS」 | `docs/requirements.md:114,64` | 已修（`get` → `open`；F10 → 三驱动单活） |
| P10 | Spec | 低 | `.env.example` 缺 `WEAVE_ASSET_TEST_OBS_*`；手册 §6.2 只有阿里真桶命令 | `deploy/.env.example:54-60`、`deploy/object-storage.md` §6.2、`server/storage/obs/obs_test.go:146-150` | 已修 |
| P11 | Spec | 低 | `scripts/run-with-env.mjs` 是 spec 未要求的工具面（新增 81 行 ＋ 手册一节） | `scripts/run-with-env.mjs:1-81` | 记录不改（见「已知不改」6） |
| P12 | Spec | 低 | 本地盘部署下 `dc-storage-config` 从不执行；`_doctor/…` 探针 key 不在 R1 形状里，豁免只在注释 | `doctor.go:95-118,130-152`、`cases.json` 的 `dc-storage-roundtrip` | 记录不改（见「已知不改」7） |
| R1 | 回归 | — | 全量门禁（基线）：供应链 9 ✔ ／ 面板 202 passed + 1 skipped ✔ ／ Go build+vet+test ✔ ／ 契约 55/55 ✔ ／ 变异 37/37 ✔ | `node scripts/check-release.mjs` exit 0 | 通过 |
| R2 | 回归 | — | `doctor` 旧行为不变：本地盘 3 条（Windows 上 `dc-file-mode` SKIP）；`obs` 缺 endpoint ⇒ `dc-storage-config` FAIL、退出码 1；未知取值 ⇒ 启动失败并列出 `local / oss / obs` | 实测输出（local 3 条；`WEAVE_ASSET_STORAGE=obs` 缺 endpoint；`=bogus`） | 通过 |
| R3 | 回归 | — | 旧 `oss_test` 的 10 条断言逐条映射到 `drivertest` 套件（头固化 / 读写 / Seek-Range / 404 映射 / 幂等删除 / 列举 / 穿越 / 两种 MediaURL），唯一丢失是 `a//b`（见 S7） | `git show 6db549d:server/storage/oss/oss_test.go` 对照 `drivertest/*` | 通过 |
| R4 | 回归 | — | 密钥扫描（本机无 gitleaks ⇒ 降级为正则扫新增 2176 行）：零凭据命中；唯二匹配是 `AccessKeySecret: os.Getenv(...)` 变量名 | 确定性正则（`LTAI…` / `AKIA…` / `PRIVATE KEY` / `secret=` 等） | 通过 |

补充事实（不计入发现）：

- 审计期间跑 `serve` 生成的未跟踪 `server/data/assets.db`（12:36 生成）已删除，工作树恢复干净。
- `gofmt` 不作为判据：全仓 CRLF ＋ 60 个 `.go` 里 29 个在 Go 1.19 doc-comment 规则下本就不一致（含大量未被本次触碰的文件），非本次引入。
- 全量门禁有两次在契约步骤出现「55/55 全红」，根因是 `%TEMP%` **间歇性拒绝写入**
  （`建临时目录失败: mkdir C:\…\Temp\weave-asset-case-…: Access is denied`），与代码无关；
  把 `TMP` / `TEMP` / `GOTMPDIR` 指到 `.scratch/` 下的工作区目录后连续通过（同一手法还修掉
  `go test` 的 `fork/exec …: Access is denied`）。判据与处置已记进 `~/.dsh/dev-env-gotchas.md`。

## 第 2 轮：复核 `edf8ad4`（只审修复 delta `80c464b..edf8ad4`）

| # | 轴 | 严重度 | 发现 | 证据 | 处置 |
|---|---|---|---|---|---|
| S12 | Standards | 低 | 注释称「有效期短到一分钟以内不能返回 0」，而 `ttl <= 0` 分支正好返回 0 | `server/storage/object.go:82-88` | 已修（注释写清 `ttl ≤ 0` 的前提） |
| S13 | Standards | 低 | defer 注释称「删除本身失败也不该残留」，同一提交的测试却断言会残留（`wantLeft: 1`） | `doctor.go:138`、`doctor_test.go`（`wantLeft`） | 已修（注释改成实话 ＋ 失败 Detail 给出残留 key） |
| P13 | Spec | 中 | ADR 同节自相矛盾：「四个响应头都必须在写入时固化」与「nosniff 只能由桶 / CDN 配」「三个响应头」 | `docs/adr/0007:37-42` ↔ `:54-55` | 已修（改成三个固化 ＋ nosniff 只由 CDN / 反代） |
| P14 | Spec | 低 | 同一华为 IAM 动作两种写法：手册 `obs:bucket:GetBucketAcl`、驱动提示 `obs:GetBucketAcl` | `deploy/object-storage.md` §2.4、`obs.go:226` | 已修（统一三段式） |
| P15 | Spec | 低 | 白名单与黑名单可并存，并存时仍走「已配」分支 | `oss.go:263-270`；SDK 用例 `client_test.go:1597-1625` 证明可并存 | 记录不改（见「已知不改」8） |
| P16 | Spec | 低 | 短有效期回退**不单调**：61s 给 1s、60s 给 30s，且用例把这个异常值固化成期望 | `object.go:82-92`、`object_test.go`（原 90s→30s） | 已修（`max(ttl−1m, ttl/2)`；用例补 121s→61s、3m→2m） |
| P17 | Spec | 低 | `spec/README.md`「共四条」易读成登记表总数（实为 8） | `spec/README.md:12-13` | 已修（写明「新增四条 ＋ 兜底一条，登记表 3 → 8」） |
| S14 | Standards | 信息 | `edf8ad4` 提交信息指向 `docs/audits/…`，当时尚未入库 | `git show edf8ad4` | 已随本报告提交闭合 |

第 2 轮唯一的 1 条中危（P13，ADR 自相矛盾）已修，另有 5 条低危。

## 第 3 轮：复核 `5df47e0`（收敛确认，`edf8ad4..5df47e0`）

| # | 轴 | 严重度 | 发现 | 证据 | 处置 |
|---|---|---|---|---|---|
| S15 | Standards | 低 | 注释称「正有效期必须返回正数」，`0 < ttl < 2ns` 时不成立（`ttl/2` 整除为 0） | `server/storage/object.go:82-86` | 已修（注释写清 `ttl ≥ 2ns` 与 `SignTTLOrDefault` 兜底） |
| P18 | Spec | 低 | `spec/README.md` 把 R10 的「四条」列成三项（漏「上传目录不得被解析为脚本」） | `spec/README.md:9` ↔ `spec/rules.md` R10 | 已修（四项列全） |
| P19 | Spec | 低 | 「没接 CDN 时 nosniff 缺失」忽略了仓库自带的 nginx 片段已给 `/media/` 补该头 | `deploy/object-storage.md` §2.3、`docs/adr/0007:42`、`deploy/nginx-weave-asset.conf:50` | 已修（改成「CDN 与反代都没接时」） |
| S16 | Standards | 观察 | 报告未入库时，`edf8ad4` 提交信息对 `docs/audits/…` 是前向引用 | `git status` 曾为 `?? docs/audits/` | 已随本报告闭合 |

第 3 轮**无新的高 / 中危**（`5df47e0` 的 9 文件全在既有契约内：单测算术、文案与测试断言、条数口径逐条核对一致）⇒ 达到 3 轮上限、收尾。

## 修复与提交

| # | 改了什么 | 提交 |
|---|---|---|
| S1–S3、S7、S11、P1–P3、P6–P10 | 代码 3 处（Referer 黑名单判红、签名缓存恒正、往返探针断言删除）＋ 新增/补充 3 组用例 ＋ 文档 12 处 | `edf8ad4` |
| S12、S13、P13、P14、P16、P17 | 第 2 轮复核修正（单调化、动作名、注释与测试对齐、条数措辞、`.gitignore`） | `5df47e0` |
| 本报告 ＋ 审计锚点 ＋ S15、P18、P19 低危补漏 | `docs/audits/` 落盘、`.gitignore` 覆盖 `.dsh/state/`、R10 四项列全、nosniff 口径与 nginx 一致 | 见 `git log -- docs/audits` |

## 待拍板

- [x] **A1** `dc-bucket-audit` 的契约文字与实现口径不一致 —— 默认：只改 `cases.json` 的 `how` / `note`（写明「自检兜底；权限被拒由 `dc-bucket-acl` / `dc-bucket-referer` 各自报红」），`0.10.0` 未发布 ⇒ 不另升版本；备选：让权限拒绝也打印 `dc-bucket-audit`（与另两条重复）；影响面：契约文字，不改行为；回滚：还原 `cases.json`。
- [x] **A2** `test:` 是否进提交规范 —— 默认：`AGENTS.md` 提交规范加 `test: …`（`93417ae` 已用，且是通行类型）；备选：保持五类，把 `93417ae` 记为历史偏差（已推送，不改写历史）；影响面：仓规；回滚：删一行。
- [x] **A3** 未发布期间改 spec 措辞要不要升 `0.10.1` —— 默认：不升（`0.10.0` 尚未发布，本次只是把已登记的检查与决定写进同一版变更记录）；备选：升 `0.10.1` 并同步五处版本声明（会给一个没人用过的版本凭空加一档）；影响面：版本号；回滚：五处改回。

## 已知不改

1. **S4 两家驱动的 `AuditBucket` / `Put` / `Open` / `List` 同构** —— 厂商 SDK 形状不同（函数式选项 vs Input 结构体）；已收口的是 `CleanKey` / `ObjectStream` / `ObjectConfig` / `ContentTypeFor`，再抽一层会把 SDK 差异藏进接口，改判据的风险大于重复的维护成本。
2. **S6 `ctx` 不对称 / oss 惰性 open 捕获旧 ctx** —— 华为 SDK 没有 ctx 入口（收了只能丢）；oss 的闭包捕获与 `6db549d` 的行为一致，非本次引入。
3. **S8 `media` 参数名 `name`** —— 同一函数既接相对路径也接文件名，注释已写清「按文件名 / 相对路径的扩展名」。
4. **S9 `AuditFinding` 双 bool 三态** —— 改类型只增 churn；`doctor` 的 switch 先判 `Skip`，驱动不产出 `OK && Skip` 组合。
5. **P4 302 不先 `Stat`** —— ADR-0007 的决策（`Open` 不在请求路径上）；多一次 HEAD 就废掉「服务只回几百字节」，而不存在的对象由桶回 404，端到端仍不是 5xx。手册已写清这条边界。
6. **P11 `run-with-env.mjs` 属工具面 scope creep** —— 不碰契约、只影响本机开发体验（只打印键名、不打印值），已进 `AGENTS.md` 命令表。
7. **P12 本地盘不跑 `dc-storage-config` / `_doctor/` key 不在 R1 形状** —— 本地盘可写性由 R10 三条覆盖；探针是运行后立即删除的临时对象，`cases.json` 的 `dc-storage-roundtrip` 已把「探针对象」写进检查口径。
8. **P15 白名单 ＋ 黑名单并存仍判 PASS** —— 白名单存在即非「完全公开」，黑名单只会更严（阿里语义：命中黑名单即拒绝）；并存不是假绿。
9. **本轮未做的验证** —— `govulncheck`（需联网，仓规要求发版前手动跑）、`-race`（需容器，本机无 gcc）、真桶（阿里 ticket 05 仍是人工待办；华为侧 02 票已用真桶验过）、面板 UI（本版 `web/` 只改版本号，无布局改动 ⇒ 不跑浏览器截图）。

## 决策

- 2026-11-24 用户拍板：**A1 / A2 / A3 均采纳默认**。
  - A1：只改 `cases.json` 的 `how` / `note`（写明「自检兜底；权限被拒由 `dc-bucket-acl` / `dc-bucket-referer` 各自报红」），不改行为、不升版本；`spec/rules.md` 对照口径本已一致，无需动。
  - A2：`AGENTS.md` 提交规范加 `test: …`；`93417ae` 不再是偏差。
  - A3：不升 `0.10.1`（`0.10.0` 尚未发布，措辞收口进同一版变更记录）。
