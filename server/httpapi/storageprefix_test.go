package httpapi_test

// v0.8.0 的声明改名在**真实路径判定**里也生效（auth.md §2.0）。
// 这一条与 auth 包的三个单元测试互补：那边验解析，这边验它真的参与 scope 校验。

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// signTokenWithStoragePrefix 签一个用**新声明名**的令牌。
func signTokenWithStoragePrefix(t *testing.T, scopes []string, prefix string) string {
	t.Helper()
	claims := jwt.MapClaims{
		"sub":            "u_scoped",
		"scope":          scopes,
		"storage_prefix": prefix,
		"exp":            time.Now().Add(time.Hour).Unix(),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(testSecret)
	if err != nil {
		t.Fatalf("签令牌失败: %v", err)
	}
	return token
}

// TestStoragePrefixDeclarationIsEnforced：新名不是纸面改动 ——
// 越界令牌看不见当前月的资产，授权到当前月的令牌看得见。
func TestStoragePrefixDeclarationIsEnforced(t *testing.T) {
	ts, fullToken := setup(t)

	resp, body := upload(t, ts, fullToken, "scoped.png", pngSample())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传期望 201，实际 %d：%s", resp.StatusCode, body)
	}
	var asset struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &asset); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}

	outside := signTokenWithStoragePrefix(t, []string{"asset:read", "asset:write"}, "1999/01")
	resp, body = doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets/"+asset.ID, outside, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("新名越界详情期望 404，实际 %d：%s", resp.StatusCode, body)
	}

	inside := signTokenWithStoragePrefix(t, []string{"asset:read"}, currentStoragePrefix())
	resp, body = doJSON(t, http.MethodGet, ts.URL+"/api/v1/assets/"+asset.ID, inside, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("新名命中详情期望 200，实际 %d：%s", resp.StatusCode, body)
	}
}
