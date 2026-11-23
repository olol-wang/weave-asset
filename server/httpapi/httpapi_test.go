package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"gitee.com/juzee_admin/weave-asset/server/auth"
	"gitee.com/juzee_admin/weave-asset/server/httpapi"
	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/model"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

var testSecret = []byte("weave-asset-test-secret")

// setup 起一个真实的服务实例（真 SQLite ＋ 真本地磁盘 ＋ 真 HTTP 层）。
func setup(t *testing.T) (*httptest.Server, string) {
	return setupWith(t, httpapi.Options{PublicPrefix: "/media/"})
}

// setupWith 同上，但允许指定 HTTP 层配置（CORS 这类）。
func setupWith(t *testing.T, opts httpapi.Options) (*httptest.Server, string) {
	t.Helper()
	return setupWithDriver(t, opts, nil)
}

// setupWithDriver 同 setupWith，但允许把底层驱动包一层（并发闸的探针要统计 Put）。
func setupWithDriver(t *testing.T, opts httpapi.Options, wrap func(storage.Driver) storage.Driver) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	ctx := context.Background()

	st, err := store.OpenSQLite(ctx, filepath.Join(dir, "meta.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	local, err := storage.NewLocalDisk(filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("建存储根失败: %v", err)
	}
	var drv storage.Driver = local
	if wrap != nil {
		drv = wrap(drv)
	}
	svc := media.New(st, drv, media.Options{PublicPrefix: "/media/"})
	ts := httptest.NewServer(httpapi.New(svc, drv, auth.NewVerifier(testSecret), opts))
	t.Cleanup(ts.Close)
	return ts, signToken(t, []string{"asset:read", "asset:write"})
}

// signToken 签一个 HS256 令牌。
func signToken(t *testing.T, scopes []string) string {
	t.Helper()
	claims := jwt.MapClaims{
		"sub":   "u_test",
		"scope": scopes,
		"exp":   time.Now().Add(time.Hour).Unix(),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(testSecret)
	if err != nil {
		t.Fatalf("签令牌失败: %v", err)
	}
	return token
}

// pngSample 造一张 8×8 的 PNG。
func pngSample() []byte {
	return []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xDE, 0x00, 0x00, 0x00, 0x0C, 0x49, 0x44, 0x41,
		0x54, 0x08, 0xD7, 0x63, 0xF8, 0xCF, 0xC0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xDD, 0x8D,
		0xB0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4E,
		0x44, 0xAE, 0x42, 0x60, 0x82,
	}
}

// upload 走 multipart 上传（不带 folder ⇒ 落在根）。
func upload(t *testing.T, ts *httptest.Server, token, filename string, data []byte) (*http.Response, []byte) {
	t.Helper()
	return uploadTo(t, ts, token, filename, data, "")
}

// uploadTo 同 upload，但可以带目标素材文件夹（R14：不存在时隐式创建）。
func uploadTo(t *testing.T, ts *httptest.Server, token, filename string, data []byte, folder string) (*http.Response, []byte) {
	t.Helper()
	fields := map[string]string{"filename": filename}
	if folder != "" {
		fields["folder"] = folder
	}
	return uploadMultipart(t, ts, token, filename, data, fields)
}

// uploadMultipart 是上传的底层：file ＋ 任意文本字段（R17 的 alt 等）。
//
// 字段按名字排序后写入，保证同一用例每次发出的 multipart 顺序一致。
func uploadMultipart(t *testing.T, ts *httptest.Server, token, filename string, data []byte, fields map[string]string) (*http.Response, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("建表单失败: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("写表单失败: %v", err)
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := mw.WriteField(key, fields[key]); err != nil {
			t.Fatalf("写字段 %s 失败: %v", key, err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("关表单失败: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/assets", &buf)
	if err != nil {
		t.Fatalf("建请求失败: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("发请求失败: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, body
}

// doJSON 发一个 JSON 请求并读回响应体。
func doJSON(t *testing.T, method, url, token string, payload any) (*http.Response, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("编 JSON 失败: %v", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatalf("建请求失败: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("发请求失败: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

// TestUploadListGetDelete 走一遍主链路。
func TestUploadListGetDelete(t *testing.T) {
	ts, token := setup(t)

	resp, body := upload(t, ts, token, "photo.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传期望 201，实际 %d：%s", resp.StatusCode, body)
	}
	var asset struct {
		ID       string `json:"id"`
		URL      string `json:"url"`
		Filename string `json:"filename"`
		Kind     string `json:"kind"`
		Mime     string `json:"mime"`
		State    string `json:"state"`
	}
	if err := json.Unmarshal(body, &asset); err != nil {
		t.Fatalf("解析上传响应失败: %v（%s）", err, body)
	}
	if asset.Kind != "image" || asset.Mime != "image/png" {
		t.Fatalf("kind/mime 不对: %s / %s", asset.Kind, asset.Mime)
	}
	if !strings.HasPrefix(asset.URL, "/media/") || strings.Contains(asset.URL, "://") {
		t.Fatalf("URL 必须是相对路径: %s", asset.URL)
	}

	// 列表
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("列表请求失败: %v", err)
	}
	defer resp2.Body.Close()
	listBody, _ := io.ReadAll(resp2.Body)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("列表期望 200，实际 %d", resp2.StatusCode)
	}
	if !strings.Contains(string(listBody), `"total":1`) {
		t.Fatalf("列表 total 期望 1：%s", listBody)
	}

	// 详情
	req3, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets/"+asset.ID, nil)
	req3.Header.Set("Authorization", "Bearer "+token)
	resp3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatalf("详情请求失败: %v", err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("详情期望 200，实际 %d", resp3.StatusCode)
	}

	// 媒体字节（公开读，不需要令牌）
	resp4, err := http.Get(ts.URL + asset.URL)
	if err != nil {
		t.Fatalf("取媒体失败: %v", err)
	}
	defer resp4.Body.Close()
	mediaBody, _ := io.ReadAll(resp4.Body)
	if resp4.StatusCode != http.StatusOK || len(mediaBody) != len(pngSample()) {
		t.Fatalf("媒体字节不对: status=%d len=%d", resp4.StatusCode, len(mediaBody))
	}

	// 删除
	req5, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/assets/"+asset.ID, nil)
	req5.Header.Set("Authorization", "Bearer "+token)
	resp5, err := http.DefaultClient.Do(req5)
	if err != nil {
		t.Fatalf("删除请求失败: %v", err)
	}
	resp5.Body.Close()
	if resp5.StatusCode != http.StatusNoContent {
		t.Fatalf("删除期望 204，实际 %d", resp5.StatusCode)
	}

	// 删完再取 ⇒ 404
	req6, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets/"+asset.ID, nil)
	req6.Header.Set("Authorization", "Bearer "+token)
	resp6, err := http.DefaultClient.Do(req6)
	if err != nil {
		t.Fatalf("详情请求失败: %v", err)
	}
	resp6.Body.Close()
	if resp6.StatusCode != http.StatusNotFound {
		t.Fatalf("删除后详情期望 404，实际 %d", resp6.StatusCode)
	}
}

// TestAuth 验证鉴权分支。
func TestAuth(t *testing.T) {
	ts, _ := setup(t)

	// 没令牌 ⇒ 401
	resp, err := http.Get(ts.URL + "/api/v1/assets")
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无令牌期望 401，实际 %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), `"unauthenticated"`) {
		t.Fatalf("错误体应是契约形状: %s", body)
	}

	// 令牌有效但 scope 不足 ⇒ 403
	readOnly := signToken(t, []string{"asset:read"})
	resp2, body2 := upload(t, ts, readOnly, "x.png", pngSample())
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("scope 不足期望 403，实际 %d：%s", resp2.StatusCode, body2)
	}
	if !strings.Contains(string(body2), `"forbidden"`) {
		t.Fatalf("错误码应是 forbidden: %s", body2)
	}

	// 签名错 ⇒ 401
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets", nil)
	req.Header.Set("Authorization", "Bearer "+signTokenWithWrongSecret(t))
	resp3, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusUnauthorized {
		t.Fatalf("签名错期望 401，实际 %d", resp3.StatusCode)
	}
}

// signTokenWithWrongSecret 造一个签名错的令牌。
func signTokenWithWrongSecret(t *testing.T) string {
	t.Helper()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":   "u_test",
		"scope": []string{"asset:read"},
		"exp":   time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte("wrong-secret"))
	if err != nil {
		t.Fatalf("签令牌失败: %v", err)
	}
	return token
}

// TestStaticMediaRules 验证静态托管的暴露面规则。
func TestStaticMediaRules(t *testing.T) {
	ts, token := setup(t)
	resp, body := upload(t, ts, token, "photo.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传失败: %d %s", resp.StatusCode, body)
	}

	for _, p := range []string{"/media/", "/media/2026/", "/media/2026/11/"} {
		r, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatalf("请求 %s 失败: %v", p, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("%s 期望 404，实际 %d", p, r.StatusCode)
		}
	}

	// 路径穿越 ⇒ 404（不是重定向）
	r, err := http.Get(ts.URL + "/media/../etc/passwd")
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("路径穿越期望 404，实际 %d", r.StatusCode)
	}
}

// TestDocumentMediaForcedDownload 守住文档类的 Content-Disposition。
//
// 拓扑 B（宿主把 /media/ 代理到自己域名）下媒体与 CMS 同源 ⇒ 用户上传的 PDF /
// Office 不应被浏览器内联渲染；图片 / 视频 / 音频必须保持内联（面板要预览/播放）。
func TestDocumentMediaForcedDownload(t *testing.T) {
	ts, token := setup(t)

	pdf, err := os.ReadFile(filepath.Join("..", "..", "spec", "testdata", "ok.pdf"))
	if err != nil {
		t.Fatalf("读 PDF 样本失败: %v", err)
	}
	resp, body := upload(t, ts, token, "doc.pdf", pdf)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传 PDF 失败: %d %s", resp.StatusCode, body)
	}
	var doc struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}
	r, err := http.Get(ts.URL + doc.URL)
	if err != nil {
		t.Fatalf("取 PDF 失败: %v", err)
	}
	r.Body.Close()
	if got := r.Header.Get("Content-Disposition"); got != "attachment" {
		t.Fatalf("PDF 期望 Content-Disposition: attachment，实际 %q", got)
	}

	// 图片保持内联：面板的缩略图 / 预览直接 <img src>。
	resp, body = upload(t, ts, token, "photo.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传 PNG 失败: %d %s", resp.StatusCode, body)
	}
	var img struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(body, &img); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}
	r, err = http.Get(ts.URL + img.URL)
	if err != nil {
		t.Fatalf("取 PNG 失败: %v", err)
	}
	r.Body.Close()
	if got := r.Header.Get("Content-Disposition"); got != "" {
		t.Fatalf("图片不应强制下载，实际 Content-Disposition=%q", got)
	}
}

// TestMediaStreaming 守的是 C2：媒体字节走流式托管，不是「整份读进内存再写」。
//
// 三条断言各自对应一个能力，且只有换成 http.ServeContent + Driver.Open 才会同时成立：
//   · Cache-Control：ULID 不可变 ⇒ 可以永久缓存（否则翻页整屏重下）
//   · Range ⇒ 206 + Content-Range：视频可以拖着看，断点续传成立
//   · If-Modified-Since ⇒ 304：条件请求不重传字节
func TestMediaStreaming(t *testing.T) {
	ts, token := setup(t)
	resp, body := upload(t, ts, token, "photo.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传失败: %d %s", resp.StatusCode, body)
	}
	var asset struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(body, &asset); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}

	// ① 缓存头
	r, err := http.Get(ts.URL + asset.URL)
	if err != nil {
		t.Fatalf("取媒体失败: %v", err)
	}
	raw, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("取媒体期望 200，实际 %d", r.StatusCode)
	}
	if cc := r.Header.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("Cache-Control 期望含 immutable（ULID 不可变），实际 %q", cc)
	}
	if got := len(raw); got != len(pngSample()) {
		t.Fatalf("字节数不符：%d vs %d", got, len(pngSample()))
	}

	// ② Range ⇒ 206（只看前 8 字节）
	req, _ := http.NewRequest(http.MethodGet, ts.URL+asset.URL, nil)
	req.Header.Set("Range", "bytes=0-7")
	rr, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Range 请求失败: %v", err)
	}
	part, _ := io.ReadAll(rr.Body)
	rr.Body.Close()
	if rr.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range 期望 206，实际 %d", rr.StatusCode)
	}
	if len(part) != 8 {
		t.Fatalf("Range 期望 8 字节，实际 %d", len(part))
	}
	if cr := rr.Header.Get("Content-Range"); !strings.HasPrefix(cr, "bytes 0-7/") {
		t.Fatalf("Content-Range 不对：%q", cr)
	}

	// ③ 条件请求 ⇒ 304（不重传字节）
	req2, _ := http.NewRequest(http.MethodGet, ts.URL+asset.URL, nil)
	req2.Header.Set("If-Modified-Since", r.Header.Get("Last-Modified"))
	r3, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("条件请求失败: %v", err)
	}
	cond, _ := io.ReadAll(r3.Body)
	r3.Body.Close()
	if r3.StatusCode != http.StatusNotModified {
		t.Fatalf("条件请求期望 304，实际 %d", r3.StatusCode)
	}
	if len(cond) != 0 {
		t.Fatalf("304 不该带响应体，实际 %d 字节", len(cond))
	}
}

// TestForceRejected 验证契约：服务不接受 force 参数。
func TestForceRejected(t *testing.T) {
	ts, token := setup(t)
	resp, body := upload(t, ts, token, "photo.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传失败: %d %s", resp.StatusCode, body)
	}
	var asset struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(body, &asset)

	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/assets/"+asset.ID+"?force=true", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	delBody, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("带 force 期望 400，实际 %d：%s", r.StatusCode, delBody)
	}
}

// TestRenameKeepsURL 验证改名不影响寻址（R2）。
func TestRenameKeepsURL(t *testing.T) {
	ts, token := setup(t)
	resp, body := upload(t, ts, token, "a.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传失败: %d %s", resp.StatusCode, body)
	}
	var asset struct {
		ID       string `json:"id"`
		URL      string `json:"url"`
		Filename string `json:"filename"`
	}
	_ = json.Unmarshal(body, &asset)

	payload, _ := json.Marshal(map[string]string{"filename": "b.png"})
	req, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/v1/assets/"+asset.ID, bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("改名失败: %v", err)
	}
	patchBody, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("改名期望 200，实际 %d：%s", r.StatusCode, patchBody)
	}
	var patched struct {
		Filename string `json:"filename"`
		URL      string `json:"url"`
	}
	_ = json.Unmarshal(patchBody, &patched)
	if patched.Filename != "b.png" {
		t.Fatalf("展示名应是 b.png，实际 %s", patched.Filename)
	}
	if patched.URL != asset.URL {
		t.Fatalf("改名不该改 URL：%s ⇒ %s", asset.URL, patched.URL)
	}
}

// TestUploadRejectsSVG 验证 SVG 显式拒绝（独立错误码）。
func TestUploadRejectsSVG(t *testing.T) {
	ts, token := setup(t)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	resp, body := upload(t, ts, token, "icon.svg", svg)
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("SVG 期望 415，实际 %d：%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"svg_not_allowed"`) {
		t.Fatalf("错误码应是 svg_not_allowed: %s", body)
	}
}

// TestUploadRejectsFakeImage 验证魔数与二次解码的分流。
func TestUploadRejectsFakeImage(t *testing.T) {
	ts, token := setup(t)
	fake := []byte("<!doctype html><html>not an image</html>")
	resp, body := upload(t, ts, token, "fake.png", fake)
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("伪图期望 415（unsupported_type），实际 %d：%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"unsupported_type"`) {
		t.Fatalf("错误码应是 unsupported_type: %s", body)
	}

	// polyglot：魔数合法但解不开 ⇒ 422 corrupt_image
	poly := append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, []byte("<html>no IHDR</html>")...)
	resp2, body2 := upload(t, ts, token, "poly.png", poly)
	if resp2.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("polyglot 期望 422，实际 %d：%s", resp2.StatusCode, body2)
	}
	if !strings.Contains(string(body2), `"corrupt_image"`) {
		t.Fatalf("错误码应是 corrupt_image: %s", body2)
	}
}

// TestExifStrippedBytesUnchanged 验证 R7：剥离 EXIF 后图像数据一个字节都不改。
func TestExifStrippedBytesUnchanged(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	st, err := store.OpenSQLite(ctx, filepath.Join(dir, "meta.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	defer st.Close()
	drv, err := storage.NewLocalDisk(filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("建存储根失败: %v", err)
	}
	svc := media.New(st, drv, media.Options{PublicPrefix: "/media/"})

	sample, err := os.ReadFile(filepath.Join("..", "..", "spec", "testdata", "exif-gps.jpg"))
	if err != nil {
		t.Skipf("读不到 exif-gps.jpg 样本: %v", err)
	}
	asset, err := svc.Upload(ctx, model.UploadInput{Filename: "photo.jpg", Data: sample})
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	stored, err := storage.ReadAll(ctx, drv, asset.StoragePath)
	if err != nil {
		t.Fatalf("读回落盘文件失败: %v", err)
	}
	if media.ContainsEXIF(stored, "image/jpeg") {
		t.Fatal("落盘文件里还有 EXIF")
	}
	before := media.ImageDataOf(sample, "image/jpeg")
	after := media.ImageDataOf(stored, "image/jpeg")
	if before == nil || after == nil || string(before) != string(after) {
		t.Fatal("剥离 EXIF 后图像数据变了（R7 要求一个字节都不改）")
	}
}

// TestCORS 验证「前端直连」拓扑要用的 CORS 行为。
//
// ⚠️ 这条是补上的：`Options.CORSOrigins` 早就有实现，但 `cmd/weave-asset`
// 一直没把它接出来 ⇒ 真部署里浏览器直连会被同源策略挡死。接线之后这里守着不回归。
func TestCORS(t *testing.T) {
	const origin = "https://cms.example.com"
	ts, token := setupWith(t, httpapi.Options{
		PublicPrefix: "/media/",
		CORSOrigins:  []string{origin},
	})

	// ① 放行的来源 ⇒ 回 Access-Control-Allow-Origin
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", origin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Fatalf("Allow-Origin 期望 %q，实际 %q", origin, got)
	}

	// ② 预检 ⇒ 204 且带齐方法/头
	preflight, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/v1/assets", nil)
	preflight.Header.Set("Origin", origin)
	preflight.Header.Set("Access-Control-Request-Method", "POST")
	preResp, err := http.DefaultClient.Do(preflight)
	if err != nil {
		t.Fatalf("预检失败: %v", err)
	}
	preResp.Body.Close()
	if preResp.StatusCode != http.StatusNoContent {
		t.Fatalf("预检期望 204，实际 %d", preResp.StatusCode)
	}
	if !strings.Contains(preResp.Header.Get("Access-Control-Allow-Methods"), "POST") {
		t.Fatalf("预检没放行 POST：%q", preResp.Header.Get("Access-Control-Allow-Methods"))
	}
	if !strings.Contains(preResp.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("预检没放行 Authorization：%q", preResp.Header.Get("Access-Control-Allow-Headers"))
	}

	// ③ 不在名单里的来源 ⇒ 不发 CORS 头（浏览器会自己拦，服务端不应假装放行）
	elsewhere, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets", nil)
	elsewhere.Header.Set("Authorization", "Bearer "+token)
	elsewhere.Header.Set("Origin", "https://evil.example.com")
	otherResp, err := http.DefaultClient.Do(elsewhere)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	otherResp.Body.Close()
	if got := otherResp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("不该放行的来源却拿到了 Allow-Origin: %q", got)
	}
}

// ---------------------------------------------------------------------------
// 素材文件夹（spec 0.5.0 / R13–R16）
// ---------------------------------------------------------------------------

// errDetail 解析错误体里的 code 与 detail.reason。
type errDetail struct {
	Code   string         `json:"code"`
	Detail map[string]any `json:"detail"`
}

func parseErr(t *testing.T, body []byte) errDetail {
	t.Helper()
	var e errDetail
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("解析错误体失败: %v（%s）", err, body)
	}
	return e
}

// reasonOf 取 detail.reason（没有时返回空串）。
func reasonOf(body []byte) string {
	var e errDetail
	if err := json.Unmarshal(body, &e); err != nil {
		return ""
	}
	if s, ok := e.Detail["reason"].(string); ok {
		return s
	}
	return ""
}

// TestFolderCRUDAndDeleteNonEmpty 覆盖 PUT/POST/GET/DELETE /folders 的主路径（R14 / R16）。
func TestFolderCRUDAndDeleteNonEmpty(t *testing.T) {
	ts, token := setup(t)
	base := ts.URL + "/api/v1/folders"

	// ① 创建（mkdir -p）⇒ 200 ＋ created:true ＋ 规范化后的 path。
	resp, body := doJSON(t, http.MethodPost, base, token, map[string]string{"path": "a/b"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("创建文件夹期望 200，实际 %d：%s", resp.StatusCode, body)
	}
	var created struct {
		Path    string `json:"path"`
		Created bool   `json:"created"`
	}
	_ = json.Unmarshal(body, &created)
	if created.Path != "a/b" || !created.Created {
		t.Fatalf("创建结果不对: %+v", created)
	}

	// ② 幂等：再建一次 ⇒ 200 ＋ created:false（**不是** 409）。
	resp, body = doJSON(t, http.MethodPost, base, token, map[string]string{"path": "a/b"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("重复创建期望 200，实际 %d：%s", resp.StatusCode, body)
	}
	_ = json.Unmarshal(body, &created)
	if created.Created {
		t.Fatal("已存在时 created 应当是 false")
	}

	// ③ 列根的直接子级 ⇒ 只有 a（a/b 是更深层）。
	resp, body = doJSON(t, http.MethodGet, base, token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("列文件夹期望 200，实际 %d：%s", resp.StatusCode, body)
	}
	var list struct {
		Items []struct {
			Path        string `json:"path"`
			Name        string `json:"name"`
			AssetCount  int    `json:"asset_count"`
			FolderCount int    `json:"folder_count"`
		} `json:"items"`
		Truncated bool `json:"truncated"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("解析文件夹列表失败: %v（%s）", err, body)
	}
	if len(list.Items) != 1 || list.Items[0].Path != "a" || list.Items[0].FolderCount != 1 {
		t.Fatalf("根应当只有 a（folder_count=1），实际 %+v", list.Items)
	}
	if list.Truncated {
		t.Fatal("3 个以内不该被截断")
	}

	// ④ 删非空 ⇒ 409 folder_not_empty（a 有子文件夹）。
	resp, body = doJSON(t, http.MethodDelete, base+"?path=a", token, nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("删非空期望 409，实际 %d：%s", resp.StatusCode, body)
	}
	if e := parseErr(t, body); e.Code != "folder_not_empty" {
		t.Fatalf("错误码应当是 folder_not_empty：%s", body)
	}

	// ⑤ 删空 ⇒ 204；然后父级也空了 ⇒ 204。
	resp, body = doJSON(t, http.MethodDelete, base+"?path=a/b", token, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("删空文件夹期望 204，实际 %d：%s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodDelete, base+"?path=a", token, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("删空的父文件夹期望 204，实际 %d：%s", resp.StatusCode, body)
	}

	// ⑥ 删不存在 ⇒ 404。
	resp, body = doJSON(t, http.MethodDelete, base+"?path=nope", token, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("删不存在期望 404，实际 %d：%s", resp.StatusCode, body)
	}

	// ⑦ 缺 path ⇒ 400 field=path；写作用域不足 ⇒ 403。
	resp, body = doJSON(t, http.MethodDelete, base, token, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("缺 path 期望 400，实际 %d：%s", resp.StatusCode, body)
	}
	readOnly := signToken(t, []string{"asset:read"})
	resp, body = doJSON(t, http.MethodPost, base, readOnly, map[string]string{"path": "x"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("scope 不足期望 403，实际 %d：%s", resp.StatusCode, body)
	}
	// 读作用域够 GET。
	resp, body = doJSON(t, http.MethodGet, base, readOnly, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET 只要求 asset:read，实际 %d：%s", resp.StatusCode, body)
	}
}

// TestFolderPathNormalized 验证 R13 的规范化与三个原因码。
func TestFolderPathNormalized(t *testing.T) {
	ts, token := setup(t)
	base := ts.URL + "/api/v1/folders"

	var created struct {
		Path    string `json:"path"`
		Created bool   `json:"created"`
	}
	// 契约向量 `folder-path-normalized`：`"\a//b/./c"` ⇒ `a/b/c`。
	resp, body := doJSON(t, http.MethodPost, base, token, map[string]string{"path": `\a//b/./c`})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("规范化创建期望 200，实际 %d：%s", resp.StatusCode, body)
	}
	_ = json.Unmarshal(body, &created)
	if created.Path != "a/b/c" {
		t.Fatalf("路径期望 a/b/c，实际 %q", created.Path)
	}

	// 大小写**不**归一：Photos 与 photos 是两个文件夹。
	for _, p := range []string{"Photos", "photos"} {
		if resp, body := doJSON(t, http.MethodPost, base, token, map[string]string{"path": p}); resp.StatusCode != http.StatusOK {
			t.Fatalf("建 %s 期望 200，实际 %d：%s", p, resp.StatusCode, body)
		}
	}

	cases := []struct {
		path   string
		reason string
	}{
		{"a/b/c/d/e/f/g/h/i", "folder_too_deep"},
		{strings.Repeat("x", 65), "folder_segment_too_long"},
		{"bad\x01seg", "invalid_folder_path"},
		{"zero\u200bwidth", "invalid_folder_path"},
	}
	for _, tc := range cases {
		resp, body := doJSON(t, http.MethodPost, base, token, map[string]string{"path": tc.path})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("非法路径 %q 期望 400，实际 %d：%s", tc.path, resp.StatusCode, body)
		}
		if got := reasonOf(body); got != tc.reason {
			t.Fatalf("非法路径 %q 的 reason 期望 %q，实际 %q：%s", tc.path, tc.reason, got, body)
		}
	}
}

// TestUploadImplicitFolder 验证上传带 folder ⇒ 隐式创建（R14）且资产落在该文件夹。
func TestUploadImplicitFolder(t *testing.T) {
	ts, token := setup(t)

	resp, body := uploadTo(t, ts, token, "photo.png", pngSample(), "uploads/2026")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传失败: %d %s", resp.StatusCode, body)
	}
	var asset struct {
		ID     string `json:"id"`
		URL    string `json:"url"`
		Folder string `json:"folder"`
	}
	_ = json.Unmarshal(body, &asset)
	if asset.Folder != "uploads/2026" {
		t.Fatalf("资产的 folder 期望 uploads/2026，实际 %q", asset.Folder)
	}

	// 文件夹（含祖先）被隐式创建出来了。
	resp2, listBody := doJSON(t, http.MethodGet, ts.URL+"/api/v1/folders?parent=uploads", token, nil)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("列文件夹失败: %d %s", resp2.StatusCode, listBody)
	}
	if !strings.Contains(string(listBody), `"path":"uploads/2026"`) {
		t.Fatalf("隐式创建的文件夹没出现: %s", listBody)
	}
	// 资产计数是子树口径 ⇒ uploads/2026 上有 1 个。
	var list struct {
		Items []struct {
			Path       string `json:"path"`
			AssetCount int    `json:"asset_count"`
		} `json:"items"`
	}
	_ = json.Unmarshal(listBody, &list)
	if len(list.Items) != 1 || list.Items[0].AssetCount != 1 {
		t.Fatalf("uploads/2026 的 asset_count 期望 1，实际 %+v", list.Items)
	}

	// 列表按 folder 精确过滤：子文件夹直属 ⇒ 1 条；根 ⇒ 0 条。
	resp3, filtered := doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets?folder=uploads/2026", token, nil)
	if resp3.StatusCode != http.StatusOK || !strings.Contains(string(filtered), `"total":1`) {
		t.Fatalf("按 folder 过滤期望 total=1，实际 %d：%s", resp3.StatusCode, filtered)
	}
	resp4, rootOnly := doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets?folder=", token, nil)
	if resp4.StatusCode != http.StatusOK || !strings.Contains(string(rootOnly), `"total":0`) {
		t.Fatalf("只看根期望 total=0，实际 %d：%s", resp4.StatusCode, rootOnly)
	}
	// 不传 folder = 不筛 ⇒ 1 条。
	resp5, all := doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets", token, nil)
	if resp5.StatusCode != http.StatusOK || !strings.Contains(string(all), `"total":1`) {
		t.Fatalf("不传 folder 应当是全局，实际 %d：%s", resp5.StatusCode, all)
	}
}

// TestMoveAssetKeepsURL 验证 R14 的移动语义：只改逻辑归类，不动 url／存储路径。
func TestMoveAssetKeepsURL(t *testing.T) {
	ts, token := setup(t)

	resp, body := upload(t, ts, token, "a.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传失败: %d %s", resp.StatusCode, body)
	}
	var asset struct {
		ID     string `json:"id"`
		URL    string `json:"url"`
		Folder string `json:"folder"`
	}
	_ = json.Unmarshal(body, &asset)
	if asset.Folder != "" {
		t.Fatalf("默认应当落在根，实际 %q", asset.Folder)
	}

	// 目标文件夹必须已存在（与上传的隐式创建刻意不同）。
	resp, body = doJSON(t, http.MethodPatch, ts.URL+"/api/v1/assets/"+asset.ID, token, map[string]string{"folder": "pics"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("移到不存在的文件夹期望 400，实际 %d：%s", resp.StatusCode, body)
	}
	if got := reasonOf(body); got != "folder_not_found" {
		t.Fatalf("reason 期望 folder_not_found，实际 %q：%s", got, body)
	}
	if e := parseErr(t, body); e.Code != "invalid_request" {
		t.Fatalf("错误码期望 invalid_request：%s", body)
	}

	// 建好再移 ⇒ 200，folder 变了，url 一个字符都没变。
	if resp, body := doJSON(t, http.MethodPost, ts.URL+"/api/v1/folders", token, map[string]string{"path": "pics"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("建文件夹失败: %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodPatch, ts.URL+"/api/v1/assets/"+asset.ID, token, map[string]string{"folder": "pics"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("移动期望 200，实际 %d：%s", resp.StatusCode, body)
	}
	var moved struct {
		URL    string `json:"url"`
		Folder string `json:"folder"`
	}
	_ = json.Unmarshal(body, &moved)
	if moved.Folder != "pics" {
		t.Fatalf("folder 期望 pics，实际 %q", moved.Folder)
	}
	if moved.URL != asset.URL {
		t.Fatalf("移动文件夹改了 url（违反 R13）：%s ⇒ %s", asset.URL, moved.URL)
	}
	// 原图仍按原 URL 可读。
	if r, err := http.Get(ts.URL + asset.URL); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("移动后原图读不到了: %v", err)
	} else {
		r.Body.Close()
	}
}

// TestListOffsetAndCursorConflict 验证 R15：offset 翻页与「二选一」。
func TestListOffsetAndCursorConflict(t *testing.T) {
	ts, token := setup(t)

	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		resp, body := upload(t, ts, token, "p.png", pngSample())
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("上传失败: %d %s", resp.StatusCode, body)
		}
		var a struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(body, &a)
		ids = append(ids, a.ID)
	}

	type listResp struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		Total int `json:"total"`
	}
	fetch := func(query string) (int, listResp, []byte) {
		resp, body := doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets"+query, token, nil)
		var lr listResp
		_ = json.Unmarshal(body, &lr)
		return resp.StatusCode, lr, body
	}

	// 首页 offset=0 ≡ 不传。
	code, first, body := fetch("?offset=0&limit=2")
	if code != http.StatusOK || first.Total != 3 || len(first.Items) != 2 {
		t.Fatalf("offset=0 期望 total=3 ＋ 2 条，实际 %d：%s", code, body)
	}
	code, second, body := fetch("?offset=2&limit=2")
	if code != http.StatusOK || second.Total != 3 || len(second.Items) != 1 {
		t.Fatalf("offset=2 期望 total=3 ＋ 1 条，实际 %d：%s", code, body)
	}
	if first.Items[0].ID == second.Items[0].ID {
		t.Fatalf("两页返回了同一条（offset 没生效）：%s", first.Items[0].ID)
	}

	// 越界 ⇒ 空 items，total 照常。
	code, far, body := fetch("?offset=99&limit=2")
	if code != http.StatusOK || far.Total != 3 || len(far.Items) != 0 {
		t.Fatalf("offset 越界期望空列表 ＋ total=3，实际 %d：%s", code, body)
	}

	// cursor ＋ offset 同时出现 ⇒ invalid_request ＋ reason=cursor_offset_conflict。
	code, _, body = fetch("?cursor=whatever&offset=0")
	if code != http.StatusBadRequest {
		t.Fatalf("cursor+offset 期望 400，实际 %d：%s", code, body)
	}
	if got := reasonOf(body); got != "cursor_offset_conflict" {
		t.Fatalf("reason 期望 cursor_offset_conflict，实际 %q：%s", got, body)
	}

	// 非法 offset ⇒ 400 field=offset。
	if code, _, body = fetch("?offset=-1"); code != http.StatusBadRequest {
		t.Fatalf("offset=-1 期望 400，实际 %d：%s", code, body)
	}
	if code, _, body = fetch("?offset=abc"); code != http.StatusBadRequest {
		t.Fatalf("offset=abc 期望 400，实际 %d：%s", code, body)
	}
}

// TestInvalidCursorIsInvalidRequest 守 errors.md §2：游标解不开属「分页参数非法」⇒
// `invalid_request`（400），**不是** `storage_error`（500）。
//
// ⚠️ 旧实现把 store 的解码错误一律包成 storage_error ⇒ 面板按 errors.md §4 对
// `storage_error` 的行为是「提示可重试」，于是带着同一个坏游标无限重发；同时 5xx
// 指标被客户端噪声污染，排障还会被引向存储。
func TestInvalidCursorIsInvalidRequest(t *testing.T) {
	ts, token := setup(t)

	// 三个坏样本：非 base64 / 含非法字符 / base64 解得开但缺 `纳秒\nid` 结构。
	for _, cursor := range []string{"@@@", "not-base64!", "Zm9v"} {
		resp, body := doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets?cursor="+cursor, token, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("cursor=%q 期望 400，实际 %d：%s", cursor, resp.StatusCode, body)
		}
		var e struct {
			Code   string         `json:"code"`
			Detail map[string]any `json:"detail"`
		}
		if err := json.Unmarshal(body, &e); err != nil {
			t.Fatalf("解析错误体失败: %v", err)
		}
		if e.Code != "invalid_request" {
			t.Fatalf("cursor=%q 错误码期望 invalid_request，实际 %q：%s", cursor, e.Code, body)
		}
		if e.Detail["field"] != "cursor" {
			t.Fatalf("cursor=%q detail.field 期望 cursor，实际 %v", cursor, e.Detail)
		}
	}
}

// TestFoldersKindAwareAndLimit 验证 R16 的 kind 感知与 limit 边界。
func TestFoldersKindAwareAndLimit(t *testing.T) {
	ts, token := setup(t)

	// pics 里放图，vids 里放视频（mp4 只验魔数，够用）。
	if resp, body := uploadTo(t, ts, token, "p.png", pngSample(), "pics"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传图片失败: %d %s", resp.StatusCode, body)
	}
	mp4 := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '1',
		0x00, 0x00, 0x00, 0x08, 'f', 'r', 'e', 'e', 0x00, 0x00, 0x00, 0x00}
	if resp, body := uploadTo(t, ts, token, "v.mp4", mp4, "vids"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传视频失败: %d %s", resp.StatusCode, body)
	}

	base := ts.URL + "/api/v1/folders"
	var list struct {
		Items []struct {
			Path       string `json:"path"`
			AssetCount int    `json:"asset_count"`
		} `json:"items"`
	}
	resp, body := doJSON(t, http.MethodGet, base+"?kind=video", token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("按 kind 列文件夹失败: %d %s", resp.StatusCode, body)
	}
	_ = json.Unmarshal(body, &list)
	if len(list.Items) != 1 || list.Items[0].Path != "vids" || list.Items[0].AssetCount != 1 {
		t.Fatalf("kind=video 只该返回 vids，实际 %+v", list.Items)
	}

	// limit 边界：0 / 501 ⇒ 400；非法 kind ⇒ 400。
	for _, q := range []string{"?limit=0", "?limit=501", "?kind=bogus"} {
		if resp, body := doJSON(t, http.MethodGet, base+q, token, nil); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s 期望 400，实际 %d：%s", q, resp.StatusCode, body)
		}
	}
}

// putGateDriver 统计「同时在 Put 里」的最大数量（上传并发闸的探针）。
//
// 嵌入真实驱动 ⇒ Open / Delete / Stat / Exists / List 原样转发，只拦 Put。
type putGateDriver struct {
	storage.Driver
	delay    time.Duration
	inFlight int32
	max      int32
}

func (d *putGateDriver) Put(ctx context.Context, relPath string, data []byte) error {
	n := atomic.AddInt32(&d.inFlight, 1)
	for {
		old := atomic.LoadInt32(&d.max)
		if n <= old || atomic.CompareAndSwapInt32(&d.max, old, n) {
			break
		}
	}
	defer atomic.AddInt32(&d.inFlight, -1)
	if d.delay > 0 {
		time.Sleep(d.delay)
	}
	return d.Driver.Put(ctx, relPath, data)
}

func (d *putGateDriver) maxSeen() int { return int(atomic.LoadInt32(&d.max)) }

// TestUploadConcurrencyIsBounded 守 F-14：上传必须过一道并发闸。
//
// ⚠️ 每个上传会把整份文件读进内存（≤ 64 MiB）再校验/写盘；目标机是 512m 容器 ⇒
//    不设闸时并发上传就能把进程打到 OOM。这里把 Put 拖慢以拉长重叠窗口，然后并发
//    发 6 个上传，断言「同时在 Put 里」的数量不超过闸位（4）。
//    ⚠️ 4 是**镜像** httpapi.maxConcurrentUploads 的测试前提（外部测试包看不到私有常量）：
//    改闸位时这条断言要跟着改。
func TestUploadConcurrencyIsBounded(t *testing.T) {
	const (
		uploads = 6
		slots   = 4
	)
	counting := &putGateDriver{delay: 120 * time.Millisecond}
	ts, token := setupWithDriver(t, httpapi.Options{PublicPrefix: "/media/"}, func(d storage.Driver) storage.Driver {
		counting.Driver = d
		return counting
	})

	// goroutine 安全的 multipart 上传（不能用 upload()：它会 t.Fatalf）。
	post := func() (int, []byte, error) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		part, err := mw.CreateFormFile("file", "p.png")
		if err != nil {
			return 0, nil, err
		}
		if _, err := part.Write(pngSample()); err != nil {
			return 0, nil, err
		}
		if err := mw.Close(); err != nil {
			return 0, nil, err
		}
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/assets", &buf)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body, nil
	}

	var wg sync.WaitGroup
	for i := 0; i < uploads; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, body, err := post()
			if err != nil {
				t.Errorf("上传请求失败: %v", err)
				return
			}
			if code != http.StatusCreated {
				t.Errorf("上传期望 201，实际 %d：%s", code, body)
			}
		}()
	}
	wg.Wait()

	if got := counting.maxSeen(); got > slots {
		t.Fatalf("上传并发度超过闸位：同时在 Put 里的最多 %d 个（期望 ≤ %d）", got, slots)
	}
}

// TestAltLengthLimit 守 R17：alt 最多 1000 个 rune（**不是**字节），上传与改名同一条口径。
//
// ① 1000 个汉字（3000 字节）必须**接受** —— 按 len() 判字节的实现会在这里红；
// ② 1001 个 rune 上传 ⇒ 400 invalid_request{field:alt}；
// ③ PATCH 同样口径（JSON 路径），且错误体带同一个 field。
func TestAltLengthLimit(t *testing.T) {
	ts, token := setup(t)
	okAlt := strings.Repeat("界", media.MaxAltRunes)
	longAlt := okAlt + "界"

	parseErr := func(body []byte) (string, map[string]any) {
		var e struct {
			Code   string         `json:"code"`
			Detail map[string]any `json:"detail"`
		}
		if err := json.Unmarshal(body, &e); err != nil {
			t.Fatalf("解析错误体失败: %v（%s）", err, body)
		}
		return e.Code, e.Detail
	}

	resp, body := uploadMultipart(t, ts, token, "alt.png", pngSample(), map[string]string{
		"filename": "alt.png",
		"alt":      okAlt,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("1000 rune（3000 字节）期望 201，实际 %d：%s", resp.StatusCode, body)
	}
	var created struct {
		ID  string  `json:"id"`
		Alt *string `json:"alt"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}
	if created.Alt == nil {
		t.Fatal("响应里没有 alt（上传的 alt 字段没被接住）")
	}
	if *created.Alt != okAlt {
		t.Fatalf("alt 未原样保存：长度 %d（期望 %d）", len(*created.Alt), len(okAlt))
	}

	resp, body = uploadMultipart(t, ts, token, "alt2.png", pngSample(), map[string]string{
		"filename": "alt2.png",
		"alt":      longAlt,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("1001 rune 上传期望 400，实际 %d：%s", resp.StatusCode, body)
	}
	if code, detail := parseErr(body); code != "invalid_request" || detail["field"] != "alt" {
		t.Fatalf("上传错误体期望 invalid_request/field=alt，实际 %s %v", code, detail)
	}

	resp, body = doJSON(t, http.MethodPatch, ts.URL+"/api/v1/assets/"+created.ID, token,
		map[string]any{"alt": longAlt})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("PATCH 1001 rune 期望 400，实际 %d：%s", resp.StatusCode, body)
	}
	if code, detail := parseErr(body); code != "invalid_request" || detail["field"] != "alt" {
		t.Fatalf("PATCH 错误体期望 invalid_request/field=alt，实际 %s %v", code, detail)
	}
}

// TestPatchAltNullKeepsValue 守 v0.8.1 写清的那条口径（审计 F-22）：
// `PATCH {"alt": null}` 与「不提供 alt」等价 —— **保持原值、且不报错**。
//
// ⚠️ 为什么它值得一条用例：spec 之前没写，集成方按直觉以为 `null` 能清空，
// 结果是静默不改（既没清、也没报错，最难排查的那种）。现在写进契约了，
// 就得有东西守着：改成「null ⇒ 400」或「null ⇒ 清空」都会让这条红。
// ⚠️ 顺带钉住正确做法 —— 要清空必须传空串 `""`（存储层的 COALESCE 只会跳过 NULL）。
func TestPatchAltNullKeepsValue(t *testing.T) {
	ts, token := setup(t)

	resp, body := uploadMultipart(t, ts, token, "keep.png", pngSample(), map[string]string{
		"filename": "keep.png",
		"alt":      "原值",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传期望 201，实际 %d：%s", resp.StatusCode, body)
	}
	var created struct {
		ID  string  `json:"id"`
		Alt *string `json:"alt"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}
	if created.Alt == nil || *created.Alt != "原值" {
		t.Fatalf("上传后 alt = %v，期望「原值」", created.Alt)
	}

	url := ts.URL + "/api/v1/assets/" + created.ID

	// ① null ⇒ 不改（也不报错）
	resp, body = doJSON(t, http.MethodPatch, url, token, map[string]any{"alt": nil})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH alt=null 期望 200（视为未提供），实际 %d：%s", resp.StatusCode, body)
	}
	var afterNull struct {
		Alt *string `json:"alt"`
	}
	if err := json.Unmarshal(body, &afterNull); err != nil {
		t.Fatalf("解析 PATCH 响应失败: %v", err)
	}
	if afterNull.Alt == nil || *afterNull.Alt != "原值" {
		t.Fatalf("PATCH alt=null 之后 alt = %v，期望仍是「原值」（null 不是清除）", afterNull.Alt)
	}

	// ② 空串 ⇒ 真的清空（这才是契约里给的清除方式）
	resp, body = doJSON(t, http.MethodPatch, url, token, map[string]any{"alt": ""})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH alt=\"\" 期望 200，实际 %d：%s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &afterNull); err != nil {
		t.Fatalf("解析 PATCH 响应失败: %v", err)
	}
	if afterNull.Alt == nil || *afterNull.Alt != "" {
		t.Fatalf("PATCH alt=\"\" 之后 alt = %v，期望空串", afterNull.Alt)
	}

	// ③ 落到库里也是空串（不是被 COALESCE 吞掉）
	resp, body = doJSON(t, http.MethodGet, url, token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET 期望 200，实际 %d：%s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &afterNull); err != nil {
		t.Fatalf("解析 GET 响应失败: %v", err)
	}
	if afterNull.Alt == nil || *afterNull.Alt != "" {
		t.Fatalf("重新读取后 alt = %v，期望空串（空串必须真的落库）", afterNull.Alt)
	}
}