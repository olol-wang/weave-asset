package httpapi_test

// C6（形状那一半）：契约的**响应形状**只写一次，而且由测试盯着。
//
// 现状是同一份形状有四处落点：`spec/openapi.yaml`（契约）、`model.Asset`（json tag）、
// `httpapi.assetResponse`（再包一层 base_url）、`web/src/types.ts`（手写 TS）。
// 加一个字段要改四处，而没有任何断言要求它们一致 —— `folder` 与 `base_url`
// 当初就是各改了三处才对齐的。
//
// 这条测试锁的是**键集合**（不是取值）：
//   · 加字段 / 删字段 / 改名 ⇒ 红，必须来改这张金样，顺便去改另外三处；
//   · 取值变化（id、时间戳、字节数）⇒ 不红，不会因为换个样本就假失败。
//
// ⚠️ 为什么不用 openapi 的 schema 校验器：那要引一个 YAML 解析 ＋ JSON Schema 依赖，
//    只为一条断言不值。键集合已经能挡住「四处漂移」这个真实故障。

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// uploadSyncDerivatives 上传一张宽图并要求**同步**出派生图（这样响应里就有 derivatives）。
//
// ⚠️ 用 400×300 的 wide.png：它会生成 320 一档，形状里就有真实的派生图对象。
func uploadSyncDerivatives(t *testing.T, ts *httptest.Server, token, sample string) (*http.Response, []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "spec", "testdata", sample))
	if err != nil {
		t.Skipf("读不到样本 %s: %v", sample, err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", sample)
	if err != nil {
		t.Fatalf("建表单失败: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("写表单失败: %v", err)
	}
	if err := mw.WriteField("filename", sample); err != nil {
		t.Fatalf("写 filename 失败: %v", err)
	}
	// alt 也一起给：可选字段只有**真的给过**才在响应里出现，金样要覆盖完整形状。
	if err := mw.WriteField("alt", "形状测试"); err != nil {
		t.Fatalf("写 alt 失败: %v", err)
	}
	if err := mw.WriteField("derivatives", "sync"); err != nil {
		t.Fatalf("写 derivatives 失败: %v", err)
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
		t.Fatalf("上传失败: %v", err)
	}
	defer resp.Body.Close()
	raw := new(bytes.Buffer)
	_, _ = raw.ReadFrom(resp.Body)
	return resp, raw.Bytes()
}

// goldenKeys 读一份「每行一个键」的金样。
func goldenKeys(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("读不到金样 %s: %v", name, err)
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

// sortedKeys 取对象的键（排过序，便于比对）。
func sortedKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func assertKeys(t *testing.T, label string, got, want []string) {
	t.Helper()
	if len(got) == len(want) {
		equal := true
		for i := range got {
			if got[i] != want[i] {
				equal = false
				break
			}
		}
		if equal {
			return
		}
	}
	t.Fatalf("%s 的键集合与金样不一致（契约形状变了？改完请同步 openapi / model / assetResponse / web types 与金样）\n  金样: %v\n  实际: %v", label, want, got)
}

// TestResponseShapeMatchesGolden 锁住资产响应与派生图的键集合。
func TestResponseShapeMatchesGolden(t *testing.T) {
	ts, token := setup(t)

	// sync 派生图：让响应里同时出现 derivatives（否则形状里永远缺这一块）。
	resp, body := uploadSyncDerivatives(t, ts, token, "wide.png")
	if resp.StatusCode != 201 {
		t.Fatalf("上传期望 201，实际 %d：%s", resp.StatusCode, body)
	}

	var asset map[string]json.RawMessage
	if err := json.Unmarshal(body, &asset); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}
	assertKeys(t, "Asset", sortedKeys(asset), goldenKeys(t, "asset_keys.golden.txt"))

	// 派生图也是契约的一部分（derivatives[] 里的一项）。
	rawDerivs, ok := asset["derivatives"]
	if !ok {
		t.Fatalf("sync 模式下响应应当带 derivatives：%s", body)
	}
	var derivs []map[string]json.RawMessage
	if err := json.Unmarshal(rawDerivs, &derivs); err != nil {
		t.Fatalf("解析 derivatives 失败: %v", err)
	}
	if len(derivs) == 0 {
		t.Fatal("sync 模式下 derivatives 不该为空")
	}
	assertKeys(t, "Derivative", sortedKeys(derivs[0]), goldenKeys(t, "derivative_keys.golden.txt"))

	// 列表响应的外层形状（items / total / next_cursor）。
	var list map[string]json.RawMessage
	listResp, listBody := doJSON(t, "GET", ts.URL+"/api/v1/assets", token, nil)
	if listResp.StatusCode != 200 {
		t.Fatalf("列表期望 200，实际 %d：%s", listResp.StatusCode, listBody)
	}
	if err := json.Unmarshal(listBody, &list); err != nil {
		t.Fatalf("解析列表失败: %v", err)
	}
	assertKeys(t, "AssetList", sortedKeys(list), goldenKeys(t, "asset_list_keys.golden.txt"))
}
