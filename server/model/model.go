// Package model 定义资产库契约的数据形状。
//
// 这些类型同时是 HTTP 层的响应结构（json tag 即契约），
// 内部寻址字段（StoragePath）不返回给客户端 —— 契约要求 URL 一律相对路径。
package model

import "time"

// Kind 是资产的大类，由 mime 推导（R3），不是独立的事实来源。
type Kind string

const (
	KindImage    Kind = "image"
	KindDocument Kind = "document"
	KindOther    Kind = "other"
)

// State 是资产当前的可用状态。StateReady 不代表派生图已就绪。
type State string

const (
	StatePending State = "pending"
	StateReady   State = "ready"
	StateFailed  State = "failed"
)

// ErrorInfo 是稳定的错误码 ＋ 中文兜底文案。
type ErrorInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Derivative 是派生图（缩档图）的一条记录。
type Derivative struct {
	Width    int    `json:"width"`
	URL      string `json:"url"`
	Mime     string `json:"mime,omitempty"`
	ByteSize int64  `json:"byte_size,omitempty"`
}

// Asset 是一条已入库的资产记录。
type Asset struct {
	ID              string       `json:"id"`
	URL             string       `json:"url"`
	Filename        string       `json:"filename"`
	Mime            string       `json:"mime"`
	Kind            Kind         `json:"kind"`
	ByteSize        int64        `json:"byte_size"`
	Width           *int         `json:"width,omitempty"`
	Height          *int         `json:"height,omitempty"`
	SHA256          string       `json:"sha256,omitempty"`
	Alt             *string      `json:"alt,omitempty"`
	State           State        `json:"state"`
	Derivatives     []Derivative `json:"derivatives,omitempty"`
	DerivativeError *ErrorInfo   `json:"derivative_error,omitempty"`
	CreatedAt       time.Time    `json:"created_at"`

	// StoragePath 是内部寻址，形如 "2026/11/01J8ZQ....jpg"，不返回给客户端。
	StoragePath string `json:"-"`
}

// UploadInput 是一次上传请求的输入。
type UploadInput struct {
	// Filename 是客户端提交的文件名，只作展示（R2），会被清洗（R9）。
	Filename string
	// Alt 是替代文本。
	Alt string
	// ContentType 是客户端声明，**不可信**（R5）。
	ContentType string
	// Data 是文件字节。
	Data []byte
	// MaxBytes 是体积上限，<=0 时用服务默认（R6）。
	MaxBytes int64
	// Derivatives 是派生图生成时机："sync" / "async"，空串用服务默认。
	Derivatives string
}

// ListFilter 是列表查询条件。
type ListFilter struct {
	// Kind 非空时按类型过滤（image / document / other）。
	Kind string
	// Query 是关键词，扫 filename ＋ alt 两列，大小写不敏感（R11）。
	Query string
	// Prefix 是目录前缀过滤，形如 "2026/11"。
	Prefix string
	// State 非空时按状态过滤（pending / ready / failed）。
	// 异步派生图的崩溃恢复用它捞出「卡在 pending」的资产。
	State string
	// Limit 是每页条数，<=0 时按 50。
	Limit int
	// Cursor 是上一页返回的游标。
	Cursor string
}

// AssetList 是列表响应。
type AssetList struct {
	Items      []Asset `json:"items"`
	Total      int     `json:"total"`
	NextCursor string  `json:"next_cursor,omitempty"`
}
