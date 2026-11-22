package store

// kind 的 SQL 口径（R3）：kind 不是表里的列 ⇒ 靠 mime 前缀表达。
//
// ⚠️ 这份 switch 是 kind 白名单的**第三处**落点（另外两处已收敛到 model）：
// 它没法搬进 model，因为条件里写的是 SQL。所以用两条测试把它钉住 ——
// 加第六种类型时，这里会红，而不是静默地「过滤不到任何东西」。

import (
	"testing"

	"gitee.com/juzee_admin/weave-asset/server/model"
)

// TestKindMimeCondsCoversAllKinds 每一个白名单类型都必须有对应的 mime 条件。
func TestKindMimeCondsCoversAllKinds(t *testing.T) {
	for _, kind := range model.AllKinds {
		parts := kindMimeConds([]string{string(kind)})
		if len(parts) != 1 {
			t.Fatalf("kind %q 没有唯一的 mime 条件（实际 %v）⇒ 新增类型时忘了补 switch？", kind, parts)
		}
		if parts[0] == "0" {
			t.Fatalf("kind %q 落到了 default 分支 ⇒ 它会被当成「匹配不到」", kind)
		}
	}
}

// TestKindMimeCondsUnknownMatchesNothing 不认识的 kind 必须**匹配不到任何行**，
// 而不是「不加条件」（那会让拼错的 kind 静默退化成返回全部）。
func TestKindMimeCondsUnknownMatchesNothing(t *testing.T) {
	parts := kindMimeConds([]string{"movie"})
	if len(parts) != 1 || parts[0] != "0" {
		t.Fatalf("未知 kind 应当产生「匹配不到」的条件，实际 %v", parts)
	}
}

// TestKindMimeCondsMultiIsUnion 多值之间是「或」（R3 的筛选口径）。
func TestKindMimeCondsMultiIsUnion(t *testing.T) {
	parts := kindMimeConds([]string{"video", "audio"})
	if len(parts) != 2 {
		t.Fatalf("多值应当产生两条条件，实际 %v", parts)
	}
}
