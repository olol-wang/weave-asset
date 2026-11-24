package storage

import (
	"fmt"
	"strings"
	"time"
)

// 本文件收纳「两家对象存储驱动必须一致」的那几件小事。
//
// ⚠️ 两家 SDK 没有共享抽象（阿里是函数式选项，华为是 Input 结构体），但**口径**必须只有一份：
//    同样的配置必填项、同样的签名有效期默认值与缓存余量、同样的列举前缀归一化、
//    同样的「公开域名 + key」拼接。各写一份时它们会分叉，而分叉只在换桶那天暴露。

// ObjectConfig 是对象存储驱动的公共连接与托管参数。
//
// ⚠️ 两家驱动写 `type Config = storage.ObjectConfig`：字段集合与语义必须完全一致，
//    否则同一个环境变量在两家里会落下两种含义。
type ObjectConfig struct {
	// Endpoint 形如 `https://oss-cn-hangzhou.aliyuncs.com`（阿里）
	// 或 `https://obs.cn-north-4.myhuaweicloud.com`（华为），不带桶名。
	Endpoint string
	// Bucket 是桶名。
	Bucket string
	// AccessKeyID / AccessKeySecret 是访问凭据。
	AccessKeyID     string
	AccessKeySecret string
	// CacheControl 在**写入对象时**固化。
	//
	// ⚠️ 302 之后服务不再经手字节 ⇒ 响应头只能在 Put 时定下来（ADR-0007）。
	// 必须与 HTTP 层的媒体缓存策略同源，否则「直接读」与「跳转后读」两套缓存语义。
	CacheControl string
	// SignTTL 是签名地址的有效期；0 ⇒ DefaultSignTTL。
	SignTTL time.Duration
	// PublicBase 非空 ⇒ **不签名**，直接拼「公开域名 + key」。
	//
	// ⚠️ 只适用于**桶公开读**的部署：URL 一旦外流就永久有效。默认空（走签名）。
	PublicBase string
}

// ValidateObjectConfig 校验对象存储驱动的必填配置。vendor 是错误前缀（如 "oss"）。
func ValidateObjectConfig(vendor, endpoint, bucket, accessKeyID, accessKeySecret string) error {
	switch {
	case strings.TrimSpace(endpoint) == "":
		return fmt.Errorf("%s: 缺 endpoint", vendor)
	case strings.TrimSpace(bucket) == "":
		return fmt.Errorf("%s: 缺 bucket", vendor)
	case accessKeyID == "" || accessKeySecret == "":
		return fmt.Errorf("%s: 缺 AccessKey", vendor)
	}
	return nil
}

// SignTTLOrDefault 返回生效的签名有效期（未配置 ⇒ DefaultSignTTL）。
func SignTTLOrDefault(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return DefaultSignTTL
	}
	return ttl
}

// CleanPrefix 把列举前缀归一化成对象 key 前缀（空 ⇒ 列举整个桶）。
//
// 与 CleanKey 的区别：前缀只用于过滤，允许为空，也不逐段校验路径合法性。
func CleanPrefix(prefix string) string {
	return strings.Trim(strings.ReplaceAll(prefix, "\\", "/"), "/")
}

// PublicObjectURL 拼「公开域名 + key」。configured=false ⇒ publicBase 为空（走签名模式）。
func PublicObjectURL(publicBase, key string) (url string, configured bool) {
	base := strings.TrimRight(strings.TrimSpace(publicBase), "/")
	if base == "" {
		return "", false
	}
	return base + "/" + key, true
}

// SignedURLCacheAge 是签名地址允许被缓存的时长。
//
// 比有效期少一分钟：刚好相等时，浏览器缓存命中与签名过期会撞在同一秒。
//
// ⚠️ 有效期短到两分钟以内时取**一半**（而不是 ttl−1m —— 那会在 61 秒上返回 1 秒，几乎不缓存，
// 且整体不单调）。真正的硬约束是：**正有效期必须返回正数**（`ttl ≥ 2ns`；实际配置经
// SignTTLOrDefault 兜底至少 5m，走不到更小的值）。HTTP 层把 0 当成「公开域名 ⇒ 按默认策略长期缓存」，
// 那会让一个马上过期的签名地址被缓存一年，之后每次打开都是裂图。
//
// ttl ≤ 0（配置非法）⇒ 0：驱动构造时已由 SignTTLOrDefault 兜底，这里只是不替调用方编造有效期。
func SignedURLCacheAge(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return 0
	}
	if age := ttl - time.Minute; age > ttl/2 {
		return age
	}
	return ttl / 2
}
