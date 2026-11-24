package storage

import (
	"errors"
	"io"
	"io/fs"
	"time"
)

// ObjectStream 把「按偏移重发一次请求」的取数函数包装成可寻址的流。
//
// 用途：对象存储没有可寻址文件，而 `http.ServeContent`、派生图重跑、sha256 复算都要求
// `io.Seeker`。这里在 Seek 时只把旧流关掉、把位置记下来，**下次 Read 才按新偏移重新 open**
// —— 也就是把一条 Range 请求推迟到真正需要时再发。
//
// ⚠️ 这份实现只放在 storage 包：两家厂商驱动各抄一份时，就已经分叉过一次
// （其中一份带了个从来没人用的 `ctx` 字段，因为没人对着另一份看）。
// 第三家再接进来时，它只需要提供 `open`。
type ObjectStream struct {
	size int64
	pos  int64
	body io.ReadCloser
	open func(off int64) (io.ReadCloser, error)
}

// NewObjectStream 造一条可寻址流。
//
// open 必须遵守：`open(0)` 返回从头开始的整条流，`open(n)` 返回从第 n 字节到结尾的流。
func NewObjectStream(size int64, open func(off int64) (io.ReadCloser, error)) *ObjectStream {
	return &ObjectStream{size: size, open: open}
}

// Read 在需要时惰性打开底层流。
func (o *ObjectStream) Read(p []byte) (int, error) {
	if o.pos >= o.size {
		return 0, io.EOF
	}
	if o.body == nil {
		body, err := o.open(o.pos)
		if err != nil {
			return 0, err
		}
		o.body = body
	}
	n, err := o.body.Read(p)
	o.pos += int64(n)
	if err != nil {
		// 出错（含提前 EOF）就关掉这条流，下次 Read 重开，不复用死流。
		o.closeBody()
		if errors.Is(err, io.EOF) && o.pos < o.size {
			// 服务端提前收尾：不能把 io.EOF 透传给调用方 —— io.Copy/ReadAll
			// 见到 EOF 就停，「下一次 Read 重开」永远不会发生，半截会被当完整。
			if n > 0 {
				return n, nil // 藏起这次 EOF，调用方继续读 ⇒ 触发重开
			}
			// 重开也拿不到字节 ⇒ 失败而不是空转重试。
			return 0, io.ErrUnexpectedEOF
		}
	}
	return n, err
}

// Seek 只改位置，不发请求。
func (o *ObjectStream) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = o.pos + offset
	case io.SeekEnd:
		abs = o.size + offset
	default:
		return 0, errors.New("storage: 非法 whence")
	}
	if abs < 0 {
		return 0, errors.New("storage: 负偏移")
	}
	if abs != o.pos {
		o.closeBody()
		o.pos = abs
	}
	return abs, nil
}

// Close 释放底层流。
func (o *ObjectStream) Close() error {
	o.closeBody()
	return nil
}

func (o *ObjectStream) closeBody() {
	if o.body != nil {
		_ = o.body.Close()
		o.body = nil
	}
}

// NewFileInfo 造一个只读的 fs.FileInfo。
//
// 对象存储没有权限位、也没有目录 ⇒ 这里只填 Name/Size/ModTime，Mode 固定为 0444。
func NewFileInfo(name string, size int64, mod time.Time) fs.FileInfo {
	return objectInfo{name: name, size: size, mod: mod}
}

type objectInfo struct {
	name string
	size int64
	mod  time.Time
}

func (i objectInfo) Name() string       { return i.name }
func (i objectInfo) Size() int64        { return i.size }
func (i objectInfo) Mode() fs.FileMode  { return 0o444 }
func (i objectInfo) ModTime() time.Time { return i.mod }
func (i objectInfo) IsDir() bool        { return false }
func (i objectInfo) Sys() any           { return nil }

// 编译期断言：包装出来的东西必须满足契约要的形状。
var _ io.ReadSeekCloser = (*ObjectStream)(nil)
