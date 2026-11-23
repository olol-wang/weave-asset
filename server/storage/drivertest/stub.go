package drivertest

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// ObjectStub 是两家厂商 stub 的**公共内核**：内存对象、写入时固化的响应头、请求记录，
// 以及对象级动词（PUT / HEAD / Range-GET / DELETE）的响应。
//
// ⚠️ 厂商差异留在各自的测试包里：请求路由（list / 桶级查询参数）、桶级 XML（ACL / Referer）、
//    列举 XML。这里只收「两家必须表现一致」的那部分 —— 两份各写一遍时已经分叉过一次
//    （其中一份带了个从没人写过的 `missing` 字段）。
type ObjectStub struct {
	mu      sync.Mutex
	objects map[string][]byte
	headers map[string]http.Header
	reqs    []*http.Request
}

// stubModTime 是所有假对象的 Last-Modified（固定值，便于断言）。
const stubModTime = "Sun, 01 Nov 2026 00:00:00 GMT"

// NewObjectStub 造一个空的内核。
func NewObjectStub() *ObjectStub {
	return &ObjectStub{objects: map[string][]byte{}, headers: map[string]http.Header{}}
}

// Record 记下请求（Clone 不复制 body，与真实请求的生命周期一致）。
func (s *ObjectStub) Record(r *http.Request) {
	clone := r.Clone(r.Context())
	s.mu.Lock()
	s.reqs = append(s.reqs, clone)
	s.mu.Unlock()
}

// Key 去掉 `/` 与 `bucket/` 前缀，得到对象 key。
func (s *ObjectStub) Key(bucket, urlPath string) string {
	p := strings.TrimPrefix(urlPath, "/")
	return strings.TrimPrefix(p, bucket+"/")
}

// HeaderOf 返回某对象**写入时固化**的响应头（一致性套件的观察点）。
func (s *ObjectStub) HeaderOf(rel string) http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.headers[rel].Clone()
}

// LastGetRange 返回最近一次 GET 的 Range 头（一致性套件的观察点）。
func (s *ObjectStub) LastGetRange() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.reqs) - 1; i >= 0; i-- {
		if s.reqs[i].Method == http.MethodGet {
			return s.reqs[i].Header.Get("Range")
		}
	}
	return ""
}

// Has 报告对象是否存在。
func (s *ObjectStub) Has(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.objects[key]
	return ok
}

// Keys 返回前缀匹配的对象 key（列举用）。
func (s *ObjectStub) Keys(prefix string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for k := range s.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	return keys
}

// NotFound 回 404 + NoSuchKey（两家 SDK 都按这个 XML 映射 fs.ErrNotExist）。
func (s *ObjectStub) NotFound(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`<?xml version="1.0"?><Error><Code>NoSuchKey</Code><Message>no</Message></Error>`))
}

// Put 存对象，并把它**写入时**的请求头固化下来。
func (s *ObjectStub) Put(w http.ResponseWriter, r *http.Request, key string) {
	data, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.objects[key] = data
	s.headers[key] = r.Header.Clone()
	s.mu.Unlock()
	w.Header().Set("ETag", `"stub"`)
	w.WriteHeader(http.StatusOK)
}

// Delete 删对象；不存在也回 204（与契约同口径）。
func (s *ObjectStub) Delete(w http.ResponseWriter, key string) {
	s.mu.Lock()
	delete(s.objects, key)
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// Head 回对象元信息（HEAD，以及华为 SDK 的 `?metadata` GET）。
func (s *ObjectStub) Head(w http.ResponseWriter, key string) {
	s.mu.Lock()
	body := s.objects[key]
	meta := s.headers[key]
	s.mu.Unlock()
	for _, h := range []string{"Content-Type", "Cache-Control", "Content-Disposition"} {
		if v := meta.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Last-Modified", stubModTime)
	w.Header().Set("ETag", `"stub"`)
	w.WriteHeader(http.StatusOK)
}

// Get 回对象字节，支持 `Range: bytes=N-`。
func (s *ObjectStub) Get(w http.ResponseWriter, r *http.Request, key string) {
	s.mu.Lock()
	body := s.objects[key]
	s.mu.Unlock()
	start := int64(0)
	if raw := r.Header.Get("Range"); strings.HasPrefix(raw, "bytes=") {
		spec := strings.TrimSuffix(strings.TrimPrefix(raw, "bytes="), "-")
		if n, err := strconv.ParseInt(spec, 10, 64); err == nil {
			start = n
		}
	}
	if start >= int64(len(body)) {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	part := body[start:]
	w.Header().Set("Content-Length", strconv.Itoa(len(part)))
	if start > 0 {
		w.WriteHeader(http.StatusPartialContent)
	}
	_, _ = w.Write(part)
}
