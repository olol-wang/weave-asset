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
