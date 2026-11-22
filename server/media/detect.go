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

	"gitee.com/juzee_admin/weave-asset/server/derive"
	"gitee.com/juzee_admin/weave-asset/server/errs"
	"gitee.com/juzee_admin/weave-asset/server/model"
)

// maxPixels 是解码前的像素数上限。
//
// 依据：golang.org/x/image v0.43.0 修掉的 CVE-2026-46601（webp 尺寸校验缺失 → 最高 1 GiB 分配）。
// 目标机只有 2 核 2G（可用约 1.6 GiB），必须自己设闸。
//
// ⚠️ 值来自 `derive.DefaultMaxPixels`（只此一处）：derive 自己也有一道同样的闸
// （补扫路径不经过这里），两处若各写一份，调一处就会让两条闸不一致。
const maxPixels = derive.DefaultMaxPixels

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
	// v0.4.0：视频 / 音频（R4）
	"video/mp4":  ".mp4",
	"video/webm": ".webm",
	"audio/mpeg": ".mp3",
	"audio/wav":  ".wav",
	"audio/ogg":  ".ogg",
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
	// 视频（v0.4.0）
	"video/mp4":  true,
	"video/webm": true,
	// 音频（v0.4.0）
	"audio/mpeg": true,
	"audio/wav":  true,
	"audio/ogg":  true,
}

// 魔数表（R5.1）。
var (
	magicJPEG = []byte{0xFF, 0xD8, 0xFF}
	magicPNG  = []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	magicPDF  = []byte{0x25, 0x50, 0x44, 0x46, 0x2D}
	magicOLE2 = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	magicZIP  = []byte{0x50, 0x4B, 0x03, 0x04}

	// v0.4.0：视频 / 音频
	magicRIFF = []byte("RIFF")             // WebP 与 WAV 共用
	magicEBML = []byte{0x1A, 0x45, 0xDF, 0xA3} // WebM 与 MKV 共用
	magicOggS = []byte("OggS")
	magicID3  = []byte("ID3")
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
	// v0.4.0
	".mp4":  "video/mp4",
	".webm": "video/webm",
	".mp3":  "audio/mpeg",
	".wav":  "audio/wav",
	".ogg":  "audio/ogg",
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
		case hasGuess && isVideoMime(guess) && !s.rules.MagicVideo:
			mime = guess
		case hasGuess && isAudioMime(guess) && !s.rules.MagicAudio:
			mime = guess
		case hasGuess && !isImageMime(guess) && !isVideoMime(guess) && !isAudioMime(guess) && !s.rules.MagicDocument:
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
		// ③.1 **先判尺寸，再解码**（顺序很重要）。
		//
		// ⚠️ DecodeConfig 只读文件头、不解码像素；而 decodeImage 会把整张图解进内存。
		//    顺序反过来（先解码再判像素）时，闸门形同虚设：一张「头部声明 20000×20000、
		//    内容只给个开头」的图会先分配 ~1.6 GiB 再被拒 —— 在 1.6 GiB 的目标机上
		//    这就是一次 OOM。这里的判据是「头部已经能算出像素数」。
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
		if s.rules.SecondDecode {
			if cfgErr != nil {
				return detected{}, errs.New(errs.CodeCorruptImage, map[string]any{"stage": "decode"})
			}
			if _, err := decodeImage(data, mime); err != nil {
				return detected{}, errs.New(errs.CodeCorruptImage, map[string]any{"stage": "decode"})
			}
		}
	}

	// ③.5 视频 / 音频：只验魔数，不二次解码（R5.4）。
	//
	// 正常路径这里**什么都不做** —— 下面的分支只在反向控制的变异里打开。
	// 打开后对任何视频/音频都强制「解码」⇒ 必然失败 ⇒ `video-not-decoded` 变红。
	if s.rules.SecondDecodeVideo && (isVideoMime(mime) || isAudioMime(mime)) {
		return detected{}, errs.New(errs.CodeCorruptImage, map[string]any{
			"stage": "decode", "reason": "R5.4 的反事实变异：强制解码视频/音频",
		})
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
//
// ⚠️ 规则本体在 `model.KindOf` —— 这里只是薄别名，别在本包再写一份 switch
// （store 里还原行时也要用同一条规则，两份会各自自洽地漂移）。
func kindOf(mime string) model.Kind { return model.KindOf(mime) }

func isImageMime(mime string) bool { return strings.HasPrefix(mime, "image/") }
func isVideoMime(mime string) bool { return strings.HasPrefix(mime, "video/") }
func isAudioMime(mime string) bool { return strings.HasPrefix(mime, "audio/") }

const (
	familyImage = iota
	familyDocument
)

// matchMagic 读文件头比对魔数（R5.1 / R5.3）。
//
// ⚠️ 两处前缀冲突，顺序有意义：
//  1. `RIFF` 被 WebP 与 WAV 共用 ⇒ **先看第 9–12 字节**（WEBP / WAVE），不能只看前 4 字节。
//  2. `1A 45 DF A3` 被 WebM 与 MKV 共用 ⇒ 在头 64 字节里找 `webm` 字样，找不到就不认。
func matchMagic(data []byte) string {
	switch {
	case bytes.HasPrefix(data, magicJPEG):
		return "image/jpeg"
	case bytes.HasPrefix(data, magicPNG):
		return "image/png"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && bytes.HasPrefix(data, magicRIFF):
		switch string(data[8:12]) {
		case "WEBP":
			return "image/webp"
		case "WAVE":
			return "audio/wav"
		}
		// RIFF 但不是 WEBP / WAVE ⇒ 不认（AVI 等不在白名单）。
		return ""
	case bytes.HasPrefix(data, magicPDF):
		return "application/pdf"
	case bytes.HasPrefix(data, magicOLE2):
		return "application/msword"
	case bytes.HasPrefix(data, magicZIP):
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case isMP4Box(data):
		return "video/mp4"
	case isWebM(data):
		return "video/webm"
	case isMP3Frame(data):
		return "audio/mpeg"
	case len(data) >= 5 && bytes.HasPrefix(data, magicOggS) && data[4] == 0:
		return "audio/ogg"
	}
	return ""
}

// isMP4Box：第 5–8 字节是 `ftyp`（R5.1）。
//
// ⚠️ 只认 ftyp ⇒ `.m4a`（audio/mp4）与 `.mov` 也会落到这里被判 video/mp4 ——
// 它们本来就不在白名单（R4 的不收录表），所以不会造成错误的 kind。
func isMP4Box(data []byte) bool {
	return len(data) >= 8 && string(data[4:8]) == "ftyp"
}

// isWebM：EBML 头 ＋ 头 64 字节内出现 `webm`（R5.1）。
//
// ⚠️ 这道「找 webm 字样」是为了把 MKV（同 EBML 头、DocType=matroska）挡在外面。
func isWebM(data []byte) bool {
	if !bytes.HasPrefix(data, magicEBML) {
		return false
	}
	head := data
	if len(head) > 64 {
		head = head[:64]
	}
	return bytes.Contains(head, []byte("webm"))
}

// isMP3Frame：`ID3` 头，或 MPEG 帧同步（首字节 FF、第二字节高位三位全 1 ⇒ FF Ex / FF Fx）。
func isMP3Frame(data []byte) bool {
	if bytes.HasPrefix(data, magicID3) {
		return true
	}
	return len(data) >= 2 && data[0] == 0xFF && data[1]&0xE0 == 0xE0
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
