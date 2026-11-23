package obs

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

	sdkobs "github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"

	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/storage/drivertest"
)

const testBucket = "test-bucket"

const testCacheControl = "public, max-age=31536000, immutable"

// stubOBS 是一个最小的 OBS 端点：只实现驱动用到的五个动词。
//
// ⚠️ 它不校验签名 —— 要验的是**驱动怎么用 SDK**（头部固化、Range 取值、404 映射），
//    不是华为的鉴权实现。真桶由 TestIntegration 覆盖（不设环境变量则 SKIP）。
type stubOBS struct {
	mu      sync.Mutex
	objects map[string][]byte
	headers map[string]http.Header
	reqs    []*http.Request

	// publicRead 决定 GetBucketAcl 里是否有 AllUsers+READ 那条授权。
	publicRead bool
}

func newStubOBS() *stubOBS {
	return &stubOBS{objects: map[string][]byte{}, headers: map[string]http.Header{}}
}

func (s *stubOBS) key(p string) string {
	p = strings.TrimPrefix(p, "/")
	return strings.TrimPrefix(p, testBucket+"/")
}

func (s *stubOBS) headerOf(rel string) http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.headers[rel].Clone()
}

func (s *stubOBS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.reqs = append(s.reqs, r.Clone(context.Background()))
	key := s.key(r.URL.Path)
	body, has := s.objects[key]
	meta := s.headers[key]
	s.mu.Unlock()

	// 列举：SDK 会带 prefix / max-keys / marker 这些查询参数。
	if r.Method == http.MethodGet && r.URL.Query().Has("acl") {
		s.serveBucketAcl(w)
		return
	}
	if r.Method == http.MethodGet && r.URL.Query().Get("max-keys") != "" {
		s.serveList(w, r)
		return
	}

	switch {
	case !has && r.Method != http.MethodPut && r.Method != http.MethodDelete:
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
	case r.Method == http.MethodHead || r.Method == http.MethodGet && r.URL.Query().Get("metadata") != "":
		for _, h := range []string{"Content-Type", "Cache-Control", "Content-Disposition"} {
			if v := meta.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("Last-Modified", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Format(http.TimeFormat))
		w.Header().Set("ETag", `"stub"`)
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

// serveBucketAcl 返回桶 ACL：publicRead 为真时带 AllUsers+READ 授权。
func (s *stubOBS) serveBucketAcl(w http.ResponseWriter) {
	s.mu.Lock()
	public := s.publicRead
	s.mu.Unlock()
	grant := ""
	if public {
		grant = "<Grant><Grantee type=\"Group\"><URI>http://acs.amazonaws.com/groups/global/AllUsers</URI></Grantee><Permission>READ</Permission></Grant>"
	}
	body := `<?xml version="1.0" encoding="UTF-8"?><AccessControlPolicy><AccessControlList>` + grant + `</AccessControlList></AccessControlPolicy>`
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

func (s *stubOBS) serveList(w http.ResponseWriter, r *http.Request) {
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
		b.WriteString("<Contents><Key>" + k + "</Key><Size>1</Size><LastModified>2026-11-01T00:00:00.000Z</LastModified><StorageClass>STANDARD</StorageClass></Contents>")
	}
	b.WriteString(`</ListBucketResult>`)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

func (s *stubOBS) lastGet() *http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.reqs) - 1; i >= 0; i-- {
		if s.reqs[i].Method == http.MethodGet {
			return s.reqs[i]
		}
	}
	return nil
}

// newHarness 指向 stub 端点，并把两项观察点交给一致性套件。
//
// ⚠️ 用 WithPathStyle：请求落到 `127.0.0.1:PORT/<bucket>/<key>`，
//    否则 SDK 会拼 `bucket.127.0.0.1` —— 那个域名解析不了。
func newHarness(t *testing.T, cfg Config) drivertest.Harness {
	t.Helper()
	stub := newStubOBS()
	ts := httptest.NewServer(stub)
	t.Cleanup(ts.Close)
	client, err := sdkobs.New("id", "secret", ts.URL, sdkobs.WithPathStyle(true))
	if err != nil {
		t.Fatalf("建客户端: %v", err)
	}
	cfg.Bucket = testBucket
	cfg.CacheControl = testCacheControl
	return drivertest.Harness{
		Driver:  NewWithClient(client, cfg),
		Headers: stub.headerOf,
		WantURL: func(t *testing.T, rel, url string, maxAge int) {
			t.Helper()
			if cfg.PublicBase != "" {
				if want := strings.TrimRight(cfg.PublicBase, "/") + "/" + rel; url != want {
					t.Fatalf("url = %q，期望 %q", url, want)
				}
				if maxAge != 0 {
					t.Fatalf("maxAge = %d，期望 0（公开域名不需要短缓存）", maxAge)
				}
				return
			}
			// 私有桶：签名地址（华为的签名参数名与阿里不同，判据是「不是裸路径」）。
			if !strings.Contains(url, "AccessKeyId=") && !strings.Contains(url, "Signature=") {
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

// TestOpenSeekIssuesRangeRequest 是 OBS 专属判据：Seek 只能靠重新发一条 Range 请求。
func TestOpenSeekIssuesRangeRequest(t *testing.T) {
	stub := newStubOBS()
	ts := httptest.NewServer(stub)
	t.Cleanup(ts.Close)
	client, err := sdkobs.New("id", "secret", ts.URL, sdkobs.WithPathStyle(true))
	if err != nil {
		t.Fatalf("建客户端: %v", err)
	}
	drv := NewWithClient(client, Config{Bucket: testBucket, CacheControl: testCacheControl})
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
	req := stub.lastGet()
	if req == nil {
		t.Fatal("没发出 GET")
	}
	if got := req.Header.Get("Range"); got != "bytes=7-" {
		t.Fatalf("Range = %q，期望 bytes=7-", got)
	}
}

// TestIntegration 打真实桶。不设端点则 SKIP（不假装通过）。
//
//	WEAVE_ASSET_TEST_OBS_ENDPOINT / _BUCKET / _ACCESS_KEY_ID / _ACCESS_KEY_SECRET
func TestIntegration(t *testing.T) {
	endpoint := os.Getenv("WEAVE_ASSET_TEST_OBS_ENDPOINT")
	if endpoint == "" {
		t.Skip("未设 WEAVE_ASSET_TEST_OBS_ENDPOINT ⇒ 跳过真桶集成测试")
	}
	drv, err := New(Config{
		Endpoint:        endpoint,
		Bucket:          os.Getenv("WEAVE_ASSET_TEST_OBS_BUCKET"),
		AccessKeyID:     os.Getenv("WEAVE_ASSET_TEST_OBS_ACCESS_KEY_ID"),
		AccessKeySecret: os.Getenv("WEAVE_ASSET_TEST_OBS_ACCESS_KEY_SECRET"),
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
// TestAuditBucketACL 守「桶 ACL 与托管口径自洽」这条判据：
// 配了 PUBLIC_BASE 却是私有桶 ⇒ 302 之后浏览器拿 403，而服务端日志里看不见。
func TestAuditBucketACL(t *testing.T) {
	cases := []struct {
		name       string
		publicRead bool
		publicBase string
		wantOK     bool
	}{
		{"公共桶 + 外网地址", true, "https://cdn.example.com", true},
		{"私有桶 + 外网地址（浏览器会 403）", false, "https://cdn.example.com", false},
		{"私有桶 + 签名模式", false, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := newStubOBS()
			stub.publicRead = tc.publicRead
			ts := httptest.NewServer(stub)
			t.Cleanup(ts.Close)
			client, err := sdkobs.New("id", "secret", ts.URL, sdkobs.WithPathStyle(true))
			if err != nil {
				t.Fatalf("建客户端: %v", err)
			}
			drv := NewWithClient(client, Config{Bucket: testBucket, PublicBase: tc.publicBase})
			findings, err := drv.AuditBucket(context.Background())
			if err != nil {
				t.Fatalf("AuditBucket: %v", err)
			}
			var acl storage.AuditFinding
			for _, f := range findings {
				if f.ID == "dc-bucket-acl" {
					acl = f
				}
			}
			if acl.ID == "" {
				t.Fatalf("自检结果里没有 dc-bucket-acl：%+v", findings)
			}
			if acl.OK != tc.wantOK {
				t.Fatalf("OK = %v，期望 %v（detail=%s）", acl.OK, tc.wantOK, acl.Detail)
			}
			// 防盗链这条华为恒 SKIP（SDK 无读接口），不能是 OK。
			for _, f := range findings {
				if f.ID == "dc-bucket-referer" && !f.Skip {
					t.Fatalf("华为侧防盗链应 SKIP，实际 %+v", f)
				}
			}
		})
	}
}