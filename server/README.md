# weave-asset server —— Go 参考实现

契约在 [`../spec/`](../spec/)（**真相源**）。本目录是照它写的**参考实现**：
既可以 `go get` 当库用，也可以独立跑成服务。

```bash
go get gitee.com/juzee_admin/weave-asset/server
```

## 目录

| 包 | 职责 |
| --- | --- |
| `model/` | 数据形状（同时是 HTTP 响应结构） |
| `errs/` | 稳定错误码（对应 `spec/errors.md` 的码表） |
| `storage/` | 存储驱动接口 ＋ localdisk 实现（0640 文件 / 0750 目录）。读取是**流式**的（`Open` ⇒ `io.ReadSeekCloser`），`ReadAll` 只是需要整份字节时的便利函数 |
| `store/` | 元数据持久化接口 ＋ SQLite 实现 |
| `media/` | 核心规则：校验链 / EXIF 剥离 / 命名 / 派生图编排 |
| `derive/` | 派生图生成（320 / 768 / 1600）。**自带像素闸**（先 `DecodeConfig` 判尺寸再解码）与 ctx 检查 —— 补扫与直接调库都不经过上传校验，闸不能只放在上游 |
| `auth/` | HS256 令牌验签 ＋ `Scope`（目录前缀的**唯一**判定点，读写共用） |
| `pathscope/` | 「这个存储路径在不在某前缀内」这一条规则（按路径段判，防 `2026/1` 放行 `2026/11`） |
| `httpapi/` | HTTP 层（REST ＋ 静态托管 ＋ 错误码映射 ＋ CORS） |
| `cmd/weave-asset/` | 服务入口 ＋ `doctor` 部署期自检 |
| `cmd/contract/` | 契约测试 runner（A1 ＋ A2） |

**依赖全是纯 Go（无 CGO）**：`golang.org/x/image`、`golang-jwt/jwt/v5`、`oklog/ulid/v2`、`modernc.org/sqlite`
⇒ `CGO_ENABLED=0` 交叉编译出单文件，丢哪都能跑。

## 验收怎么跑

```bash
# 1) 契约向量（A1）：每个用例在干净环境（空库 ＋ 空存储）里独立跑
go run ./cmd/contract              # 加 -v 看每条断言的明细

# 2) 反向控制（A2）：逐条关掉某条规则，看**它自己的探针**会不会红
go run ./cmd/contract -mutations

# 3) 部署期检查：本地盘三条 R10（文件权限 / 目录 404 / 禁脚本执行）
#    ＋ 配置的那个驱动（往返探针、桶 ACL / 防盗链）
go run ./cmd/weave-asset doctor

# 4) 单元与端到端测试
go test ./...
```

### ⚠️ `doctor` 必须补跑一次 Linux

文件权限（0640 / 0750）是 **POSIX 语义** —— 在 Windows 上**无法断言**，
所以 `doctor` 在 Windows 上会把 `dc-file-mode` **显式 SKIP**（不假绿）。
完整验收必须在 Linux 上补跑：

```bash
# 用 Docker（Debian trixie ＝ 部署目标同款）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /tmp/weave-asset ./cmd/weave-asset
docker run --rm -v /tmp:/app:ro debian:trixie-slim \
  /bin/sh -c 'cp /app/weave-asset /tmp/wa && chmod +x /tmp/wa && /tmp/wa doctor'
```

预期输出（本地盘部署：**3 条全过、0 跳过**；首行会先打印当前存储驱动）：

```
存储驱动: local

PASS dc-file-mode           文件 640 / 目录 750（2026/11/01M7WV394CB7ZM60T83AFB1TR0.png）
PASS dc-dir-listing-404     媒体根目录与子目录均返回 404，未泄露任何列表
PASS dc-no-script-exec      按原始字节返回，未被执行
```

⚠️ 对象存储部署（`WEAVE_ASSET_STORAGE=oss|obs`）会多出该驱动的检查：`dc-storage-roundtrip`（真实的
写入 → 读回 → 删除）与 `dc-bucket-acl` / `dc-bucket-referer`（桶 ACL 与防盗链）；本地盘不跑往返探针
（那会把探针写进生产存储根）。详见 `deploy/object-storage.md`。

## 配置

服务读**环境变量**（命令行参数可覆盖）：

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `WEAVE_ASSET_SECRET` | — | **必填**。HS256 共享密钥；不入库、不进仓库 |
| `WEAVE_ASSET_MEDIA_ROOT` | `./data/media` | 存储根；**必须在 web 根之外**（R10） |
| `WEAVE_ASSET_DB` | `./data/assets.db` | SQLite 文件路径 |
| `WEAVE_ASSET_LISTEN` | `:8080` | 监听地址 |
| `WEAVE_ASSET_PUBLIC_PREFIX` | `/media/` | 媒体公开路径前缀 |
| `WEAVE_ASSET_MAX_BYTES` | — | 上传体积上限（R6）。⚠️ **设了它 = 关掉按 kind 分档**（所有类型共用这个值）；不设则用 spec 默认分档（视频 50 MiB、其余 20 MiB） |
| `WEAVE_ASSET_DERIVATIVES` | `async` | 派生图默认时机（`async` / `sync`） |
| `WEAVE_ASSET_CORS_ORIGINS` | — | 允许跨域的前端来源（逗号分隔）。⚠️ **拓扑 A（浏览器直连服务）必须配**，否则同源策略会把请求挡死；拓扑 B（宿主代理）不需要 |
| `WEAVE_ASSET_MEDIA_CACHE_CONTROL` | `public, max-age=31536000, immutable` | 媒体响应的 `Cache-Control`。⚠️ 若在 CDN / 网关给 `/media/` 加鉴权，必须改成 `private, no-store`（或在网关覆写） |
| `WEAVE_ASSET_STORAGE` | `local` | 存储驱动：`local` / `oss` / `obs`（**单活**）。对象存储的六项 `WEAVE_ASSET_{OSS,OBS}_*`（endpoint / bucket / AK / PUBLIC_BASE / SIGN_TTL）见 [`../deploy/object-storage.md`](../deploy/object-storage.md) |

## 边界（别在这里找）

- **不管理用户与角色** —— 只验签 + 按 `scope` 与目录前缀放行（`spec/auth.md` §1）。
  ⚠️ 目录前缀**读与写都生效**（§6.1）：越界的详情/改名/删除 ⇒ `404`（不泄露存在性），越界上传 ⇒ `403 outside_scope`。
- **不做引用检查** —— 删除前查引用由宿主负责；本服务不提供 `/references`，也不接受 `force`（§6）。
- **不绑数据库 / 对象存储** —— 只认 `Store` 与 `storage.Driver` 两个接口。
- **媒体读取默认公开** —— 正文里的 `<img src>` 不带令牌（§5）；响应带 `Cache-Control: immutable`（落盘名是 ULID，内容不可变；可用 `WEAVE_ASSET_MEDIA_CACHE_CONTROL` 覆写），支持 `Range` 与 `If-Modified-Since`。文档类（PDF / Office）带 `Content-Disposition: attachment` 强制下载；图片 / 视频 / 音频保持内联（面板要预览/播放）。⚠️ 对象存储部署下 `/media/…` 回 **302**，字节由桶发（见 `deploy/object-storage.md`）。

## 部署

容器化与部署步骤在 [`../deploy/`](../deploy/)：Dockerfile（多阶段 / 预编译两条路径）、compose、
Nginx 反代片段、部署期自检清单。

✅ 已在 2 核 2G 的 Debian 13.3 真机验证：容器内 `doctor` 3 条全过，真实上传→派生图→改名→删除全通。

