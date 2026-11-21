// 独立验证：确认生成的样本**真的**具备 spec 期望的性质。
//
// ��法：go run ./verify <样本目录>
//
// ⚠️ 这一步是必要的：样本是自己造的，若不验，就只是「造了几个文件」，
// 而「造出来的文件确实能区分各条规则」才是契约测试的前提。
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
)

var failed bool

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "用法: go run ./verify <样本目录>")
		os.Exit(2)
	}
	dir := os.Args[1]

	// 1. ok.png 必须能被 PNG 解码器解开，且是 8×8
	cfg, err := png.DecodeConfig(bytes.NewReader(mustRead(dir, "ok.png")))
	check("ok.png 是合法 PNG", err == nil)
	check("ok.png 尺寸 8×8", err == nil && cfg.Width == 8 && cfg.Height == 8)

	// 2. ok.jpg 必须能被 JPEG 解码器解开
	jcfg, err := jpeg.DecodeConfig(bytes.NewReader(mustRead(dir, "ok.jpg")))
	check("ok.jpg 是合法 JPEG", err == nil)
	check("ok.jpg 尺寸 8×8", err == nil && jcfg.Width == 8 && jcfg.Height == 8)

	// 2b. wide.png：必须是 400×300 的合法 PNG（派生图探针的源图；
	//     宽度必须大于 320 档位，否则「只缩小不放大」会让它一档都不生成）
	wcfg, err := png.DecodeConfig(bytes.NewReader(mustRead(dir, "wide.png")))
	check("wide.png 是合法 PNG", err == nil)
	check("wide.png 尺寸 400×300", err == nil && wcfg.Width == 400 && wcfg.Height == 300)
	check("wide.png 宽度大于 320 档位", err == nil && wcfg.Width > 320)

	// 3. exif-gps.jpg：既能解码，又**确实带 EXIF 且带 GPS**
	exifBytes := mustRead(dir, "exif-gps.jpg")
	_, err = jpeg.DecodeConfig(bytes.NewReader(exifBytes))
	check("exif-gps.jpg 仍是合法 JPEG", err == nil)
	check("exif-gps.jpg 含 Exif\\0\\0 头", bytes.Contains(exifBytes, []byte("Exif\x00\x00")))
	// GPSInfoIFD 标签 0x8825，小端存储为 25 88
	check("exif-gps.jpg 含 GPS IFD 指针(0x8825)", bytes.Contains(exifBytes, []byte{0x25, 0x88}))
	// GPSLatitudeRef = "N"
	check("exif-gps.jpg 含 GPS 纬度参考 N", bytes.Contains(exifBytes, []byte{'N', 0x00}))

	// 4. fake.png：**没有** PNG 魔数 ⇒ 魔数检查就能拒
	fake := mustRead(dir, "fake.png")
	check("fake.png 无 PNG 魔数", !bytes.HasPrefix(fake, []byte{0x89, 'P', 'N', 'G'}))
	_, err = png.Decode(bytes.NewReader(fake))
	check("fake.png 解不开", err != nil)

	// 5. polyglot.png：**有** PNG 魔数、但没有 IHDR ⇒ 只能靠二次解码拒
	poly := mustRead(dir, "polyglot.png")
	check("polyglot.png 有 PNG 魔数（过魔数检查）", bytes.HasPrefix(poly, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}))
	_, err = png.Decode(bytes.NewReader(poly))
	check("polyglot.png 解不开（被二次解码拒）", err != nil)

	// 6. evil.svg 含脚本
	svg := mustRead(dir, "evil.svg")
	check("evil.svg 含 <script>", bytes.Contains(svg, []byte("<script>")))

	// 7. empty.png 是 0 字节
	check("empty.png 是 0 字节", len(mustRead(dir, "empty.png")) == 0)

	// 8. 伪 PDF / 伪 DOC 不带正确魔数
	check("fake.pdf 无 %PDF- 魔数", !bytes.HasPrefix(mustRead(dir, "fake.pdf"), []byte("%PDF-")))
	// ⚠️ 磁盘名是 fake-doc.bin（生成器写 .doc 会被本机安全策略终止），被测的提交名仍是 doc.doc。
	check("fake-doc.bin 无 OLE2 魔数", !bytes.HasPrefix(mustRead(dir, "fake-doc.bin"),
		[]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}))

	// 9. ok.pdf 必须是**结构合法**的 PDF（xref 偏移对得上），不是只带魔数
	pdf := mustRead(dir, "ok.pdf")
	check("ok.pdf 以 %PDF- 开头", bytes.HasPrefix(pdf, []byte("%PDF-")))
	check("ok.pdf 有 trailer/xref/EOF", bytes.Contains(pdf, []byte("xref")) &&
		bytes.Contains(pdf, []byte("trailer")) && bytes.HasSuffix(pdf, []byte("%%EOF\n")))
	check("ok.pdf 的 startxref 指向 xref 关键字", startxrefPointsAtXref(pdf))

	// 10. WebP 样本：容器结构、EXIF 块的有无、以及「图像块一个字节没动」
	webpPlain := mustRead(dir, "webp.webp")
	webpExif := mustRead(dir, "webp-exif.webp")
	check("webp.webp 是 RIFF/WEBP 容器", isWebPContainer(webpPlain))
	check("webp.webp 有 VP8 图像块", hasChunk(webpPlain, "VP8 "))
	check("webp.webp 没有 EXIF 块", !hasChunk(webpPlain, "EXIF"))
	check("webp.webp 没有 VP8X 块", !hasChunk(webpPlain, "VP8X"))
	w, h, ok := webpLossySize(chunkPayload(webpPlain, "VP8 "))
	check("webp.webp 尺寸 1700×80", ok && w == 1700 && h == 80)

	check("webp-exif.webp 是 RIFF/WEBP 容器", isWebPContainer(webpExif))
	check("webp-exif.webp 有 EXIF 块", hasChunk(webpExif, "EXIF"))
	check("webp-exif.webp 有 VP8X 块", hasChunk(webpExif, "VP8X"))
	check("webp-exif.webp 有 VP8 图像块", hasChunk(webpExif, "VP8 "))
	check("webp-exif.webp 的 EXIF 载荷以 Exif\\0\\0 开头",
		bytes.HasPrefix(chunkPayload(webpExif, "EXIF"), []byte("Exif\x00\x00")))
	vp8x := chunkPayload(webpExif, "VP8X")
	check("webp-exif.webp 的 VP8X 置了 EXIF 标志位(bit3)", len(vp8x) >= 1 && vp8x[0]&(1<<3) != 0)
	ew, eh, eok := webpLossySize(chunkPayload(webpExif, "VP8 "))
	check("webp-exif.webp 尺寸 1700×80", eok && ew == 1700 && eh == 80)
	// ⚠️ 关键：加 EXIF 前后，**VP8 图像块一个字节都不许变**（R7 的核心断言）。
	check("webp-exif.webp 的 VP8 图像块与原样夹具逐字节相同",
		bytes.Equal(chunkPayload(webpExif, "VP8 "), chunkPayload(webpPlain, "VP8 ")))

	// 11. 视频 / 音频样本（v0.4.0）
	//
	// ⚠️ 这里验的是「魔数层面确实有分辨力」，不是「文件能播放」——
	//    R5.4 明确 v1 不对视频/音频做二次解码，样本本来就不可播放。
	mp4 := mustRead(dir, "ok.mp4")
	check("ok.mp4 有 ftyp box（第 5–8 字节）", len(mp4) >= 8 && string(mp4[4:8]) == "ftyp")
	check("ok.mp4 不以 JPEG/PNG 魔数开头", !bytes.HasPrefix(mp4, []byte{0xFF, 0xD8, 0xFF}) &&
		!bytes.HasPrefix(mp4, []byte{0x89, 'P', 'N', 'G'}))

	webm := mustRead(dir, "ok.webm")
	check("ok.webm 以 EBML 头开头", bytes.HasPrefix(webm, []byte{0x1A, 0x45, 0xDF, 0xA3}))
	check("ok.webm 头 64 字节内有 webm 字样", headContains(webm, 64, []byte("webm")))
	check("ok.webm 头 64 字节内**没有** matroska 字样", !headContains(webm, 64, []byte("matroska")))

	mkv := mustRead(dir, "mkv-as-webm")
	check("mkv-as-webm 也是 EBML 头（与 WebM 共用魔数）", bytes.HasPrefix(mkv, []byte{0x1A, 0x45, 0xDF, 0xA3}))
	check("mkv-as-webm 头 64 字节内有 matroska", headContains(mkv, 64, []byte("matroska")))
	check("mkv-as-webm 头 64 字节内**没有** webm（所以能区分）", !headContains(mkv, 64, []byte("webm")))

	mp3 := mustRead(dir, "ok.mp3")
	check("ok.mp3 以 ID3 开头", bytes.HasPrefix(mp3, []byte("ID3")))

	wav := mustRead(dir, "ok.wav")
	check("ok.wav 是 RIFF 容器", len(wav) >= 12 && bytes.HasPrefix(wav, []byte("RIFF")))
	check("ok.wav 第 9–12 字节是 WAVE", len(wav) >= 12 && string(wav[8:12]) == "WAVE")
	check("ok.wav 第 9–12 字节**不是** WEBP（与 WebP 前缀冲突已有分辨力）",
		len(wav) >= 12 && string(wav[8:12]) != "WEBP")

	ogg := mustRead(dir, "ok.ogg")
	check("ok.ogg 以 OggS 开头", bytes.HasPrefix(ogg, []byte("OggS")))
	check("ok.ogg 第 5 字节（版本）为 0", len(ogg) >= 5 && ogg[4] == 0)

	fakeMP4 := mustRead(dir, "fake.mp4")
	check("fake.mp4 没有 ftyp", len(fakeMP4) < 8 || string(fakeMP4[4:8]) != "ftyp")
	fakeMP3 := mustRead(dir, "fake.mp3")
	check("fake.mp3 既无 ID3 也无帧同步", !bytes.HasPrefix(fakeMP3, []byte("ID3")) &&
		!(len(fakeMP3) >= 2 && fakeMP3[0] == 0xFF && fakeMP3[1]&0xE0 == 0xE0))

	fmt.Println()
	if failed {
		fmt.Println("结果：有断言未通过 ❌")
		os.Exit(1)
	}
	fmt.Println("结果：全部断言通过 ✅")
}

// startxrefPointsAtXref 读 PDF 尾部的 startxref，核对它指的正是 "xref" 关键字的位置。
// （只信魔数的话，一份坏 PDF 也能过；这条断言保证样本本身是结构合法的。）
func startxrefPointsAtXref(pdf []byte) bool {
	idx := bytes.LastIndex(pdf, []byte("startxref"))
	if idx < 0 {
		return false
	}
	rest := pdf[idx+len("startxref"):]
	num := 0
	seen := false
	for _, c := range rest {
		if c >= '0' && c <= '9' {
			num = num*10 + int(c-'0')
			seen = true
			continue
		}
		if seen {
			break
		}
		if c != ' ' && c != '\r' && c != '\n' {
			return false
		}
	}
	if !seen || num < 0 || num+4 > len(pdf) {
		return false
	}
	return bytes.HasPrefix(pdf[num:], []byte("xref"))
}

func mustRead(dir, name string) []byte {	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		panic(err)
	}
	return data
}

// isWebPContainer 判断是不是 RIFF/WEBP 容器。
func isWebPContainer(data []byte) bool {
	return len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP"
}

// webpChunk 解析 WebP 容器，返回「块名 → 载荷」。
func webpChunk(data []byte) map[string][]byte {
	out := map[string][]byte{}
	if !isWebPContainer(data) {
		return out
	}
	off := 12
	for off+8 <= len(data) {
		id := string(data[off : off+4])
		size := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		if off+8+size > len(data) {
			return out
		}
		out[id] = data[off+8 : off+8+size]
		off += 8 + size
		if size%2 == 1 {
			off++
		}
	}
	return out
}

// hasChunk 判断容器里有没有某个块。
func hasChunk(data []byte, id string) bool {
	_, ok := webpChunk(data)[id]
	return ok
}

// chunkPayload 取某个块的载荷（没有则返回 nil）。
func chunkPayload(data []byte, id string) []byte {
	return webpChunk(data)[id]
}

// webpLossySize 从 VP8 有损关键帧头里读出宽高（14 位各一个，小端）。
func webpLossySize(vp8 []byte) (int, int, bool) {
	if len(vp8) < 10 || vp8[3] != 0x9D || vp8[4] != 0x01 || vp8[5] != 0x2A {
		return 0, 0, false
	}
	w := int(vp8[6]) | int(vp8[7])<<8
	h := int(vp8[8]) | int(vp8[9])<<8
	return w & 0x3FFF, h & 0x3FFF, true
}

// headContains 判断 data 的前 n 个字节里是否含有 needle。
//
// 用途：WebM / MKV 的分辨力 —— 两者共用 EBML 头，spec 用「头 64 字节内有没有 webm 字样」区分。
func headContains(data []byte, n int, needle []byte) bool {
	head := data
	if len(head) > n {
		head = head[:n]
	}
	return bytes.Contains(head, needle)
}
func check(label string, ok bool) {	if ok {
		fmt.Printf("  ✅ %s\n", label)
		return
	}
	failed = true
	fmt.Printf("  ❌ %s\n", label)
}
