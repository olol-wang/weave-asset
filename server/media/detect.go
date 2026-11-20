package media

import (
	"bytes"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"

	"golang.org/x/image/webp"

	"gitee.com/juzee_admin/weave-asset/server/errs"
	"gitee.com/juzee_admin/weave-asset/server/model"
)

// maxPixels 是解码前的像素数上限。
//
// 依据：golang.org/x/image v0.43.0 修掉的 CVE-2026-46601（webp 尺寸校验缺失 → 最高 1 GiB 分配）。
// 目标机只有 2 核 2G（可用约 1.6 GiB），必须自己设闸。
const maxPixels = 4000 * 4000

// detected 是类型判定的结果。
type detected struct {
	Mime    string
	Kind    model.Kind
	Ext     string
	IsImage bool
	Width   int
	Height  int
}

// mimeExt 是「判定出的 mime ⇒ 落盘扩展名」的映射（R1：扩展名由判定结果决定，不由客户端声明）。
var mimeExt = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/gif":  ".gif",
	"image/webp": ".webp",
	"application/pdf": ".pdf",
	// OLE2 / ZIP 的魔数无法区分 doc 与 xls、docx 与 xlsx：
	// v1 按固定表映射（不解析压缩包内部结构，属 R5.3 的已知弱点）。
	"application/msword": ".doc",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
}

// whitelist 是 v1 的类型白名单（R4）。
var whitelist = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/gif":  true,
	"image/webp": true,
	"application/pdf": true,
	"application/msword": true,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": true,
	"application/vnd.ms-excel": true,
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": true,
}

// 魔数表（R5.1）。
var (
	magicJPEG = []byte{0xFF, 0xD8, 0xFF}
	magicPNG  = []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	magicPDF  = []byte{0x25, 0x50, 0x44, 0x46, 0x2D}
	magicOLE2 = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	magicZIP  = []byte{0x50, 0x4B, 0x03, 0x04}
)

// extMime 是「扩展名 ⇒ mime」的兜底表。
//
// ⚠️ 只在**魔数检查被关闭**时用（反向控制的变异），正常路径绝不走这里 ——
// 契约要求 mime 取判定结果，不是客户端声明。
var extMime = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".pdf":  "application/pdf",
	".doc":  "application/msword",
	".xls":  "application/vnd.ms-excel",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
}

// detectType 做类型判定：SVG → 魔数 → 二次解码 → 白名单。
//
// 判定顺序由契约固定（openapi：魔数 → 二次解码 → 体积 → EXIF 剥离 → 派生图）。
func (s *Service) detectType(data []byte, submittedName string) (detected, error) {
	// ① SVG 显式拒绝（R4）。必须排在魔数之前：SVG 没有魔数，
	// 否则会被判成 unsupported_type 而不是 svg_not_allowed。
	if s.rules.Whitelist && looksLikeSVG(data, submittedName) {
		return detected{}, errs.New(errs.CodeSVGNotAllowed, map[string]any{
			"reason": "SVG 是可携带脚本的矢量格式，与其它图片信任级别不同",
		})
	}

	// ② 魔数判定（R5.1 图片 / R5.3 文档）。
	mime := matchMagic(data)
	if mime == "" {
		// 魔数没过 ⇒ 「这个类型不被支持」（不是 corrupt_image）。
		//
		// 反向控制的变异：对应**类别**的魔数检查被关掉 ⇒ 退回按扩展名推断，
		// 好让「魔数检查」这条规则能被证伪（关掉它 ⇒ 伪样本从 unsupported_type
		// 变成被接受/变成 corrupt_image ⇒ 用例会红）。
		ext := strings.ToLower(extOf(submittedName))
		guess, hasGuess := extMime[ext]
		switch {
		case hasGuess && isImageMime(guess) && !s.rules.MagicImage:
			mime = guess
		case hasGuess && !isImageMime(guess) && !s.rules.MagicDocument:
			mime = guess
		default:
			return detected{}, errs.New(errs.CodeUnsupportedType, map[string]any{
				"stage": "magic",
			})
		}
	}

	// ③ 二次解码（R5.2）：图片必须用真实解码器打开。
	//    这一步同时挡住 polyglot（魔数合法、内容是 HTML）。
	if isImageMime(mime) {
		cfg, cfgErr := imageConfig(data, mime)
		if s.rules.SecondDecode {
			if cfgErr != nil {
				return detected{}, errs.New(errs.CodeCorruptImage, map[string]any{"stage": "decode"})
			}
			if _, err := decodeImage(data, mime); err != nil {
				return detected{}, errs.New(errs.CodeCorruptImage, map[string]any{"stage": "decode"})
			}
		} else if cfgErr == nil {
			// 变异：跳过完整解码（尺寸仍取 DecodeConfig）。
			_ = cfg
		}
		if cfgErr == nil {
			if cfg.Width <= 0 || cfg.Height <= 0 {
				return detected{}, errs.New(errs.CodeCorruptImage, map[string]any{"stage": "decode"})
			}
			if cfg.Width*cfg.Height > maxPixels {
				return detected{}, errs.New(errs.CodeCorruptImage, map[string]any{
					"stage": "decode", "reason": "像素数超过上限",
				})
			}
		}
	}

	// ④ 白名单（R4）。放在解码之后 ⇒ 反向控制的变异只影响白名单类用例。
	if !s.rules.Whitelist {
		// 反向控制的变异：白名单为空 ⇒ 任何类型都不被支持。
		return detected{}, errs.New(errs.CodeUnsupportedType, map[string]any{
			"mime": mime, "stage": "whitelist",
		})
	}
	if !whitelist[mime] {
		return detected{}, errs.New(errs.CodeUnsupportedType, map[string]any{
			"mime": mime, "stage": "whitelist",
		})
	}

	d := detected{Mime: mime, Kind: kindOf(mime)}
	d.IsImage = isImageMime(mime)
	d.Ext = mimeExt[mime]
	if d.Ext == "" {
		d.Ext = extOf(submittedName)
	}
	if cfg, err := imageConfig(data, mime); err == nil {
		d.Width, d.Height = cfg.Width, cfg.Height
	}
	return d, nil
}

// kindOf 从 mime 推导类型（R3：不是独立事实来源）。
func kindOf(mime string) model.Kind {
	switch {
	case mime == "":
		return model.KindOther
	case strings.HasPrefix(mime, "image/"):
		return model.KindImage
	default:
		return model.KindDocument
	}
}

func isImageMime(mime string) bool { return strings.HasPrefix(mime, "image/") }

const (
	familyImage = iota
	familyDocument
)

// matchMagic 读文件头比对魔数（R5.1 / R5.3）。
func matchMagic(data []byte) string {
	switch {
	case bytes.HasPrefix(data, magicJPEG):
		return "image/jpeg"
	case bytes.HasPrefix(data, magicPNG):
		return "image/png"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && string(data[8:12]) == "WEBP":
		return "image/webp"
	case bytes.HasPrefix(data, magicPDF):
		return "application/pdf"
	case bytes.HasPrefix(data, magicOLE2):
		return "application/msword"
	case bytes.HasPrefix(data, magicZIP):
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
	return ""
}

// looksLikeSVG 判断是不是 SVG（按扩展名或内容嗅探）。
func looksLikeSVG(data []byte, submittedName string) bool {
	if strings.EqualFold(extOf(submittedName), ".svg") {
		return true
	}
	head := data
	if len(head) > 1024 {
		head = head[:1024]
	}
	lower := strings.ToLower(string(head))
	return strings.Contains(lower, "<svg") || strings.Contains(lower, "<?xml")
}

// imageConfig 取图片尺寸（不解码像素）。
func imageConfig(data []byte, mime string) (image.Config, error) {
	switch mime {
	case "image/jpeg":
		return jpeg.DecodeConfig(bytes.NewReader(data))
	case "image/png":
		return png.DecodeConfig(bytes.NewReader(data))
	case "image/gif":
		return gif.DecodeConfig(bytes.NewReader(data))
	case "image/webp":
		return webp.DecodeConfig(bytes.NewReader(data))
	}
	return image.Config{}, fmt.Errorf("media: 非图片类型 %s", mime)
}

// decodeImage 完整解码图片（R5.2 的「必须用真实解码器打开」）。
func decodeImage(data []byte, mime string) (image.Image, error) {
	switch mime {
	case "image/jpeg":
		return jpeg.Decode(bytes.NewReader(data))
	case "image/png":
		return png.Decode(bytes.NewReader(data))
	case "image/gif":
		// gif.Decode 只解第一帧；GIF 无 EXIF，派生图也只取首帧。
		return gif.Decode(bytes.NewReader(data))
	case "image/webp":
		return webp.Decode(bytes.NewReader(data))
	}
	return nil, fmt.Errorf("media: 非图片类型 %s", mime)
}

// extOf 取文件名的扩展名（含点，小写）。
func extOf(name string) string {
	base := name
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.LastIndex(base, "."); i >= 0 {
		return strings.ToLower(base[i:])
	}
	return ""
}
