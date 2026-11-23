package media

import (
	"crypto/rand"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
)

// 落盘名与展示名（R1 / R2 / R9）。
//
// R1：落盘名 = ULID ＋ 扩展名；目录 = UTC 的 YYYY/MM；**绝不用用户给的文件名参与路径拼接**。
// R2：展示名不参与寻址。
// R9：展示名清洗（只影响展示）。

// newULID 生成一个 ULID（26 位 Crockford Base32）。
func newULID(now time.Time) (ulid.ULID, error) {
	// ulid.New(ms, entropy io.Reader) 从熵源读 10 字节随机数。
	// ulid.Timestamp 取 Unix 毫秒；ULID 前 48 位是时间戳 ⇒ 字典序即时间序。
	return ulid.New(ulid.Timestamp(now), rand.Reader)
}

// storageDir 计算落盘目录（UTC 的 YYYY/MM）。
func storageDir(now time.Time) string {
	u := now.UTC()
	return u.Format("2006") + "/" + u.Format("01")
}

// storageName 计算落盘名（ULID ＋ 扩展名）。
func storageName(now time.Time, ext string) (string, error) {
	id, err := newULID(now)
	if err != nil {
		return "", err
	}
	return id.String() + ext, nil
}

// sanitizeFilename 清洗展示名（R9）。
//
// 顺序固定：
//  1. `\` 统一替换为 `/`；
//  2. 取最后一段（basename）；
//  3. 去掉控制字符与零宽字符；
//  4. 去掉首尾空白与首尾的点；
//  5. 空 ⇒ 用 fallback（ULID）兜底；
//  6. 截断到 255 个 rune。
func sanitizeFilename(name, fallback string) string {
	s := strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !hasForbiddenRune(rune(r)) {
			b.WriteRune(r)
		}
	}
	s = strings.TrimSpace(b.String())
	s = strings.Trim(s, ".")
	s = strings.TrimSpace(s)
	if s == "" {
		s = fallback
	}
	r := []rune(s)
	if len(r) > 255 {
		s = string(r[:255])
	}
	return s
}

// hasForbiddenRune 判断字符是否属于「展示名 / 文件夹段」都不许出现的集合。
//
// ⚠️ R9（展示名清洗）与 R13（文件夹段校验）共用这一份规则：
//    两边各写一份时，补一个零宽字符漏改一边，就会出现「展示名清了、文件夹路径没清」。
func hasForbiddenRune(r rune) bool {
	// C0 控制字符与 DEL。
	if r < 0x20 || r == 0x7f {
		return true
	}
	switch r {
	case '\u200b', '\u200c', '\u200d', '\ufeff':
		return true
	}
	return false
}
