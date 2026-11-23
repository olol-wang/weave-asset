package httpapi_test

// C2 的关键性质不是「响应对了」，而是「没有把整份文件读进内存」。
// Range 请求能拿到 206 只能证明走了 http.ServeContent；这一条直接**数读取字节数**：
// 一个 500 KB 的文件只要 8 字节，实际从存储读出的量必须远小于文件大小。

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"gitee.com/juzee_admin/weave-asset/server/auth"
	"gitee.com/juzee_admin/weave-asset/server/httpapi"
	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

// countingDriver 包一层 Driver，只统计 Open 之后被真正 Read 走的字节数。
type countingDriver struct {
	storage.Driver
	read int64
}

func (d *countingDriver) Open(ctx context.Context, relPath string) (io.ReadSeekCloser, fs.FileInfo, error) {
	rc, info, err := d.Driver.Open(ctx, relPath)
	if err != nil {
		return nil, nil, err
	}
	return &countingReader{ReadSeekCloser: rc, total: &d.read}, info, nil
}

type countingReader struct {
	io.ReadSeekCloser
	total *int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.ReadSeekCloser.Read(p)
	*r.total += int64(n)
	return n, err
}

// noisePNG 造一张噪声 PNG（不可压缩 ⇒ 体积够大，才能看出「有没有整份读」）。
func noisePNG(t *testing.T, side int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	// 线性同余伪随机：只要不可压缩，不要求密码学性质。
	seed := uint32(2463534242)
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			seed ^= seed << 13
			seed ^= seed >> 17
			seed ^= seed << 5
			img.Set(x, y, color.RGBA{R: uint8(seed), G: uint8(seed >> 8), B: uint8(seed >> 16), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("编 PNG 失败: %v", err)
	}
	return buf.Bytes()
}

func TestRangeDoesNotReadWholeFile(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	st, err := store.OpenSQLite(ctx, filepath.Join(dir, "meta.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base, err := storage.NewLocalDisk(filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("建存储根失败: %v", err)
	}
	drv := &countingDriver{Driver: base}
	svc := media.New(st, base, media.Options{PublicPrefix: "/media/", DefaultDerivatives: "sync"})
	ts := httptest.NewServer(httpapi.New(svc, drv, auth.NewVerifier(testSecret),
		httpapi.Options{PublicPrefix: "/media/"}))
	t.Cleanup(ts.Close)

	// 512×512 噪声 ≈ 数百 KB；派生图会让断言更嘈杂 ⇒ 用 document 类型不上派生图。
	// 但 document 的白名单要 PDF/OLE2 魔数……这里干脆用 png，并关掉派生图（sync 也不影响读取量）。
	data := noisePNG(t, 512)
	if len(data) < 200_000 {
		t.Skipf("样本太小（%d 字节），量不出差别", len(data))
	}

	resp, body := upload(t, ts, signToken(t, []string{"asset:read", "asset:write"}), "noise.png", data)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("上传失败: %d %s", resp.StatusCode, body)
	}
	var asset struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(body, &asset); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}

	// 前面的断言已经读过 0 字节？没有 —— 上传走的是 Put。清一次计数更干净。
	drv.read = 0

	req, _ := http.NewRequest(http.MethodGet, ts.URL+asset.URL, nil)
	req.Header.Set("Range", "bytes=0-7")
	rr, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Range 请求失败: %v", err)
	}
	part, _ := io.ReadAll(rr.Body)
	rr.Body.Close()
	if rr.StatusCode != http.StatusPartialContent || len(part) != 8 {
		t.Fatalf("Range 期望 206 + 8 字节，实际 %d + %d", rr.StatusCode, len(part))
	}

	// ServeContent 只读到覆盖该 range 的位置。留一档余量给内部缓冲，
	// 但这条上限必须远小于文件大小 —— 否则「整份读入」的老实现也能通过。
	limit := int64(64 * 1024)
	if drv.read > limit {
		t.Fatalf("只请求 8 字节，却从存储读出 %d 字节（上限 %d，文件 %d）⇒ 仍在整份读入",
			drv.read, limit, len(data))
	}
}

// TestMediaContentType 媒体托管按落盘扩展名给出 Content-Type。
//
// 视频 / 音频在 v0.4.0 进了白名单，但托管表曾漏掉它们 ⇒ `octet-stream` ＋
// `nosniff` 会让 `<video>` / `<audio>` 拒绝播放。这里把「扩展名 → mime」
// 与「文档强制下载」两条口径一起钉住。
func TestMediaContentType(t *testing.T) {
	ts, token := setupWith(t, httpapi.Options{PublicPrefix: "/media/"})
	cases := []struct {
		file     string
		mime     string
		download bool
	}{
		{file: "ok.png", mime: "image/png"},
		{file: "ok.mp4", mime: "video/mp4"},
		{file: "ok.webm", mime: "video/webm"},
		{file: "ok.mp3", mime: "audio/mpeg"},
		{file: "ok.wav", mime: "audio/wav"},
		{file: "ok.ogg", mime: "audio/ogg"},
		{file: "ok.pdf", mime: "application/pdf", download: true},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "spec", "testdata", tc.file))
			if err != nil {
				t.Fatalf("读样本失败: %v", err)
			}
			resp, body := upload(t, ts, token, tc.file, data)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("上传失败: %d %s", resp.StatusCode, body)
			}
			var asset struct {
				URL string `json:"url"`
			}
			if err := json.Unmarshal(body, &asset); err != nil {
				t.Fatalf("解析上传响应失败: %v", err)
			}
			rr, err := http.Get(ts.URL + asset.URL)
			if err != nil {
				t.Fatalf("取媒体失败: %v", err)
			}
			defer rr.Body.Close()
			if got := rr.Header.Get("Content-Type"); got != tc.mime {
				t.Fatalf("Content-Type = %q，期望 %q", got, tc.mime)
			}
			got := rr.Header.Get("Content-Disposition") == "attachment"
			if got != tc.download {
				t.Fatalf("Content-Disposition = %q，download 期望 %v", rr.Header.Get("Content-Disposition"), tc.download)
			}
		})
	}
}
