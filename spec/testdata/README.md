# 契约测试向量（cases.json）

> 这是**跨语言自证**的载体：任何语言的实现跑完 `cases.json` 就知道自己有没有实现对。
> 本文把用例格式与**断言词汇**写清楚 —— 换语言实现时照这张表写执行器即可，
> 不必照抄 Go 那份 runner（`server/cmd/contract`，约 900 行）。

## 文件

| 文件 | 说明 |
| --- | --- |
| `cases.json` | 用例本体（输入 ＋ 期望）。**按顺序**执行，每个用例在**干净环境**（空库 ＋ 空存储）里独立跑 |
| `*.png` / `*.jpg` / `*.pdf` / … | 上传样本。字节级固定，由 `tools/gen` 生成（重跑哈希不变） |
| `tools/gen` | 生成样本；`tools/verify` 验样本本身具备期望性质 |

⚠️ 样本是**字节级固定**的：换行符一变哈希就变，「重跑 gen 后哈希不变」这条可复现性断言就废了
⇒ `.gitattributes` 把本目录的非文本样本按二进制处理。

## 用例

```json
{
  "id": "ok-png",
  "covers": ["R1", "R2", "R3", "R5.1"],
  "decider": "R4",
  "why": "image/png 在白名单内 ⇒ 放行；同时锁定落盘名、类型推导、sha256、相对 URL。",
  "uploads": [
    { "file": "ok.png", "submitted_filename": "photo.png", "folder": "", "derivatives": "sync",
      "max_bytes": 20971520,
      "expect": { "accepted": true, "kind": "image" } }
  ],
  "then": [
    { "op": "list", "sort": "filename", "order": "asc", "expect": { "total": 3 } }
  ]
}
```

| 字段 | 必填 | 含义 |
| --- | --- | --- |
| `id` | ✅ | 用例名（报告里用它，删规则时要能指名道姓） |
| `covers` | ✅ | 这条用例**顺带**守住哪些规则 |
| `decider` | ✅ | **决定这条用例结果**的那条规则。反向控制看的就是它：关掉 `decider` ⇒ 这条必须红 |
| `why` | ✅ | 一句话说明它为什么能证明那条规则（给下一个人看，不是给机器看） |
| `uploads[]` | ⭕ | 依次上传。字段：`file`（样本名）、`submitted_filename`、`folder`、`derivatives`、`max_bytes`、`expect` |
| `then[]` | ⭕ | 上传之后的动作（`list` / `get` / `patch` / `delete` / `create_folder` / `delete_folder` / `list_folders` …）与期望 |

## 断言词汇

`expect` 里的键是**固定词汇**，不是自由 JSON。下面每条都对应一处可观察事实。

### 上传结果

| 键 | 类型 | 含义 |
| --- | --- | --- |
| `accepted` | bool | 是否被接受（`false` 时必须同时给 `code`） |
| `code` | string | 稳定错误码（`spec/errors.md` §2）。**不是** HTTP 状态码 |
| `field` | string | 拒绝时的 `detail.field`（锁「哪个参数非法」；R17 的 `alt` 用它） |
| `kind` / `mime` | string | R3 推导出的类型与判定出的 mime |
| `width` / `height` | int | 图片尺寸（视频/音频没有） |
| `filename` | string | 清洗后的展示名（R9） |
| `url_starts_with` | string | URL 前缀（R12 要求以 `/` 开头） |
| `url_has_no_host` | bool | URL 里不得出现域名（R12） |
| `storage_name_pattern` | 正则 | 落盘名形状（R1：`<ULID>.<ext>`） |
| `storage_dir_pattern` | 正则 | 落盘目录形状（R1：`YYYY/MM`） |
| `sha256_present` | bool | 是否有 sha256（R8） |
| `exif_present_after` | bool | 落盘后是否仍含 EXIF（R7） |
| `gps_absent` | bool | GPS 块是否消失（R7） |
| `decodable_after` | bool | 落盘后是否仍可解码（R7：剥离不能破坏图像数据） |
| `pixel_bytes_identical` | bool | **图像数据段**是否逐字节未变（R7） |
| `stored_bytes_identical` | bool | **整个文件**是否逐字节未变（视频/音频必须原样） |
| `state` | string | `pending` / `ready` / `failed` |
| `derivative_error_absent` | bool | 没有 `derivative_error`（「不需要派生图」≠「失败」） |
| `derivatives` | array | 每项 `{ "width": 320, "ext": ".png" }`（档位与扩展名） |
| `derivative_count` | int | 派生图档数 |
| `folder` | string | 资产所属**素材文件夹**（R13）；`""` = 根 |
| `url_unchanged` / `storage_path_unchanged` | bool | 改名 / 移动后寻址是否未变（R2 / R14） |

### 列表结果（`op: "list"` / `"list_folders"`）

| 键 | 类型 | 含义 |
| --- | --- | --- |
| `total` | int | 同一组筛选下的总数（文件夹不计入，R15） |
| `item_count` | int | 本次返回条数（分页切片） |
| `filenames` | string[] | **filename 序列** —— 排序的唯一可移植断言面（R15）。不要断 ULID / 时间戳 |
| `next_cursor_absent` | bool | 是否**没有** `next_cursor`。自定义排序必须为空（游标只对缺省序有意义，R15） |
| `folders` | array | `[{ "path", "asset_count", "folder_count" }]`（R16） |

### 错误细节

| 键 | 类型 | 含义 |
| --- | --- | --- |
| `reason` | string | 错误体的 `detail.reason`（区分「参数非法」的细分原因） |
| `field` | string | 错误体的 `detail.field`（哪个参数非法） |

### 文件夹操作

| 键 | 类型 | 含义 |
| --- | --- | --- |
| `created` | bool | 这次是否**真的**创建了（R14 幂等：第二次必须 `false`，不是 409） |

## 执行器的四条纪律

1. **每个用例独立环境**：空库 ＋ 空存储。否则 `total` 这类断言会互相污染。
2. **反向控制**：关掉某条规则后，`decider` 指向它的用例必须红。若删掉规则却没红 ⇒
   那条规则**从未被证伪** ⇒ 探针失效。
3. **不许静默**：不认识的 `kind` / 白名单外的 `sort` 一律报错，不静默回退默认值 ——
   静默会把「拼错一个字母」变成「看起来正常」。
4. **时间必须可区分**：同一个用例里多次 `upload` 的 `created_at` 必须能排出先后
   （推荐给 service 注入**严格递增**的时钟，而不是依赖系统时钟精度）。
   理由：`list-sort-default-created-desc` 断言「默认序 = 创建倒序」；若两次上传撞进
   同一时钟粒度，`created_at` 相同 ⇒ 排序退化为 `id DESC`，而 ULID 的随机部分
   **不保证**创建顺序 ⇒ 断言偶发失败。
   2026-11-22 实测：开启 SQLite WAL 后上传变快，同一个变异矩阵的连带红数量在
   14 / 16 之间摇摆（多出来的是 `list-sort-default-created-desc`），根因就是执行器
   用了真实时钟。Go 执行器现在注入 `newStepClock()`（每次前进 1ms，起点固定 2026-01-01 UTC）。

## 实现状态

- **只有 Go 一份执行器**（`server/cmd/contract`），且它是**白盒**的：直接调 service 方法，
  会断言落盘名、EXIF 残留这类存储层事实（ADR-0001）。
- ⇒ 鉴权（`spec/auth.md` §6.1）**不在**本文件覆盖范围内：白盒执行器没有令牌概念，
  那部分由实现测试覆盖，见 `spec/rules.md` 末尾的对照表。
- 换语言实现时：读本文 ＋ `openapi.yaml` ＋ `rules.md`，写一个 200 行左右的执行器即可；
  若向量格式需要扩展（新的断言词汇），**先改 spec（升版本）＋ 改本文**，再改实现。
