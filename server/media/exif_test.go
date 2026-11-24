package media_test

// R7 的容器边界：RIFF 声明长度之外的 EXIF 也必须消失。
//
// 构造的样本仍能被解码器打开（所以上传路径会接受它），但 EXIF 块落在
// `webpEnd` 声明的容器之外。旧实现重建容器时只保留 data[:end]，会顺带
// 丢掉尾随字节；若「没找到 EXIF 就原样返回」，这段 EXIF 就会留存，
// 而 ContainsEXIF 按同一个 end 遍历 ⇒ 契约探针也看不见它。

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"testing"

	"gitee.com/juzee_admin/weave-asset/server/derive"
	"gitee.com/juzee_admin/weave-asset/server/media"
)

func TestStripWebPEXIFBeyondDeclaredRIFFEnd(t *testing.T) {
	orig, err := os.ReadFile("../../spec/testdata/webp-exif.webp")
	if err != nil {
		t.Fatalf("读样本失败: %v", err)
	}

	// 把 EXIF 块整体移到文件尾，再把 RIFF 声明长度收窄到图像块结束。
	start, end := webpChunkRange(t, orig, "EXIF")
	crafted := append([]byte{}, orig[:start]...)
	crafted = append(crafted, orig[end:]...)
	crafted = append(crafted, orig[start:end]...)
	declaredEnd := len(crafted) - (end - start)
	binary.LittleEndian.PutUint32(crafted[4:8], uint32(declaredEnd-8))

	if string(crafted[declaredEnd:declaredEnd+4]) != "EXIF" {
		t.Fatal("构造失败：声明长度之外不是 EXIF 块")
	}
	// 前提：解码器接受这个文件 ⇒ 上传路径不会先用 corrupt_image 拦下它。
	if _, err := derive.DecodeConfig(crafted, "image/webp"); err != nil {
		t.Fatalf("前提不成立（DecodeConfig）: %v", err)
	}
	if _, err := derive.Decode(crafted, "image/webp"); err != nil {
		t.Fatalf("前提不成立（Decode）: %v", err)
	}

	stripped, err := media.StripEXIF(crafted, "image/webp")
	if err != nil {
		t.Fatalf("剥离失败: %v", err)
	}
	if len(stripped) != declaredEnd {
		t.Fatalf("声明长度外的尾随字节没有截掉：len=%d，期望 %d", len(stripped), declaredEnd)
	}
	if !bytes.Equal(stripped, crafted[:declaredEnd]) {
		t.Fatal("剥离改动了容器内的字节")
	}
	if media.ContainsEXIF(stripped, "image/webp") {
		t.Fatal("剥离后仍带 EXIF")
	}
}

// webpChunkRange 在测试样本里定位一个 RIFF chunk 的 [start, end)（含 pad）。
func webpChunkRange(t *testing.T, data []byte, want string) (int, int) {
	t.Helper()
	pos := 12
	for pos+8 <= len(data) {
		typ := string(data[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		end := pos + 8 + size
		if size%2 == 1 {
			end++
		}
		if end > len(data) {
			break
		}
		if typ == want {
			return pos, end
		}
		pos = end
	}
	t.Fatalf("样本里找不到 %s chunk", want)
	return 0, 0
}

// pngBlock 造一个 PNG chunk（含 CRC），与 derive_test 同口径。
func pngBlock(typ string, data []byte) []byte {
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

// TestStripPNGEXIF 守 PNG 的隐私契约：eXIf 必须整块（含 CRC）摘掉且图像数据逐字节不变。
// 旧实现 walkPNG 步进漏 4 字节 CRC ⇒ IHDR 之后解析即坏、eXIf 永远找不到（ocr 全仓扫描 C2）；
// 此前 testdata 没有 PNG EXIF 夹具，门禁因此一直绿。
func TestStripPNGEXIF(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatalf("编 PNG 失败: %v", err)
	}
	plain := buf.Bytes()
	// 在 IHDR 之后（签名 8 + IHDR 块 25 = 33）插入 eXIf。
	exif := pngBlock("eXIf", []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x00\x00"))
	orig := append([]byte{}, plain[:33]...)
	orig = append(orig, exif...)
	orig = append(orig, plain[33:]...)

	if !media.ContainsEXIF(orig, "image/png") {
		t.Fatal("前提不成立：构造样本应带 eXIf —— 此处红说明 walker 仍走不到 IHDR 之后")
	}
	stripped, err := media.StripEXIF(orig, "image/png")
	if err != nil {
		t.Fatalf("剥离失败: %v", err)
	}
	if media.ContainsEXIF(stripped, "image/png") {
		t.Fatal("剥离后仍带 EXIF")
	}
	if !bytes.Equal(stripped, plain) {
		t.Fatal("剥离结果应与无 eXIf 原图逐字节一致（CRC 一并摘除，无孤儿字节）")
	}
	if !bytes.Equal(media.ImageDataOf(stripped, "image/png"), media.ImageDataOf(orig, "image/png")) {
		t.Fatal("R7：剥离改动了 IDAT 图像数据")
	}
	if _, err := png.Decode(bytes.NewReader(stripped)); err != nil {
		t.Fatalf("剥离后的 PNG 不可解码（孤儿 CRC？）: %v", err)
	}

	// 没有 eXIf ⇒ 原样返回（契约：不分配、不拷贝）。bytes.Equal 锁不住「不拷贝」，
	// 再断言同一底层数组（stripRanges 无 range 时返回原切片）。
	same, err := media.StripEXIF(plain, "image/png")
	if err != nil || !bytes.Equal(same, plain) {
		t.Fatalf("无 eXIf 的 PNG 应原样返回: %v", err)
	}
	if len(same) == 0 || &same[0] != &plain[0] {
		t.Fatal("无 eXIf 时返回了拷贝 —— 契约要求原切片（不分配）")
	}
}
