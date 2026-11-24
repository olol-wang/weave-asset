# 部署 weave-asset 服务

目标机：**2 核 2G**（可用内存约 1.6 GiB）＋ 3M 带宽 ⇒ 部署要克制：
派生图默认异步、单容器内存上限 512m、上传并发闸 4（服务内部，见
`httpapi.maxConcurrentUploads`）、端口只绑回环。

## ⚠️ 三个踩过的坑（别再踩）

| 坑 | 现象 | 结论 |
| --- | --- | --- |
| **运行时镜像装 apk 包** | `apk add ca-certificates tzdata` 在 Aliyun ECS 上**一直卡住**（Alpine CDN 不通） | **别装**：服务只处理本地文件、全用 UTC ⇒ 用不到这两个包 ⇒ 构建期**零网络依赖** |
| **`alpine:3.21` 这个 tag** | 国内镜像源（daocloud）对它返回 **404** ⇒ `docker build` 无限挂着 | 用 `alpine:3`（镜像源上有） |
| **容器内 `go mod download`** | 直连 `proxy.golang.org` 不通 ⇒ 多阶段构建失败 | Dockerfile 里 `ARG GOPROXY=https://goproxy.cn,direct` |

## 1. 准备密钥（**绝不入库**）

```bash
mkdir -p /opt/weave-asset && cd /opt/weave-asset
cp deploy/.env.example .env
openssl rand -base64 32        # 把结果填进 .env 的 WEAVE_ASSET_SECRET
chmod 600 .env
```

⚠️ **别用 `-secret` 把密钥交给命令行**（审计 F-23）：它会留在 shell history 与
`ps` / 进程列表里。`cmd/token` 默认读 `WEAVE_ASSET_SECRET` 环境变量，`export` 一次即可。

**轮换密钥**（会让所有已签发令牌立即失效，按需执行）：

```bash
# ① 换掉 .env 里的 WEAVE_ASSET_SECRET（openssl rand -base64 32）
# ② 重启服务（旧密钥签的令牌从这一刻起 401）
docker compose up -d --force-recreate
# ③ 各签发方同步换密钥 —— 它们各自持有一份，不会自动跟上
# ④ 旧令牌不回收：它们只是验签失败，无需清理（服务无状态）
```

## 2. 两种构建方式

### A. 低配构建机（推荐：不在机器上装 Go）

```bash
# 在开发机上交叉编译（静态、无 CGO）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -ldflags="-s -w" -o deploy/weave-asset ./cmd/weave-asset

# 打包成镜像（compose 不负责构建，只认现成镜像）
docker build -f deploy/Dockerfile.prebuilt -t weave-asset:local deploy/

# 把二进制 + Dockerfile.prebuilt + compose 传上去
scp deploy/weave-asset deploy/Dockerfile.prebuilt deploy/docker-compose.yml root@<host>:/opt/weave-asset/
```

### B. 标准多阶段构建（机器上有 Docker 就能编）

```bash
docker build -f server/Dockerfile -t weave-asset:local server/
```

## 3. 起服务

```bash
cd /opt/weave-asset
docker compose up -d
docker compose ps
docker compose logs -f weave-asset
```

- 端口：`127.0.0.1:18080` ⇒ **公网进不来**，对外走 Nginx（`nginx-weave-asset.conf`）。
- 数据：`weave-data` 卷（存储根 ＋ 元数据库）⇒ 容器重建不丢数据。

## 4. 部署期自检（**上线前必跑**）

```bash
docker compose exec weave-asset /app/weave-asset doctor
```

期望 **3 条全过、0 跳过**（本地盘部署；对象存储部署会多出该驱动的往返探针与桶侧检查）：

```
存储驱动: local

PASS dc-file-mode           文件 640 / 目录 750（2026/11/01M7WV394CB7ZM60T83AFB1TR0.png）
PASS dc-dir-listing-404     媒体根目录与子目录均返回 404，未泄露任何列表
PASS dc-no-script-exec      按原始字节返回，未被执行
```

⚠️ `dc-file-mode` 是 **POSIX 语义** ⇒ 在 Windows 上只会 SKIP；**必须在 Linux 上跑**才算数。

## 5. 冒烟（真机上传一张真图）

令牌由**宿主**签发（服务只验签，不管用户）：

```bash
# 生成一个测试令牌（scope 要含 asset:read / asset:write）
# ⚠️ 不用 -secret：命令默认读 WEAVE_ASSET_SECRET，写进命令行会进 history 与 ps
TOKEN=$(go run ./cmd/token -scopes asset:read,asset:write)

curl -sS -X POST http://127.0.0.1:18080/api/v1/assets \
  -H "Authorization: Bearer $TOKEN" \
  -F "file=@/path/to/real.jpg" -F "filename=real.jpg" | jq .

# 列表（按创建时间倒序）
curl -sS "http://127.0.0.1:18080/api/v1/assets?limit=5" -H "Authorization: Bearer $TOKEN" | jq .

# 媒体字节（公开读，不需要令牌）
curl -sS -o /dev/null -w '%{http_code} %{content_type}\n' http://127.0.0.1:18080/media/2026/11/<ULID>.jpg
```

## 6. 反代（Nginx）

```bash
cp nginx-weave-asset.conf /etc/nginx/sites-available/weave-asset
ln -sf /etc/nginx/sites-available/weave-asset /etc/nginx/sites-enabled/
nginx -t && systemctl reload nginx
```

⚠️ **备案前只在本机 / 内网用 `:80`；公网必须等 443。** 示例默认给的是 `:80` 过渡形态，
而它会 `Authorization: Bearer <JWT>` 走明文 —— 同一网络路径上的人抓到令牌，就能在 `exp`
之前拿走它的全部读写/删除权限。国内域名要先 ICP 备案才能绑 443，所以「明文期」常常是
数天到数周，不是几分钟。

- 备案通过后按 `nginx-weave-asset.conf` 末尾的注释块启用 443（证书路径、TLS 参数、HSTS 都写好了）；
- 启用 443 后，`:80` 只保留 ACME 挑战与 `301` 跳转（注释块里有现成的形态）；
- HSTS 先从小值（`max-age=300`）验证，稳定后再调大；`preload` 不要随手加。

证书用 certbot 签（**先备案再绑 443**）：`certbot certonly --webroot -w /var/www/certbot -d <域名>`。

## 7. 运维备忘

> ✅ **已在阿里云 ECS（Debian 13.7 / 2C2G）真机验证**：容器内 `doctor` 3 条全过；
> 真实上传 → 列表 → 取字节 → 异步派生图补齐 → 改名（URL 不变）→ 删除，**全部通过**。

| 事 | 怎么办 |
| --- | --- |
| 看派生图有没有补齐 | `GET /api/v1/assets/{id}` ⇒ `state` 与 `derivatives` |
| 服务重启后派生图卡在 `pending` | **不用管**：启动时会自动捞 pending 的资产重新排队（幂等覆盖） |
| 磁盘满了 | 存储根在卷里 ⇒ `docker system df` / `du -sh /var/lib/docker/volumes/*weave-data*` |
| 日志 | `docker compose logs weave-asset`（json-file，10m × 3 份轮转）。每行 access 带 `request_id` / `status` / `duration_ms` / `remote_ip`；同一请求的 `asset audit` 行用**同一个 id**，可直接 `grep <id>` 串起来。⚠️ `remote_ip` 要记真实调用方，须在 `.env` 打开 `WEAVE_ASSET_TRUST_PROXY=1`（仅在 nginx 之后才打开） |
| 备份 | ⚠️ **SQLite 开了 WAL**（`journal_mode=WAL`）⇒ 库旁边有 `assets.db-wal` 与 `assets.db-shm`。热备份要么三个文件一起拷、要么先 `sqlite3 assets.db 'PRAGMA wal_checkpoint(TRUNCATE)'` 再拷 `.db`；**只拷 `.db` 会丢掉最近未 checkpoint 的事务** |
| 升级 | 换二进制 ⇒ `docker compose up -d`（数据卷不受影响） |
| 停服 | `docker compose down`（**数据卷留着**；加 `-v` 才会删数据） |
