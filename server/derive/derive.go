// Package derive 生成派生图（缩档图）。
//
// 契约：档位 320/768/1600 写死不可改；默认不转码保持原格式，
// 唯一例外是 WebP 原图 ⇒ 派生图输出 PNG（纯 Go 编不出 WebP）；
// JPEG 质量 85；GIF 只取第一帧；只缩小不放大。
//
// ⚠️ 缩放算法**不写进契约**（各语言可选自己的实现）⇒ 派生图的像素可能有差异，
// 但档位、命名、格式、跳过条件必须一致 —— 已发布内容不会裂图。
package derive

import (
	"bytes"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

// Tiers 是派生图档位（写死，不可变）。
var Tiers = []int{320, 768, 1600}

// JPEGQuality 是派生图 JPEG 的质量。
const JPEGQuality = 85

// Image 是一张生成好的派生图（尚未落盘）。
type Image struct {
	// Width 是档位宽度。
	Width int
	// Ext 是扩展名（WebP 原图 ⇒ .png）。
	Ext string
	// Mime 是 mime。
	Mime string
	// Data 是图像字节。
	Data []byte
}

// Options 控制派生行为。
type Options struct {
	// NoUpscale=true 时「源图宽度 ≤ 档位」不生成该档（契约默认口径）。
	NoUpscale bool
	// WebPToPNG=true 时 WebP 原图的派生图输出 PNG（契约 D3 的唯一例外）。
	// ⚠️ 关掉它 = 不做转码例外 = 想保持 WebP ⇒ 纯 Go 编不出 WebP ⇒ 生成失败。
	WebPToPNG bool
}

// Generate 生成派生图。
//
// source 是原图字节（已剥离 EXIF），mime 是原图判定出的 mime，srcWidth 是原图宽度。
func Generate(source []byte, mime string, srcWidth int, opts Options) ([]Image, error) {
	if srcWidth <= 0 {
		return nil, nil
	}
	img, err := decode(source, mime)
	if err != nil {
		return nil, err
	}
	bounds := img.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()
	if sw <= 0 || sh <= 0 {
		return nil, nil
	}

	var out []Image
	for _, tier := range Tiers {
		// 只缩小不放大：源图宽度不超过目标档位时不生成。
		if opts.NoUpscale && sw <= tier {
			continue
		}
		if sw < tier && opts.NoUpscale {
			continue
		}
		targetH := sh * tier / sw
		if targetH < 1 {
			targetH = 1
		}
		dst := image.NewRGBA(image.Rect(0, 0, tier, targetH))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, bounds, draw.Over, nil)

		ext, outMime, encoded, err := encode(dst, mime, opts)
		if err != nil {
			return nil, err
		}
		out = append(out, Image{Width: tier, Ext: ext, Mime: outMime, Data: encoded})
	}
	return out, nil
}

// decode 解出原图。
func decode(data []byte, mime string) (image.Image, error) {
	switch mime {
	case "image/jpeg":
		return jpeg.Decode(bytes.NewReader(data))
	case "image/png":
		return png.Decode(bytes.NewReader(data))
	case "image/gif":
		// GIF 只取第一帧（契约：派生图只取第一帧）。
		return gif.Decode(bytes.NewReader(data))
	case "image/webp":
		return webp.Decode(bytes.NewReader(data))
	}
	return nil, errUnsupported
}

type deriveError string

func (e deriveError) Error() string { return string(e) }

const errUnsupported = deriveError("derive: 不支持的派生图源类型")

// encode 按源类型编码派生图（默认不转码；WebP ⇒ PNG 是唯一例外）。
func encode(img image.Image, srcMime string, opts Options) (ext, mime string, data []byte, err error) {
	var buf bytes.Buffer
	switch srcMime {
	case "image/jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: JPEGQuality}); err != nil {
			return "", "", nil, err
		}
		return ".jpg", "image/jpeg", buf.Bytes(), nil
	case "image/png":
		if err := png.Encode(&buf, img); err != nil {
			return "", "", nil, err
		}
		return ".png", "image/png", buf.Bytes(), nil
	case "image/gif":
		// 单帧静态 GIF。
		if err := gif.Encode(&buf, img, nil); err != nil {
			return "", "", nil, err
		}
		return ".gif", "image/gif", buf.Bytes(), nil
	case "image/webp":
		// D3 的唯一例外：纯 Go 编不出 WebP ⇒ 派生图输出 PNG。
		if !opts.WebPToPNG {
			return "", "", nil, deriveError("derive: 纯 Go 无法编码 WebP（契约 D3 要求转成 PNG）")
		}
		if err := png.Encode(&buf, img); err != nil {
			return "", "", nil, err
		}
		return ".png", "image/png", buf.Bytes(), nil
	}
	return "", "", nil, errUnsupported
}
