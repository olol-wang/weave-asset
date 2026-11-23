// Package drivertest 是存储驱动的**一致性测试套件**：一份用例，所有驱动都跑。
//
// 存在的理由：`storage.Driver` 是「换存储不改变行为」的唯一承诺点。每个驱动各写一份用例，
// 两份就会漂移 —— 而漂移在部署时才暴露（换了桶才发现删除语义不一样）。
//
// 用法：驱动自己的测试只留「起 stub 端点 / 建临时目录 + 造驱动」的工厂，
// 断言全部交给这里。
//
// ⚠️ 只断言**接口可见行为**：写后能读回、删掉就不在、列得出、越界被拒、缺失映射成契约哨兵。
//    不碰 SDK 内部怎么拼签名，也不碰驱动私有字段。
//
// ⚠️ 几点口径上的差异**故意不测**，因为没有驱动会收到这种输入（R1 只产出 `YYYY/MM/<ULID>.<ext>`）：
//    `a//b` 本地盘会归一化成 `a/b`，对象存储驱动会直接拒绝。两种都不危险，谁也不必迁就谁。
package drivertest

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/storage"
)

// Harness 是一个被测驱动的实例，外加它**可选**的两项能力观察点。
type Harness struct {
	// Driver 是被测驱动。
	Driver storage.Driver
	// Headers 非 nil ⇒ 这是对象存储驱动：给定相对路径，返回**写入时固化**的响应头。
	//
	// 302 之后服务不再经手字节，所以 Content-Type / Content-Disposition / Cache-Control
	// 只能在 Put 时落到对象上（ADR-0007）。这份观察点是那条决策的唯一判据。
	Headers func(rel string) http.Header
	// LastRange 非 nil ⇒ 对象存储驱动：返回最近一次底层 GET 的 Range 头
	//（"" 表示整份）。用来断言 Seek 之后重发的是 Range 请求，而不是从头重下整份。
	LastRange func() string
	// WantURL 非 nil ⇒ 驱动实现了「直取地址」这项可选能力（storage.Redirector）。
	// 不同厂商的地址形态不同，形状断言交给调用方。
	WantURL func(t *testing.T, rel, url string, maxAge int)
}

// Factory 造一个**全新且相互隔离**的 harness（不同临时目录 / 不同 stub 端点）。
type Factory func(t *testing.T) Harness

const (
	pngKey = "2026/11/01J8ZQ3K7YB2M4N6P8R0T2V4X6.png"
	pdfKey = "2026/11/01J8ZQ3K7YB2M4N6P8R0T2V4X7.pdf"
	decKey = "2026/12/01J8ZQ3K7YB2M4N6P8R0T2V4X8.png"
)

// png / pdf 只需要「扩展名能被 mime 表认出来」，内容不必是真图片。
var (
	pngBytes = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	pdfBytes = []byte("%PDF-1.7\n")
)

// Run 跑整套用例。对象存储专属的两组（固化的头、直取地址）只在 harness 提供观察点时跑。
func Run(t *testing.T, newHarness Factory) {
	t.Helper()

	t.Run("写入后可原样读回", func(t *testing.T) {
		h := newHarness(t)
		if err := h.Driver.Put(t.Context(), pngKey, pngBytes); err != nil {
			t.Fatalf("Put: %v", err)
		}
		rc, info, err := h.Driver.Open(t.Context(), pngKey)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = rc.Close() }()
		got, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if string(got) != string(pngBytes) {
			t.Fatalf("读回的字节与写入不一致：%q", got)
		}
		if info.Size() != int64(len(pngBytes)) {
			t.Fatalf("Size = %d，期望 %d", info.Size(), len(pngBytes))
		}
	})

	t.Run("缺失映射为不存在", func(t *testing.T) {
		h := newHarness(t)
		// 契约哨兵：HTTP 层据此给 404，而不是把「没有」当成 500。
		if _, err := h.Driver.Stat(t.Context(), decKey); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("Stat 不存在的对象 = %v，期望 fs.ErrNotExist", err)
		}
	})

	t.Run("删除后不再存在", func(t *testing.T) {
		h := newHarness(t)
		if err := h.Driver.Put(t.Context(), pngKey, pngBytes); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := h.Driver.Delete(t.Context(), pngKey); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, err := h.Driver.Stat(t.Context(), pngKey); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("删除后 Stat = %v，期望 fs.ErrNotExist", err)
		}
	})

	t.Run("删除不存在的对象不算错", func(t *testing.T) {
		h := newHarness(t)
		// 口径统一很重要：删除是幂等的，宿主重试时不该看到一个假错误。
		if err := h.Driver.Delete(t.Context(), decKey); err != nil {
			t.Fatalf("Delete 不存在的对象应成功，实际 %v", err)
		}
	})

	t.Run("按前缀列举", func(t *testing.T) {
		h := newHarness(t)
		for _, rel := range []string{pngKey, decKey} {
			if err := h.Driver.Put(t.Context(), rel, pngBytes); err != nil {
				t.Fatalf("Put %s: %v", rel, err)
			}
		}
		got, err := h.Driver.List(t.Context(), "2026/11")
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		sort.Strings(got)
		if len(got) != 1 || got[0] != pngKey {
			t.Fatalf("List(2026/11) = %v，期望只有 %s", got, pngKey)
		}
	})

	t.Run("流可寻址", func(t *testing.T) {
		h := newHarness(t)
		const body = "0123456789"
		if err := h.Driver.Put(t.Context(), pngKey, []byte(body)); err != nil {
			t.Fatalf("Put: %v", err)
		}
		rc, _, err := h.Driver.Open(t.Context(), pngKey)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = rc.Close() }()

		// 这正是 http.ServeContent 的用法：先问长度，再定位。
		end, err := rc.Seek(0, io.SeekEnd)
		if err != nil || end != int64(len(body)) {
			t.Fatalf("Seek(End) = %d, %v；期望 %d", end, err, len(body))
		}
		if _, err := rc.Seek(7, io.SeekStart); err != nil {
			t.Fatalf("Seek: %v", err)
		}
		buf := make([]byte, 3)
		if _, err := io.ReadFull(rc, buf); err != nil {
			t.Fatalf("ReadFull: %v", err)
		}
		if string(buf) != "789" {
			t.Fatalf("从偏移 7 读到 %q，期望 789", buf)
		}
	})

	t.Run("越界路径被拒", func(t *testing.T) {
		h := newHarness(t)
		for _, bad := range []string{"", "/", "../etc/passwd", "2026/../../x.png"} {
			if err := h.Driver.Put(t.Context(), bad, pngBytes); !errors.Is(err, storage.ErrInvalidPath) {
				t.Fatalf("Put(%q) = %v，期望 storage.ErrInvalidPath", bad, err)
			}
			if _, err := h.Driver.Stat(t.Context(), bad); !errors.Is(err, storage.ErrInvalidPath) {
				t.Fatalf("Stat(%q) = %v，期望 storage.ErrInvalidPath", bad, err)
			}
		}
	})

	if h := newHarness(t); h.Headers != nil {
		runFixedHeaders(t, newHarness)
	}
	if h := newHarness(t); h.LastRange != nil {
		runSeekRanges(t, newHarness)
	}
	if h := newHarness(t); h.WantURL != nil {
		runRedirector(t, newHarness)
	}
}

// runFixedHeaders 验「三个响应头在写入时固化」。
//
// 反向控制：把驱动里 Content-Disposition 那段去掉，这里必须变红 ——
// 否则「拓扑 B 下 PDF 不在宿主同源里内联渲染」这条就没人守了。
func runFixedHeaders(t *testing.T, newHarness Factory) {
	t.Run("写入时固化响应头", func(t *testing.T) {
		h := newHarness(t)
		if err := h.Driver.Put(t.Context(), pngKey, pngBytes); err != nil {
			t.Fatalf("Put png: %v", err)
		}
		img := h.Headers(pngKey)
		if got := img.Get("Content-Type"); got != "image/png" {
			t.Fatalf("png 的 Content-Type = %q，期望 image/png", got)
		}
		if got := img.Get("Cache-Control"); !strings.Contains(got, "max-age") {
			t.Fatalf("png 的 Cache-Control = %q，期望固化缓存策略", got)
		}
		if got := img.Get("Content-Disposition"); got != "" {
			t.Fatalf("png 不该强制下载，实际 %q", got)
		}

		if err := h.Driver.Put(t.Context(), pdfKey, pdfBytes); err != nil {
			t.Fatalf("Put pdf: %v", err)
		}
		doc := h.Headers(pdfKey)
		if got := doc.Get("Content-Type"); got != "application/pdf" {
			t.Fatalf("pdf 的 Content-Type = %q，期望 application/pdf", got)
		}
		if got := doc.Get("Content-Disposition"); got != "attachment" {
			t.Fatalf("pdf 的 Content-Disposition = %q，期望 attachment", got)
		}
	})
}

// runRedirector 验「直取地址」这项可选能力。
func runRedirector(t *testing.T, newHarness Factory) {
	t.Run("能给出直取地址", func(t *testing.T) {
		h := newHarness(t)
		if err := h.Driver.Put(t.Context(), pngKey, pngBytes); err != nil {
			t.Fatalf("Put: %v", err)
		}
		rd, ok := h.Driver.(storage.Redirector)
		if !ok {
			t.Fatal("harness 声明了 WantURL，但驱动没实现 storage.Redirector")
		}
		url, maxAge, err := rd.MediaURL(t.Context(), pngKey)
		if err != nil {
			t.Fatalf("MediaURL: %v", err)
		}
		if url == "" {
			t.Fatal("MediaURL 返回空地址 ⇒ HTTP 层会退回代理，状态不会消失但会悄悄变慢")
		}
		h.WantURL(t, pngKey, url, int(maxAge.Seconds()))
	})

	t.Run("越界路径不给地址", func(t *testing.T) {
		h := newHarness(t)
		rd, ok := h.Driver.(storage.Redirector)
		if !ok {
			t.Fatal("驱动没实现 storage.Redirector")
		}
		if _, _, err := rd.MediaURL(t.Context(), "../etc/passwd"); err == nil {
			t.Fatal("越界路径必须报错，不能签出一个桶外地址")
		}
	})
}

// runSeekRanges 验「Seek 之后重发的是 Range 请求」。
//
// ⚠️ 为什么这条也在一致性套件里：「可寻址」不能靠「整份读进内存再假装 Seek」实现 ——
//    那会让补扫 / 复算在大对象上退化成整份下载。结果字节对，不代表实现没退化。
func runSeekRanges(t *testing.T, newHarness Factory) {
	t.Run("Seek 后用 Range 重取", func(t *testing.T) {
		h := newHarness(t)
		const body = "0123456789"
		if err := h.Driver.Put(t.Context(), pngKey, []byte(body)); err != nil {
			t.Fatalf("Put: %v", err)
		}
		rc, _, err := h.Driver.Open(t.Context(), pngKey)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = rc.Close() }()
		if _, err := rc.Seek(7, io.SeekStart); err != nil {
			t.Fatalf("Seek: %v", err)
		}
		buf := make([]byte, 3)
		if _, err := io.ReadFull(rc, buf); err != nil {
			t.Fatalf("ReadFull: %v", err)
		}
		if string(buf) != "789" {
			t.Fatalf("从偏移 7 读到 %q，期望 789", buf)
		}
		if got := h.LastRange(); got != "bytes=7-" {
			t.Fatalf("Seek 后应发 Range 请求，实际 Range = %q", got)
		}
	})
}

// ExpectMediaURL 是对象存储驱动 MediaURL 的标准断言。
//
//   - 配了公开域名：地址 = base + "/" + rel，且不要求短缓存（maxAge=0 表示用默认长缓存）；
//   - 没配：签名地址（至少命中一个 signedMarkers），且缓存时长短于签名有效期
//     —— 否则浏览器缓存里的地址会先过期 ⇒ 裂图。
func ExpectMediaURL(t *testing.T, publicBase, rel, url string, maxAge int, signTTL time.Duration, signedMarkers ...string) {
	t.Helper()
	if publicBase != "" {
		if want := strings.TrimRight(publicBase, "/") + "/" + rel; url != want {
			t.Fatalf("url = %q，期望 %q", url, want)
		}
		if maxAge != 0 {
			t.Fatalf("maxAge = %d，期望 0（公开域名不需要短缓存）", maxAge)
		}
		return
	}
	hit := false
	for _, marker := range signedMarkers {
		if strings.Contains(url, marker) {
			hit = true
			break
		}
	}
	if !hit {
		t.Fatalf("私有桶模式应给出签名地址（应含 %s），实际 %q", strings.Join(signedMarkers, " 或 "), url)
	}
	if ttl := int(storage.SignTTLOrDefault(signTTL).Seconds()); maxAge <= 0 || maxAge >= ttl {
		t.Fatalf("maxAge = %d，期望 (0, %d)", maxAge, ttl)
	}
}

// FindingOf 按 ID 从驱动的自检结果里取出一条（找不到直接 Fatal）。
func FindingOf(t *testing.T, findings []storage.AuditFinding, id string) storage.AuditFinding {
	t.Helper()
	for _, f := range findings {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("自检结果里没有 %s（实际 %+v）", id, findings)
	return storage.AuditFinding{}
}
