package httpapi_test

// 目录前缀授权的验收（auth.md §6.1）。
//
// ⚠️ 这块**不**由 spec/testdata/cases.json 覆盖：契约 runner 是白盒的，
// 直接调 service 方法、没有令牌概念（ADR-0001）。所以它归实现测试，
// 判据写在这里，并在 spec/rules.md 的对照表里登记为「实现测试」而不是向量。

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// signTokenWithFolder 签一个带目录前缀声明的令牌。
func signTokenWithFolder(t *testing.T, scopes []string, folder string) string {
	t.Helper()
	claims := jwt.MapClaims{
		"sub":    "u_scoped",
		"scope":  scopes,
		"folder": folder,
		"exp":    time.Now().Add(time.Hour).Unix(),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(testSecret)
	if err != nil {
		t.Fatalf("签令牌失败: %v", err)
	}
	return token
}

// currentStoragePrefix 是 R1 里「今天会落到哪个目录」的镜像。
//
// ⚠️ 只用于**造测试前提**（把令牌授权到当前月 / 授权到古代），
// 不参与实现判定 —— 实现里算 YYYY/MM 的地方只有一处（media.storageDir）。
func currentStoragePrefix() string { return time.Now().UTC().Format("2006/01") }

func TestWriteOutsideScopeIsNotFound(t *testing.T) {
	ts, fullToken := setup(t)

	// 先用**不受限**的令牌造一条资产（它落在当前月）。
	resp, body := upload(t, ts, fullToken, "photo.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传期望 201，实际 %d：%s", resp.StatusCode, body)
	}
	var asset struct {
		ID       string `json:"id"`
		Filename string `json:"filename"`
	}
	if err := json.Unmarshal(body, &asset); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}

	// 一个授权到「古代」的令牌：它看不见当前月的资产。
	ancient := signTokenWithFolder(t, []string{"asset:read", "asset:write"}, "1999/01")

	// ① 详情 ⇒ 404（读路径本来就这样）
	resp, body = doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets/"+asset.ID, ancient, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("越界详情期望 404，实际 %d：%s", resp.StatusCode, body)
	}

	// ② 删除 ⇒ 404，而且**资产必须还在**（这条以前是 204 且真的删掉了）
	resp, body = doJSON(t, http.MethodDelete, ts.URL+"/api/v1/assets/"+asset.ID, ancient, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("越界删除期望 404，实际 %d：%s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets/"+asset.ID, fullToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("越界删除之后资产应当仍然存在，实际 %d：%s", resp.StatusCode, body)
	}

	// ③ 改名 ⇒ 404，且展示名未变
	resp, body = doJSON(t, http.MethodPatch, ts.URL+"/api/v1/assets/"+asset.ID, ancient,
		map[string]any{"filename": "hacked.png"})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("越界改名期望 404，实际 %d：%s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets/"+asset.ID, fullToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("读回资产失败: %d %s", resp.StatusCode, body)
	}
	var after struct {
		Filename string `json:"filename"`
	}
	if err := json.Unmarshal(body, &after); err != nil {
		t.Fatalf("解析详情失败: %v", err)
	}
	if after.Filename != "photo.png" {
		t.Fatalf("越界改名不该生效，filename=%q", after.Filename)
	}

	// ④ 直传地址 ⇒ 404（它属读操作）
	resp, body = doJSON(t, http.MethodPost, ts.URL+"/api/v1/assets/"+asset.ID+"/upload-url", ancient, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("越界直传地址期望 404，实际 %d：%s", resp.StatusCode, body)
	}
}

func TestWriteInsideScopeSucceeds(t *testing.T) {
	ts, fullToken := setup(t)

	// 授权到**当前月** ⇒ 上传/改名/删除都应当正常。
	scoped := signTokenWithFolder(t, []string{"asset:read", "asset:write"}, currentStoragePrefix())
	resp, body := upload(t, ts, scoped, "in-scope.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("范围内上传期望 201，实际 %d：%s", resp.StatusCode, body)
	}
	var asset struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &asset); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}

	resp, body = doJSON(t, http.MethodPatch, ts.URL+"/api/v1/assets/"+asset.ID, scoped,
		map[string]any{"filename": "renamed.png"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("范围内改名期望 200，实际 %d：%s", resp.StatusCode, body)
	}

	resp, body = doJSON(t, http.MethodDelete, ts.URL+"/api/v1/assets/"+asset.ID, scoped, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("范围内删除期望 204，实际 %d：%s", resp.StatusCode, body)
	}

	// 兜底：确实删掉了。
	resp, _ = doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets/"+asset.ID, fullToken, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("删除后详情期望 404，实际 %d", resp.StatusCode)
	}
}

func TestUploadOutsideScopeIsForbidden(t *testing.T) {
	ts, _ := setup(t)

	// 授权到古代 ⇒ 这次上传会写到当前月 ⇒ 越界。
	ancient := signTokenWithFolder(t, []string{"asset:write"}, "1999/01")
	resp, body := upload(t, ts, ancient, "blocked.png", pngSample())
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("越界上传期望 403，实际 %d：%s", resp.StatusCode, body)
	}
	var e struct {
		Code   string         `json:"code"`
		Detail map[string]any `json:"detail"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("解析错误体失败: %v", err)
	}
	if e.Code != "forbidden" {
		t.Fatalf("错误码期望 forbidden，实际 %q", e.Code)
	}
	if reason, _ := e.Detail["reason"].(string); reason != "outside_scope" {
		t.Fatalf("detail.reason 期望 outside_scope，实际 %v", e.Detail)
	}
}

// TestPrefixBoundaryNotFailOpen 守的是那条 fail-open 回归：
// 令牌写 `2026/1`（少一位）时，`2026/11/*` 曾经被放行。
func TestPrefixBoundaryNotFailOpen(t *testing.T) {
	ts, fullToken := setup(t)
	resp, body := upload(t, ts, fullToken, "photo.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传期望 201，实际 %d：%s", resp.StatusCode, body)
	}
	var asset struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &asset); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}

	sibling := currentStoragePrefix()
	if len(sibling) < 2 {
		t.Skipf("当前月前缀异常: %q", sibling)
	}
	// 去掉最后一位 ⇒ 变成同前缀但不同段的兄弟（2026/11 ⇒ 2026/1）。
	short := sibling[:len(sibling)-1]
	resp, body = doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets/"+asset.ID,
		signTokenWithFolder(t, []string{"asset:read"}, short), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("前缀 %q 不该放行 %q，实际 %d：%s", short, sibling, resp.StatusCode, body)
	}
}

func TestListScopeIntersectionIsEmpty(t *testing.T) {
	ts, fullToken := setup(t)
	resp, body := upload(t, ts, fullToken, "photo.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传期望 201，实际 %d：%s", resp.StatusCode, body)
	}

	ancient := signTokenWithFolder(t, []string{"asset:read"}, "1999/01")
	resp, body = doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets", ancient, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("列表期望 200，实际 %d：%s", resp.StatusCode, body)
	}
	var list struct {
		Items []json.RawMessage `json:"items"`
		Total int               `json:"total"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("解析列表失败: %v", err)
	}
	// ⚠️ total 是「同一组筛选」下的总数；越界时前缀已被收敛到授权目录，
	// 所以这里必须是 0 —— 不能出现「items 空、total 非 0」这种自相矛盾。
	if len(list.Items) != 0 || list.Total != 0 {
		t.Fatalf("越界列表应当为空，实际 items=%d total=%d：%s", len(list.Items), list.Total, body)
	}
}

// TestListShortClaimLeaksNoTotal 守的是 auth.md §6.1 的另一半：
// 令牌 folder 不是按路径段对齐时（spec 自己举例的 `2026/1`），
// **total 与 next_cursor 也不得把越界行算进去**（「items 空、total 非 0」禁止）。
//
// ⚠️ 旧实现只过滤 items，total / 游标仍来自 `storage_path LIKE '2026/1%'`：
// `2026/10…12` 的行会被计数，游标还会把越界资产的 ULID 编码出去。
func TestListShortClaimLeaksNoTotal(t *testing.T) {
	ts, fullToken := setup(t)

	// 造两条资产（同一个月）⇒ limit=1 时旧实现会发出 next_cursor。
	for _, name := range []string{"a.png", "b.png"} {
		resp, body := upload(t, ts, fullToken, name, pngSample())
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("上传 %s 期望 201，实际 %d：%s", name, resp.StatusCode, body)
		}
	}

	cur := currentStoragePrefix() // 形如 "2026/11"
	short := cur[:len(cur)-1]     // "2026/1"：同前缀、不同段

	resp, body := doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets?limit=1",
		signTokenWithFolder(t, []string{"asset:read"}, short), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("列表期望 200，实际 %d：%s", resp.StatusCode, body)
	}
	var list struct {
		Items      []json.RawMessage `json:"items"`
		Total      int               `json:"total"`
		NextCursor string            `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("解析列表失败: %v", err)
	}
	if len(list.Items) != 0 || list.Total != 0 || list.NextCursor != "" {
		t.Fatalf("短 claim %q 泄露越界元数据：items=%d total=%d next_cursor=%q",
			short, len(list.Items), list.Total, list.NextCursor)
	}
}
