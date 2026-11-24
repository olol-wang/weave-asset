# 对象存储（阿里 OSS / 华为 OBS）接入手册

> 对应决策：`docs/adr/0007-media-serving-is-separable-from-storage.md`。
> 一句话：**文章里永远只有 `/media/…`**，字节由对象存储直接发给浏览器，服务只回一个 302。

## 1. 形态

```
浏览器  ──GET /media/2026/11/<ULID>.jpg──▶  服务（回 302）
                                              │
                                              ▼
                                        https://<桶或 CDN 域名>/2026/11/<ULID>.jpg
```

- 存储 key **就是** `storage_path`（R1：`YYYY/MM/<ULID>.<ext>`）⇒ 302 的地址是「base + key」纯拼接。
- **单活**：同一时刻只有一个驱动在服务。换驱动 = 搬完存量再改配置（见 §4）。
  没有「新上传写新桶、旧资产留旧桶」那种并存形态 —— 那会让派生图写回、删除、补扫都得先查资产属于哪个驱动。

## 2. 必配项（两项缺一不可）

### 2.1 服务侧环境变量

| 变量 | 说明 |
| --- | --- |
| `WEAVE_ASSET_STORAGE` | `local`（默认）/ `oss` / `obs` |
| `WEAVE_ASSET_OSS_ENDPOINT` | 形如 `https://oss-cn-hangzhou.aliyuncs.com`（不带 bucket） |
| `WEAVE_ASSET_OSS_BUCKET` | 桶名 |
| `WEAVE_ASSET_OSS_ACCESS_KEY_ID` / `_ACCESS_KEY_SECRET` | 具备该桶读写权限的 AK |
| `WEAVE_ASSET_OSS_PUBLIC_BASE` | 桶域名或 CDN 域名，**推荐**。设了它 302 的地址才稳定、才能被 CDN 与浏览器缓存 |
| `WEAVE_ASSET_OSS_SIGN_TTL` | 只有**不设** `PUBLIC_BASE`（私有桶模式）时才生效，如 `5m` |
| `WEAVE_ASSET_OBS_ENDPOINT` | 形如 `https://obs.cn-north-4.myhuaweicloud.com`（不带 bucket） |
| `WEAVE_ASSET_OBS_BUCKET` / `_ACCESS_KEY_ID` / `_ACCESS_KEY_SECRET` | 同形，换成华为的桶与 AK |
| `WEAVE_ASSET_OBS_PUBLIC_BASE` / `_SIGN_TTL` | 同形，语义与上表两行完全一致 |

三家共用同一段代码路径：`local` 由服务自己发字节，`oss` / `obs` 只回 302。

#### ⚠️ Endpoint 用**内网**，PUBLIC_BASE 用**外网**（配错就是白烧流量）

浏览器永远不会访问 `WEAVE_ASSET_OSS_ENDPOINT` —— 它只给**服务自己**用（写入、补扫、复算）。
所以：

| 变量 | 该填 | 理由 |
| --- | --- | --- |
| `WEAVE_ASSET_OSS_ENDPOINT` | 同地域**内网** endpoint，如 `https://oss-cn-beijing-internal.aliyuncs.com` | 服务与桶同地域时走内网，**不计外网流量费**、也不占那 3M 上行 |
| `WEAVE_ASSET_OSS_PUBLIC_BASE` | 外网**桶域名**或**自定义 CNAME 域名**，如 `https://juzee-public.oss-cn-beijing.aliyuncs.com` | 302 的 `Location` 要发给浏览器，必须是公网可达的域名 |

⚠️ 内网 endpoint 只对**同地域**的 ECS 有效；跨地域或本机开发请用外网 endpoint（`oss-cn-<region>.aliyuncs.com`），
否则会连不上而不是走慢。

⚠️ 用自定义 CNAME 域名当 `PUBLIC_BASE` 有个额外好处：以后接 CDN 只改 DNS，**正文里的 `/media/…` 一个字都不用动**；
前提是该域名已解析到桶且 HTTPS 证书配好。

⚠️ 桶的**读写权限**必须是「公共读」（私有桶请改走签名模式，把 `PUBLIC_BASE` 留空）。桶是私有时，
302 把浏览器送到桶会拿到 403 —— 这个错在服务端日志里看不出来，只在浏览器 Network 面板里。

⚠️ `WEAVE_ASSET_MEDIA_CACHE_CONTROL` 若改过，两边要一致：302 之后响应头只能在**写入对象时**固化，
服务侧那份用于 302 本身的缓存，桶里那份用于最终字节。

### 2.2 桶侧：Referer 白名单（防盗链）

**这一步不做，等于桶完全公开。** 在控制台或 CLI 配一次即可，不要写进服务启动流程
（服务不该持有改桶配置的权限）。

阿里云 OSS：

```bash
# 白名单：站点自己的域名；第二个参数 = 是否放行空 Referer
ossutil bucket-referer --method put oss://<bucket> \
  --referer "https://cms.example.com,https://www.example.com" \
  --allow-empty-referer false
```

华为云 OBS：控制台 → 桶 → 基础配置 → **防盗链**，填白名单域名，同理关闭「允许空 Referer」。

#### 必须知道的三个边界

1. **防盗链不是授权。** Referer 是客户端自己写的 —— `curl -H 'Referer: https://cms.example.com'`
   就能把图拿走。它挡的是「别家网站嵌你的图、烧你的流量」，挡不住「有人存心下载」。
   这是 `spec/auth.md` §5「媒体一旦入库即公开可取」的既有定性，本次不改变它。
2. **放行空 Referer = 任何人粘 URL 到地址栏都能看。** 关掉更严格，但代价是：
   用户「右键复制图片地址 → 新标签打开」会 403；站点若设了 `Referrer-Policy: no-referrer`，
   图片会**整站裂图**。现代默认是 `strict-origin-when-cross-origin`（跨域只发源），按域名白名单能命中。
3. **HTTPS 页面引 HTTP 桶不发 Referer** ⇒ 桶必须也走 HTTPS，否则白名单必然误杀。

#### ⚠️ 用 OSS **默认域名**访问图片会被平台强制下载（不是开关，关不掉）

现象：`curl -I` 看到 `x-oss-force-download: true` 与 `Content-Disposition: attachment`，
连 PNG 也被浏览器下载。

原因（阿里云官方口径）：这是 OSS 对**默认域名 / 传输加速域名**的平台级安全策略 ——
特定时间点之后创建的桶，用默认域名访问图片与 HTML 时，平台自动加这两个头。
**它不是桶上的一个开关**，控制台与手机端都找不到可关的地方。

解法只有一条：**绑自定义域名**（`域名管理 → 绑定自定义域名` ＋ 证书托管）。绑好之后
把 `WEAVE_ASSET_OSS_PUBLIC_BASE` 换成那个域名，302 的目标就换成它，强制下载头随之消失。

⚠️ 绑域名的验收别只看控制台「已绑定」：先用 `curl -I` 打一次，两个症状说明还差一步 —

| 症状 | 含义 |
| --- | --- |
| `403 HostForbidden`（`0003-00001404`） | DNS 已指向 OSS，但桶上**没有**绑这个域名（或校验未通过） |
| `curl: (60) SEC_E_WRONG_PRINCIPAL` | 域名没绑证书 ⇒ HTTPS 用不了（HTTP 能用也不该用） |

### 2.3 桶侧：访问权限

公有读（配合 §2.2 的 Referer 白名单）。若因合规必须私有，就把 `WEAVE_ASSET_OSS_PUBLIC_BASE` 留空走签名模式 ——
代价是 302 的 `Location` 每次都变，**CDN 与浏览器都缓存不了**，每张图的首个请求都要回一次源站
（很小，但服务必须在线；签名有效期一到还会再回一次）。

⚠️ **302 部署下服务不再查存在性**：`/media/…` 一律先回 302，不存在的对象由桶回 404。服务**不**先 `Stat`
—— 那会让每个请求多一次 HEAD，302 的意义（服务只回几百字节）就没了。只有 `MediaURL` 失败、退回内联托管时，
404 才由服务判。

⚠️ `X-Content-Type-Options: nosniff` 不在对象元数据里（两家都只允许固化 `Content-Type` / `Cache-Control` /
`Content-Disposition`）⇒ 302 部署下这个头**只能由 CDN 或反向代理补**（仓库的 `deploy/nginx-weave-asset.conf`
已给 `/media/` 加上）；两者都没接时它缺失，浏览器按桶返回的 `Content-Type` 渲染（内容类型在写入时已按扩展名
固化，风险主要落在未知类型的 `application/octet-stream` 上）。

### 2.4 子账号与最小权限（别用主账号 AK）

给服务单独一个 RAM 子账号，策略只开到**这一个桶**、只开服务真正会调的动作：

```json
{
  "Version": "1",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["oss:PutObject", "oss:GetObject", "oss:DeleteObject"],
      "Resource": ["acs:oss:*:*:<bucket>/*"]
    },
    {
      "Effect": "Allow",
      "Action": ["oss:ListObjects", "oss:GetBucketInfo", "oss:GetBucketReferer"],
      "Resource": ["acs:oss:*:*:<bucket>"]
    }
  ]
}
```

- `oss:GetObject` 同时覆盖 HEAD（驱动的 `Stat` 用它）；**退回内联托管**时的 404 判定也走它 ——
  302 路径不查存在性，见 §2.3。
- `oss:ListObjects` 是列举；`oss:GetBucketInfo` / `oss:GetBucketReferer` 只给 `doctor` 读桶 ACL 与防盗链用 —— **只读**。
- ⚠️ **不要给** `oss:PutBucketReferer` / `oss:PutBucketAcl` 这类写桶配置的权限：改桶策略应该是人的动作，
  服务被攻破时不该顺手把桶翻成公开。
- ⚠️ **不要给** `oss:*`。上面六条就是这个库的全部需要。
- 建议先不加 IP 条件（冒烟测试要从本机跑），**冒烟通过后再**把源 IP 收窄到 ECS 公网地址。

#### 华为侧的等价做法（IAM 子用户）

华为没有 RAM 那套 `acs:*` 资源串，权限写在 IAM 自定义策略里（动作名 `obs:<资源类型>:<操作>`，
资源只有 `bucket` 与 `object` 两级）：

```json
{
  "Version": "1.1",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["obs:object:PutObject", "obs:object:GetObject", "obs:object:DeleteObject"],
      "Resource": ["obs:*:*:object:<bucket>/*"]
    },
    {
      "Effect": "Allow",
      "Action": ["obs:bucket:ListBucket", "obs:bucket:GetBucketAcl"],
      "Resource": ["obs:*:*:bucket:<bucket>"]
    }
  ]
}
```

- `obs:bucket:ListBucket` 是列举（`Driver.List`）；`obs:bucket:GetBucketAcl` 只给 `doctor` 读桶 ACL 用 —— **只读**。
- 同样**不要给** `obs:bucket:PutBucketAcl` / `obs:bucket:PutBucketReferer` 这类写桶配置的权限，也不要给 `obs:*`。
- 动作名以华为云 IAM 的「OBS 权限」文档为准（2026-11 核对过一次）；控制台策略编辑器里能按名字搜到。

## 3. 上 CDN（可选，第二阶段）

要做「既有缓存、又不公读」，正确形态是 **CDN + 私有源站回源鉴权**，不是把签名塞进 302：

1. 桶保持私有，CDN 回源时带 OSS 的私有 Bucket 回源凭据（控制台配）。
2. `WEAVE_ASSET_OSS_PUBLIC_BASE` 改成 CDN 域名 ⇒ 302 的地址稳定 ⇒ CDN 可缓存。
3. CDN 侧再配防盗链 / 限速 / 用量封顶。

⚠️ 这一步会把安全边界从「桶级白名单」挪到「CDN 域名级」：CDN 地址本身是公开可读的。
「每个请求都鉴权」与「CDN 缓存命中」在物理上互斥，只能选一个。

## 4. 换驱动：手工搬存量（**没有** `migrate` 子命令）

存储不会经常变，所以这件事按一次性作业处理。

```bash
# ① 停写：把服务切到只读（或直接停服），避免搬的过程中还有新对象落本地盘
# ② 搬：ossutil 的 cp -r 会保留目录结构 ⇒ key 天然等于 storage_path
ossutil cp -r ./data/media/ oss://<bucket>/ --update

# ③ 对账（关键，别跳过）：随机抽若干条，比对 sha256
#    本地文件的 sha256 与资产记录里的 sha256 都是「剥离 EXIF 后、派生前」的字节
#    —— 对象存储里存的就是同一份字节，所以两边必须相等
sha256sum ./data/media/2026/11/<ULID>.jpg
ossutil stat oss://<bucket>/2026/11/<ULID>.jpg   # 看 Content-MD5 / ETag（非分片上传时 ETag = MD5）

# ④ 改配置：WEAVE_ASSET_STORAGE=oss + §2.1 的变量 ⇒ 重启
# ⑤ 回归：随便打开几篇已发布文章，确认图片 200（而不是 302 到 404）
```

⚠️ **顺序不能反**：先改配置再搬，`/media/2026/11/…` 的 302 会指向一个还不存在的对象 ⇒
历史内容当场整片裂图。

## 5. 两家对象存储的实现差异（给维护者看）

驱动是**两份独立适配**，不是「一个适配器换参数」——两家 SDK 的 API 形状完全不同：

| | 阿里 OSS | 华为 OBS |
| --- | --- | --- |
| SDK | `aliyun-oss-go-sdk` | `huaweicloud-sdk-go-obs` |
| 写入 | 函数式选项 `PutObject(key, reader, oss.ContentType(...))` | Input 结构体 `PutObjectInput{...}` |
| 读取 | `GetObject(key, oss.Range(...))` 返回 `io.ReadCloser` | `GetObjectInput.Range = "bytes=N-"`，取 `out.Body` |
| 签名 | `bucket.SignURL(key, oss.HTTPGet, 秒)` | `CreateSignedUrl{Method, Bucket, Key, Expires}` |
| 404 判定 | `ServiceError.StatusCode == 404` | `ObsError.Status == "404 Not Found"`（**整行状态**，只能按前缀比） |

⚠️ 两个 SDK 都**没有 `go.mod`**（模块代理里全是 `+incompatible`）⇒ 版本语义不受 semver 保护、
传递依赖由本仓 MVS 重解析、`check-supply-chain` 的已知下限表管不到。**发版前必须单独跑**
`govulncheck ./...`。华为 SDK 额外会经 `golang.org/x/net` 带入 idna 与 x/text。

⚠️ 两家行为一致性不靠人记：`server/storage/drivertest` 里一份用例，三家驱动都跑
（本地盘跑通用七条，两个对象驱动再加「固化响应头」「Seek 后发 Range」与「直取地址」三组）。

桶侧防盗链两家都有：华为在控制台 → 桶 → 基础配置 → **防盗链**，语义与阿里的 Referer 白名单一致
（包含「允许空 Referer」开关，取舍见 §2.2 的三条边界）。

## 6. 项目级 `.env`（别写进系统环境变量）

`WEAVE_ASSET_*` 这些键**不设进系统/用户环境变量**也完全够用，分两种场景：

### 6.1 生产（docker compose）—— 自动

`deploy/.env` 就是项目级配置，`docker compose` 会自己读它。模板见 `deploy/.env.example`。

```bash
cd deploy && cp .env.example .env && $EDITOR .env   # 填 SECRET 与存储项
docker compose up -d
```

⚠️ `.env` 在 `.gitignore` 里（`.env.*` 也是，只留 `.env.example`）⇒ AK/SK 不会入库。

### 6.2 本机（`doctor` / `go test`）—— 需要注入

**Go 进程不会自己读 `.env`**（`loadConfig` 只认 `os.Getenv`），所以要有个入口把文件塞进
进程环境，而不是写进系统设置。用仓库自带的脚本：

```bash
# 仓库根放一个 .env（同样被 gitignore），内容照 deploy/.env.example 抄
cp deploy/.env.example .env && $EDITOR .env

# 跑 doctor：只影响这一条命令所在的进程
node scripts/run-with-env.mjs -- go -C server run ./cmd/weave-asset doctor

# 跑真桶冒烟（阿里）
node scripts/run-with-env.mjs -- go -C server test ./storage/oss/ -run TestIntegration -v

# 跑真桶冒烟（华为）
node scripts/run-with-env.mjs -- go -C server test ./storage/obs/ -run TestIntegration -v
```

脚本只做三件事：解析 `KEY=VALUE`（忽略 `#` 与 `export `）、只覆盖文件里出现的键、
**只打印键名不打印值**。所以 AK/SK 不会出现在终端回滚里。

⚠️ 一次性的临时变量仍然可以直接在 shell 里设（`$env:WEAVE_ASSET_STORAGE='oss'`），
但那种变量**只属于当前 shell**，关掉就没了 —— 适合试参数，不适合当配置。
