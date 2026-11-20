package media

import (
	"bytes"
	"encoding/binary"
	"errors"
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

// exifPayloadMarker 是 EXIF 数据的起始标记（APP1 payload 的前 6 字节）。
var exifPayloadMarker = []byte("Exif\x00\x00")

// ErrNotEXIF 表示该文件不承载 EXIF（或格式不支持剥离）。
var ErrNotEXIF = errors.New("media: 该文件不含 EXIF")

// StripEXIF 剥离 EXIF 并返回新字节。
//
// 返回的字节与输入的关系：
//   - 原文件没有 EXIF ⇒ 返回**原切片本身**（未复制、未改动）；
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

// stripJPEGEXIF 摘掉 JPEG 里的 APP1/Exif 段。
func stripJPEGEXIF(data []byte) ([]byte, error) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return data, nil
	}
	out := make([]byte, 0, len(data))
	out = append(out, data[0], data[1]) // SOI

	pos := 2
	for pos < len(data) {
		if data[pos] != 0xFF {
			// 理论上不该发生；遇到就原样收尾。
			out = append(out, data[pos:]...)
			return out, nil
		}
		// 跳过填充的 0xFF。
		markerStart := pos
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos >= len(data) {
			out = append(out, data[markerStart:]...)
			return out, nil
		}
		marker := data[pos]
		pos++ // 指向 marker 字节之后

		switch marker {
		case 0xD8, 0x01, 0xD0, 0xD1, 0xD2, 0xD3, 0xD4, 0xD5, 0xD6, 0xD7:
			// 无长度字段的标记（SOI / TEM / RSTn）。
			out = append(out, 0xFF, marker)
			continue
		case 0xDA:
			// SOS：后面是熵编码数据，整段原样搬运。
			out = append(out, 0xFF, marker)
			out = append(out, data[pos:]...)
			return out, nil
		case 0xD9:
			// EOI
			out = append(out, 0xFF, marker)
			out = append(out, data[pos:]...)
			return out, nil
		}

		if pos+2 > len(data) {
			out = append(out, data[markerStart:]...)
			return out, nil
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			out = append(out, data[markerStart:]...)
			return out, nil
		}
		payload := data[pos+2 : pos+segLen]
		isExif := marker == 0xE1 && bytes.HasPrefix(payload, exifPayloadMarker)
		if !isExif {
			out = append(out, data[markerStart:pos+segLen]...)
		}
		pos += segLen
	}
	return out, nil
}

// stripPNGEXIF 摘掉 PNG 的 eXIf chunk。
func stripPNGEXIF(data []byte) ([]byte, error) {
	if len(data) < 8 || !bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}) {
		return data, nil
	}
	out := make([]byte, 0, len(data))
	out = append(out, data[:8]...) // PNG 签名

	pos := 8
	for pos+8 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		if length < 0 || pos+8+length > len(data) {
			out = append(out, data[pos:]...)
			return out, nil
		}
		chunkType := string(data[pos+4 : pos+8])
		if chunkType != "eXIf" {
			out = append(out, data[pos:pos+8+length]...)
		}
		pos += 8 + length
		if chunkType == "IEND" {
			break
		}
	}
	if pos < len(data) {
		out = append(out, data[pos:]...)
	}
	return out, nil
}

// stripWebPEXIF 摘掉 WebP（RIFF）的 EXIF chunk。
//
// 还要同步：① RIFF 长度字段；② VP8X 的 EXIF 标志位（bit 3）。
// ⚠️ 这两处都是**容器元数据**，不属于图像数据（VP8/VP8L 块原样保留）。
func stripWebPEXIF(data []byte) ([]byte, error) {
	if len(data) < 12 || !bytes.HasPrefix(data, []byte("RIFF")) || string(data[8:12]) != "WEBP" {
		return data, nil
	}
	riffSize := int(binary.LittleEndian.Uint32(data[4:8]))
	end := 8 + riffSize
	if end > len(data) {
		end = len(data)
	}

	out := make([]byte, 0, len(data))
	out = append(out, data[0:12]...) // "RIFF" + size + "WEBP"

	pos := 12
	for pos+8 <= end {
		chunkType := string(data[pos : pos+4])
		chunkSize := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		if chunkSize < 0 || pos+8+chunkSize > end {
			// 容器已损坏 ⇒ 原样收尾。
			out = append(out, data[pos:end]...)
			break
		}
		chunkEnd := pos + 8 + chunkSize
		blockEnd := chunkEnd
		if chunkSize%2 == 1 && chunkEnd+1 <= end {
			// RIFF 的 chunk 按**偶数字节**对齐：奇数长度的载荷后面有 1 个 pad 字节。
			blockEnd = chunkEnd + 1
		}
		if chunkType != "EXIF" {
			// 头部 ＋ 载荷原样搬运（pad 字节也原样带上）。
			out = append(out, data[pos:chunkEnd]...)
			if chunkType == "VP8X" && chunkSize >= 1 {
				// 清掉 VP8X 的 EXIF 标志位（bit 3）。
				out[len(out)-chunkSize] &^= 0x08
			}
			if blockEnd > chunkEnd {
				out = append(out, data[chunkEnd:blockEnd]...)
			}
		}
		pos = blockEnd
	}
	if pos < end {
		out = append(out, data[pos:end]...)
	}
	// 修正 RIFF 长度字段。
	if len(out) >= 8 {
		binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	}
	return out, nil
}

// ContainsEXIF 判断字节里是否还带 EXIF 数据。
//
// 用于契约向量的断言（剥离后应当没有 EXIF）。
func ContainsEXIF(data []byte, mime string) bool {
	switch mime {
	case "image/jpeg":
		// 找 APP1 段且 payload 以 "Exif\0\0" 开头。
		pos := 2
		for pos+4 <= len(data) {
			if data[pos] != 0xFF {
				return false
			}
			for pos < len(data) && data[pos] == 0xFF {
				pos++
			}
			if pos >= len(data) {
				return false
			}
			marker := data[pos]
			pos++
			if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
				continue
			}
			if marker == 0xDA || marker == 0xD9 {
				return false
			}
			if pos+2 > len(data) {
				return false
			}
			segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
			if segLen < 2 || pos+segLen > len(data) {
				return false
			}
			if marker == 0xE1 && bytes.HasPrefix(data[pos+2:pos+segLen], exifPayloadMarker) {
				return true
			}
			pos += segLen
		}
		return false
	case "image/png":
		pos := 8
		for pos+8 <= len(data) {
			length := int(binary.BigEndian.Uint32(data[pos : pos+4]))
			if pos+8+length > len(data) {
				return false
			}
			if string(data[pos+4:pos+8]) == "eXIf" {
				return true
			}
			pos += 8 + length
		}
		return false
	case "image/webp":
		pos := 12
		for pos+8 <= len(data) {
			chunkType := string(data[pos : pos+4])
			chunkSize := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
			if pos+8+chunkSize > len(data) {
				return false
			}
			if chunkType == "EXIF" {
				return true
			}
			pos += 8 + chunkSize + chunkSize%2
		}
		return false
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
		pos := 8
		for pos+8 <= len(data) {
			length := int(binary.BigEndian.Uint32(data[pos : pos+4]))
			if pos+8+length > len(data) {
				break
			}
			if string(data[pos+4:pos+8]) == "IDAT" {
				out = append(out, data[pos+8:pos+8+length]...)
			}
			pos += 8 + length
		}
		return out
	case "image/webp":
		var out []byte
		pos := 12
		for pos+8 <= len(data) {
			chunkType := string(data[pos : pos+4])
			chunkSize := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
			if pos+8+chunkSize > len(data) {
				break
			}
			switch chunkType {
			case "VP8 ", "VP8L", "ALPH":
				out = append(out, data[pos+8:pos+8+chunkSize]...)
			}
			pos += 8 + chunkSize + chunkSize%2
		}
		return out
	}
	return nil
}
