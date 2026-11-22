// Package pathscope 只做一件事：判断一个**存储相对路径**是否落在某个目录前缀内。
//
// 存在的理由只有一条：这条规则曾经有三份实现（一份带路径段边界但没人调用、
// 一份用于列表前缀拼接、一份用裸 strings.HasPrefix），而上传路径的判定干脆没有。
// 三份之间没有任何断言要求一致 ⇒ 收成一处，谁要判就调这里。
//
// ⚠️ 它服务的是**存储目录**（storage_path，形如 `2026/11/<ULID>.jpg`），
//    与资产的「素材文件夹」（R13 的逻辑路径）无关 —— 两者同名不同义。
package pathscope

import "strings"

// Normalize 规整目录前缀：去掉首尾空白与斜杠（`/2026/11/` ⇒ `2026/11`）。
func Normalize(raw string) string {
	return strings.Trim(strings.TrimSpace(raw), "/")
}

// Within 判断 rel 是否等于 prefix 或落在 prefix 之下。
//
// ⚠️ 边界按**路径段**算：prefix=`2026/1` 不匹配 `2026/11/x.jpg`。
// 裸 `strings.HasPrefix` 会把这种「同前缀不同段」判成命中，属 fail-open。
// prefix 为空 ⇒ 不受限（恒真）。
func Within(prefix, rel string) bool {
	prefix = Normalize(prefix)
	if prefix == "" {
		return true
	}
	rel = strings.TrimPrefix(strings.TrimSpace(rel), "/")
	return rel == prefix || strings.HasPrefix(rel, prefix+"/")
}

// Combine 把授权前缀与请求的前缀取交集；无交集返回 false。
//
// 调用方拿到 false 应当返回**空结果**而不是错误（「你要的范围我没有」不是非法请求）。
func Combine(scope, requested string) (string, bool) {
	scope = Normalize(scope)
	requested = Normalize(requested)
	switch {
	case scope == "":
		return requested, true
	case requested == "":
		return scope, true
	case Within(scope, requested):
		return requested, true // 请求更细，且在授权范围内
	case Within(requested, scope):
		return scope, true // 授权更细
	default:
		return "", false
	}
}
