// Package derive 生成派生图（缩档图）。
//
// 契约：档位 320/768/1600 写死不可改；默认不转码保持原格式，
// 唯一例外是 WebP 原图 ⇒ 派生图输出 PNG（纯 Go 编不出 WebP）；
// JPEG 质量 85；GIF 只取第一帧；只缩小不放大。
//
// ⚠️ 缩放算法**不写进契约**（各语言可选自己的实现）⇒ 派生图的像素可能有差异，
// 但档位、命名、格式、跳过条件必须一致 —— 已发布内容不会裂图。
//
// ## 这个包自己守自己的内存
//
// ⚠️ 它以前**完全信任调用方**：没有 ctx、没有像素上限，直接把 `source` 丢给
// `jpeg/png/gif/webp` 解码。问题是 decode 会按**文件头声明的尺寸**分配内存 ——
// 一张「IHDR 写 20000×20000、内容只有几个字节」的 PNG 就是一次约 1.6 GiB 的分配。
//
// 上游 `media` 的 detect 确实有闸，但：
//   - `media.RecoverPending` 是拿**存储里的字节**重新派生的，不经过 detect；
//   - 宿主把 `media.Options.Derive` 换成自己的实现、或直接 `go get` 用这个包时，
//     那道闸根本不在链路上。
//
// ⇒ 闸放在这里：先 `DecodeConfig`（只读头）算像素数，超了直接拒，一个像素都不解。
package derive

import (
	"bytes"
	"context"
	"errors"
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

// DefaultMaxPixels 是解码前的像素数上限（4000×4000），与参考实现的 detect 同口径。
//
// 依据：目标机只有 2 核 2G（可用约 1.6 GiB），一张 16 MP 的图解码后约占 64 MiB；
// 再往上就只剩 OOM 一条路。调用方可以按自己的机器放宽/收紧（Options.MaxPixels）。
const DefaultMaxPixels = 4000 * 4000

// ErrTooManyPixels 表示像素数超过上限（源图在**解码之前**拒；目标尺寸在**分配之前**拒）。
//
// ⚠️ 单独一个哨兵而不是普通错误：调用方要把「图太大」与「图坏了」分开处置
// （前者是配置问题、后者是数据问题），而且它证明闸确实跑在 decode 前面。
var ErrTooManyPixels = errors.New("derive: 像素数超过上限（源图或目标尺寸）")

// ErrUnsupported 表示不支持的源类型（契约 D1–D3 只覆盖图片）。
var ErrUnsupported = errors.New("derive: 不支持的派生图源类型")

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
	// MaxPixels 是解码前的像素数上限；<=0 ⇒ DefaultMaxPixels。
	MaxPixels int
}

// Generate 生成派生图。
//
// source 是原图字节（已剥离 EXIF），mime 是原图判定出的 mime，srcWidth 是原图宽度。
//
// ⚠️ ctx 会在三处被检查：解码前、每档缩放前、编码后。它不是装饰 ——
// 队列的 taskTimeout / 请求取消靠它才真的生效（Ctrl+C 或超时后不会继续跑完三档）。
func Generate(ctx context.Context, source []byte, mime string, srcWidth int, opts Options) ([]Image, error) {
	if srcWidth <= 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// ① 先读头、判像素（不解码）。
	cfg, err := DecodeConfig(source, mime)
	if err != nil {
		return nil, err
	}
	limit := opts.MaxPixels
	if limit <= 0 {
		limit = DefaultMaxPixels
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, ErrUnsupported
	}
	// 用 int64 相乘：20000×20000 在 32 位 int 上会溢出成负数，闸就白设了。
	if int64(cfg.Width)*int64(cfg.Height) > int64(limit) {
		return nil, ErrTooManyPixels
	}

	// ② 真正解码。
	img, err := Decode(source, mime)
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
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// 只缩小不放大：源图宽度不超过目标档位时不生成。
		if opts.NoUpscale && sw <= tier {
			continue
		}
		// 目标侧同样要闸：细长图（如 1×16M）源图能过闸，但 targetH = sh*tier/sw
		// 可达数十亿 ⇒ 不设闸 NewRGBA 会直接 OOM。用 int64 相乘：32 位 int 上
		// sh*tier 溢出成负数会被 targetH<1 静默钳成 1，产出错误尺寸而不是报错。
		targetH := int64(sh) * int64(tier) / int64(sw)
		if targetH < 1 {
			targetH = 1
		}
		if int64(tier)*targetH > int64(limit) {
			return nil, ErrTooManyPixels
		}
		dst := image.NewRGBA(image.Rect(0, 0, tier, int(targetH)))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, bounds, draw.Over, nil)

		ext, outMime, encoded, err := encode(dst, mime, opts)
		if err != nil {
			return nil, err
		}
		out = append(out, Image{Width: tier, Ext: ext, Mime: outMime, Data: encoded})
	}
	return out, nil
}

// DecodeConfig 只读文件头拿尺寸（不分配像素内存）。
//
// ⚠️ 「mime ⇒ 解码器」的分派只有这一处：media 的二次解码 / 像素闸也调它，
//    两边各写一份 switch 时，新增一种图片格式漏改一边就是
//    「上传校验能过、派生图说 unsupported」。
func DecodeConfig(data []byte, mime string) (image.Config, error) {
	r := bytes.NewReader(data)
	switch mime {
	case "image/jpeg":
		return jpeg.DecodeConfig(r)
	case "image/png":
		return png.DecodeConfig(r)
	case "image/gif":
		return gif.DecodeConfig(r)
	case "image/webp":
		return webp.DecodeConfig(r)
	}
	return image.Config{}, ErrUnsupported
}

// Decode 解出原图（调用前必须已经过 DecodeConfig 的像素闸）。
func Decode(data []byte, mime string) (image.Image, error) {
	r := bytes.NewReader(data)
	switch mime {
	case "image/jpeg":
		return jpeg.Decode(r)
	case "image/png":
		return png.Decode(r)
	case "image/gif":
		// GIF 只取第一帧（契约：派生图只取第一帧）。
		return gif.Decode(r)
	case "image/webp":
		return webp.Decode(r)
	}
	return nil, ErrUnsupported
}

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
			return "", "", nil, ErrUnsupported
		}
		if err := png.Encode(&buf, img); err != nil {
			return "", "", nil, err
		}
		return ".png", "image/png", buf.Bytes(), nil
	}
	return "", "", nil, ErrUnsupported
}
