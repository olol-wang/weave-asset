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

// Config 是 OBS 驱动的配置（字段集合与阿里 OSS 完全相同，见 storage.ObjectConfig）。
type Config = storage.ObjectConfig

// Driver 是 OBS 存储驱动。
type Driver struct {
	client *sdkobs.ObsClient
	bucket string
	// cfg 里的 SignTTL 已归一化为生效值（构造时补默认）。
	cfg Config
}

// New 按配置造一个 OBS 驱动。
func New(cfg Config) (*Driver, error) {
	if err := storage.ValidateObjectConfig("obs", cfg.Endpoint, cfg.Bucket, cfg.AccessKeyID, cfg.AccessKeySecret); err != nil {
		return nil, err
	}
	client, err := sdkobs.New(cfg.AccessKeyID, cfg.AccessKeySecret, strings.TrimSpace(cfg.Endpoint))
	if err != nil {
		return nil, fmt.Errorf("obs: 建客户端: %w", err)
	}
	return newWithClient(client, cfg), nil
}

// newWithClient 用已经建好的客户端造驱动（单测要指向本地 stub 端点）。
func newWithClient(client *sdkobs.ObsClient, cfg Config) *Driver {
	cfg.SignTTL = storage.SignTTLOrDefault(cfg.SignTTL)
	return &Driver{client: client, bucket: cfg.Bucket, cfg: cfg}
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
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return nil, nil, err
	}
	info, err := d.statKey(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	return storage.NewObjectStream(info.Size(), func(off int64) (io.ReadCloser, error) {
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
	}), info, nil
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
	return d.statKey(ctx, key)
}

// statKey 是 Stat 与 Open 共用的一次 HEAD（key 已经过 CleanKey）。
func (d *Driver) statKey(ctx context.Context, key string) (fs.FileInfo, error) {
	out, err := d.client.GetObjectMetadata(&sdkobs.GetObjectMetadataInput{Bucket: d.bucket, Key: key})
	if err != nil {
		return nil, mapErr(err)
	}
	return storage.NewFileInfo(path.Base(key), out.ContentLength, out.LastModified), nil
}

// List 列出前缀下的所有对象（自动翻页）。
func (d *Driver) List(ctx context.Context, prefix string) ([]string, error) {
	clean := storage.CleanPrefix(prefix)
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
		if !res.IsTruncated {
			return out, nil
		}
		// V1 分页在不带 delimiter 时 NextMarker 可能为空 ⇒ 用本页最后一个 key
		// 续标；否则 IsTruncated=true 会被当成列举完成，静默返回部分列表
		// （ocr 全仓扫描 H4）。空页又截断 ⇒ 报错而不是死循环或假完成。
		next := res.NextMarker
		if next == "" {
			if len(res.Contents) == 0 {
				return nil, fmt.Errorf("obs: 列举 %q 截断但无 marker 且本页为空", prefix)
			}
			next = res.Contents[len(res.Contents)-1].Key
		}
		// 进展检查：服务端/代理回同一页或末 key 为空串 ⇒ marker 不前进，拒绝死循环。
		if next == marker {
			return nil, fmt.Errorf("obs: 列举 %q marker 不前进（%q）", prefix, next)
		}
		marker = next
	}
}

// MediaURL 给出浏览器可以直接取字节的地址（302 的目标）。
func (d *Driver) MediaURL(ctx context.Context, relPath string) (string, time.Duration, error) {
	key, err := storage.CleanKey(relPath)
	if err != nil {
		return "", 0, err
	}
	if target, ok := storage.PublicObjectURL(d.cfg.PublicBase, key); ok {
		return target, 0, nil
	}
	out, err := d.client.CreateSignedUrl(&sdkobs.CreateSignedUrlInput{
		Method:  sdkobs.HTTP_GET,
		Bucket:  d.bucket,
		Key:     key,
		Expires: int(d.cfg.SignTTL / time.Second),
	})
	if err != nil {
		return "", 0, fmt.Errorf("obs: 签名 %s: %w", key, err)
	}
	return out.SignedUrl, storage.SignedURLCacheAge(d.cfg.SignTTL), nil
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
			return storage.AuditFinding{ID: id, Detail: "读桶 ACL 被拒 —— AK 缺 obs:bucket:GetBucketAcl（只读即可，不要给写权限）"}, nil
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

// mapErr 把「对象不存在」映射成契约里的哨兵（HTTP 层据此给 404）。
//
// ⚠️ 华为的 `ObsError.Status` 是**整行状态**（实测 `"404 Not Found"`），不是阿里那种整型状态码
//    ⇒ 只能按前缀比。写成 `== "404"` 会静默漏掉所有 404（这条是驱动一致性套件当场逮到的）。
func mapErr(err error) error {
	var oe sdkobs.ObsError
	if errors.As(err, &oe) {
		notFound := strings.HasPrefix(oe.Status, strconv.Itoa(http.StatusNotFound))
		if notFound || oe.Code == "NoSuchKey" || oe.Code == "NoSuchObject" {
			return fs.ErrNotExist
		}
	}
	return err
}
