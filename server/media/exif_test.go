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
