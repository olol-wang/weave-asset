// Package storage 定义存储驱动接口、本地磁盘实现，以及与对象存储驱动共享的 key 规则与部署期自检类型。
//
// 契约只要求「不绑对象存储」：业务代码只认 Driver 接口。
package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"time"
)

// ErrNotRegular 表示目标存在但不是普通文件（目录、设备、命名管道…）。
//
// 单独一个哨兵的理由：HTTP 层要把「目录」映射成 404（R10：不列举目录），
// 而「读失败 / 权限」必须是 500。混成一个错误就没法区分。
var ErrNotRegular = errors.New("storage: not a regular file")

// Driver 是存储驱动接口。
type Driver interface {
	// Put 写入相对路径下的文件（父目录自动创建；文件 0640、目录 0750）。
	Put(ctx context.Context, relPath string, data []byte) error
	// Open 打开相对路径下的文件，给出**可寻址的流**与其元信息。
	//
	// ⚠️ 这是「媒体按字节托管」唯一需要的形状：有了 io.ReadSeekCloser，
	//    HTTP 层就能交给 http.ServeContent —— Range / 206 / If-Modified-Since / 304
	//    全部由标准库实现，不必手写，也不必把整个文件读进内存。
	// ⚠️ 目标不是普通文件 ⇒ ErrNotRegular；不存在 ⇒ fs.ErrNotExist。
	Open(ctx context.Context, relPath string) (io.ReadSeekCloser, fs.FileInfo, error)
	// Delete 删除相对路径下的文件（不存在不算错）。
	Delete(ctx context.Context, relPath string) error
	// Stat 返回文件信息；不存在返回 fs.ErrNotExist。
	Stat(ctx context.Context, relPath string) (fs.FileInfo, error)
	// List 列出某前缀下的所有文件（返回相对路径）。
	List(ctx context.Context, prefix string) ([]string, error)
}

// Redirector 是 Driver 的**可选能力**：能给「浏览器可直接取字节的地址」就实现它。
// ⚠️ 它不是契约的一部分，也不做成 Driver 的第 6 个方法：本地盘没有可直取的外部地址，
//    把它塞进接口就是逼一个驱动回答它没有答案的问题。HTTP 层用类型断言探测（ADR-0007）。
type Redirector interface {
	// MediaURL 返回可直取地址与**允许缓存的时长**（0 ⇒ 用默认的长缓存）。
	//
	// ⚠️ 调用方拿到错误时必须退回「自己发字节」，而不是把已发布内容变成裂图。
	MediaURL(ctx context.Context, relPath string) (url string, maxAge time.Duration, err error)
}

// ReadAll 把整份内容读成字节。
//
// 这是**调用方的便利函数，不是接口能力**：需要「全部字节」的场合（算 sha256、
// 断言 EXIF、重跑派生图）才用它；HTTP 托管不要用它 —— 那会把内存占满。
//
// ⚠️ 之所以不把 `Get []byte` 留在 Driver 上：那个形状会逼每个 adapter
//    （包括以后的对象存储）为「全量读」付出代价，而绝大多数调用只需要一个流。
func ReadAll(ctx context.Context, drv Driver, relPath string) ([]byte, error) {
	rc, _, err := drv.Open(ctx, relPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(rc)
}

// CleanKey 把相对路径校验成对象 key。
// ⚠️ 存储 key **就是** storage_path（R1），所以这里不做任何前缀改写：
//    加了前缀，托管侧就只能靠驱动反解，「公开域名 + key」的纯拼接立刻失效。
//
// 放在 storage 包而不是各驱动各写一份：两家对象存储的 key 规则必须完全一致，
// 否则同一个 `storage_path` 在两家桶里会落到不同位置（换桶就全 404）。
func CleanKey(relPath string) (string, error) {
	clean := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" {
		return "", ErrInvalidPath
	}
	for _, seg := range strings.Split(clean, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", ErrInvalidPath
		}
	}
	return clean, nil
}

// AuditFinding 是部署期检查的一条结论（驱动自检与 doctor 共用，**不是契约规则**）。
type AuditFinding struct {
	// ID 是检查标识（doctor 直接把它打印成 `PASS/SKIP/FAIL <id>`）。
	ID string
	// OK 为真表示通过。
	OK bool
	// Skip 为真表示本环境无法判定 —— 必须给出原因，不能假装通过。
	Skip bool
	// Detail 是人读的结论（失败时说清该去改什么）。
	Detail string
}

// BucketAuditor 是对象存储驱动的**可选能力**：自检桶侧策略。
//
// ⚠️ 不进契约、也不做成 Driver 的方法：本地盘没有桶，HTTP 层也不需要它。
//    只有 `doctor` 用（部署期检查）。
type BucketAuditor interface {
	AuditBucket(ctx context.Context) ([]AuditFinding, error)
}

// DefaultSignTTL 是「私有桶 + 短时签名」模式下签名地址的默认有效期。
//
// 两家对象存储驱动共用同一个默认值 —— 它属于托管口径，不属于某一家 SDK。
const DefaultSignTTL = 5 * time.Minute
