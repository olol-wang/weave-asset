package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/httpapi"
	"gitee.com/juzee_admin/weave-asset/server/storage"
)

// redirectDriver 给驱动补上「可直取地址」这项**可选能力**，模拟对象存储驱动。
//
// ⚠️ 这就是 reverse control 的落点：删掉 httpapi 里那段类型断言 + 302，
// 这两个用例必须变红。本地盘驱动**没有**这个方法，所以现有用例走的是内联托管。
type redirectDriver struct {
	storage.Driver
	url    string
	maxAge time.Duration
}

func (d redirectDriver) MediaURL(context.Context, string) (string, time.Duration, error) {
	if d.url == "" {
		return "", 0, errors.New("stub: 签名失败")
	}
	return d.url + "/2026/11/x.png", d.maxAge, nil
}

// uploadOnce 上传一张 PNG 并返回它的相对 URL。
func uploadOnce(t *testing.T, ts *httptest.Server, token string) string {
	t.Helper()
	resp, body := upload(t, ts, token, "shot.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传失败: status=%d body=%s", resp.StatusCode, body)
	}
	var asset struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(body, &asset); err != nil {
		t.Fatalf("解响应失败: %v", err)
	}
	return asset.URL
}

// noRedirectClient 不跟随 302，好断言跳转本身。
func noRedirectClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// TestMediaRedirectsToObjectStorage 守的是「字节不经服务」这条（ADR-0007）：
// 驱动给得出直取地址 ⇒ 回 302，而不是自己发字节。
func TestMediaRedirectsToObjectStorage(t *testing.T) {
	ts, token := setupWithDriver(t, httpapi.Options{PublicPrefix: "/media/"}, func(d storage.Driver) storage.Driver {
		return redirectDriver{Driver: d, url: "https://cdn.example.com", maxAge: 4 * time.Minute}
	})
	mediaURL := uploadOnce(t, ts, token)

	resp, err := noRedirectClient().Get(ts.URL + mediaURL)
	if err != nil {
		t.Fatalf("取媒体失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d，期望 302（字节应由对象存储直接发）", resp.StatusCode)
	}
	if got, want := resp.Header.Get("Location"), "https://cdn.example.com/2026/11/x.png"; got != want {
		t.Fatalf("Location = %q，期望 %q", got, want)
	}
	// 签名地址会过期 ⇒ 缓存时长必须短于有效期；这里是 private 而不是共享缓存。
	if got := resp.Header.Get("Cache-Control"); !strings.Contains(got, "private") || !strings.Contains(got, "max-age=240") {
		t.Fatalf("Cache-Control = %q，期望 private, max-age=240", got)
	}
}

// TestMediaFallsBackWhenRedirectFails 守的是「宁可慢，也别裂图」：
// 拿不到直取地址时必须退回内联托管，而不是回 5xx。
func TestMediaFallsBackWhenRedirectFails(t *testing.T) {
	ts, token := setupWithDriver(t, httpapi.Options{PublicPrefix: "/media/"}, func(d storage.Driver) storage.Driver {
		return redirectDriver{Driver: d} // url 为空 ⇒ MediaURL 返回错误
	})
	mediaURL := uploadOnce(t, ts, token)

	resp, err := noRedirectClient().Get(ts.URL + mediaURL)
	if err != nil {
		t.Fatalf("取媒体失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d，期望 200（签名失败要退回代理）", resp.StatusCode)
	}
	got, _ := io.ReadAll(resp.Body)
	if len(got) == 0 {
		t.Fatal("退回代理后没有字节")
	}
}
