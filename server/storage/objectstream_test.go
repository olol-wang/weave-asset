package storage_test

import (
	"errors"
	"io"
	"testing"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/storage"
)

// fakeBody 记录它被谁关掉。
type fakeBody struct {
	data   string
	pos    int
	closed bool
}

func (f *fakeBody) Read(p []byte) (int, error) {
	if f.pos >= len(f.data) {
		return 0, io.EOF
	}
	n := copy(p, f.data[f.pos:])
	f.pos += n
	return n, nil
}

func (f *fakeBody) Close() error { f.closed = true; return nil }

// TestObjectStreamSeekIsLazy 守这条流的核心承诺：**Seek 不发请求**，只有 Read 才 open。
func TestObjectStreamSeekIsLazy(t *testing.T) {
	var opens []int64
	s := storage.NewObjectStream(10, func(off int64) (io.ReadCloser, error) {
		opens = append(opens, off)
		return &fakeBody{data: "0123456789"[off:]}, nil
	})

	// Seek(0, End) 只该读长度，不该 open —— http.ServeContent 第一步就是这个。
	end, err := s.Seek(0, io.SeekEnd)
	if err != nil || end != 10 {
		t.Fatalf("Seek(End) = %d, %v；期望 10", end, err)
	}
	if len(opens) != 0 {
		t.Fatalf("Seek 不该触发 open，实际 %v", opens)
	}

	if _, err := s.Seek(7, io.SeekStart); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	buf := make([]byte, 3)
	if _, err := io.ReadFull(s, buf); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if string(buf) != "789" {
		t.Fatalf("读到 %q，期望 789", buf)
	}
	if len(opens) != 1 || opens[0] != 7 {
		t.Fatalf("应在偏移 7 处 open 一次，实际 %v", opens)
	}
}

// TestObjectStreamReadsToEnd：整条读完是 size 字节，然后 EOF。
func TestObjectStreamReadsToEnd(t *testing.T) {
	s := storage.NewObjectStream(10, func(off int64) (io.ReadCloser, error) {
		return &fakeBody{data: "0123456789"[off:]}, nil
	})
	got, err := io.ReadAll(s)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(got) != "0123456789" {
		t.Fatalf("读到 %q", got)
	}
	if _, err := s.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("读完之后应 EOF，实际 %v", err)
	}
}

// TestObjectStreamRejectsBadSeek：非法 whence / 负偏移都要报错，而不是静默当成 0。
func TestObjectStreamRejectsBadSeek(t *testing.T) {
	s := storage.NewObjectStream(10, func(int64) (io.ReadCloser, error) { return &fakeBody{}, nil })
	if _, err := s.Seek(0, 42); err == nil {
		t.Fatal("非法 whence 应报错")
	}
	if _, err := s.Seek(-1, io.SeekStart); err == nil {
		t.Fatal("负偏移应报错")
	}
}

// TestObjectStreamCloseClosesBody：Close 必须把底层流关掉（连接泄漏就出在这）。
func TestObjectStreamCloseClosesBody(t *testing.T) {
	body := &fakeBody{data: "abc"}
	s := storage.NewObjectStream(3, func(int64) (io.ReadCloser, error) { return body, nil })
	if _, err := s.Read(make([]byte, 1)); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !body.closed {
		t.Fatal("Close 没有关闭底层流")
	}
}

// TestNewFileInfoShape：对象存储没有权限位与目录。
func TestNewFileInfoShape(t *testing.T) {
	info := storage.NewFileInfo("a.png", 1234, timeZero())
	if info.Name() != "a.png" || info.Size() != 1234 || info.IsDir() {
		t.Fatalf("FileInfo 形状不对: %+v", info)
	}
	if info.Mode() != 0o444 {
		t.Fatalf("Mode = %v，期望 0444", info.Mode())
	}
}

func timeZero() time.Time { return time.Unix(0, 0).UTC() }

// earlyEOFBody 返回数据的同时就报 EOF（模拟服务端提前收尾）。
type earlyEOFBody struct {
	data string
	pos  int
}

func (b *earlyEOFBody) Read(p []byte) (int, error) {
	if b.pos >= len(b.data) {
		return 0, io.EOF
	}
	n := copy(p, b.data[b.pos:])
	b.pos += n
	return n, io.EOF
}

func (b *earlyEOFBody) Close() error { return nil }

// TestObjectStreamEarlyEOFReopens：服务端提前收尾时不能把 io.EOF 透传给调用方，
// 否则 io.ReadAll 把截断流当完整（ocr 全仓扫描 H1）；应藏起 EOF 触发重开读满。
func TestObjectStreamEarlyEOFReopens(t *testing.T) {
	var opens []int64
	s := storage.NewObjectStream(10, func(off int64) (io.ReadCloser, error) {
		opens = append(opens, off)
		end := off + 3
		if end > 10 {
			end = 10
		}
		return &earlyEOFBody{data: "0123456789"[off:end]}, nil
	})
	got, err := io.ReadAll(s)
	if err != nil {
		t.Fatalf("ReadAll 应经重开读满: %v", err)
	}
	if string(got) != "0123456789" {
		t.Fatalf("读到 %q，期望完整 10 字节（截断不得被当完整）", got)
	}
	if len(opens) < 2 {
		t.Fatalf("期望多次重开，实际 %v", opens)
	}
}

// TestObjectStreamZeroProgressEarlyEOF：重开也拿不到字节 ⇒ 报错而不是空转重试。
func TestObjectStreamZeroProgressEarlyEOF(t *testing.T) {
	s := storage.NewObjectStream(10, func(int64) (io.ReadCloser, error) {
		return &earlyEOFBody{data: ""}, nil
	})
	if _, err := io.ReadAll(s); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("期望 ErrUnexpectedEOF，实际 %v", err)
	}
}
