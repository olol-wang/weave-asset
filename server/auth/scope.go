// Package auth 实现宿主签发的 HS256 令牌验签，以及「令牌能碰哪些存储目录」这一条判定。
//
// 服务不管理用户与角色：只验签、按 scope 与目录前缀放行（auth.md §1）。
package auth

import (
	"gitee.com/juzee_admin/weave-asset/server/pathscope"
)

// Scope 是令牌里 `folder` 声明的**唯一判定点**（auth.md §6.1）。
//
// ⚠️ 为什么必须收成一个 module：这条规则曾经有三份实现 ——
// 一份带路径段边界（正确、但没人调用）、一份用于列表前缀拼接、一份用裸
// `strings.HasPrefix`（`2026/1` 会放行 `2026/11/*`）。三份互不相干，
// 而**写操作一份都没有**：上传 / 改名 / 删除拿到 claims 后只塞进审计日志。
// 结果是一个只授权 `2026/11` 的令牌能把 `2026/12` 的资产删掉。
//
// ⇒ 现在读和写都穿过同一个 Allows；调用方不许自己拼前缀。
type Scope struct {
	// prefix 是规范化后的存储目录前缀（无首尾斜杠）；空串 = 不受限（全部目录）。
	prefix string
}

// NewScope 从已验签的声明造一个判定器。
func NewScope(c Claims) Scope {
	return Scope{prefix: pathscope.Normalize(c.Folder)}
}

// Unrestricted 表示令牌没有声明目录前缀（缺省 = 全部目录）。
func (s Scope) Unrestricted() bool { return s.prefix == "" }

// Prefix 返回规范化后的前缀（日志与审计用；不要拿它自己去拼判定）。
func (s Scope) Prefix() string { return s.prefix }

// Allows 判断一个**存储相对路径**（形如 `2026/11/<ULID>.jpg`）是否在授权目录内。
//
// ⚠️ 参数是 storage_path，**不是**资产的素材文件夹（R13 的逻辑路径）。
func (s Scope) Allows(storagePath string) bool {
	return pathscope.Within(s.prefix, storagePath)
}

// Combine 把授权目录与调用方请求的目录前缀取交集。
//
// 返回 false 表示两者无交集 ⇒ 调用方应当返回空结果（不是错误）。
func (s Scope) Combine(requested string) (string, bool) {
	return pathscope.Combine(s.prefix, requested)
}
