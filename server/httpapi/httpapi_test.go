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
	"strings"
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
	dir := t.TempDir()
	ctx := context.Background()

	st, err := store.OpenSQLite(ctx, filepath.Join(dir, "meta.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	drv, err := storage.NewLocalDisk(filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("建存储根失败: %v", err)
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

// upload 走 multipart 上传。
func upload(t *testing.T, ts *httptest.Server, token, filename string, data []byte) (*http.Response, []byte) {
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
	if err := mw.WriteField("filename", filename); err != nil {
		t.Fatalf("写字段失败: %v", err)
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
	stored, err := drv.Get(ctx, asset.StoragePath)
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