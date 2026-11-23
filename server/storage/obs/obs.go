// Package obs 是华为云 OBS 存储驱动。
//
// 定位与阿里 OSS 驱动完全一致：五个必需方法 ＋ `storage.Redirector` 这个**可选能力**
// —— 媒体字节不经本服务，由 302 把浏览器送到签名地址或公开域名（ADR-0007）。
//
// ⚠️ 两家 SDK **没有共享抽象**：阿里用函数式选项 `GetObject(key, oss.Range(...))`，
// 华为用 Input 结构体 ＋ 指针返回。所以这里是第二份适配代码，不是第二个适配器参数。
//
// ⚠️ 这个 SDK 同样**没有 go.mod**（`+incompatible`）⇒ 版本语义不受 semver 保护、
// 传递依赖由本仓 MVS 重解析、供应链下限表管不到。发版前必须单独跑 `govulncheck ./...`。
package obs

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

	sdkobs "github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"

	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/storage"
)

// Config 是 OBS 驱动的配置（与阿里驱动的 Config 同形状，命名保持一致）。
type Config struct {
	// Endpoint 形如 `https://obs.cn-north-4.myhuaweicloud.com`。
	Endpoint string
	// Bucket 是桶名。
	Bucket string
	// AccessKeyID / AccessKeySecret 是访问凭据。
	AccessKeyID     string
	AccessKeySecret string
	// CacheControl 在**写入对象时**固化（302 之后服务不再经手字节）。
	CacheControl string
	// SignTTL 是签名地址的有效期；0 ⇒ 5 分钟。
	SignTTL time.Duration
	// PublicBase 非空 ⇒ **不签名**，直接拼「公开域名 + key」（桶公开读的部署）。
	PublicBase string
}

// Driver 是 OBS 存储驱动。
type Driver struct {
	client  *sdkobs.ObsClient
	bucket  string
	cfg     Config
	signTTL time.Duration
}

// New 按配置造一个 OBS 驱动。
func New(cfg Config) (*Driver, error) {
	switch {
	case strings.TrimSpace(cfg.Endpoint) == "":
		return nil, errors.New("obs: 缺 endpoint")
	case strings.TrimSpace(cfg.Bucket) == "":
		return nil, errors.New("obs: 缺 bucket")
	case cfg.AccessKeyID == "" || cfg.AccessKeySecret == "":
		return nil, errors.New("obs: 缺 AccessKey")
	}
	client, err := sdkobs.New(cfg.AccessKeyID, cfg.AccessKeySecret, strings.TrimSpace(cfg.Endpoint))
	if err != nil {
		return nil, fmt.Errorf("obs: 建客户端: %w", err)
	}
	return NewWithClient(client, cfg), nil
}

// NewWithClient 用已经建好的客户端造驱动（单测要指向本地 stub 端点）。
func NewWithClient(client *sdkobs.ObsClient, cfg Config) *Driver {
	ttl := cfg.SignTTL
	if ttl <= 0 {
		ttl = storage.DefaultSignTTL
	}
	return &Driver{client: client, bucket: cfg.Bucket, cfg: cfg, signTTL: ttl}
}

var _ storage.Driver = (*Driver)(nil)
var _ storage.Redirector = (*Driver)(nil)

// Put 写入对象，并把三个响应头固化在对象上。
//
// 与阿里驱动同一条口径：取值与 HTTP 层同源，否则两种部署给浏览器两套语义。
func (d *Driver) Put(ctx context.Context, relPath string, data []byte) error {
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return err
	}
	header := sdkobs.HttpHeader{ContentType: media.ContentTypeFor(key)}
	if d.cfg.CacheControl != "" {
		header.CacheControl = d.cfg.CacheControl
	}
	if media.WantsAttachment(key) {
		header.ContentDisposition = "attachment"
	}
	input := &sdkobs.PutObjectInput{
		PutObjectBasicInput: sdkobs.PutObjectBasicInput{
			ObjectOperationInput: sdkobs.ObjectOperationInput{Bucket: d.bucket, Key: key},
			HttpHeader:           header,
			ContentLength:        int64(len(data)),
		},
		Body: bytes.NewReader(data),
	}
	if _, err := d.client.PutObject(input); err != nil {
		return fmt.Errorf("obs: 写入 %s: %w", key, err)
	}
	return nil
}

// Open 打开对象，给一个可寻址的流。
//
// ⚠️ 与阿里驱动同样：对象存储没有可寻址文件，`Seek` 只能重新发一条 Range 请求。
//    这在请求路径上并不发生（媒体走 302），只有补扫 / 复算 / 派生图重跑会用到。
func (d *Driver) Open(ctx context.Context, relPath string) (io.ReadSeekCloser, fs.FileInfo, error) {
	info, err := d.Stat(ctx, relPath)
	if err != nil {
		return nil, nil, err
	}
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return nil, nil, err
	}
	return &object{
		size: info.Size(),
		open: func(off int64) (io.ReadCloser, error) {
			input := &sdkobs.GetObjectInput{
				GetObjectMetadataInput: sdkobs.GetObjectMetadataInput{Bucket: d.bucket, Key: key},
			}
			if off > 0 {
				// 与 HTTP 的 Range 同形：`bytes=<off>-` 表示从 off 读到结尾。
				input.Range = "bytes=" + strconv.FormatInt(off, 10) + "-"
			}
			out, err := d.client.GetObject(input)
			if err != nil {
				return nil, mapErr(err)
			}
			return out.Body, nil
		},
	}, info, nil
}

// Delete 删除对象；不存在不算错（与本地盘、阿里驱动同一口径）。
func (d *Driver) Delete(ctx context.Context, relPath string) error {
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return err
	}
	if _, err := d.client.DeleteObject(&sdkobs.DeleteObjectInput{Bucket: d.bucket, Key: key}); err != nil {
		if errors.Is(mapErr(err), fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("obs: 删除 %s: %w", key, err)
	}
	return nil
}

// Stat 返回对象信息（HEAD 请求）。
func (d *Driver) Stat(ctx context.Context, relPath string) (fs.FileInfo, error) {
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return nil, err
	}
	out, err := d.client.GetObjectMetadata(&sdkobs.GetObjectMetadataInput{Bucket: d.bucket, Key: key})
	if err != nil {
		return nil, mapErr(err)
	}
	return objectInfo{name: path.Base(key), size: out.ContentLength, mod: out.LastModified}, nil
}

// List 列出前缀下的所有对象（自动翻页）。
func (d *Driver) List(ctx context.Context, prefix string) ([]string, error) {
	clean := strings.Trim(strings.ReplaceAll(prefix, "\\", "/"), "/")
	marker := ""
	var out []string
	for {
		input := &sdkobs.ListObjectsInput{
			ListObjsInput: sdkobs.ListObjsInput{MaxKeys: 1000},
			Bucket:        d.bucket,
			Marker:        marker,
		}
		if clean != "" {
			input.Prefix = clean + "/"
		}
		res, err := d.client.ListObjects(input)
		if err != nil {
			return nil, fmt.Errorf("obs: 列举 %q: %w", prefix, err)
		}
		for _, obj := range res.Contents {
			out = append(out, obj.Key)
		}
		if !res.IsTruncated || res.NextMarker == "" {
			return out, nil
		}
		marker = res.NextMarker
	}
}

// MediaURL 给出浏览器可以直接取字节的地址（302 的目标）。
func (d *Driver) MediaURL(ctx context.Context, relPath string) (string, time.Duration, error) {
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return "", 0, err
	}
	if base := strings.TrimRight(strings.TrimSpace(d.cfg.PublicBase), "/"); base != "" {
		return base + "/" + key, 0, nil
	}
	out, err := d.client.CreateSignedUrl(&sdkobs.CreateSignedUrlInput{
		Method:  sdkobs.HTTP_GET,
		Bucket:  d.bucket,
		Key:     key,
		Expires: int(d.signTTL / time.Second),
	})
	if err != nil {
		return "", 0, fmt.Errorf("obs: 签名 %s: %w", key, err)
	}
	// 留一分钟余量：刚好等于有效期时，浏览器缓存命中与签名过期会撞在同一秒。
	maxAge := d.signTTL - time.Minute
	if maxAge < 0 {
		maxAge = 0
	}
	return out.SignedUrl, maxAge, nil
}

// AuditBucket 自检桶侧策略（部署期检查用，不是契约能力）。
//
// 两条判据，ID 与 `spec/testdata/cases.json` 的 deployment_checks 一一对应：
//   - dc-bucket-acl：桶是否「公共读」（配了 PUBLIC_BASE 却是私有桶 ⇒ 浏览器 403）
//   - dc-bucket-referer：防盗链白名单 —— ⚠️ 华为 SDK 没有读接口，只能 SKIP 并指明去控制台核对
func (d *Driver) AuditBucket(ctx context.Context) ([]storage.AuditFinding, error) {
	acl, err := d.auditACL(ctx)
	if err != nil {
		return nil, err
	}
	return []storage.AuditFinding{acl, d.auditReferer()}, nil
}

// auditACL 判断「桶 ACL 与托管口径是否自洽」。
//
// 华为的 ACL 是标准的 Grants 列表 ⇒ 找「AllUsers 且含 READ」那条授权。
func (d *Driver) auditACL(ctx context.Context) (storage.AuditFinding, error) {
	const id = "dc-bucket-acl"
	out, err := d.client.GetBucketAcl(d.bucket)
	if err != nil {
		var oe sdkobs.ObsError
		if errors.As(err, &oe) && (strings.HasPrefix(oe.Status, strconv.Itoa(http.StatusForbidden)) || oe.Code == "AccessDenied") {
			return storage.AuditFinding{ID: id, Detail: "读桶 ACL 被拒 —— AK 缺 obs:GetBucketAcl（只读即可，不要给写权限）"}, nil
		}
		return storage.AuditFinding{}, fmt.Errorf("obs: 读桶 ACL: %w", err)
	}
	publicRead := false
	for _, g := range out.Grants {
		allUsers := strings.Contains(string(g.Grantee.URI), "AllUsers") || strings.Contains(g.Grantee.ID, "AllUsers")
		read := strings.Contains(strings.ToUpper(string(g.Permission)), "READ")
		if allUsers && read {
			publicRead = true
			break
		}
	}
	needsPublic := strings.TrimSpace(d.cfg.PublicBase) != ""
	switch {
	case needsPublic && !publicRead:
		return storage.AuditFinding{
			ID:     id,
			Detail: "桶不是公共读，但配了 PUBLIC_BASE ⇒ 302 之后浏览器会拿到 403（服务端日志里看不出来）；把桶改成「公共读」，或清空 PUBLIC_BASE 走签名模式",
		}, nil
	case !needsPublic && publicRead:
		return storage.AuditFinding{ID: id, OK: true, Detail: "桶是公共读（走签名模式，多开放了公共读，不致命）"}, nil
	default:
		return storage.AuditFinding{ID: id, OK: true, Detail: "桶 ACL 与托管口径自洽（公共读=" + strconv.FormatBool(publicRead) + "）"}, nil
	}
}

// auditReferer 判断防盗链白名单。
//
// ⚠️ 只能 SKIP：华为 SDK 没有暴露「读桶防盗链配置」的接口，服务端判不出来。
//    跳过时要写清原因并指出该去哪核对 —— 不能假装通过。
func (d *Driver) auditReferer() storage.AuditFinding {
	const id = "dc-bucket-referer"
	if strings.TrimSpace(d.cfg.PublicBase) == "" {
		return storage.AuditFinding{ID: id, Skip: true, Detail: "私有桶模式（未设 PUBLIC_BASE）⇒ 不依赖 Referer 白名单"}
	}
	return storage.AuditFinding{ID: id, Skip: true, Detail: "华为 SDK 未暴露防盗链配置的读取 ⇒ 请在控制台「桶 → 基础配置 → 防盗链」人工核对"}
}

// object 是「按 Seek 重新发 Range 请求」的可寻址流。
type object struct {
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
		return 0, errors.New("obs: 非法 whence")
	}
	if abs < 0 {
		return 0, errors.New("obs: 负偏移")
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

// mapErr 把「对象不存在」映射成契约里的哨兵（HTTP 层据此给 404）。
//
// ⚠️ 华为的 `ObsError` 用**字符串** `Status`（"404"）而不是整型状态码 ——
//    与阿里那套 `ServiceError.StatusCode` 不同，不能共用一个判断。
func mapErr(err error) error {
	var oe sdkobs.ObsError
	if errors.As(err, &oe) {
		// ⚠️ 华为这里的 `Status` 是**整行状态**（实测 `"404 Not Found"`），不是阿里那种
		//    整型状态码 ⇒ 只能按前缀比。写成 `== "404"` 会静默漏掉所有 404。
		notFound := strings.HasPrefix(oe.Status, strconv.Itoa(http.StatusNotFound))
		if notFound || oe.Code == "NoSuchKey" || oe.Code == "NoSuchObject" {
			return fs.ErrNotExist
		}
	}
	return err
}
