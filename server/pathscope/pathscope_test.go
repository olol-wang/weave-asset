package pathscope_test

import (
	"testing"

	"gitee.com/juzee_admin/weave-asset/server/pathscope"
)

// 这几条是 C1 的**规则边界**：以前三份实现里有两份在这里判错。
func TestWithin(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
		rel    string
		want   bool
	}{
		{"空前缀不受限", "", "2026/11/a.jpg", true},
		{"同目录命中", "2026/11", "2026/11/a.jpg", true},
		{"前缀自身命中", "2026/11", "2026/11", true},
		{"首尾斜杠不影响", "/2026/11/", "2026/11/a.jpg", true},
		{"子目录命中", "2026", "2026/11/a.jpg", true},
		{"不同月不命中", "2026/11", "2026/12/a.jpg", false},
		// ⚠️ 这一条是 fail-open 的回归：裸 HasPrefix 会判成 true。
		{"同前缀不同段不命中", "2026/1", "2026/11/a.jpg", false},
		{"同一个字符串但前缀更长", "2026/11", "2026/1/a.jpg", false},
		{"只有前缀名相同的一段", "2026/11", "2026/110/a.jpg", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := pathscope.Within(tc.prefix, tc.rel); got != tc.want {
				t.Fatalf("Within(%q, %q) = %v，期望 %v", tc.prefix, tc.rel, got, tc.want)
			}
		})
	}
}

func TestCombine(t *testing.T) {
	cases := []struct {
		name      string
		scope     string
		requested string
		want      string
		ok        bool
	}{
		{"双方都空", "", "", "", true},
		{"只有授权", "2026/11", "", "2026/11", true},
		{"只有请求", "", "2026/12", "2026/12", true},
		{"请求更细且在范围内", "2026", "2026/11", "2026/11", true},
		{"授权更细", "2026/11", "2026", "2026/11", true},
		{"无交集", "2026/11", "2025/01", "", false},
		// ⚠️ 边界：`2026/1` 与 `2026/11` 是**兄弟段**，不是包含关系。
		{"同前缀不同段不算包含", "2026/1", "2026/11", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := pathscope.Combine(tc.scope, tc.requested)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("Combine(%q, %q) = (%q, %v)，期望 (%q, %v)",
					tc.scope, tc.requested, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	for raw, want := range map[string]string{
		"":            "",
		"/2026/11/":   "2026/11",
		"  2026/11  ": "2026/11",
		"2026/11":     "2026/11",
	} {
		if got := pathscope.Normalize(raw); got != want {
			t.Fatalf("Normalize(%q) = %q，期望 %q", raw, got, want)
		}
	}
}
