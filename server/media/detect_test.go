package media_test

// 像素闸的**顺序**（v0.6.1）：
//
// 旧实现先整图解码、再判像素数 ⇒ 一张「头部声明 20000×20000、内容只给个开头」的
// PNG 会先分配约 1.6 GiB 再被拒。在 1.6 GiB 的目标机上这就是一次 OOM。
// 现在先读头部（DecodeConfig）判像素，再解码。
//
// 这条测试的可判别性来自错误明细：旧顺序下 decodeImage 先失败，
// 报的是 `stage=decode`（没有 reason）；新顺序报 `reason=像素数超过上限`。

import (
	"context"
	"encoding/binary"
	"hash/crc32"
	"testing"

	"gitee.com/juzee_admin/weave-asset/server/errs"
	"gitee.com/juzee_admin/weave-asset/server/model"
)

// pngChunk 造一个 PNG 数据块（长度 + 类型 + 数据 + CRC）。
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

// bombHeaderPNG 只要 IHDR 合法、没有 IDAT：DecodeConfig 会成功，完整解码会失败。
func bombHeaderPNG(width, height uint32) []byte {
	sig := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // color type: truecolor
	// compression / filter / interlace 都是 0（默认值）
	out := append([]byte{}, sig...)
	out = append(out, pngChunk("IHDR", ihdr)...)
	// 再给一个空的 IDAT，避免解码器抱怨「没有 IDAT」而不是抱怨像素。
	out = append(out, pngChunk("IDAT", nil)...)
	return append(out, pngChunk("IEND", nil)...)
}

func TestPixelCapRunsBeforeDecode(t *testing.T) {
	svc, _ := setup(t)

	// 20000 × 20000 = 4 亿像素，远超 maxPixels（16 MP）。
	data := bombHeaderPNG(20000, 20000)

	_, err := svc.Upload(context.Background(), model.UploadInput{
		Filename: "bomb.png",
		Data:     data,
	})
	if err == nil {
		t.Fatal("超大像素数应当被拒")
	}
	de, ok := errs.As(err)
	if !ok {
		t.Fatalf("期望契约错误，实际 %T: %v", err, err)
	}
	if de.Code != errs.CodeCorruptImage {
		t.Fatalf("错误码期望 corrupt_image，实际 %s", de.Code)
	}
	if reason, _ := de.Detail["reason"].(string); reason != "像素数超过上限" {
		t.Fatalf("期望在**解码之前**就被像素闸拦下（detail.reason=像素数超过上限），实际 detail=%v —— "+
			"若这里没有 reason，说明仍然是「先解码、后判像素」", de.Detail)
	}
}
