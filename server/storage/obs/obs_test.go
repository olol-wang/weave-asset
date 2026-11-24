package obs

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

	sdkobs "github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"

	"gitee.com/juzee_admin/weave-asset/server/storage/drivertest"
)

const testBucket = "test-bucket"

const testCacheControl = "public, max-age=31536000, immutable"

// stubOBS 是一个最小的 OBS 端点。对象级动词（PUT / HEAD / Range-GET / DELETE）
// 交给 drivertest.ObjectStub（与 OSS 共用同一份假语义），这里只补 OBS 自己的路由与桶级 XML。
//
// ⚠️ 它不校验签名 —— 要验的是**驱动怎么用 SDK**（头部固化、Range 取值、404 映射），
//    不是华为的鉴权实现。真桶由 TestIntegration 覆盖（不设环境变量则 SKIP）。
type stubOBS struct {
	*drivertest.ObjectStub
	// publicRead 决定 GetBucketAcl 里是否有 AllUsers+READ 那条授权。
	publicRead bool
}

func newStubOBS() *stubOBS {
	return &stubOBS{ObjectStub: drivertest.NewObjectStub()}
}

func (s *stubOBS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Record(r)
	key := s.Key(testBucket, r.URL.Path)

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
	case !s.Has(key) && r.Method != http.MethodPut && r.Method != http.MethodDelete:
		s.NotFound(w)
	case r.Method == http.MethodPut:
		s.Put(w, r, key)
	case r.Method == http.MethodHead || r.Method == http.MethodGet && r.URL.Query().Get("metadata") != "":
		s.Head(w, key)
	case r.Method == http.MethodGet:
		s.Get(w, r, key)
	case r.Method == http.MethodDelete:
		s.Delete(w, key)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// serveBucketAcl 返回桶 ACL：publicRead 为真时带 AllUsers+READ 授权。
func (s *stubOBS) serveBucketAcl(w http.ResponseWriter) {
	grant := ""
	if s.publicRead {
		grant = "<Grant><Grantee type=\"Group\"><URI>http://acs.amazonaws.com/groups/global/AllUsers</URI></Grantee><Permission>READ</Permission></Grant>"
	}
	body := `<?xml version="1.0" encoding="UTF-8"?><AccessControlPolicy><AccessControlList>` + grant + `</AccessControlList></AccessControlPolicy>`
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

func (s *stubOBS) serveList(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult>`)
	b.WriteString("<Name>" + testBucket + "</Name><Prefix>" + prefix + "</Prefix><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated>")
	for _, k := range s.Keys(prefix) {
		b.WriteString("<Contents><Key>" + k + "</Key><Size>1</Size><LastModified>2026-11-01T00:00:00.000Z</LastModified><StorageClass>STANDARD</StorageClass></Contents>")
	}
	b.WriteString(`</ListBucketResult>`)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

// newStubDriver 起 stub 端点并造驱动；tweak 在起服务前改桶侧配置（ACL）。
func newStubDriver(t *testing.T, cfg Config, tweak func(*stubOBS)) (*Driver, *stubOBS) {
	t.Helper()
	stub := newStubOBS()
	if tweak != nil {
		tweak(stub)
	}
	ts := httptest.NewServer(stub)
	t.Cleanup(ts.Close)
	client, err := sdkobs.New("id", "secret", ts.URL, sdkobs.WithPathStyle(true))
	if err != nil {
		t.Fatalf("建客户端: %v", err)
	}
	cfg.Bucket = testBucket
	cfg.CacheControl = testCacheControl
	return newWithClient(client, cfg), stub
}

// TestListPaginatesWithoutNextMarker 守 V1 分页：截断但 NextMarker 为空时须用本页
// 最后一个 key 续标；旧实现把它当列举完成，静默返回部分列表（ocr 全仓扫描 H4）。
func TestListPaginatesWithoutNextMarker(t *testing.T) {
	var markers []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		marker := r.URL.Query().Get("marker")
		markers = append(markers, marker)
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>` + testBucket + `</Name><MaxKeys>1000</MaxKeys>`)
		if marker == "" {
			b.WriteString(`<IsTruncated>true</IsTruncated><Contents><Key>a</Key><Size>1</Size></Contents><Contents><Key>b</Key><Size>1</Size></Contents>`)
		} else {
			b.WriteString(`<IsTruncated>false</IsTruncated><Contents><Key>c</Key><Size>1</Size></Contents>`)
		}
		b.WriteString(`</ListBucketResult>`)
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(b.String()))
	}))
	t.Cleanup(ts.Close)
	client, err := sdkobs.New("id", "secret", ts.URL, sdkobs.WithPathStyle(true))
	if err != nil {
		t.Fatalf("建客户端: %v", err)
	}
	drv := newWithClient(client, Config{Bucket: testBucket, CacheControl: testCacheControl})
	got, err := drv.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("期望完整 a,b,c（NextMarker 空时用末 key 续标），实际 %v", got)
	}
	if len(markers) != 2 || markers[1] != "b" {
		t.Fatalf("第二页应以 marker=b 续标，实际 %v", markers)
	}
}

// TestListRejectsNonAdvancingMarker：服务端/代理反复回同一页（marker 不前进）⇒ 报错而不是死循环。
func TestListRejectsNonAdvancingMarker(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>` + testBucket + `</Name><MaxKeys>1000</MaxKeys><IsTruncated>true</IsTruncated><Contents><Key>a</Key><Size>1</Size></Contents></ListBucketResult>`))
	}))
	t.Cleanup(ts.Close)
	client, err := sdkobs.New("id", "secret", ts.URL, sdkobs.WithPathStyle(true))
	if err != nil {
		t.Fatalf("建客户端: %v", err)
	}
	drv := newWithClient(client, Config{Bucket: testBucket, CacheControl: testCacheControl})
	if _, err := drv.List(context.Background(), ""); err == nil {
		t.Fatal("marker 不前进应报错而不是死循环")
	}
}

// newHarness 指向 stub 端点，并把可选能力的观察点（固化头 / Range / 直取地址）交给一致性套件。
//
// ⚠️ 用 WithPathStyle：请求落到 `127.0.0.1:PORT/<bucket>/<key>`，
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
			drivertest.ExpectMediaURL(t, cfg.PublicBase, rel, url, maxAge, cfg.SignTTL, "AccessKeyId=", "Signature=")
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
			drv, _ := newStubDriver(t, Config{PublicBase: tc.publicBase}, func(s *stubOBS) {
				s.publicRead = tc.publicRead
			})
			findings, err := drv.AuditBucket(context.Background())
			if err != nil {
				t.Fatalf("AuditBucket: %v", err)
			}
			acl := drivertest.FindingOf(t, findings, "dc-bucket-acl")
			if acl.OK != tc.wantOK {
				t.Fatalf("OK = %v，期望 %v（detail=%s）", acl.OK, tc.wantOK, acl.Detail)
			}
			// 防盗链这条华为恒 SKIP（SDK 无读接口），不能是 OK。
			if f := drivertest.FindingOf(t, findings, "dc-bucket-referer"); !f.Skip {
				t.Fatalf("华为侧防盗链应 SKIP，实际 %+v", f)
			}
		})
	}
}
