package oss

import (
	"context"
	"io"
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
	"gitee.com/juzee_admin/weave-asset/server/storage/drivertest"
)

const testBucket = "test-bucket"

// testCacheControl 与 HTTP 层默认值同源；这里只需要一个带 max-age 的值。
const testCacheControl = "public, max-age=31536000, immutable"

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
	// referer 是桶的 Referer 白名单（AuditBucket 的判据）。
	referer []string
	// acl 是桶的读写权限；空 = public-read。
	acl string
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

// headerOf 返回某对象**写入时固化**的响应头（一致性套件的观察点）。
func (s *stubOSS) headerOf(rel string) http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.headers[rel].Clone()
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
	// 桶级 Referer 配置（GetBucketReferer 打的是 `?referer`）。
	if r.Method == http.MethodGet && r.URL.Query().Has("bucketInfo") {
		s.serveBucketInfo(w)
		return
	}
	if r.Method == http.MethodGet && r.URL.Query().Has("referer") {
		s.serveReferer(w)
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

// serveBucketInfo 返回桶信息（ACL 在里面）。
func (s *stubOSS) serveBucketInfo(w http.ResponseWriter) {
	s.mu.Lock()
	acl := s.acl
	s.mu.Unlock()
	if acl == "" {
		acl = "public-read"
	}
	body := `<?xml version="1.0" encoding="UTF-8"?><BucketInfo><Bucket><Name>` + testBucket +
		`</Name><AccessControlList><Grant>` + acl + `</Grant></AccessControlList></Bucket></BucketInfo>`
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

// serveReferer 返回桶的防盗链配置。
func (s *stubOSS) serveReferer(w http.ResponseWriter) {
	s.mu.Lock()
	list := append([]string(nil), s.referer...)
	s.mu.Unlock()
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><RefererConfiguration><AllowEmptyReferer>false</AllowEmptyReferer><RefererList>`)
	for _, ref := range list {
		b.WriteString("<Referer>" + ref + "</Referer>")
	}
	b.WriteString(`</RefererList></RefererConfiguration>`)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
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
	b.WriteString("<Name>" + testBucket + "</Name><Prefix>" + prefix + "</Prefix><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated>")
	for _, k := range keys {
		b.WriteString("<Contents><Key>" + k + "</Key><Size>1</Size>")
		b.WriteString("<LastModified>2026-11-01T00:00:00.000Z</LastModified><StorageClass>Standard</StorageClass><Type>Normal</Type></Contents>")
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

// newHarness 指向 stub 端点，并把「固化的头」与「直取地址形状」两项观察点交给一致性套件。
//
// ⚠️ 用 UseCname：把 bucket 名从 host 里摘掉，请求直接落到 `127.0.0.1:PORT/<key>`，
//    否则 SDK 会拼 `bucket.127.0.0.1` —— 那个域名解析不了。
func newHarness(t *testing.T, cfg Config) drivertest.Harness {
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
	cfg.CacheControl = testCacheControl
	return drivertest.Harness{
		Driver:  NewWithBucket(bucket, cfg),
		Headers: stub.headerOf,
		WantURL: func(t *testing.T, rel, url string, maxAge int) {
			t.Helper()
			if cfg.PublicBase != "" {
				// 公有桶：地址稳定 ⇒ 浏览器与 CDN 都能长期缓存（maxAge=0 表示用默认长缓存）。
				if want := strings.TrimRight(cfg.PublicBase, "/") + "/" + rel; url != want {
					t.Fatalf("url = %q，期望 %q", url, want)
				}
				if maxAge != 0 {
					t.Fatalf("maxAge = %d，期望 0（公开域名不需要短缓存）", maxAge)
				}
				return
			}
			// 私有桶：签名地址；缓存时长必须短于有效期，否则缓存里的地址先过期 ⇒ 裂图。
			if !strings.Contains(url, "Signature=") {
				t.Fatalf("私有桶模式应给出签名地址，实际 %q", url)
			}
			const ttl = 600
			if maxAge <= 0 || maxAge >= ttl {
				t.Fatalf("maxAge = %d，期望 (0, %d)", maxAge, ttl)
			}
		},
	}
}

// TestContractPublicBase：公有桶 ＋ 稳定地址（推荐形态）。
func TestContractPublicBase(t *testing.T) {
	drivertest.Run(t, func(t *testing.T) drivertest.Harness {
		return newHarness(t, Config{PublicBase: "https://cdn.example.com/"})
	})
}

// TestContractSignedURL：私有桶 ＋ 短时签名（备选形态）。
func TestContractSignedURL(t *testing.T) {
	drivertest.Run(t, func(t *testing.T) drivertest.Harness {
		return newHarness(t, Config{SignTTL: 10 * time.Minute})
	})
}

// TestOpenSeekIssuesRangeRequest 是 OSS 专属判据：对象存储没有可寻址文件，
// Seek 只能靠重新发一条 Range 请求 —— 一致性套件看不见这件事（它只看结果字节）。
func TestOpenSeekIssuesRangeRequest(t *testing.T) {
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
	drv := NewWithBucket(bucket, Config{CacheControl: testCacheControl})
	ctx := context.Background()
	const rel = "2026/11/01J8ZQ3K7YB2M4N6P8R0T2V4X6.png"
	if err := drv.Put(ctx, rel, []byte("0123456789")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	rc, _, err := drv.Open(ctx, rel)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if _, err := rc.Seek(7, io.SeekStart); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	buf := make([]byte, 3)
	if _, err := io.ReadFull(rc, buf); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	req := stub.lastReq(http.MethodGet)
	if req == nil {
		t.Fatal("没发出 GET")
	}
	if got := req.Header.Get("Range"); got != "bytes=7-" {
		t.Fatalf("Range = %q，期望 bytes=7-", got)
	}
}

// TestIntegration 打真实桶。不设端点则 SKIP（不假装通过）。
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
		CacheControl:    testCacheControl,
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

// findingOf 按 ID 从自检结果里取出一条。
func findingOf(t *testing.T, findings []storage.AuditFinding, id string) storage.AuditFinding {
	t.Helper()
	for _, f := range findings {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("自检结果里没有 %s（实际 %+v）", id, findings)
	return storage.AuditFinding{}
}

// TestAuditBucketFlagsMissingReferer：**白名单没配 = 桶完全公开**，必须报红。
func TestAuditBucketFlagsMissingReferer(t *testing.T) {
	h := newHarness(t, Config{PublicBase: "https://cdn.example.com"})
	findings, err := h.Driver.(*Driver).AuditBucket(context.Background())
	if err != nil {
		t.Fatalf("AuditBucket: %v", err)
	}
	if f := findingOf(t, findings, "dc-bucket-referer"); f.OK || f.Skip {
		t.Fatalf("白名单为空时必须报红，实际 %+v", f)
	}
}

// TestAuditBucketPassesWithWhitelist：反向对照，配了就通过。
func TestAuditBucketPassesWithWhitelist(t *testing.T) {
	stub := newStubOSS()
	stub.referer = []string{"https://cms.example.com"}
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
	drv := NewWithBucket(bucket, Config{PublicBase: "https://cdn.example.com"})
	findings, err := drv.AuditBucket(context.Background())
	if err != nil {
		t.Fatalf("AuditBucket: %v", err)
	}
	if f := findingOf(t, findings, "dc-bucket-referer"); !f.OK {
		t.Fatalf("配了白名单应通过，实际 %+v", f)
	}
}

// TestAuditBucketSkipsRefererInPrivateMode：私有桶靠签名 ⇒ 白名单这条要 SKIP 而不是假通过。
func TestAuditBucketSkipsRefererInPrivateMode(t *testing.T) {
	h := newHarness(t, Config{SignTTL: 10 * time.Minute})
	findings, err := h.Driver.(*Driver).AuditBucket(context.Background())
	if err != nil {
		t.Fatalf("AuditBucket: %v", err)
	}
	if f := findingOf(t, findings, "dc-bucket-referer"); !f.Skip {
		t.Fatalf("私有桶模式应 SKIP，实际 %+v", f)
	}
}

// TestAuditBucketFlagsPrivateBucketWithPublicBase 守的是最阴的一类假绿：
// 配了 PUBLIC_BASE（302 打外网）但桶是私有的 ⇒ 浏览器拿到 403，而服务端日志里什么都看不到。
func TestAuditBucketFlagsPrivateBucketWithPublicBase(t *testing.T) {
	stub := newStubOSS()
	stub.acl = "private"
	stub.referer = []string{"https://cms.example.com"}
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
	drv := NewWithBucket(bucket, Config{PublicBase: "https://cdn.example.com"})
	findings, err := drv.AuditBucket(context.Background())
	if err != nil {
		t.Fatalf("AuditBucket: %v", err)
	}
	if f := findingOf(t, findings, "dc-bucket-acl"); f.OK || f.Skip {
		t.Fatalf("私有桶 + PUBLIC_BASE 必须报红，实际 %+v", f)
	}
}