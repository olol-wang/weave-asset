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
	write(dir, "fake.doc", []byte("plain text pretending to be an OLE2 doc\n"))

	fmt.Println("样本已生成:", dir)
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

func write(dir, name string, data []byte) {	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o640); err != nil {
		panic(err)
	}
	fmt.Printf("  %-16s %6d bytes\n", name, len(data))
}
