package media

import (
	"bytes"
	"encoding/binary"
)

// EXIF 剥离（保留字节口径）。
//
// 契约要求：**剥离后图像数据一个字节都不改** —— 不重新编码、不重采样；
// 文件本来就没有 EXIF ⇒ 原样返回。
//
// 标准库做不到（image/jpeg 只有 Decode/Encode，走 Encode 必然改字节），
// 所以这里做「容器手术」：只摘掉承载 EXIF 的那段，其余字节原样搬运。
//
// 覆盖：JPEG 的 APP1（payload 以 "Exif\0\0" 开头）、PNG 的 eXIf chunk、WebP 的 RIFF EXIF chunk。
// 其余格式（如 GIF）没有 EXIF ⇒ 原样返回。
//
// ⚠️ 三种操作（剥离 / 是否存在 / 取图像数据）共用下面的遍历器：
//    以前每个格式各写 2–3 份段遍历，边界检查彼此已经不一致，
//    补一条解析规则要记得改三处。

// exifPayloadMarker 是 EXIF 数据的起始标记（APP1 payload 的前 6 字节）。
var exifPayloadMarker = []byte("Exif\x00\x00")

// StripEXIF 剥离 EXIF 并返回新字节。
//
// 返回的字节与输入的关系：
//   - 原文件没有 EXIF ⇒ 返回**原切片本身**（未复制、未改动）；
//     WebP 例外：RIFF 声明长度之外的尾随字节不属于容器，会被截掉 ——
//     否则一段越界的 EXIF chunk 会留存（旧实现随重建一起丢弃）。
//   - 有 EXIF ⇒ 只删除承载它的那一段，其余字节逐字节保持不变。
func StripEXIF(data []byte, mime string) ([]byte, error) {
	switch mime {
	case "image/jpeg":
		return stripJPEGEXIF(data)
	case "image/png":
		return stripPNGEXIF(data)
	case "image/webp":
		return stripWebPEXIF(data)
	default:
		return data, nil
	}
}

// stripRanges 摘除 ranges（按起点升序、互不重叠）并返回新字节。
//
// 只保留 data[:end]：WebP 的 RIFF 声明之外可能有垃圾字节，旧实现同样丢掉它们。
// 没有任何 range ⇒ 返回**原切片**（不分配、不拷贝）。
func stripRanges(data []byte, end int, ranges [][2]int) []byte {
	if len(ranges) == 0 {
		return data
	}
	out := make([]byte, 0, end)
	copied := 0
	for _, r := range ranges {
		out = append(out, data[copied:r[0]]...)
		copied = r[1]
	}
	return append(out, data[copied:end]...)
}

// ---------------------------------------------------------------------------
// JPEG
// ---------------------------------------------------------------------------

// jpegSegment 描述 JPEG 的一个段。
type jpegSegment struct {
	marker  byte
	start   int // 段起点（含填充的 0xFF）
	end     int // 段尾（不含）
	payload []byte
}

// walkJPEG 从头遍历 JPEG 段。无法继续解析时把剩余字节作为一段交回。
func walkJPEG(data []byte, fn func(jpegSegment)) {
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return
	}
	pos := 2
	for pos < len(data) {
		if data[pos] != 0xFF {
			// 理论上不该发生；遇到就把剩余字节原样交回。
			fn(jpegSegment{start: pos, end: len(data)})
			return
		}
		// 跳过填充的 0xFF；段起点包含它们，保证「未被摘除的字节」一个不丢。
		start := pos
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos >= len(data) {
			fn(jpegSegment{start: start, end: len(data)})
			return
		}
		marker := data[pos]
		pos++ // 指向 marker 字节之后

		switch marker {
		case 0xD8, 0x01, 0xD0, 0xD1, 0xD2, 0xD3, 0xD4, 0xD5, 0xD6, 0xD7:
			// 无长度字段的标记（SOI / TEM / RSTn）。
			fn(jpegSegment{marker: marker, start: start, end: pos})
			continue
		case 0xDA, 0xD9:
			// SOS 之后是熵编码数据，EOI 之后是文件尾：整段原样交回。
			fn(jpegSegment{marker: marker, start: start, end: len(data)})
			return
		}

		if pos+2 > len(data) {
			fn(jpegSegment{start: start, end: len(data)})
			return
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			fn(jpegSegment{start: start, end: len(data)})
			return
		}
		fn(jpegSegment{marker: marker, start: start, end: pos + segLen, payload: data[pos+2 : pos+segLen]})
		pos += segLen
	}
}

// isJPEGEXIF 判断一个段是否承载 EXIF（剥离与断言共用这一条判据）。
func isJPEGEXIF(seg jpegSegment) bool {
	return seg.marker == 0xE1 && bytes.HasPrefix(seg.payload, exifPayloadMarker)
}

// stripJPEGEXIF 摘掉 JPEG 里的 APP1/Exif 段。
//
// ⚠️ 只在**真的找到** EXIF 段时才分配输出缓冲：没有 EXIF 的原图直接返回原切片
//    （契约承诺，也是每次上传省下的一次整份拷贝）。
func stripJPEGEXIF(data []byte) ([]byte, error) {
	var ranges [][2]int
	walkJPEG(data, func(seg jpegSegment) {
		if isJPEGEXIF(seg) {
			ranges = append(ranges, [2]int{seg.start, seg.end})
		}
	})
	return stripRanges(data, len(data), ranges), nil
}

// ---------------------------------------------------------------------------
// PNG
// ---------------------------------------------------------------------------

// pngChunk 描述一个 PNG chunk。
type pngChunk struct {
	start, end int
	blockEnd   int // 含 CRC 的块尾（摘除整块时用；end 仍是载荷尾，R7 比对不含 CRC）
	dataStart  int // 载荷起点
	typ        string
}

// walkPNG 遍历 PNG chunk；IEND 或容器损坏时停止（剩余字节不属于任何 chunk）。
func walkPNG(data []byte, fn func(pngChunk)) {
	if len(data) < 8 || !bytes.HasPrefix(data, magicPNG) {
		return
	}
	pos := 8
	for pos+8 <= len(data) {
		// chunk = length(4) + type(4) + data(length) + CRC(4)：步进必须含 CRC，
		// 否则下一轮把上一块的 CRC 当 length 解析，IHDR 之后全部失配 ⇒ eXIf 永远找不到。
		// 用 int64 做边界算术：32 位 int 上 pos+12+length 会溢出绕过检查。
		length := int64(binary.BigEndian.Uint32(data[pos : pos+4]))
		if int64(pos)+12+length > int64(len(data)) {
			fn(pngChunk{start: pos, end: len(data), blockEnd: len(data), dataStart: pos})
			return
		}
		typ := string(data[pos+4 : pos+8])
		end := pos + 8 + int(length)
		fn(pngChunk{start: pos, end: end, blockEnd: end + 4, dataStart: pos + 8, typ: typ})
		pos = end + 4
		if typ == "IEND" {
			return
		}
	}
}

// stripPNGEXIF 摘掉 PNG 的 eXIf chunk。没有 eXIf ⇒ 返回原切片。
func stripPNGEXIF(data []byte) ([]byte, error) {
	var ranges [][2]int
	walkPNG(data, func(c pngChunk) {
		if c.typ == "eXIf" {
			// 整块摘除（含 CRC）：只摘载荷会留下 4 字节孤儿 CRC，产出损坏的 PNG。
			ranges = append(ranges, [2]int{c.start, c.blockEnd})
		}
	})
	return stripRanges(data, len(data), ranges), nil
}

// ---------------------------------------------------------------------------
// WebP（RIFF）
// ---------------------------------------------------------------------------

// webpChunk 描述一个 RIFF chunk。
type webpChunk struct {
	start, end int // end 是载荷结尾（不含 pad）
	blockEnd   int // 含 pad 的块尾
	dataStart  int
	typ        string
}

// webpEnd 返回 RIFF 声明的容器尾（不超过 len(data)）；头不合法返回 -1。
func webpEnd(data []byte) int {
	if len(data) < 12 || !bytes.HasPrefix(data, magicRIFF) || string(data[8:12]) != "WEBP" {
		return -1
	}
	end := 8 + int(binary.LittleEndian.Uint32(data[4:8]))
	if end > len(data) {
		end = len(data)
	}
	return end
}

// walkWebP 遍历 WebP 的 RIFF chunk；容器损坏时停止。
func walkWebP(data []byte, fn func(webpChunk)) {
	end := webpEnd(data)
	if end < 0 {
		return
	}
	pos := 12
	for pos+8 <= end {
		typ := string(data[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		if size < 0 || pos+8+size > end {
			fn(webpChunk{start: pos, end: end, blockEnd: end, dataStart: pos})
			return
		}
		chunkEnd := pos + 8 + size
		blockEnd := chunkEnd
		if size%2 == 1 && chunkEnd+1 <= end {
			// RIFF 的 chunk 按**偶数字节**对齐：奇数长度的载荷后面有 1 个 pad 字节。
			blockEnd = chunkEnd + 1
		}
		fn(webpChunk{start: pos, end: chunkEnd, blockEnd: blockEnd, dataStart: pos + 8, typ: typ})
		pos = blockEnd
	}
}

// stripWebPEXIF 摘掉 WebP（RIFF）的 EXIF chunk。
//
// 还要同步：① RIFF 长度字段；② VP8X 的 EXIF 标志位（bit 3）。
// ⚠️ 这两处都是**容器元数据**，不属于图像数据（VP8/VP8L 块原样保留）。
//
// 没有 EXIF chunk **且声明长度覆盖全文** ⇒ 返回原切片。
// RIFF 声明长度之外的尾随字节不属于容器：即使没找到 EXIF 也要截掉 ——
// 留着会让一段越界的 EXIF chunk 存活（R7），而 ContainsEXIF 按同一个
// `end` 遍历 ⇒ 契约探针会一起看不见它。
func stripWebPEXIF(data []byte) ([]byte, error) {
	end := webpEnd(data)
	if end < 0 {
		return data, nil
	}
	var ranges [][2]int
	walkWebP(data, func(c webpChunk) {
		if c.typ == "EXIF" {
			ranges = append(ranges, [2]int{c.start, c.blockEnd})
		}
	})
	if len(ranges) == 0 {
		if end < len(data) {
			return data[:end], nil
		}
		return data, nil
	}
	out := stripRanges(data, end, ranges)

	// 清掉 VP8X 的 EXIF 标志位（bit 3）。在原缓冲上第二次遍历即可 ——
	// 只有 EXIF chunk 被摘掉，VP8X 的位置在输出里可以重新定位。
	walkWebP(out, func(c webpChunk) {
		if c.typ == "VP8X" && c.dataStart < c.end {
			out[c.dataStart] &^= 0x08
		}
	})
	// 修正 RIFF 长度字段。
	if len(out) >= 8 {
		binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// 断言辅助
// ---------------------------------------------------------------------------

// ContainsEXIF 判断字节里是否还带 EXIF 数据。
//
// 用于契约向量的断言（剥离后应当没有 EXIF）。
func ContainsEXIF(data []byte, mime string) bool {
	switch mime {
	case "image/jpeg":
		found := false
		walkJPEG(data, func(seg jpegSegment) {
			if isJPEGEXIF(seg) {
				found = true
			}
		})
		return found
	case "image/png":
		found := false
		walkPNG(data, func(c pngChunk) {
			if c.typ == "eXIf" {
				found = true
			}
		})
		return found
	case "image/webp":
		found := false
		walkWebP(data, func(c webpChunk) {
			if c.typ == "EXIF" {
				found = true
			}
		})
		return found
	}
	return false
}

// ImageDataOf 取文件里的「图像数据」字节，用于验证「剥离后图像数据一个字节都不改」。
//
//   - JPEG：从 SOS 标记（0xFFDA）到文件末尾。
//   - PNG：所有 IDAT chunk 的数据（按出现顺序拼接）。
//   - WebP：VP8 / VP8L / VP8X 之后的图像 chunk 负载。
//
// 其它格式返回 nil（表示「无法这样比较」）。
func ImageDataOf(data []byte, mime string) []byte {
	switch mime {
	case "image/jpeg":
		for i := 0; i+1 < len(data); i++ {
			if data[i] == 0xFF && data[i+1] == 0xDA {
				return data[i:]
			}
		}
		return nil
	case "image/png":
		var out []byte
		walkPNG(data, func(c pngChunk) {
			if c.typ == "IDAT" {
				out = append(out, data[c.dataStart:c.end]...)
			}
		})
		return out
	case "image/webp":
		var out []byte
		walkWebP(data, func(c webpChunk) {
			switch c.typ {
			case "VP8 ", "VP8L", "ALPH":
				out = append(out, data[c.dataStart:c.end]...)
			}
		})
		return out
	}
	return nil
}
