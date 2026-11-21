// Package errs 定义契约里的稳定错误码。
//
// 错误码一旦发布就不得改语义（跨语言一致性的基础），
// 也不得由实现自造 —— 没有对应码的场景应先改 spec。
package errs

import (
	"errors"
	"fmt"
)

// Code 是稳定错误码。
type Code string

const (
	CodeInvalidRequest   Code = "invalid_request"
	CodeUnauthenticated  Code = "unauthenticated"
	CodeForbidden        Code = "forbidden"
	CodeNotFound         Code = "not_found"
	CodeNameTaken        Code = "name_taken"
	// CodeFolderNotEmpty：想删的文件夹里还有资产或子文件夹（R14，**不做级联删除**）。
	CodeFolderNotEmpty Code = "folder_not_empty"
	CodeUnsupportedType  Code = "unsupported_type"
	CodeSVGNotAllowed    Code = "svg_not_allowed"
	CodeTooLarge         Code = "too_large"
	CodeCorruptImage     Code = "corrupt_image"
	CodeStorageError     Code = "storage_error"
	CodeDerivativeFailed Code = "derivative_failed"
)

// messages 是每个错误码的内置中文文案（errors.md §1：message 只是兜底，前端按 code 判断）。
var messages = map[Code]string{
	CodeInvalidRequest:   "请求参数不合法",
	CodeUnauthenticated:  "令牌缺失、过期或签名不正确",
	CodeForbidden:        "权限不足",
	CodeNotFound:         "资产不存在",
	CodeNameTaken:        "同名冲突",
	CodeFolderNotEmpty:   "文件夹非空，不能删除",
	CodeUnsupportedType:  "不支持的文件类型",
	CodeSVGNotAllowed:    "SVG 不允许上传",
	CodeTooLarge:         "文件超过体积上限",
	CodeCorruptImage:     "文件内容不是有效图片",
	CodeStorageError:     "存储操作失败",
	CodeDerivativeFailed: "派生图生成失败",
}

// Error 是带稳定错误码的服务端错误。
type Error struct {
	Code    Code
	Message string
	Detail  map[string]any
}

// Error 实现 error。
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// New 造一个错误；message 缺省用该错误码的内置中文文案。
func New(code Code, detail map[string]any) *Error {
	msg, ok := messages[code]
	if !ok {
		msg = string(code)
	}
	return &Error{Code: code, Message: msg, Detail: detail}
}

// WithDetail 追加一条结构化上下文（不覆盖已有的同名键）。
func (e *Error) WithDetail(key string, value any) *Error {
	if e.Detail == nil {
		e.Detail = map[string]any{}
	}
	e.Detail[key] = value
	return e
}

// As 判断 err 是否是本包的错误。
func As(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

// HTTPStatus 返回错误码对应的 HTTP 状态码。
//
// errors.md §3.3：HTTP 状态码只是粗分类，前端一律读 code。
func HTTPStatus(code Code) int {
	switch code {
	case CodeInvalidRequest:
		return 400
	case CodeUnauthenticated:
		return 401
	case CodeForbidden:
		return 403
	case CodeNotFound:
		return 404
	case CodeNameTaken:
		return 409
	case CodeFolderNotEmpty:
		return 409
	case CodeTooLarge:
		return 413
	case CodeUnsupportedType, CodeSVGNotAllowed:
		return 415
	case CodeCorruptImage:
		return 422
	default:
		return 500
	}
}
