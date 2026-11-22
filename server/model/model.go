// Package model 定义资产库契约的数据形状。
//
// 这些类型同时是 HTTP 层的响应结构（json tag 即契约），
// 内部寻址字段（StoragePath）不返回给客户端 —— 契约要求 URL 一律相对路径。
package model

import (
	"strings"
	"time"
)

// Kind 是资产的大类，由 mime 推导（R3），不是独立的事实来源。
type Kind string

const (
	KindImage Kind = "image"
	// KindVideo / KindAudio 是 v0.4.0 新增的两档（R3）。
	// ⚠️ 它们只验魔数、不二次解码（R5.4），也不剥元数据、不出派生图（R7 / D4）。
	KindVideo    Kind = "video"
	KindAudio    Kind = "audio"
	KindDocument Kind = "document"
	KindOther    Kind = "other"
)

// AllKinds 是 kind 白名单的**唯一来源**。
//
// ⚠️ 以前这份名单有三处：model 的常量、httpapi.parseKinds 里的 valid map、
// store.kindMimeConds 的 switch。加第六种类型时漏改任何一处都不会让测试变红
// （一处静默忽略、一处静默回退）。现在前两处都从这里派生，
// store 那处由 `TestKindMimeCondsCoversAllKinds` 盯着。
var AllKinds = []Kind{
	KindImage, KindVideo, KindAudio, KindDocument, KindOther,
}

// ParseKind 把查询参数里的字符串收敛成 Kind；不在白名单 ⇒ false。
//
// ⚠️ 调用方**不要**静默忽略不认识的取值：那会把「拼错一个字母」变成「返回全部」。
func ParseKind(raw string) (Kind, bool) {
	for _, kind := range AllKinds {
		if string(kind) == raw {
			return kind, true
		}
	}
	return "", false
}

// KindOf 按 mime 推导 kind（R3）。
//
// ⚠️ **推导规则只有这一处**。media（上传时的类型判定）与 store（读库时的行还原）
// 都调它 —— 两边各写一份 switch 的话，扩类型时漏改一边就会出现
// 「刚上传是 video、列表里变 document」，而且没有任何测试会红（两份都自洽）。
// 判定顺序与 spec 一致：image → video → audio → document，空 mime 才是 other。
func KindOf(mime string) Kind {
	switch {
	case mime == "":
		return KindOther
	case strings.HasPrefix(mime, "image/"):
		return KindImage
	case strings.HasPrefix(mime, "video/"):
		return KindVideo
	case strings.HasPrefix(mime, "audio/"):
		return KindAudio
	default:
		return KindDocument
	}
}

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
	// Folder 是素材文件夹的**逻辑路径**（R13），空串 = 根。
	// ⚠️ 不参与寻址：改它不改 URL（R2 / R12），落盘位置仍只由 StoragePath 决定。
	Folder          string       `json:"folder"`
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
	// Folder 是目标素材文件夹的逻辑路径（R13），缺省 = 根。
	// ⚠️ 不存在时**隐式创建**（`mkdir -p`，R14）—— 与 Patch 的移动语义刻意不同。
	Folder string
	// MaxBytes 是体积上限，<=0 时用服务默认（R6）。
	MaxBytes int64
	// ScopePrefix 是令牌授权的**存储目录前缀**（形如 "2026/11"，空串 = 不受限）。
	//
	// ⚠️ 落盘位置由服务生成（R1 的 YYYY/MM）⇒ 调用方只能把授权范围作为**数据**传进来，
	// 由领域层在写盘之前判定。httpapi **不要**自己算 YYYY/MM 再比对 —— 那会让 R1 有第二份实现。
	// ⚠️ 这是存储目录（storage_path），与本结构里的 Folder（素材文件夹，R13 的逻辑路径）无关。
	ScopePrefix string
	// Derivatives 是派生图生成时机："sync" / "async"，空串用服务默认。
	Derivatives string
}

// 排序字段白名单（R15 / v0.6.0）。store 只接受这三个值。
const (
	SortCreatedAt = "created_at"
	SortFilename  = "filename"
	SortByteSize  = "byte_size"
)

// 排序方向白名单（R15 / v0.6.0）。
const (
	OrderAsc  = "asc"
	OrderDesc = "desc"
)

// ListFilter 是列表查询条件。
type ListFilter struct {
	// Kinds 非空时按类型过滤，**多值是「或」的关系**（如 `video,audio` = 媒体）。
	//
	// 取值：image / video / audio / document / other。
	// ⚠️ 多值不能退化成单值：编辑器的「插入视频/音频」是**一个**入口，
	// 但它要同时看到 video 与 audio（见 openapi 的 kind 参数说明）。
	Kinds []string
	// Query 是关键词，扫 filename ＋ alt 两列，大小写不敏感（R11）。
	Query string
	// Prefix 是目录前缀过滤，形如 "2026/11"。
	Prefix string
	// PrefixAtSegment 为 true 时 Prefix 必须按**路径段**匹配（`2026/1` 不命中 `2026/11/…`）。
	//
	// ⚠️ 只有「令牌授权的根目录」会用它：那一档的 SQL 裸前缀（LIKE 'scope%'）比
	//    pathscope.Within 的路径段判定更宽，会把越界行计进 total、写进 next_cursor。
	//    普通调用方的 prefix 过滤保持既有 LIKE 语义 —— 不改公开契约。
	PrefixAtSegment bool
	// State 非空时按状态过滤（pending / ready / failed）。
	// 异步派生图的崩溃恢复用它捞出「卡在 pending」的资产。
	State string
	// Folder 是素材文件夹的**精确**过滤（R13 / R14），三档语义别混：
	//
	//   - nil        ⇒ 不筛文件夹（全局，搜索用这个）；
	//   - 指向 ""    ⇒ 只要**根**下的资产；
	//   - 指向 "a/b" ⇒ 只要该文件夹**直属**的资产（不含子文件夹）。
	//
	// ⚠️ 用指针而不是空串，就是为了区分「没传」与「传了空串」——
	// 两者在契约里意思完全不同（不筛 vs 只要根）。
	Folder *string
	// Limit 是每页条数，<=0 时按 50。
	Limit int
	// Cursor 是上一页返回的游标。
	Cursor string
	// Offset 是偏移分页（R15）。
	//
	// ⚠️ 0 是合法值 ⇒ 必须用 OffsetSet 区分「没传」与「传了 0」。
	Offset int
	// OffsetSet 表示请求里**显式**给了 offset。
	OffsetSet bool
	// Sort / Order 是排序（v0.6.0 / R15），取值必须在白名单内。
	//
	// 空串 = 缺省（created_at / desc）⇒ 与 0.5.0 的行为完全一致。
	// ⚠️ 白名单校验在领域层（那里才有 R15 的反事实开关），store 只接收
	// 收敛过的枚举值 —— 不允许把请求里的字符串直接拼进 SQL。
	Sort  string
	Order string
}

// AssetList 是列表响应。
type AssetList struct {
	Items      []Asset `json:"items"`
	Total      int     `json:"total"`
	NextCursor string  `json:"next_cursor,omitempty"`
}

// Folder 是素材文件夹的一行（R16）。
//
// ⚠️ 它是**逻辑路径**，不进存储路径（R13）—— 对象存储里根本没有目录，
// key 是扁平字符串，`/` 只是字符。
type Folder struct {
	// Path 是完整逻辑路径（无首尾斜杠、无空段 —— R13）。
	Path string `json:"path"`
	// Name 是最后一段，便于界面直接渲染。
	Name string `json:"name"`
	// AssetCount 是**子树内**资产数（R16）：给了 kind ⇒ 只数匹配 kind 的；
	// 未给 ⇒ 子树总数。⚠️ 不是直属数 —— 算直属会让「图片全在子文件夹里」的
	// 父目录显示 0 并被误藏。
	AssetCount int `json:"asset_count"`
	// FolderCount 是直接子文件夹数（界面据此判断「能不能删」，R14）。
	FolderCount int `json:"folder_count"`
}

// FolderList 是文件夹列表响应。
//
// v1 不分页（R16）：超出 limit 按 path 升序截断，并用 Truncated **显式**告知（不静默）。
type FolderList struct {
	Items     []Folder `json:"items"`
	Truncated bool     `json:"truncated"`
}
