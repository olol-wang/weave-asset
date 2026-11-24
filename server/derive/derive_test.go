package derive_test

// derive 自己的两条纪律（以前这个包 0 覆盖，什么都靠上游兜）：
//
//  ① **解码之前**就判像素 —— 否则「IHDR 声明 20000×20000、内容只有几个字节」
//     的图会先分配约 1.6 GiB 再失败。
//  ② **响应 ctx** —— 队列的 taskTimeout 与请求取消靠它才真的生效。

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"gitee.com/juzee_admin/weave-asset/server/derive"
)

// pngChunk 造一个 PNG 数据块。
func pngChunk(typ string, data []byte) []byte {
	out := make([]byte, 0, len(data)+12)
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(data)))
	out = append(out, length[:]...)
	out = append(out, typ...)
	out = append(out, data...)
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte(typ))
	_, _ = crc.Write(data)
	var sum [4]byte
	binary.BigEndian.PutUint32(sum[:], crc.Sum32())
	return append(out, sum[:]...)
}

// bombPNG 只有合法的 IHDR（不写像素数据）：DecodeConfig 成功、Decode 必失败。
func bombPNG(width, height uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8
	ihdr[9] = 2
	out := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	out = append(out, pngChunk("IHDR", ihdr)...)
	out = append(out, pngChunk("IDAT", nil)...)
	return append(out, pngChunk("IEND", nil)...)
}

// pngOf 造一张纯色 PNG。
func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 90, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("编 PNG 失败: %v", err)
	}
	return buf.Bytes()
}

func TestGenerateRejectsHugeHeaderBeforeDecode(t *testing.T) {
	// 20000×20000 = 4 亿像素。旧实现会先解码（这一步就 OOM），根本走不到判像素。
	_, err := derive.Generate(context.Background(), bombPNG(20000, 20000), "image/png", 20000, derive.Options{NoUpscale: true})
	if !errors.Is(err, derive.ErrTooManyPixels) {
		t.Fatalf("期望 ErrTooManyPixels（在解码之前被拒），实际 %v —— "+
			"若这里是解码错误，说明闸仍排在 decode 之后", err)
	}
}

func TestGenerateHonorsCancelledContext(t *testing.T) {
	// ⚠️ 刻意用**巨图头**而不是普通小图：这样能区分「解码前就退出」与「跑完一档才发现取消」。
	//    若第一处 ctx 检查被删掉，这里会先撞上像素闸、返回 ErrTooManyPixels（测试红）。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := derive.Generate(ctx, bombPNG(20000, 20000), "image/png", 20000, derive.Options{NoUpscale: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消的 ctx 期望 context.Canceled，实际 %v —— 若这里是 ErrTooManyPixels，"+
			"说明取消信号是在读头之后才被看到的", err)
	}
}

func TestGenerateTiersAndNoUpscale(t *testing.T) {
	// 400 宽 ⇒ 只出 320 一档（768 / 1600 都比源宽，不放大）。
	out, err := derive.Generate(context.Background(), pngOf(t, 400, 300), "image/png", 400,
		derive.Options{NoUpscale: true})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(out) != 1 || out[0].Width != 320 {
		t.Fatalf("期望只有 320 一档，实际 %+v", widths(out))
	}
	if out[0].Ext != ".png" || out[0].Mime != "image/png" {
		t.Fatalf("不转码口径不对: ext=%q mime=%q", out[0].Ext, out[0].Mime)
	}
	if len(out[0].Data) == 0 {
		t.Fatal("派生图字节为空")
	}
}

func TestGenerateNoUpscaleDisabledEmitsAllTiers(t *testing.T) {
	// NoUpscale=false（变异体）⇒ 三档全出，且最大档比源图还大。
	out, err := derive.Generate(context.Background(), pngOf(t, 400, 300), "image/png", 400,
		derive.Options{NoUpscale: false})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(out) != len(derive.Tiers) {
		t.Fatalf("期望 %d 档，实际 %d", len(derive.Tiers), len(out))
	}
}

func TestGenerateUnsupportedMime(t *testing.T) {
	_, err := derive.Generate(context.Background(), []byte("not an image"), "application/pdf", 100, derive.Options{})
	if !errors.Is(err, derive.ErrUnsupported) {
		t.Fatalf("期望 ErrUnsupported，实际 %v", err)
	}
}

func TestGenerateZeroWidthSkips(t *testing.T) {
	// 量不到尺寸 ⇒ 一档都不出（D4 的既有语义）。
	out, err := derive.Generate(context.Background(), []byte("x"), "image/png", 0, derive.Options{})
	if err != nil || out != nil {
		t.Fatalf("srcWidth<=0 应当直接返回 (nil, nil)，实际 (%v, %v)", out, err)
	}
}

func TestGenerateMaxPixelsOption(t *testing.T) {
	// 调用方收紧到 100×100 ⇒ 400×300 的图必须被拒（闸是可配置的）。
	_, err := derive.Generate(context.Background(), pngOf(t, 400, 300), "image/png", 400,
		derive.Options{MaxPixels: 100 * 100})
	if !errors.Is(err, derive.ErrTooManyPixels) {
		t.Fatalf("收紧 MaxPixels 后期望 ErrTooManyPixels，实际 %v", err)
	}
}

// TestGenerateGatesTargetPixels 守目标侧像素闸：细长图源图能过源闸，
// 但 targetH = sh*tier/sw 可达数十亿 ⇒ 不设闸 NewRGBA 直接 OOM（ocr 全仓扫描 C1）。
func TestGenerateGatesTargetPixels(t *testing.T) {
	// 1×400 = 400 像素过源闸；tier=320 ⇒ targetH=128000，320×128000 远超 400。
	_, err := derive.Generate(context.Background(), pngOf(t, 1, 400), "image/png", 1,
		derive.Options{NoUpscale: false, MaxPixels: 400})
	if !errors.Is(err, derive.ErrTooManyPixels) {
		t.Fatalf("期望目标侧 ErrTooManyPixels，实际 %v —— 若 nil/解码错误说明目标闸缺失", err)
	}
	// 正常长宽比 + 同口径闸 ⇒ 正常生成（闸不误伤）。
	out, err := derive.Generate(context.Background(), pngOf(t, 400, 300), "image/png", 400,
		derive.Options{NoUpscale: true, MaxPixels: 400 * 300})
	if err != nil {
		t.Fatalf("正常图不应被目标闸拒: %v", err)
	}
	if len(out) != 1 || out[0].Width != 320 {
		t.Fatalf("期望 320 一档，实际 %+v", widths(out))
	}
}

func TestGenerateWebPToPNG(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "spec", "testdata", "webp.webp"))
	if err != nil {
		t.Skipf("读不到 webp 样本: %v", err)
	}
	out, err := derive.Generate(context.Background(), data, "image/webp", 320, derive.Options{WebPToPNG: true})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(out) == 0 {
		t.Fatal("应当至少生成一档")
	}
	if out[0].Ext != ".png" || out[0].Mime != "image/png" {
		t.Fatalf("D3 要求 WebP ⇒ PNG，实际 ext=%q mime=%q", out[0].Ext, out[0].Mime)
	}
}

func widths(out []derive.Image) []int {
	got := make([]int, 0, len(out))
	for _, img := range out {
		got = append(got, img.Width)
	}
	return got
}
