package auth_test

import (
	"testing"

	"gitee.com/juzee_admin/weave-asset/server/auth"
)

// Scope 是「目录前缀」这条规则唯一的判定点；这里测的是它的**interface**，
// 不是 pathscope 的内部（那边另有自己的测试）。
func TestScopeAllows(t *testing.T) {
	cases := []struct {
		name    string
		folder  string
		storage string
		want    bool
	}{
		{"缺省 = 全部目录", "", "2026/11/a.jpg", true},
		{"命中", "2026/11", "2026/11/a.jpg", true},
		{"更好的月不命中", "2026/11", "2026/12/a.jpg", false},
		{"声明里的首尾斜杠被规整", "/2026/11/", "2026/11/a.jpg", true},
		// ⚠️ 这一个用例守的是曾经的 fail-open：`2026/1` 放行了 `2026/11/*`。
		{"前缀边界按路径段算", "2026/1", "2026/11/a.jpg", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scope := auth.NewScope(auth.Claims{Folder: tc.folder})
			if got := scope.Allows(tc.storage); got != tc.want {
				t.Fatalf("Scope{folder:%q}.Allows(%q) = %v，期望 %v",
					tc.folder, tc.storage, got, tc.want)
			}
		})
	}
}

func TestScopeUnrestricted(t *testing.T) {
	if !auth.NewScope(auth.Claims{}).Unrestricted() {
		t.Fatal("没有 folder 声明时应当是不受限")
	}
	if auth.NewScope(auth.Claims{Folder: "2026/11"}).Unrestricted() {
		t.Fatal("声明了 folder 就不该是不受限")
	}
	// Prefix 给审计/日志用，必须是规范化后的值（不带首尾斜杠）。
	if got := auth.NewScope(auth.Claims{Folder: "/2026/11/"}).Prefix(); got != "2026/11" {
		t.Fatalf("Prefix() = %q，期望 %q", got, "2026/11")
	}
}

func TestScopeCombine(t *testing.T) {
	scope := auth.NewScope(auth.Claims{Folder: "2026/11"})
	if got, ok := scope.Combine(""); !ok || got != "2026/11" {
		t.Fatalf("空请求应当收敛到授权目录，得到 (%q, %v)", got, ok)
	}
	if _, ok := scope.Combine("2026/12"); ok {
		t.Fatal("与授权目录无交集时应当返回 false")
	}
}
