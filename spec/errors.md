# 错误码表

## 1. 响应形状

所有非 2xx 响应都是这个形状：

```json
{
  "code": "too_large",
  "message": "文件超过 20 MB 上限",
  "detail": { "max_bytes": 20971520, "actual_bytes": 31457280 }
}
```

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `code` | ✅ | **稳定错误码**（见下表）。实现**不得**自造码。 |
| `message` | ✅ | 服务端给的默认中文文案。⚠️ 前端应**优先按 `code`** 决定显示什么，`message` 只作兜底。 |
| `detail` | ❌ | 结构化上下文。⚠️ **不得包含**文件系统路径、凭据、令牌、内部 id 以外的敏感信息。 |

## 2. 码表

| code | HTTP | 含义 | 触发规则 |
| --- | --- | --- | --- |
| `invalid_request` | 400 | 参数 / 表单不合法 | 缺字段、字段类型错、分页参数非法 |
| `unauthenticated` | 401 | 令牌缺失 / 过期 / 签名错 | `auth.md` |
| `forbidden` | 403 | scope 不足 / 目录无权 | `auth.md` |
| `not_found` | 404 | 资产不存在或已删除 | — |
| `name_taken` | 409 | 同目录同名冲突 | 仅在启用「展示名唯一」时；v1 默认不启用 |
| `folder_not_empty` | 409 | 想删的文件夹里还有资产或子文件夹 | R14（**不做级联删除**） |
| `unsupported_type` | 415 | 类型不在白名单 / 魔数不匹配 | R4、R5.1、R5.3 |
| `svg_not_allowed` | 415 | SVG 被显式拒绝 | R4 |
| `too_large` | 413 | 超体积上限 | R6 |
| `corrupt_image` | 422 | 二次解码失败（伪图 / polyglot） | R5.2 |
| `storage_error` | 500 | 存储写失败（磁盘满 / 权限 / S3 报错） | — |
| `derivative_failed` | 500 | **原图已入库**，但派生图生成失败 | `derivatives.md` |

## 3. 三条容易搞错的边界

### 3.1 `unsupported_type` vs `corrupt_image`

判据是**卡在哪一步**：

- 魔数就不匹配 ⇒ `unsupported_type`（「这个类型不支持」）。
- 魔数匹配、但解不开 ⇒ `corrupt_image`（「是这个类型，但内容是假的」）。

⚠️ 把这两者混成一个码 ⇒ 契约测试向量 `fake-png` 与 `polyglot-png` 会同时红 —— 它们就是为了分开这两条路而存在。

### 3.2 `derivative_failed` 不能回滚原图

原图已写入、元数据已入库 ⇒ **不能回滚**（否则用户白传一次）。
正确行为：资产 `state=ready`（原图可用），`derivatives` 缺失，
**`derivative_error` 里带 `derivative_failed`**（⚠️ 是资产上的**字段**，不是响应体的 `detail` —— 上传本身已经 201 成功了），
并允许重试派生图（幂等：覆盖同名的派生图文件；v1 不为此新增端点，见 `derivatives.md` §7）。

### 3.3 HTTP 状态码只是粗分类

前端**不得**按 HTTP 状态码猜业务含义（403 可能是令牌过期也可能是目录无权 ⇒ 前者该跳登录，后者该提示无权限）。
⇒ 一律读 `code`。

## 4. 前端约定（面板侧）

| code | 面板该做什么 |
| --- | --- |
| `unauthenticated` | 提示重新登录，**不自动重试** |
| `forbidden` | 提示「没有该目录权限」 |
| `unsupported_type` / `svg_not_allowed` | 提示类型不支持（列出支持的类型） |
| `too_large` | 提示大小上限（用 `detail.max_bytes`） |
| `corrupt_image` | 提示「文件内容不是有效图片」 |
| `storage_error` / `derivative_failed` | 提示可重试 |
| `folder_not_empty` | 提示「文件夹里还有素材或子文件夹，先移走或删空」 |
| `invalid_request`（看 `detail.reason`） | `folder_not_found` / `folder_too_deep` / `folder_segment_too_long` / `invalid_folder_path` 都有具体文案；`cursor_offset_conflict` 说明分页参数冲突；`sort_cursor_conflict` 说明「自定义排序不能用游标，请用 offset」；`detail.field`（`sort` / `order`）说明排序参数非法 |

⚠️ 面板**不得**把这些码翻译成英文再显示给中文用户；`message` 是中文兜底，��码表由面板自己的 i18n 决定。
