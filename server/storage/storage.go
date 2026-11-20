// Package storage 定义存储驱动接口与本地磁盘实现。
//
// 契约只要求「不绑对象存储」：业务代码只认 Driver 接口。
package storage

import (
	"context"
	"io/fs"
)

// Driver 是存储驱动接口。
type Driver interface {
	// Put 写入相对路径下的文件（父目录自动创建；文件 0640、目录 0750）。
	Put(ctx context.Context, relPath string, data []byte) error
	// Get 读取相对路径下的文件。
	Get(ctx context.Context, relPath string) ([]byte, error)
	// Delete 删除相对路径下的文件（不存在不算错）。
	Delete(ctx context.Context, relPath string) error
	// Stat 返回文件信息；不存在返回 fs.ErrNotExist。
	Stat(ctx context.Context, relPath string) (fs.FileInfo, error)
	// Exists 判断相对路径是否存在。
	Exists(ctx context.Context, relPath string) (bool, error)
	// List 列出某前缀下的所有文件（返回相对路径）。
	List(ctx context.Context, prefix string) ([]string, error)
}
