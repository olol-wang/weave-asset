package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	// dirPerm 目录权限（R10）。
	dirPerm os.FileMode = 0o750
	// filePerm 文件权限（R10）。
	filePerm os.FileMode = 0o640
)

// ErrInvalidPath 表示相对路径越界或非法。
var ErrInvalidPath = errors.New("storage: invalid path")

// LocalDisk 是把文件写到本地磁盘的驱动。
type LocalDisk struct {
	root string
}

// NewLocalDisk 创建（或复用）一个存储根目录。
//
// R10：存储根不在 web 根之下，由服务端挂静态路由。
func NewLocalDisk(root string) (*LocalDisk, error) {
	if root == "" {
		return nil, errors.New("storage: 空存储根")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("storage: 解析存储根: %w", err)
	}
	if err := os.MkdirAll(abs, dirPerm); err != nil {
		return nil, fmt.Errorf("storage: 创建存储根: %w", err)
	}
	return &LocalDisk{root: abs}, nil
}

// Root 返回存储根的绝对路径。
func (d *LocalDisk) Root() string { return d.root }

// resolve 把相对路径映射到绝对路径，并拒绝越界。
func (d *LocalDisk) resolve(relPath string) (string, error) {
	clean := filepath.ToSlash(strings.TrimSpace(relPath))
	if clean == "" {
		return "", ErrInvalidPath
	}
	if strings.HasPrefix(clean, "/") || filepath.IsAbs(clean) {
		return "", ErrInvalidPath
	}
	for _, seg := range strings.Split(clean, "/") {
		if seg == ".." || seg == "." {
			return "", ErrInvalidPath
		}
	}
	abs := filepath.Join(d.root, filepath.FromSlash(clean))
	// 双保险：拼出来的路径必须仍在存储根之下。
	if abs != d.root && !strings.HasPrefix(abs, d.root+string(os.PathSeparator)) {
		return "", ErrInvalidPath
	}
	return abs, nil
}

// Put 写入文件：先写临时文件再改名，避免留下半截文件。
func (d *LocalDisk) Put(ctx context.Context, relPath string, data []byte) error {
	abs, err := d.resolve(relPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), dirPerm); err != nil {
		return fmt.Errorf("storage: 建目录: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".put-*")
	if err != nil {
		return fmt.Errorf("storage: 建临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("storage: 写临时文件: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("storage: 刷盘: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("storage: 关临时文件: %w", err)
	}
	if err := os.Chmod(tmpName, filePerm); err != nil {
		return fmt.Errorf("storage: 设权限: %w", err)
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return fmt.Errorf("storage: 落盘: %w", err)
	}
	return nil
}

// Open 打开文件并给出可寻址的流。
//
// ⚠️ 目录 / 非普通文件一律 ErrNotRegular：R10 要求「目录不列举」，
//    HTTP 层据此给 404，而不是把目录内容当流写出去。
func (d *LocalDisk) Open(ctx context.Context, relPath string) (io.ReadSeekCloser, fs.FileInfo, error) {
	abs, err := d.resolve(relPath)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, ErrNotRegular
	}
	return f, info, nil
}

// Delete 删除文件；不存在不算错。
func (d *LocalDisk) Delete(ctx context.Context, relPath string) error {
	abs, err := d.resolve(relPath)
	if err != nil {
		return err
	}
	if err := os.Remove(abs); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("storage: 删除: %w", err)
	}
	return nil
}

// Stat 返回文件信息。
func (d *LocalDisk) Stat(ctx context.Context, relPath string) (fs.FileInfo, error) {
	abs, err := d.resolve(relPath)
	if err != nil {
		return nil, err
	}
	return os.Stat(abs)
}

// Exists 判断是否存在。
func (d *LocalDisk) Exists(ctx context.Context, relPath string) (bool, error) {
	abs, err := d.resolve(relPath)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(abs); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// List 列出前缀下的所有文件（返回相对路径）。
func (d *LocalDisk) List(ctx context.Context, prefix string) ([]string, error) {
	base := d.root
	if prefix != "" {
		abs, err := d.resolve(prefix)
		if err != nil {
			return nil, err
		}
		base = abs
	}
	var out []string
	err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(d.root, path)
		if rerr != nil {
			return rerr
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("storage: 列目录: %w", err)
	}
	return out, nil
}
