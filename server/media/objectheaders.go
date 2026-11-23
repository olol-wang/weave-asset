package media

import (
	"path"

	"gitee.com/juzee_admin/weave-asset/server/model"
)

// ContentTypeFor 按文件名 / 相对路径的扩展名给出 `Content-Type`。
//
// ⚠️ 这张表只有一处（`MimeByExt`）。对象存储驱动要在**写入对象时**把 Content-Type 固化，
// 用的必须是同一张表 —— 曾经 HTTP 层另抄一份，视频 / 音频就漏成了 octet-stream。
func ContentTypeFor(name string) string {
	ct, known := MimeByExt(path.Ext(name))
	if !known {
		return "application/octet-stream"
	}
	return ct
}

// WantsAttachment 判断是否要强制下载（文档类）。
//
// ⚠️ 与 HTTP 层同一条口径：拓扑 B（宿主把 /media/ 代理到自己域名）下，用户上传的
// PDF / Office 在**同源**里内联渲染就是 XSS 面。图片 / 视频 / 音频保持内联。
func WantsAttachment(name string) bool {
	ct, known := MimeByExt(path.Ext(name))
	return known && model.KindOf(ct) == model.KindDocument
}
