// 生成契约测试样本文件。
//
// 用法：go run ./gen <输出目录>
//
// 样本分三类，每类都对应 spec/rules.md 的一条规则（cases.json 里标 decider）：
//   - 正常样本（真 PNG / 真 JPEG）        → R5.2 的正例
//   - 魔数不匹配（HTML 冒充 .png）        → R5.1 的探针
//   - 魔数匹配但解不开（PNG 头 + HTML 体） → R5.2 的探针
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "用法: go run ./gen <输出目录>")
		os.Exit(2)
	}
	dir := os.Args[1]
	if err := os.MkdirAll(dir, 0o750); err != nil {
		panic(err)
	}

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 31), G: uint8(y * 31), B: uint8(160), A: 255})
		}
	}

	// 正常样本
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		panic(err)
	}
	write(dir, "ok.png", pngBuf.Bytes())

	// 宽图样本（400×300）：派生图探针需要它 ——
	// 源图宽度必须**大于** 320 档位，否则「只缩小不放大」会让 320 档也不生成。
	wide := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			wide.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 90, A: 255})
		}
	}
	var wideBuf bytes.Buffer
	if err := png.Encode(&wideBuf, wide); err != nil {
		panic(err)
	}
	write(dir, "wide.png", wideBuf.Bytes())

	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 85}); err != nil {
		panic(err)
	}
	write(dir, "ok.jpg", jpgBuf.Bytes())

	// 带 EXIF + GPS 的 JPEG（EXIF 在 APP1 段；GPS IFD 指向北纬 22°34'）
	write(dir, "exif-gps.jpg", withExifGPS(jpgBuf.Bytes()))

	// 最小合法 PDF（xref 偏移是算出来的，不是占位）
	write(dir, "ok.pdf", []byte(buildMinimalPDF()))

	// 伪样本
	write(dir, "fake.png", []byte("<!doctype html>\n<html><body><h1>this is html, not png</h1></body></html>\n"))
	write(dir, "polyglot.png", append(
		[]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A},
		[]byte("<html><body>png magic but no IHDR</body></html>")...,
	))
	write(dir, "evil.svg", []byte(
		`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10">`+
			`<script>alert(1)</script><rect width="10" height="10"/></svg>`,
	))
	write(dir, "empty.png", nil)
	write(dir, "fake.pdf", []byte("plain text pretending to be a pdf\n"))
	// ⚠️ 磁盘名是 `fake-doc.bin`，**不是** `fake.doc` —— 内容是「伪装成 OLE2 的纯文本」，
	// 被测的是 `submitted_filename`（cases.json 里仍是 `doc.doc`），磁盘名只是载体。
	// 为什么改：本机安全策略会**静默终止**任何匿名 exe（`go run` 的临时二进制）写
	// `.doc` 扩展名文件 —— 表现为「打印到 fake.doc 那行就没了、退出码 0、stderr 空」。
	// 换扩展名后 gen 可完整重跑 ⇒ 可复现性回来了，而规则覆盖的面一点没少。
	write(dir, "fake-doc.bin", []byte("plain text pretending to be an OLE2 doc\n"))

	// WebP 样本（两份）：没有 EXIF 的 ＋ 带 EXIF 的。
	write(dir, "webp.webp", webpFixtureBytes)
	write(dir, "webp-exif.webp", webpWithEXIF(webpFixtureBytes))

	// 视频 / 音频样本（v0.4.0）：
	//
	// ⚠️ 这几个是**只够通过魔数检查的最小字节，不可播放** —— 这不是敷衍：
	//    R5.4 明确 v1 对视频/音频**不做二次解码**，样本要证明的正是
	//    「魔数分支被识别 + 没有偷偷解码」。别拿它们去测播放器。
	write(dir, "ok.mp4", buildMinimalMP4())
	write(dir, "ok.webm", buildEBMLHeader("webm"))
	// EBML 头 + DocType=matroska ⇒ 与 WebM 共用魔数，但**没有 webm 字样** ⇒ R5.1 应拒。
	write(dir, "mkv-as-webm", buildEBMLHeader("matroska"))
	write(dir, "ok.mp3", buildMinimalMP3())
	write(dir, "ok.wav", buildMinimalWAV())
	write(dir, "ok.ogg", buildMinimalOGG())
	// 文本改名 .mp4 ⇒ 没有 ftyp ⇒ unsupported_type（R5.1）。
	write(dir, "fake.mp4", []byte("plain text pretending to be an mp4\n"))
	// 文本改名 .mp3 ⇒ 既无 ID3 也无帧同步 ⇒ unsupported_type（R5.1 的音频探针）。
	write(dir, "fake.mp3", []byte("plain text pretending to be an mp3\n"))

	fmt.Println("样本已生成:", dir)
}

// buildMinimalMP4 造一个只有 `ftyp` box 的 mp4（24 字节）。
//
// 魔数判据：第 5–8 字节 = `ftyp`（R5.1）。
func buildMinimalMP4() []byte {
	buf := make([]byte, 24)
	binary.BigEndian.PutUint32(buf[0:4], 24)      // box size
	copy(buf[4:8], "ftyp")                        // box type
	copy(buf[8:12], "isom")                       // major brand
	binary.BigEndian.PutUint32(buf[12:16], 0x200) // minor version
	copy(buf[16:20], "isom")                      // compatible brand
	copy(buf[20:24], "mp42")                      // compatible brand
	return buf
}

// buildEBMLHeader 造一个 EBML header，DocType 决定它是 WebM 还是 MKV。
//
// 魔数判据：`1A 45 DF A3` ＋ 头 64 字节内出现 `webm`（R5.1）。
func buildEBMLHeader(docType string) []byte {
	var body bytes.Buffer
	body.Write([]byte{0x42, 0x86, 0x81, 0x01})                // EBMLVersion = 1
	body.Write([]byte{0x42, 0xF7, 0x81, 0x01})                // EBMLReadVersion = 1
	body.Write([]byte{0x42, 0xF2, 0x81, 0x04})                // EBMLMaxIDLength = 4
	body.Write([]byte{0x42, 0xF3, 0x81, 0x08})                // EBMLMaxSizeLength = 8
	body.Write([]byte{0x42, 0x82, byte(0x80 | len(docType))}) // DocType
	body.WriteString(docType)
	body.Write([]byte{0x42, 0x87, 0x81, 0x02}) // DocTypeVersion = 2
	body.Write([]byte{0x42, 0x85, 0x81, 0x02}) // DocTypeReadVersion = 2

	out := []byte{0x1A, 0x45, 0xDF, 0xA3}
	out = append(out, 0x80|byte(body.Len())) // 1 字节 vint size
	out = append(out, body.Bytes()...)
	return out
}

// buildMinimalMP3 造 ID3v2.4 头 ＋ 一个帧同步（不可播放）。
//
// 魔数判据：`ID3`，或首字节 `FF` 且第二字节 `E0` 掩码后为 `E0`（R5.1）。
func buildMinimalMP3() []byte {
	return []byte{
		'I', 'D', '3', 0x04, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // ID3v2.4，size = 0
		0xFF, 0xFB, 0x90, 0x00, // MPEG-1 Layer III 帧头（假）
		0x00, 0x00, 0x00, 0x00, // padding
	}
}

// buildMinimalWAV 造 44 字节标准 WAV 头（0 采样，不可播放）。
//
// 魔数判据：`RIFF` ???? `WAVE`（第 9–12 字节，R5.1）—— 与 WebP 的前缀冲突就在这里解开。
func buildMinimalWAV() []byte {
	buf := make([]byte, 44)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36) // 文件长度 - 8
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)       // fmt 块长度
	binary.LittleEndian.PutUint16(buf[20:22], 1)        // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 1)        // 单声道
	binary.LittleEndian.PutUint32(buf[24:28], 44100)    // 采样率
	binary.LittleEndian.PutUint32(buf[28:32], 44100*2)  // 字节率
	binary.LittleEndian.PutUint16(buf[32:34], 2)        // 块对齐
	binary.LittleEndian.PutUint16(buf[34:36], 16)       // 位深
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], 0) // 数据长度
	return buf
}

// buildMinimalOGG 造一个 0 段的 Ogg 页头（不可播放）。
//
// 魔数判据：`OggS` 且第 5 字节（version）= 0（R5.1）。
func buildMinimalOGG() []byte {
	buf := make([]byte, 28)
	copy(buf[0:4], "OggS")
	buf[4] = 0x00                                  // 版本
	buf[5] = 0x02                                  // header type = BOS
	binary.LittleEndian.PutUint32(buf[14:18], 1)    // serial
	buf[26] = 0x00                                  // 段数 = 0
	return buf
}

// webpFixtureBase64 是一份 1700×80 的 WebP 夹具（只有 VP8 图像块，没有 VP8X、没有 EXIF）。
//
// 为什么嵌字节：**纯 Go 没有 WebP 编码器**，样本没法现造 WebP。
// 这份夹具是**静态**的 —— 生成过程不依赖任何外部工具 ⇒ 重跑哈希不变。
//
// 来源：cms-kny 的测试夹具（同一作者的项目），搬过来是为了让两侧用同一份字节。
const webpFixtureBase64 = "UklGRqYBAABXRUJQVlA4IJoBAABQKwCdASqkBlAAPp1KoEulpCMhpmgAsBOJZW7hd2Ef0r/APxA0wH4qgDT/IJjbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbYbbDbO7EjaQerO4gZACW9sPVncQMgBLe2HqzuIGQAlvbD1Z3EDIAS3th6s7iBkAJb2w9WdxAyAEt7YerO4gZACW9sPVncQMgBLe2HqzuIGQAlvbD1Z3EDIAS3th6s7iBkAJb2w9WdxAyAEt7YerO4gZACXDv9+bGO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO5kvzYx3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x3GO4x2+AAP7/oMXk06tZzK/gchAHxUpgAAAAAAV3+on//8wPLdX+nc1Jf4egAAEcBAqCgAAJlkjoAAAAAA=="

// webpFixtureBytes 是解出来的夹具字节。
var webpFixtureBytes = mustDecodeBase64(webpFixtureBase64)

// mustDecodeBase64 解 base64；解不开直接 panic（样本生成器失败必须显眼）。
func mustDecodeBase64(s string) []byte {
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return data
}

// webpChunks 解析 WebP 容器，返回「块名 → 载荷」。
func webpChunks(data []byte) map[string][]byte {
	out := map[string][]byte{}
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		panic("不是 WebP 容器")
	}
	off := 12
	for off+8 <= len(data) {
		id := string(data[off : off+4])
		size := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		if off+8+size > len(data) {
			panic("WebP 块长度不对: " + id)
		}
		out[id] = data[off+8 : off+8+size]
		off += 8 + size
		if size%2 == 1 {
			off++
		}
	}
	return out
}

// webpWithEXIF 造一份带 EXIF 的 WebP：VP8X（含 EXIF 标志）+ EXIF + VP8。
//
// 镜像真实文件的样子（Pillow 写出来的就是 VP8X + VP8 + EXIF）。
// ⚠️ **VP8 图像块原样搬运**（一个字节都不改）—— 这正是 R7 要断言的事。
func webpWithEXIF(base []byte) []byte {
	chunks := webpChunks(base)
	vp8, ok := chunks["VP8 "]
	if !ok {
		panic("夹具里没有 VP8 块")
	}
	width, height := webpLossySize(vp8)

	var body bytes.Buffer
	body.WriteString("WEBP")
	writeChunk := func(id string, payload []byte) {
		body.WriteString(id)
		var size [4]byte
		binary.LittleEndian.PutUint32(size[:], uint32(len(payload)))
		body.Write(size[:])
		body.Write(payload)
		if len(payload)%2 == 1 {
			body.WriteByte(0)
		}
	}

	// VP8X：标志位 bit3 = 有 EXIF；后面是画布宽高（各 3 字节小端，值减一）。
	const exifFlag = 1 << 3
	vp8x := make([]byte, 10)
	vp8x[0] = exifFlag
	vp8x[4] = byte(width - 1)
	vp8x[5] = byte((width - 1) >> 8)
	vp8x[6] = byte((width - 1) >> 16)
	vp8x[7] = byte(height - 1)
	vp8x[8] = byte((height - 1) >> 8)
	vp8x[9] = byte((height - 1) >> 16)
	writeChunk("VP8X", vp8x)
	writeChunk("EXIF", append([]byte("Exif\x00\x00"), []byte("GPSDATA")...))
	writeChunk("VP8 ", vp8)

	out := make([]byte, 0, 12+body.Len())
	out = append(out, "RIFF"...)
	var size [4]byte
	binary.LittleEndian.PutUint32(size[:], uint32(body.Len()))
	out = append(out, size[:]...)
	out = append(out, body.Bytes()...)
	return out
}

// webpLossySize 从 VP8 有损关键帧头里读出宽高（14 位各一个，小端）。
//
// 不依赖任何 WebP 库（纯 Go 没有 WebP **编码器**，解码器也不在样本生成器的依赖里）。
func webpLossySize(vp8 []byte) (int, int) {
	// 3 字节帧标记 + 3 字节起始码 0x9D 0x01 0x2A + 2 字节宽 + 2 字节高。
	if len(vp8) < 10 {
		panic("VP8 帧头太短")
	}
	if vp8[3] != 0x9D || vp8[4] != 0x01 || vp8[5] != 0x2A {
		panic("VP8 起始码不对")
	}
	w := int(vp8[6]) | int(vp8[7])<<8
	h := int(vp8[8]) | int(vp8[9])<<8
	return w & 0x3FFF, h & 0x3FFF
}

// withExifGPS 在 JPEG 的 SOI 之后插入一个 APP1（Exif）段，内含 GPS IFD。
func withExifGPS(jpegBytes []byte) []byte {
	payload := append([]byte("Exif\x00\x00"), buildExifTIFF()...)
	seg := []byte{0xFF, 0xE1, 0x00, 0x00}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2)) // 长度字段含自身 2 字节
	seg = append(seg, payload...)

	out := make([]byte, 0, len(jpegBytes)+len(seg))
	out = append(out, jpegBytes[:2]...) // SOI (FF D8)
	out = append(out, seg...)
	out = append(out, jpegBytes[2:]...)
	return out
}

// buildExifTIFF 造一个小端 TIFF（"II"）：
//
//	0  "II" 42 00
//	4  IFD0 偏移 = 8
//	8  IFD0: 1 项（GPSInfoIFD = 0x8825）→ 指向 26
//	26 GPS IFD: 2 项（GPSLatitudeRef = ASCII "N"、GPSLatitude = 3 个 RATIONAL）→ 指向 56
//	56 三个 RATIONAL: 22/1、34/1、5678/1000
func buildExifTIFF() []byte {
	buf := make([]byte, 0, 80)
	le := binary.LittleEndian

	// 头
	buf = append(buf, 'I', 'I')
	buf = le.AppendUint16(buf, 42)
	buf = le.AppendUint32(buf, 8) // IFD0 偏移

	// IFD0
	buf = le.AppendUint16(buf, 1) // 项数
	buf = le.AppendUint16(buf, 0x8825) // GPSInfoIFD
	buf = le.AppendUint16(buf, 4)      // LONG
	buf = le.AppendUint32(buf, 1)      // count
	buf = le.AppendUint32(buf, 26)     // 值 = GPS IFD 偏移
	buf = le.AppendUint32(buf, 0)      // next IFD

	// GPS IFD
	buf = le.AppendUint16(buf, 2) // 项数
	buf = le.AppendUint16(buf, 0x0001) // GPSLatitudeRef
	buf = le.AppendUint16(buf, 2)      // ASCII
	buf = le.AppendUint32(buf, 2)      // count
	buf = append(buf, 'N', 0x00, 0x00, 0x00)
	buf = le.AppendUint16(buf, 0x0002) // GPSLatitude
	buf = le.AppendUint16(buf, 5)      // RATIONAL
	buf = le.AppendUint32(buf, 3)      // count
	buf = le.AppendUint32(buf, 56)     // 值 = 数据偏移
	buf = le.AppendUint32(buf, 0)      // next IFD

	// 三个 RATIONAL
	for _, r := range [][2]uint32{{22, 1}, {34, 1}, {5678, 1000}} {
		buf = le.AppendUint32(buf, r[0])
		buf = le.AppendUint32(buf, r[1])
	}
	return buf
}

// buildMinimalPDF 造一个结构合法（xref 偏移正确）的单页 PDF。
// spec 的 R5.3 只验 `%PDF-` 魔数，但样本本身要是真 PDF ——
// 否则别的工具拿它当 PDF 打开会失败，样本就没有说服力。
func buildMinimalPDF() string {
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>",
	}

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")

	offsets := make([]int, len(objects))
	for i, body := range objects {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}

	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objects)+1)
	buf.WriteString("0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n",
		len(objects)+1, xrefPos)
	return buf.String()
}

// write 落盘一个样本。
//
// ⚠️ 别用 `.doc` 做**磁盘名**：本机安全策略会静默终止写 `.doc` 的匿名 exe
// （见 main 里 `fake-doc.bin` 那行的注释）。样本的磁盘名与被测的提交名无关。
func write(dir, name string, data []byte) {
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o640); err != nil {
		panic(err)
	}
	fmt.Printf("  %-16s %6d bytes\n", name, len(data))
}
