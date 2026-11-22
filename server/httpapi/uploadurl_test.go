package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// uploadTargetResp 是 upload-url 的响应形状（在测试里独立声明，不复用实现的私有类型）。
type uploadTargetResp struct {
	URL       string            `json:"url"`
	ExpiresAt time.Time         `json:"expires_at"`
	Headers   map[string]string `json:"headers"`
	Mode      string            `json:"mode"`
}

// TestUploadURLIsReadOnlyTarget 是 F-07 的回归探针。
//
// 旧契约把这里描述成「预签名直传地址（有效期有限）」与「用于替换文件」，
// 但全仓**没有任何接收对该 URL 写请求的路由** ⇒ 集成方照描述实现必然失败。
// 现在的契约：`url` 就是公开媒体地址、`mode` 明确只读、`expires_at` 只是提示值。
func TestUploadURLIsReadOnlyTarget(t *testing.T) {
	ts, token := setup(t)

	resp, body := uploadMultipart(t, ts, token, "pic.png", pngSample(), nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传状态码 = %d，body=%s", resp.StatusCode, body)
	}
	var asset struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := json.Unmarshal(body, &asset); err != nil {
		t.Fatalf("解析上传响应失败: %v（%s）", err, body)
	}

	// 关键断言的一半：**只读令牌**就能取。它不签发任何可写的东西，
	// 所以授权必须仍是 asset:read（改成 write 只是把一种误导换成另一种）。
	readToken := signToken(t, []string{"asset:read"})
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/assets/"+asset.ID+"/upload-url", nil)
	if err != nil {
		t.Fatalf("建请求失败: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+readToken)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp2.Body.Close()
	raw, _ := io.ReadAll(resp2.Body)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("upload-url 状态码 = %d，期望 200；body=%s", resp2.StatusCode, raw)
	}

	var target uploadTargetResp
	if err := json.Unmarshal(raw, &target); err != nil {
		t.Fatalf("解析 upload-url 响应失败: %v（%s）", err, raw)
	}

	if target.Mode != "read-only" {
		t.Errorf("mode = %q，期望 read-only —— 旧契约把只读地址伪装成了可写直传地址", target.Mode)
	}
	if target.URL != asset.URL {
		t.Errorf("url = %q，期望与资产公开地址一致 %q", target.URL, asset.URL)
	}
	if !strings.HasPrefix(target.URL, "/media/") {
		t.Errorf("url 不是公开媒体地址（%q）—— 契约不允许它变成别的东西", target.URL)
	}
	// expires_at 只是提示值，但必须落在声明过的窗口内（15 分钟，留 1 分钟容差）。
	if left := time.Until(target.ExpiresAt); left <= 0 || left > 16*time.Minute {
		t.Errorf("expires_at = %v（剩 %v），期望未来约 15 分钟内", target.ExpiresAt, left)
	}
	if target.Headers["Content-Type"] != "image/png" {
		t.Errorf("headers = %v，期望 Content-Type=image/png", target.Headers)
	}
}
