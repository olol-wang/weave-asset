// Package oss 是阿里云 OSS 存储驱动。
//
// 定位：只实现 storage.Driver 的五个必需方法，外加 storage.Redirector 这个**可选能力**
// —— 媒体字节不经本服务，由 302 把浏览器送到签名地址（ADR-0007）。
//
// ⚠️ 用**官方 SDK**（github.com/aliyun/aliyun-oss-go-sdk/oss），不是 S3 兼容层：
// 它可以切换的三家里有两家用自己的签名算法，S3 兼容端点覆盖不了 OSS 的语义。
//
// ⚠️ 这个 SDK **没有 go.mod**（模块代理里全是 `+incompatible`）⇒ 版本语义不受 semver
// 保护、传递依赖由本仓的 MVS 重新解析。`scripts/check-supply-chain.mjs` 的 FLOORS 表
// 管不到它，发版前必须单独跑 `govulncheck ./...`（AGENTS.md 已写明这条）。
package oss

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	sdkoss "github.com/aliyun/aliyun-oss-go-sdk/oss"

	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/storage"
)

// Config 是 OSS 驱动的配置。
type Config struct {
	// Endpoint 形如 `https://oss-cn-hangzhou.aliyuncs.com`。
	Endpoint string
	// Bucket 是桶名。
	Bucket string
	// AccessKeyID / AccessKeySecret 是访问凭据。
	AccessKeyID     string
	AccessKeySecret string
	// CacheControl 在**写入对象时**固化。
	//
	// ⚠️ 302 之后服务不再经手字节 ⇒ 响应头只能在 Put 时定下来（ADR-0007）。
	// 必须与 HTTP 层的媒体缓存策略同源，否则「直接读」与「跳转后读」两套缓存语义。
	CacheControl string
	// SignTTL 是签名地址的有效期；0 ⇒ 5 分钟。
	SignTTL time.Duration
	// PublicBase 非空 ⇒ **不签名**，直接拼「公开域名 + key」。
	//
	// ⚠️ 只适用于**桶公开读**的部署：URL 一旦外流就永久有效。默认空（走签名）。
	PublicBase string
}

// Driver 是 OSS 存储驱动。
type Driver struct {
	bucket *sdkoss.Bucket
	cfg    Config
	// signTTL 是生效的签名有效期（Config.SignTTL 或默认值）。
	signTTL time.Duration
}

// New 按配置造一个 OSS 驱动。
func New(cfg Config) (*Driver, error) {
	switch {
	case strings.TrimSpace(cfg.Endpoint) == "":
		return nil, errors.New("oss: 缺 endpoint")
	case strings.TrimSpace(cfg.Bucket) == "":
		return nil, errors.New("oss: 缺 bucket")
	case cfg.AccessKeyID == "" || cfg.AccessKeySecret == "":
		return nil, errors.New("oss: 缺 AccessKey")
	}
	client, err := sdkoss.New(strings.TrimSpace(cfg.Endpoint), cfg.AccessKeyID, cfg.AccessKeySecret)
	if err != nil {
		return nil, fmt.Errorf("oss: 建客户端: %w", err)
	}
	bucket, err := client.Bucket(cfg.Bucket)
	if err != nil {
		return nil, fmt.Errorf("oss: 取桶 %s: %w", cfg.Bucket, err)
	}
	return NewWithBucket(bucket, cfg), nil
}

// NewWithBucket 用已经建好的 bucket 造驱动。
//
// 存在的理由：单测要指向本地 stub 服务端（`oss.UseCname`），而生产要按 endpoint 拼域名
// —— 把「怎么连」留给调用方，驱动只管「怎么读写」。
func NewWithBucket(bucket *sdkoss.Bucket, cfg Config) *Driver {
	ttl := cfg.SignTTL
	if ttl <= 0 {
		ttl = storage.DefaultSignTTL
	}
	return &Driver{bucket: bucket, cfg: cfg, signTTL: ttl}
}

// 编译期断言：驱动必须满足契约接口。
var _ storage.Driver = (*Driver)(nil)

// 编译期断言：对象存储必须提供「直取地址」这项可选能力（302 托管的前提）。
var _ storage.Redirector = (*Driver)(nil)


// Put 写入对象，并把三个响应头固化在对象上。
//
// ⚠️ 为什么头部在这里定：302 之后字节不经过服务 ⇒ `Content-Type`、
//    `Content-Disposition`、`Cache-Control` 只能在写入时落到对象元数据。
//    取值必须与 httpapi 的内联托管同源（同一个 `media.MimeByExt` / `model.KindOf`），
//    否则「本地盘部署」与「对象存储部署」会给浏览器两套语义。
func (d *Driver) Put(ctx context.Context, relPath string, data []byte) error {
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return err
	}
	opts := []sdkoss.Option{
		sdkoss.WithContext(ctx),
		sdkoss.ContentType(media.ContentTypeFor(key)),
	}
	if d.cfg.CacheControl != "" {
		opts = append(opts, sdkoss.CacheControl(d.cfg.CacheControl))
	}
	if media.WantsAttachment(key) {
		opts = append(opts, sdkoss.ContentDisposition("attachment"))
	}
	if err := d.bucket.PutObject(key, bytes.NewReader(data), opts...); err != nil {
		return fmt.Errorf("oss: 写入 %s: %w", key, err)
	}
	return nil
}

// Open 打开对象，给一个可寻址的流。
//
// ⚠️ 对象存储没有「可寻址文件」：`Seek` 只能靠重新发一次 Range 请求实现。
//    这在请求路径上并不发生（媒体走 302，不在服务里读字节），只有派生图重跑、
//    sha256 复算、补扫这些**非请求路径**才会用到 ⇒ 包装可以很薄。
func (d *Driver) Open(ctx context.Context, relPath string) (io.ReadSeekCloser, fs.FileInfo, error) {
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return nil, nil, err
	}
	info, err := d.Stat(ctx, relPath)
	if err != nil {
		return nil, nil, err
	}
	return &object{
		ctx:  ctx,
		size: info.Size(),
		open: func(off int64) (io.ReadCloser, error) {
			opts := []sdkoss.Option{sdkoss.WithContext(ctx)}
			if off > 0 {
				// `bytes=<off>-`：从 off 读到结尾（NormalizedRange 不做校验，只拼头）。
				opts = append(opts, sdkoss.NormalizedRange(strconv.FormatInt(off, 10)+"-"))
			}
			return d.bucket.GetObject(key, opts...)
		},
	}, info, nil
}

// Delete 删除对象；不存在不算错（与 LocalDisk 同一口径）。
func (d *Driver) Delete(ctx context.Context, relPath string) error {
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return err
	}
	// OSS 的 DeleteObject 对不存在的 key 也返回成功，正好符合契约。
	if err := d.bucket.DeleteObject(key, sdkoss.WithContext(ctx)); err != nil {
		return fmt.Errorf("oss: 删除 %s: %w", key, err)
	}
	return nil
}

// Stat 返回对象信息（HEAD 请求）。
func (d *Driver) Stat(ctx context.Context, relPath string) (fs.FileInfo, error) {
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return nil, err
	}
	header, err := d.bucket.GetObjectMeta(key, sdkoss.WithContext(ctx))
	if err != nil {
		return nil, mapErr(err)
	}
	return infoFromHeader(path.Base(key), header), nil
}

// List 列出前缀下的所有对象（自动翻页）。
func (d *Driver) List(ctx context.Context, prefix string) ([]string, error) {
	clean := strings.Trim(strings.ReplaceAll(prefix, "\\", "/"), "/")
	var out []string
	token := ""
	for {
		opts := []sdkoss.Option{
			sdkoss.WithContext(ctx),
			sdkoss.MaxKeys(1000),
		}
		if clean != "" {
			opts = append(opts, sdkoss.Prefix(clean+"/"))
		}
		if token != "" {
			opts = append(opts, sdkoss.ContinuationToken(token))
		}
		res, err := d.bucket.ListObjectsV2(opts...)
		if err != nil {
			return nil, fmt.Errorf("oss: 列举 %q: %w", prefix, err)
		}
		for _, obj := range res.Objects {
			out = append(out, obj.Key)
		}
		if !res.IsTruncated || res.NextContinuationToken == "" {
			return out, nil
		}
		token = res.NextContinuationToken
	}
}

// MediaURL 给出浏览器可以直接取字节的地址（302 的目标）。
//
// 返回值 maxAge 是**允许缓存的时长**：签名地址本身会过期，缓存时长必须短于有效期，
// 否则浏览器缓存里那个地址会先失效 ⇒ 裂图。PublicBase 部署不签名 ⇒ 0（用默认长缓存）。
func (d *Driver) MediaURL(ctx context.Context, relPath string) (string, time.Duration, error) {
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return "", 0, err
	}
	if base := strings.TrimRight(strings.TrimSpace(d.cfg.PublicBase), "/"); base != "" {
		return base + "/" + key, 0, nil
	}
	signed, err := d.bucket.SignURL(key, sdkoss.HTTPGet, int64(d.signTTL/time.Second), sdkoss.WithContext(ctx))
	if err != nil {
		return "", 0, fmt.Errorf("oss: 签名 %s: %w", key, err)
	}
	// 留一分钟余量：刚好等于有效期时，浏览器缓存命中与签名过期会撞在同一秒。
	maxAge := d.signTTL - time.Minute
	if maxAge < 0 {
		maxAge = 0
	}
	return signed, maxAge, nil
}

// AuditBucket 自检桶侧策略（部署期检查用，不是契约能力）。
//
// 两条判据，ID 与 `spec/testdata/cases.json` 的 deployment_checks 一一对应：
//   - dc-bucket-acl：桶的读写权限与托管口径是否自洽
//     （配了 PUBLIC_BASE 却是私有桶 ⇒ 302 之后浏览器拿 403，而这个错在服务端日志里看不见）
//   - dc-bucket-referer：防盗链白名单配了没有（不配就等于把桶完全公开）
func (d *Driver) AuditBucket(ctx context.Context) ([]storage.AuditFinding, error) {
	acl, err := d.auditACL(ctx)
	if err != nil {
		return nil, err
	}
	referer := d.auditReferer(ctx)
	return []storage.AuditFinding{acl, referer}, nil
}

// auditACL 判断「桶 ACL 与托管口径是否自洽」。
func (d *Driver) auditACL(ctx context.Context) (storage.AuditFinding, error) {
	const id = "dc-bucket-acl"
	info, err := d.bucket.Client.GetBucketInfo(d.cfg.Bucket, sdkoss.WithContext(ctx))
	if err != nil {
		var svc sdkoss.ServiceError
		if errors.As(err, &svc) && svc.Code == "AccessDenied" {
			return storage.AuditFinding{ID: id, Detail: "读桶 ACL 被拒 —— AK 缺 oss:GetBucketInfo（只读即可，不要给写权限）"}, nil
		}
		return storage.AuditFinding{}, fmt.Errorf("oss: 读桶信息: %w", err)
	}
	acl := strings.ToLower(strings.TrimSpace(info.BucketInfo.ACL))
	publicRead := strings.Contains(acl, "public-read")
	needsPublic := strings.TrimSpace(d.cfg.PublicBase) != ""
	switch {
	case needsPublic && !publicRead:
		return storage.AuditFinding{
			ID:     id,
			Detail: "桶 ACL = " + acl + "，但配了 PUBLIC_BASE ⇒ 302 之后浏览器会拿到 403（服务端日志里看不出来）；把桶改成「公共读」，或清空 PUBLIC_BASE 走签名模式",
		}, nil
	case !needsPublic && publicRead:
		return storage.AuditFinding{ID: id, OK: true, Detail: "桶 ACL = " + acl + "（走签名模式，多开放了公共读，不致命）"}, nil
	default:
		return storage.AuditFinding{ID: id, OK: true, Detail: "桶 ACL = " + acl}, nil
	}
}

// auditReferer 判断防盗链白名单。
func (d *Driver) auditReferer(ctx context.Context) storage.AuditFinding {
	const id = "dc-bucket-referer"
	if strings.TrimSpace(d.cfg.PublicBase) == "" {
		// 私有桶模式靠签名，不依赖 Referer 白名单。
		return storage.AuditFinding{ID: id, Skip: true, Detail: "私有桶模式（未设 PUBLIC_BASE）⇒ 不依赖 Referer 白名单"}
	}
	res, err := d.bucket.Client.GetBucketReferer(d.cfg.Bucket, sdkoss.WithContext(ctx))
	if err != nil {
		// ⚠️ 这条最容易误判成「桶没配防盗链」，其实是 AK 少了一个读权限。
		var svc sdkoss.ServiceError
		if errors.As(err, &svc) && svc.Code == "AccessDenied" {
			return storage.AuditFinding{ID: id, Detail: "读桶 Referer 配置被拒 —— AK 缺 oss:GetBucketReferer（只读即可，不要给写权限）"}
		}
		return storage.AuditFinding{ID: id, Detail: "读桶 Referer 配置失败: " + err.Error()}
	}
	if len(res.RefererList) == 0 && res.RefererBlacklist == nil {
		return storage.AuditFinding{ID: id, Detail: "桶的 Referer 白名单为空 ⇒ 桶等于完全公开；用 `ossutil bucket-referer` 或控制台配一次"}
	}
	detail := "Referer 白名单已配：" + strings.Join(res.RefererList, ", ")
	if res.AllowEmptyReferer {
		// 不是失败：这是站点的取舍（复制链接直接打开 vs 更严格）。
		detail += "（⚠️ 放行空 Referer ⇒ 任何人拿着 URL 都能读）"
	}
	return storage.AuditFinding{ID: id, OK: true, Detail: detail}
}

// object 是「按 Seek 重新发 Range 请求」的可寻址流。
type object struct {
	ctx  context.Context
	size int64
	pos  int64
	body io.ReadCloser
	open func(off int64) (io.ReadCloser, error)
}

func (o *object) Read(p []byte) (int, error) {
	if o.pos >= o.size {
		return 0, io.EOF
	}
	if o.body == nil {
		body, err := o.open(o.pos)
		if err != nil {
			return 0, err
		}
		o.body = body
	}
	n, err := o.body.Read(p)
	o.pos += int64(n)
	if errors.Is(err, io.EOF) && o.pos < o.size {
		// 服务端提前收尾：下一次 Read 重开，不把半截当完整。
		o.closeBody()
	}
	return n, err
}

func (o *object) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = o.pos + offset
	case io.SeekEnd:
		abs = o.size + offset
	default:
		return 0, errors.New("oss: 非法 whence")
	}
	if abs < 0 {
		return 0, errors.New("oss: 负偏移")
	}
	if abs != o.pos {
		o.closeBody()
		o.pos = abs
	}
	return abs, nil
}

func (o *object) Close() error {
	o.closeBody()
	return nil
}

func (o *object) closeBody() {
	if o.body != nil {
		_ = o.body.Close()
		o.body = nil
	}
}

// objectInfo 是 fs.FileInfo 的最小实现（对象存储没有权限位与目录）。
type objectInfo struct {
	name string
	size int64
	mod  time.Time
}

func (i objectInfo) Name() string       { return i.name }
func (i objectInfo) Size() int64        { return i.size }
func (i objectInfo) Mode() fs.FileMode  { return 0o444 }
func (i objectInfo) ModTime() time.Time { return i.mod }
func (i objectInfo) IsDir() bool        { return false }
func (i objectInfo) Sys() any           { return nil }

// infoFromHeader 把 HEAD 的响应头翻成 fs.FileInfo。
func infoFromHeader(name string, header http.Header) fs.FileInfo {
	size, _ := strconv.ParseInt(header.Get("Content-Length"), 10, 64)
	var mod time.Time
	if raw := header.Get("Last-Modified"); raw != "" {
		if t, err := http.ParseTime(raw); err == nil {
			mod = t
		}
	}
	return objectInfo{name: name, size: size, mod: mod}
}

// mapErr 把「对象不存在」映射成契约里的哨兵（HTTP 层据此给 404）。
func mapErr(err error) error {
	var svc sdkoss.ServiceError
	if errors.As(err, &svc) {
		switch {
		case svc.StatusCode == http.StatusNotFound:
			return fs.ErrNotExist
		case svc.Code == "NoSuchKey" || svc.Code == "NoSuchObject":
			return fs.ErrNotExist
		}
	}
	return err
}
