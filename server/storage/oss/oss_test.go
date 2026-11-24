package oss

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	sdkoss "github.com/aliyun/aliyun-oss-go-sdk/oss"

	"gitee.com/juzee_admin/weave-asset/server/storage/drivertest"
)

const testBucket = "test-bucket"

// testCacheControl 与 HTTP 层默认值同源；这里只需要一个带 max-age 的值。
const testCacheControl = "public, max-age=31536000, immutable"

// stubOSS 是一个最小的 OSS 端点。对象级动词（PUT / HEAD / Range-GET / DELETE）
// 交给 drivertest.ObjectStub（与 OBS 共用同一份假语义），这里只补 OSS 自己的路由与桶级 XML。
//
// ⚠️ 它不校验签名 —— 这里要验的是**驱动怎么用 SDK**（头部固化、Range 取值、404 映射），
//    不是 OSS 的鉴权实现。真桶由 TestIntegration 覆盖（不设环境变量则 SKIP）。
type stubOSS struct {
	*drivertest.ObjectStub
	// referer 是桶的 Referer 白名单（AuditBucket 的判据）。
	referer []string
	// blacklist 非空 ⇒ 桶配的是**黑名单**（只挡列出的来源），用来守「黑名单不能当白名单通过」。
	blacklist []string
	// acl 是桶的读写权限；空 = public-read。
	acl string
}

func newStubOSS() *stubOSS {
	return &stubOSS{ObjectStub: drivertest.NewObjectStub()}
}

func (s *stubOSS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Record(r)
	key := s.Key(testBucket, r.URL.Path)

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
	case !s.Has(key) && r.Method != http.MethodPut && r.Method != http.MethodDelete:
		s.NotFound(w)
	case r.Method == http.MethodPut:
		s.Put(w, r, key)
	case r.Method == http.MethodHead:
		s.Head(w, key)
	case r.Method == http.MethodGet:
		s.Get(w, r, key)
	case r.Method == http.MethodDelete:
		s.Delete(w, key)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// serveBucketInfo 返回桶信息（ACL 在里面）。
func (s *stubOSS) serveBucketInfo(w http.ResponseWriter) {
	acl := s.acl
	if acl == "" {
		acl = "public-read"
	}
	body := `<?xml version="1.0" encoding="UTF-8"?><BucketInfo><Bucket><Name>` + testBucket +
		`</Name><AccessControlList><Grant>` + acl + `</Grant></AccessControlList></Bucket></BucketInfo>`
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

// serveReferer 返回桶的防盗链配置（白名单或黑名单，二者互斥）。
func (s *stubOSS) serveReferer(w http.ResponseWriter) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><RefererConfiguration><AllowEmptyReferer>false</AllowEmptyReferer><RefererList>`)
	for _, ref := range s.referer {
		b.WriteString("<Referer>" + ref + "</Referer>")
	}
	b.WriteString(`</RefererList>`)
	if len(s.blacklist) > 0 {
		b.WriteString(`<RefererBlacklist>`)
		for _, ref := range s.blacklist {
			b.WriteString("<Referer>" + ref + "</Referer>")
		}
		b.WriteString(`</RefererBlacklist>`)
	}
	b.WriteString(`</RefererConfiguration>`)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

func (s *stubOSS) serveList(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult>`)
	b.WriteString("<Name>" + testBucket + "</Name><Prefix>" + prefix + "</Prefix><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated>")
	for _, k := range s.Keys(prefix) {
		b.WriteString("<Contents><Key>" + k + "</Key><Size>1</Size>")
		b.WriteString("<LastModified>2026-11-01T00:00:00.000Z</LastModified><StorageClass>Standard</StorageClass><Type>Normal</Type></Contents>")
	}
	b.WriteString(`</ListBucketResult>`)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

// newStubDriver 起 stub 端点并造驱动；tweak 在起服务前改桶侧配置（ACL / Referer）。
func newStubDriver(t *testing.T, cfg Config, tweak func(*stubOSS)) (*Driver, *stubOSS) {
	t.Helper()
	stub := newStubOSS()
	if tweak != nil {
		tweak(stub)
	}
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
	cfg.Bucket = testBucket
	cfg.CacheControl = testCacheControl
	return newWithBucket(bucket, cfg), stub
}

// newHarness 指向 stub 端点，并把可选能力的观察点（固化头 / Range / 直取地址）交给一致性套件。
//
// ⚠️ 用 UseCname：把 bucket 名从 host 里摘掉，请求直接落到 `127.0.0.1:PORT/<key>`，
//    否则 SDK 会拼 `bucket.127.0.0.1` —— 那个域名解析不了。
func newHarness(t *testing.T, cfg Config) drivertest.Harness {
	t.Helper()
	drv, stub := newStubDriver(t, cfg, nil)
	return drivertest.Harness{
		Driver:    drv,
		Headers:   stub.HeaderOf,
		LastRange: stub.LastGetRange,
		WantURL: func(t *testing.T, rel, url string, maxAge int) {
			t.Helper()
			drivertest.ExpectMediaURL(t, cfg.PublicBase, rel, url, maxAge, cfg.SignTTL, "Signature=")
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

// TestAuditBucketFlagsMissingReferer：**白名单没配 = 桶完全公开**，必须报红。
func TestAuditBucketFlagsMissingReferer(t *testing.T) {
	h := newHarness(t, Config{PublicBase: "https://cdn.example.com"})
	findings, err := h.Driver.(*Driver).AuditBucket(context.Background())
	if err != nil {
		t.Fatalf("AuditBucket: %v", err)
	}
	if f := drivertest.FindingOf(t, findings, "dc-bucket-referer"); f.OK || f.Skip {
		t.Fatalf("白名单为空时必须报红，实际 %+v", f)
	}
}

// TestAuditBucketFlagsRefererBlacklist 守一类假绿：桶配的是**黑名单**（只挡列出的来源），
// 而白名单为空。黑名单挡不住「别人家的站点引用我的图」⇒ 对防盗链等于没配，必须报红。
//
// 反向控制：把 auditReferer 的判据改回 `len(list)==0 && blacklist==nil`，这条必须变红。
func TestAuditBucketFlagsRefererBlacklist(t *testing.T) {
	drv, _ := newStubDriver(t, Config{PublicBase: "https://cdn.example.com"}, func(s *stubOSS) {
		s.blacklist = []string{"https://bad.example.com"}
	})
	findings, err := drv.AuditBucket(context.Background())
	if err != nil {
		t.Fatalf("AuditBucket: %v", err)
	}
	if f := drivertest.FindingOf(t, findings, "dc-bucket-referer"); f.OK || f.Skip {
		t.Fatalf("只配黑名单时必须报红，实际 %+v", f)
	}
}

// TestAuditBucketPassesWithWhitelist：反向对照，配了就通过。
func TestAuditBucketPassesWithWhitelist(t *testing.T) {
	drv, _ := newStubDriver(t, Config{PublicBase: "https://cdn.example.com"}, func(s *stubOSS) {
		s.referer = []string{"https://cms.example.com"}
	})
	findings, err := drv.AuditBucket(context.Background())
	if err != nil {
		t.Fatalf("AuditBucket: %v", err)
	}
	if f := drivertest.FindingOf(t, findings, "dc-bucket-referer"); !f.OK {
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
	if f := drivertest.FindingOf(t, findings, "dc-bucket-referer"); !f.Skip {
		t.Fatalf("私有桶模式应 SKIP，实际 %+v", f)
	}
}

// TestAuditBucketFlagsPrivateBucketWithPublicBase 守的是最阴的一类假绿：
// 配了 PUBLIC_BASE（302 打外网）但桶是私有的 ⇒ 浏览器拿到 403，而服务端日志里什么都看不到。
func TestAuditBucketFlagsPrivateBucketWithPublicBase(t *testing.T) {
	drv, _ := newStubDriver(t, Config{PublicBase: "https://cdn.example.com"}, func(s *stubOSS) {
		s.acl = "private"
		s.referer = []string{"https://cms.example.com"}
	})
	findings, err := drv.AuditBucket(context.Background())
	if err != nil {
		t.Fatalf("AuditBucket: %v", err)
	}
	if f := drivertest.FindingOf(t, findings, "dc-bucket-acl"); f.OK || f.Skip {
		t.Fatalf("私有桶 + PUBLIC_BASE 必须报红，实际 %+v", f)
	}
}
