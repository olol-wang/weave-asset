package oss

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sdkoss "github.com/aliyun/aliyun-oss-go-sdk/oss"

	"gitee.com/juzee_admin/weave-asset/server/storage"
)

const testBucket = "test-bucket"

// stubOSS 是一个最小的 OSS 端点：只实现驱动用到的五个动词。
//
// ⚠️ 它不校验签名 —— 这里要验的是**驱动怎么用 SDK**（头部固化、Range 取值、404 映射），
//    不是 OSS 的鉴权实现。真桶由 TestIntegration 覆盖（不设环境变量则 SKIP）。
type stubOSS struct {
	mu      sync.Mutex
	objects map[string][]byte
	headers map[string]http.Header
	reqs    []*http.Request
	missing map[string]bool
}

func newStubOSS() *stubOSS {
	return &stubOSS{
		objects: map[string][]byte{},
		headers: map[string]http.Header{},
		missing: map[string]bool{},
	}
}

func (s *stubOSS) key(p string) string {
	p = strings.TrimPrefix(p, "/")
	return strings.TrimPrefix(p, testBucket+"/")
}

func (s *stubOSS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.reqs = append(s.reqs, r.Clone(context.Background()))
	key := s.key(r.URL.Path)
	body, has := s.objects[key]
	meta := s.headers[key]
	missing := s.missing[key]
	s.mu.Unlock()

	if r.URL.Query().Get("list-type") == "2" {
		s.serveList(w, r)
		return
	}
	switch {
	case missing || (!has && r.Method != http.MethodPut && r.Method != http.MethodDelete):
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`<?xml version="1.0"?><Error><Code>NoSuchKey</Code><Message>no</Message></Error>`))
	case r.Method == http.MethodPut:
		data, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.objects[key] = data
		s.headers[key] = r.Header.Clone()
		s.mu.Unlock()
		w.Header().Set("ETag", `"stub"`)
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodHead:
		for _, h := range []string{"Content-Type", "Cache-Control", "Content-Disposition"} {
			if v := meta.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("Last-Modified", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodGet:
		start := int64(0)
		if raw := r.Header.Get("Range"); strings.HasPrefix(raw, "bytes=") {
			spec := strings.TrimSuffix(strings.TrimPrefix(raw, "bytes="), "-")
			if n, err := strconv.ParseInt(spec, 10, 64); err == nil {
				start = n
			}
		}
		if start >= int64(len(body)) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		part := body[start:]
		w.Header().Set("Content-Length", strconv.Itoa(len(part)))
		if start > 0 {
			w.WriteHeader(http.StatusPartialContent)
		}
		_, _ = w.Write(part)
	case r.Method == http.MethodDelete:
		s.mu.Lock()
		delete(s.objects, key)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *stubOSS) serveList(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	s.mu.Lock()
	var keys []string
	for k := range s.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	s.mu.Unlock()
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult>`)
	fmt.Fprintf(&b, "<Name>%s</Name><Prefix>%s</Prefix><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated>", testBucket, prefix)
	for _, k := range keys {
		fmt.Fprintf(&b, "<Contents><Key>%s</Key><Size>1</Size><LastModified>2026-11-01T00:00:00.000Z</LastModified><StorageClass>Standard</StorageClass><Type>Normal</Type></Contents>", k)
	}
	b.WriteString(`</ListBucketResult>`)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

func (s *stubOSS) lastReq(method string) *http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.reqs) - 1; i >= 0; i-- {
		if s.reqs[i].Method == method {
			return s.reqs[i]
		}
	}
	return nil
}

// newTestDriver 指向 stub 端点。
//
// ⚠️ 用 UseCname：把 bucket 名从 host 里摘掉，请求直接落到 `127.0.0.1:PORT/<key>`，
//    否则 SDK 会拼 `bucket.127.0.0.1` —— 那个域名解析不了。
func newTestDriver(t *testing.T, cfg Config) (*Driver, *stubOSS) {
	t.Helper()
	stub := newStubOSS()
	ts := httptest.NewServer(stub)
	t.Cleanup(ts.Close)
	client, err := sdkoss.New(ts.URL, "id", "secret", sdkoss.UseCname(true))
	if err != nil {
		t.Fatalf("建客户端: %v", err)
	}
	bucket, err := client.Bucket(testBucket)
	if err != nil {
		t.Fatalf("取桶: %v", err)
	}
	cfg.CacheControl = "public, max-age=31536000, immutable"
	return NewWithBucket(bucket, cfg), stub
}

const pngRel = "2026/11/01J8ZQ3K7YB2M4N6P8R0T2V4X6.png"

func TestPutFixesObjectHeaders(t *testing.T) {
	drv, stub := newTestDriver(t, Config{})
	ctx := context.Background()
	if err := drv.Put(ctx, pngRel, []byte{0x89, 'P', 'N', 'G'}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	req := stub.lastReq(http.MethodPut)
	if req == nil {
		t.Fatal("没发出 PUT")
	}
	// 302 之后服务不再发字节 ⇒ 这三个头只能在写入时固化。
	if got := req.Header.Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q，期望 image/png", got)
	}
	if got := req.Header.Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("Cache-Control = %q，期望固化缓存策略", got)
	}
	if got := req.Header.Get("Content-Disposition"); got != "" {
		t.Fatalf("图片不该强制下载，实际 %q", got)
	}
}

func TestPutMarksDocumentsAsAttachment(t *testing.T) {
	drv, stub := newTestDriver(t, Config{})
	ctx := context.Background()
	if err := drv.Put(ctx, "2026/11/01J8ZQ3K7YB2M4N6P8R0T2V4X6.pdf", []byte("%PDF-1.7")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	req := stub.lastReq(http.MethodPut)
	if req == nil {
		t.Fatal("没发出 PUT")
	}
	if got := req.Header.Get("Content-Disposition"); got != "attachment" {
		t.Fatalf("Content-Disposition = %q，期望 attachment（拓扑 B 下防止 PDF 同源内联）", got)
	}
	if got := req.Header.Get("Content-Type"); got != "application/pdf" {
		t.Fatalf("Content-Type = %q，期望 application/pdf", got)
	}
}

func TestOpenReadsWholeObject(t *testing.T) {
	drv, _ := newTestDriver(t, Config{})
	ctx := context.Background()
	want := []byte("0123456789")
	if err := drv.Put(ctx, pngRel, want); err != nil {
		t.Fatalf("Put: %v", err)
	}
	rc, info, err := drv.Open(ctx, pngRel)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if info.Size() != int64(len(want)) {
		t.Fatalf("Size = %d，期望 %d", info.Size(), len(want))
	}
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("字节 = %q，期望 %q", got, want)
	}
}

func TestOpenSeekIssuesRangeRequest(t *testing.T) {
	drv, stub := newTestDriver(t, Config{})
	ctx := context.Background()
	want := []byte("0123456789")
	if err := drv.Put(ctx, pngRel, want); err != nil {
		t.Fatalf("Put: %v", err)
	}
	rc, _, err := drv.Open(ctx, pngRel)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = rc.Close() }()

	// http.ServeContent 的第一步：Seek(0, io.SeekEnd) 问长度。
	end, err := rc.Seek(0, io.SeekEnd)
	if err != nil || end != int64(len(want)) {
		t.Fatalf("Seek(End) = %d, %v；期望 %d", end, err, len(want))
	}
	if _, err := rc.Seek(7, io.SeekStart); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	buf := make([]byte, 3)
	if _, err := io.ReadFull(rc, buf); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if string(buf) != "789" {
		t.Fatalf("从偏移 7 读到 %q，期望 789", buf)
	}
	req := stub.lastReq(http.MethodGet)
	if req == nil {
		t.Fatal("没发出 GET")
	}
	// 这是「对象存储没有可寻址文件」的代价：Seek 只能靠重新发 Range 请求。
	if got := req.Header.Get("Range"); got != "bytes=7-" {
		t.Fatalf("Range = %q，期望 bytes=7-", got)
	}
}

func TestStatMapsMissingToNotExist(t *testing.T) {
	drv, stub := newTestDriver(t, Config{})
	stub.missing[pngRel] = true
	_, err := drv.Stat(context.Background(), pngRel)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v，期望 fs.ErrNotExist（HTTP 层据此给 404）", err)
	}
}

func TestDeleteMissingIsNotAnError(t *testing.T) {
	drv, _ := newTestDriver(t, Config{})
	if err := drv.Delete(context.Background(), pngRel); err != nil {
		t.Fatalf("删除不存在的对象应成功（与 LocalDisk 同口径），实际 %v", err)
	}
}

func TestListReturnsKeys(t *testing.T) {
	drv, _ := newTestDriver(t, Config{})
	ctx := context.Background()
	for _, rel := range []string{pngRel, "2026/11/01J8ZQ3K7YB2M4N6P8R0T2V4X7.png"} {
		if err := drv.Put(ctx, rel, []byte("x")); err != nil {
			t.Fatalf("Put %s: %v", rel, err)
		}
	}
	got, err := drv.List(ctx, "2026/11")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("列出 %d 条，期望 2（%v）", len(got), got)
	}
}

func TestKeyRejectsTraversal(t *testing.T) {
	drv, _ := newTestDriver(t, Config{})
	for _, bad := range []string{"", "/", "../etc/passwd", "2026/../../x.png", "a//b.png"} {
		if _, err := drv.Stat(context.Background(), bad); !errors.Is(err, storage.ErrInvalidPath) {
			t.Fatalf("路径 %q 应被拒，实际 %v", bad, err)
		}
	}
}

func TestMediaURLUsesPublicBaseWhenSet(t *testing.T) {
	drv, _ := newTestDriver(t, Config{PublicBase: "https://cdn.example.com/"})
	url, maxAge, err := drv.MediaURL(context.Background(), pngRel)
	if err != nil {
		t.Fatalf("MediaURL: %v", err)
	}
	// 稳定地址 ⇒ 可以让浏览器与 CDN 长期缓存（maxAge=0 表示用默认长缓存）。
	want := "https://cdn.example.com/" + pngRel
	if url != want {
		t.Fatalf("url = %q，期望 %q", url, want)
	}
	if maxAge != 0 {
		t.Fatalf("maxAge = %v，期望 0（公开域名不需要短缓存）", maxAge)
	}
}

func TestMediaURLSignsWhenNoPublicBase(t *testing.T) {
	drv, _ := newTestDriver(t, Config{SignTTL: 10 * time.Minute})
	url, maxAge, err := drv.MediaURL(context.Background(), pngRel)
	if err != nil {
		t.Fatalf("MediaURL: %v", err)
	}
	if !strings.Contains(url, "Signature=") {
		t.Fatalf("私有桶模式应给出签名地址，实际 %q", url)
	}
	// 缓存时长必须短于有效期：否则浏览器缓存的地址会先过期 ⇒ 裂图。
	if maxAge <= 0 || maxAge >= 10*time.Minute {
		t.Fatalf("maxAge = %v，期望 (0, 10m)", maxAge)
	}
}

// TestIntegration 打真实桶。不设下面两个环境变量则 SKIP（不假装通过）。
//
//	WEAVE_ASSET_TEST_OSS_ENDPOINT / _BUCKET / _ACCESS_KEY_ID / _ACCESS_KEY_SECRET
func TestIntegration(t *testing.T) {
	endpoint := os.Getenv("WEAVE_ASSET_TEST_OSS_ENDPOINT")
	if endpoint == "" {
		t.Skip("未设 WEAVE_ASSET_TEST_OSS_ENDPOINT ⇒ 跳过真桶集成测试")
	}
	drv, err := New(Config{
		Endpoint:        endpoint,
		Bucket:          os.Getenv("WEAVE_ASSET_TEST_OSS_BUCKET"),
		AccessKeyID:     os.Getenv("WEAVE_ASSET_TEST_OSS_ACCESS_KEY_ID"),
		AccessKeySecret: os.Getenv("WEAVE_ASSET_TEST_OSS_ACCESS_KEY_SECRET"),
		CacheControl:    "public, max-age=60",
		PublicBase:      "https://example.com",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	rel := "2026/11/integration-" + strconv.FormatInt(time.Now().UnixNano(), 10) + ".png"
	data := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	if err := drv.Put(ctx, rel, data); err != nil {
		t.Fatalf("Put: %v", err)
	}
	t.Cleanup(func() { _ = drv.Delete(context.Background(), rel) })

	rc, info, err := drv.Open(ctx, rel)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || string(got) != string(data) || info.Size() != int64(len(data)) {
		t.Fatalf("读回不一致: size=%d err=%v", info.Size(), err)
	}
}
