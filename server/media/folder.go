package media

import (
	"strings"
	"unicode/utf8"

	"gitee.com/juzee_admin/weave-asset/server/errs"
)

// 契约常量（R13）—— 不是部署配置，改它们等于改契约（属 major）。
const (
	// MaxFolderDepth 是文件夹路径的最大段数（R13 步骤 6）。
	MaxFolderDepth = 8
	// MaxFolderSegmentLen 是每一段的最大长度（**rune** 数，不是字节数）。
	MaxFolderSegmentLen = 64
)

// detail.reason 的取值（R13 / R14 / R15）。
const (
	ReasonFolderInvalidPath     = "invalid_folder_path"
	ReasonFolderTooDeep         = "folder_too_deep"
	ReasonFolderSegmentTooLong  = "folder_segment_too_long"
	ReasonFolderNotFound        = "folder_not_found"
	ReasonCursorOffsetConflict  = "cursor_offset_conflict"
	ReasonSortCursorConflict    = "sort_cursor_conflict"
)

// NormalizeFolder 按 R13 的**固定顺序**规范化素材文件夹逻辑路径。
//
// 步骤（一条链上做完，不许各实现自己发明顺序）：
//
//  1. `\` 统一替换为 `/`；
//  2. 去掉首尾 `/`；
//  3. 按 `/` 切片后丢弃空段（`a//b` ⇒ `a/b`）；
//  4. 每段去掉首尾空白，再去掉首尾的点；
//  5. 校验：段不得含控制字符或零宽字符（`U+200B`–`U+200D`、`U+FEFF`）；
//  6. 段数 ≤ 8、每段 ≤ 64 rune。
//
// 空串 = **根**（不属于任何文件夹）。⚠️ 大小写**不**归一：`Photos` 与 `photos`
// 是两个不同的文件夹。
//
// ⚠️ 步骤 4 之后变成空串的段（`.` / `..` / 纯空白）按步骤 3 的口径**继续丢弃**，
// 而不是报错 —— 契约向量 `folder-path-normalized` 明确要求 `"\a//b/./c"` ⇒ `a/b/c`
// （即 `.` 这一段是被去掉的，不是被拒的）。`..` 同理：它的点被删掉后也是空段。
// 这不是安全漏洞：文件夹**不进存储路径**（R13），`..` 拼不进任何文件路径。
//
// 不合法时返回 `invalid_request`，`detail.reason` 区分：
// `invalid_folder_path` / `folder_too_deep` / `folder_segment_too_long`。
func NormalizeFolder(raw string) (string, error) {
	// ① 反斜杠统一；② 去掉首尾斜杠。
	s := strings.Trim(strings.ReplaceAll(raw, `\`, "/"), "/")

	// ③ 丢弃空段；④ 每段去首尾空白与首尾的点。
	segs := make([]string, 0, MaxFolderDepth)
	for _, seg := range strings.Split(s, "/") {
		if seg == "" {
			continue
		}
		seg = strings.TrimSpace(seg)
		seg = strings.Trim(seg, ".")
		if seg == "" {
			// `.` / `..` / 纯空白：点与空白都被去掉后为空 ⇒ 丢掉这一段。
			continue
		}
		// ⑤ 字符校验（段本身不合法，与「超段数 / 超段长」是不同的原因码）。
		if hasForbiddenFolderRune(seg) {
			return "", folderError(ReasonFolderInvalidPath)
		}
		segs = append(segs, seg)
	}

	// ⑥ 段数 ≤ 8 在前、每段 ≤ 64 rune 在后（与 R13 步骤 6 的书写顺序一致）。
	if len(segs) > MaxFolderDepth {
		return "", folderError(ReasonFolderTooDeep)
	}
	for _, seg := range segs {
		if utf8.RuneCountInString(seg) > MaxFolderSegmentLen {
			return "", folderError(ReasonFolderSegmentTooLong)
		}
	}
	return strings.Join(segs, "/"), nil
}

// hasForbiddenFolderRune 判断一段里是否含控制字符或零宽字符（R13 步骤 5）。
func hasForbiddenFolderRune(seg string) bool {
	for _, r := range seg {
		// C0 控制字符与 DEL。
		if r < 0x20 || r == 0x7f {
			return true
		}
		switch r {
		case '\u200b', '\u200c', '\u200d', '\ufeff':
			return true
		}
	}
	return false
}

// folderError 造一个带 detail.reason 的 invalid_request。
func folderError(reason string) *errs.Error {
	return errs.New(errs.CodeInvalidRequest, map[string]any{"reason": reason})
}
