// Package httpapi 是资产库（素材库）的 HTTP 层：把领域服务暴露成 REST API，并托管媒体字节。
//
// 契约要点（真相源见 spec/openapi.yaml、spec/errors.md、spec/auth.md）：
//   - API 前缀 /api/v1；媒体公开前缀默认 /media/。
//   - 所有非 2xx 响应都是 {"code","message","detail"} 形状，code 取自 errs 的稳定错误码（不自造）。
//   - URL 一律相对路径（/media/YYYY/MM/<ULID>.<ext>），资产记录里不存域名。
//   - 删除前查引用由宿主负责：本层不提供 /references，也不接受 force。
//   - 除「按 URL 取媒体字节」外，所有端点都要 Bearer 令牌；写操作还要 asset:write。
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"gitee.com/juzee_admin/weave-asset/server/auth"
	"gitee.com/juzee_admin/weave-asset/server/errs"
	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/model"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

const (
	apiPrefix = "/api/v1"

	// defaultPublicPrefix 是媒体公开路径前缀的默认值。
	defaultPublicPrefix = "/media/"

	// defaultMediaCacheControl 是媒体响应的默认缓存策略。
	//
	// ⚠️ 可以长期缓存：落盘名是 ULID（R1）⇒ 内容不可变，换内容必然换文件名。
	//    若部署方在 CDN / 网关给 /media/ 加了鉴权，必须换掉它（见
	//    Options.MediaCacheControl / WEAVE_ASSET_MEDIA_CACHE_CONTROL）。
	defaultMediaCacheControl = "public, max-age=31536000, immutable"

	// defaultLimit / maxLimit 是列表接口的分页边界。
	defaultLimit = 50
	maxLimit     = 200

	// 文件夹列表的分页边界（R16：v1 不分页，limit 只用于截断）。
	defaultFolderLimit = 200
	maxFolderLimit     = 500

	// maxBodyBytes 是请求体硬上限（真正的大小限制由领域层按 MaxBytes 判定并返回 too_large）。
	maxBodyBytes  = 64 << 20
	maxPatchBytes = 64 << 10

	// maxConcurrentUploads 是**同时**处理的上传数上限（内存闸）。
	//
	// ⚠️ 每个上传会把整份文件读进内存（≤ maxBodyBytes = 64 MiB）再走魔数 / 解码 / 写盘；
	//    目标机 2C2G、容器上限 512m ⇒ 不设闸时约 8 个并发上传就能把进程打到 OOM
	//    （`restart: unless-stopped` 会反复重启）。4 个槽位 ≈ 最多 256 MiB 请求体，
	//    给派生图与 Go runtime 留出余量。
	// ⚠️ 这是**服务内部**的闸，与部署层 nginx 的 `limit_conn` / `limit_req` 互补：
	//    前者防内存，后者防连接数与请求速率（见 deploy/nginx-weave-asset.conf 的注释）。
	maxConcurrentUploads = 4

	// uploadURLTTL 是直传地址（可覆盖上传）的有效期。
	uploadURLTTL = 15 * time.Minute

	// ⚠️ scope 的字面量只有 auth 包一处（auth.ScopeRead / auth.ScopeWrite）。
	//    这里曾经各自抄了一份，改了 auth 那份不会有任何测试变红。
)

// AccessLog 是一次请求的访问日志条目。
//
// ⚠️ 字段全部脱敏：不含令牌、不含查询串、不含文件绝对路径。`Path` 是 URL path
// （查询串可能有宿主塞进来的敏感参数，一律不记）。
//
// ⚠️ 与 `audit()` 的分工：AccessLog 记**每个**请求（含 401/404 与公开媒体读），
// audit 记**写操作**的业务结果。两者用同一个 `RequestID` 串联 —— 出事时能回答
// 「谁在什么时候请求了什么、结果如何」，这是审计报告 F-10 的缺口。
type AccessLog struct {
	RequestID string
	Method    string
	Path      string
	Status    int
	Duration  time.Duration
	// RemoteIP 是调用方地址：默认取连接远端；信任反向代理时取 X-Real-IP。
	RemoteIP string
	// Panicked 表示这个请求的 handler 抛了未捕获的 panic（随后由 http.Server 断开连接）。
	//
	// ⚠️ 这类请求**必须**也留一行日志：否则「服务端 500 / 连接被重置」在访问日志里
	//    完全消失，排障时只能看到「客户端说打不通」。
	Panicked bool
}

// Options 是 HTTP 层配置。
type Options struct {
	// PublicPrefix 媒体公开路径前缀，默认 "/media/"。
	PublicPrefix string
	// BaseURL 可选；非空时资产响应里附带 base_url 字段（绝对地址前缀）。
	BaseURL string
	// CORSOrigins 是允许跨域的前端来源（auth.md §4 拓扑 A：浏览器直连服务）。
	// 空 ⇒ 不发任何 CORS 头（宿主代理拓扑下同源，不需要）。
	CORSOrigins []string
	// RequestLog 可选：每个请求写一行访问日志（字段见 AccessLog，已脱敏）。
	RequestLog func(AccessLog)
	// TrustProxyHeaders 为 true 时用 `X-Real-IP` 作为调用方地址。
	//
	// ⚠️ 只在**确实**部署在同源反向代理（nginx 的 proxy_set_header X-Real-IP）之后
	// 才打开：该头是客户端可伪造的，直连拓扑下打开会让审计日志记到假 IP。
	// deploy/nginx-weave-asset.conf 会设置这个头；对应环境变量 WEAVE_ASSET_TRUST_PROXY。
	TrustProxyHeaders bool
	// MediaCacheControl 是媒体响应的 Cache-Control 值；空 ⇒ defaultMediaCacheControl。
	//
	// ⚠️ 媒体按 URL 公开是**刻意的取舍**（auth.md §5）。若部署方在 CDN / 网关给
	//    /media/ 加了鉴权，必须把它改成 `private, no-store`（或在网关覆写），
	//    否则中间共享缓存可能把未鉴权的内容长期缓存下去。
	MediaCacheControl string
}

// handler 是本包的路由与编解码实现。
type handler struct {
	svc      *media.Service
	drv      storage.Driver
	verifier *auth.Verifier

	publicPrefix string
	baseURL      string
	corsOrigins  []string
	requestLog   func(AccessLog)
	// trustProxyHeaders 决定 RemoteIP 是否取 X-Real-IP（见 Options.TrustProxyHeaders）。
	trustProxyHeaders bool
	// mediaCacheControl 是媒体响应的 Cache-Control（Options.MediaCacheControl 或默认值）。
	mediaCacheControl string
	// uploadSlots 是上传的并发闸（容量 = maxConcurrentUploads）。
	//
	// ⚠️ 取到槽位**之后**才读 body：排队中的请求不占内存，这是背压而不是丢请求。
	uploadSlots chan struct{}
}

// New 构造 HTTP handler。
func New(svc *media.Service, drv storage.Driver, verifier *auth.Verifier, opts Options) http.Handler {
	h := &handler{
		svc:        svc,
		drv:        drv,
		verifier:   verifier,
		baseURL:    opts.BaseURL,
		corsOrigins: opts.CORSOrigins,
		requestLog: opts.RequestLog,
		trustProxyHeaders: opts.TrustProxyHeaders,
		uploadSlots: make(chan struct{}, maxConcurrentUploads),
	}
	h.publicPrefix = normalizePrefix(opts.PublicPrefix)
	h.mediaCacheControl = opts.MediaCacheControl
	if h.mediaCacheControl == "" {
		h.mediaCacheControl = defaultMediaCacheControl
	}

	mux := http.NewServeMux()
	// 资产 API
	mux.HandleFunc("GET "+apiPrefix+"/assets", h.listAssets)
	mux.HandleFunc("POST "+apiPrefix+"/assets", h.uploadAsset)
	mux.HandleFunc("GET "+apiPrefix+"/assets/{id}", h.getAsset)
	mux.HandleFunc("PATCH "+apiPrefix+"/assets/{id}", h.patchAsset)
	mux.HandleFunc("DELETE "+apiPrefix+"/assets/{id}", h.deleteAsset)
	mux.HandleFunc("POST "+apiPrefix+"/assets/{id}/upload-url", h.uploadURL)
	// 素材文件夹（R13–R16）：逻辑路径，与媒体字节无关。
	mux.HandleFunc("GET "+apiPrefix+"/folders", h.listFolders)
	mux.HandleFunc("POST "+apiPrefix+"/folders", h.createFolder)
	mux.HandleFunc("DELETE "+apiPrefix+"/folders", h.deleteFolder)
	// 方法兜底：避免 ServeMux 直接吐 405（那不是契约形状的响应体）。
	mux.HandleFunc(apiPrefix+"/assets", h.methodNotAllowed)
	mux.HandleFunc(apiPrefix+"/assets/{id}", h.methodNotAllowed)
	mux.HandleFunc(apiPrefix+"/assets/{id}/upload-url", h.methodNotAllowed)
	mux.HandleFunc(apiPrefix+"/folders", h.methodNotAllowed)

	// 媒体公开托管（按 URL 取字节，不需要令牌）。
	mediaPattern := h.publicPrefix + "{path...}"
	mux.HandleFunc("GET "+mediaPattern, h.serveMedia)
	if h.publicPrefix == "/" {
		// 前缀就是根：它同时是兜底路由，不能再注册 "/"。
		mux.HandleFunc(mediaPattern, h.notFound)
	} else {
		mux.HandleFunc(mediaPattern, h.methodNotAllowed)
		mux.HandleFunc("/", h.notFound)
	}

	return h.cors(h.wrap(mux))
}

// cors 处理跨域：放行配置的来源，并应答预检请求。
//
// auth.md §4 拓扑 A（浏览器直连服务）要求服务能放行宿主自己的前端域名；
// 拓扑 B（宿主代理）同源，不需要 —— 此时 CORSOrigins 为空，不发任何 CORS 头。
func (h *handler) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(h.corsOrigins) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		origin := r.Header.Get("Origin")
		if origin != "" && h.originAllowed(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			if origin != "" && h.originAllowed(origin) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// originAllowed 判断来源是否在放行名单里（支持 `*` 通配）。
func (h *handler) originAllowed(origin string) bool {
	for _, allowed := range h.corsOrigins {
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return true
		}
	}
	return false
}

// wrap 是最外层：先做路径安全检查，再交给 mux，并记录访问日志。
//
// 每个请求生成一个短 request id：写进 context（供 audit 复用）与访问日志。
// 这样「一行 access」与「一行 asset audit」能对上同一个请求 —— 审计报告 F-10 的缺口。
//
// ⚠️ 日志用 **defer** 写：`http.Server` 会 recover handler 里的 panic 并断开连接，
// 但 `next.ServeHTTP` 之后那行就执行不到了 ⇒ panic 的请求在访问日志里完全消失。
func (h *handler) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		rid := newRequestID()
		r = r.WithContext(withRequestID(r.Context(), rid))
		start := time.Now()
		defer func() {
			if p := recover(); p != nil {
				rec.panicked = true
				// 还没写响应头 ⇒ 客户端最终会看到连接被断开；日志按 500 记。
				if rec.status == 0 {
					rec.status = http.StatusInternalServerError
				}
				h.logAccess(rid, r, rec, start)
				panic(p) // 抛回给 http.Server：保持它原有的「断开连接 + 打 stack」行为
			}
			h.logAccess(rid, r, rec, start)
		}()
		if hasDotDot(r.URL.Path) {
			// 含 ".." 的路径一律 404（不进 mux，避免被重定向到别处）。
			h.writeError(rec, errs.New(errs.CodeNotFound, nil))
		} else {
			// ⚠️ **不要**在这里做 path.Clean：ServeMux 对子树根会补尾斜杠重定向
			// （"/media" ⇒ "/media/"），先 Clean 掉尾斜杠就会和它对着干，
			// 形成重定向死循环。路径规范化交给 mux 自己做。
			next.ServeHTTP(rec, r)
		}
	})
}

// logAccess 写一行访问日志（字段全部脱敏；见 AccessLog）。
func (h *handler) logAccess(rid string, r *http.Request, rec *statusRecorder, start time.Time) {
	if h.requestLog == nil {
		return
	}
	h.requestLog(AccessLog{
		RequestID: rid,
		Method:    r.Method,
		Path:      r.URL.Path,
		Status:    rec.statusCode(),
		Duration:  time.Since(start),
		RemoteIP:  clientIP(r, h.trustProxyHeaders),
		Panicked:  rec.panicked,
	})
}

// requestIDKey 是 context 里 request id 的键（私有类型 ⇒ 不会与别的包撞）。
type requestIDKey struct{}

// newRequestID 生成 16 位十六进制 id。
//
// 不要求密码学强度（只用于日志串联）：crypto/rand 不可用时退回纳秒时间戳，
// 免得「生成日志 id」这种附带动作让整个请求失败。
func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// requestIDFrom 取当前请求的 id；不在 wrap 之内的调用返回空串。
func requestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// clientIP 取调用方地址。
//
// ⚠️ 默认**不信任任何转发头**：X-Real-IP / X-Forwarded-For 都是客户端可伪造的，
// 直连拓扑下信它等于让攻击者自己填审计日志里的 IP。只有确实处在反向代理之后
// （Options.TrustProxyHeaders）才读 X-Real-IP（deploy 的 nginx 片段会设置它）。
func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ---------------------------------------------------------------------------
// 端点：列表
// ---------------------------------------------------------------------------

func (h *handler) listAssets(w http.ResponseWriter, r *http.Request) {
	claims, err := h.authenticate(r, auth.ScopeRead)
	if err != nil {
		h.writeError(w, err)
		return
	}

	q := r.URL.Query()
	kinds, kindErr := parseKinds(q.Get("kind"))
	if kindErr != nil {
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "kind"}))
		return
	}
	filter := model.ListFilter{
		Kinds:  kinds,
		Query:  q.Get("q"),
		Prefix: q.Get("prefix"),
		Cursor: q.Get("cursor"),
		Limit:  defaultLimit,
	}
	if raw := q.Get("limit"); raw != "" {
		n, convErr := strconv.Atoi(raw)
		if convErr != nil || n < 1 || n > maxLimit {
			h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "limit", "min": 1, "max": maxLimit}))
			return
		}
		filter.Limit = n
	}
	// folder 有三档语义（openapi）：不传 = 不筛；`?folder=` = 只要根；`?folder=a/b` = 该文件夹直属。
	// ⚠️ 只能用 Query().Has 判断「传没传」—— Get 对两者都返回 ""，会把「不筛」错当「只要根」。
	// 规范化放在领域层（那里才有 R13 的反事实开关），这里原样透传。
	if q.Has("folder") {
		folder := q.Get("folder")
		filter.Folder = &folder
	}
	// offset（R15）：0 是合法值 ⇒ 用 OffsetSet 记住「显式给了」。
	// 与 cursor 的互斥判定在领域层（同样是契约开关的要求）。
	if q.Has("offset") {
		n, convErr := strconv.Atoi(strings.TrimSpace(q.Get("offset")))
		if convErr != nil || n < 0 {
			h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "offset", "min": 0}))
			return
		}
		filter.Offset, filter.OffsetSet = n, true
	}
	// 排序（R15 / v0.6.0）：白名单校验与 cursor 互斥判定都在领域层
	// （那里才有契约开关）⇒ 这里**原样透传**，不解析、不纠错。
	filter.Sort = q.Get("sort")
	filter.Order = q.Get("order")

	// 令牌里的 folder 是**存储目录**前缀限制；与请求里的 prefix 取交集。
	scope := auth.NewScope(claims)
	prefix, ok := scope.Combine(filter.Prefix)
	if !ok {
		// 请求的目录与授权目录无交集 ⇒ 空结果（不是错误）。
		h.writeJSON(w, http.StatusOK, assetListResponse{Items: []assetResponse{}, Total: 0})
		return
	}
	filter.Prefix = prefix

	// ⚠️ 只有「combined 就是授权根本身」这一档，SQL 的裸前缀（LIKE 'scope%'）才会
	//    比 scope.Allows 的路径段判定更宽（`2026/1` 命中 `2026/11/…`）⇒ 越界行会被
	//    计进 total、写进 next_cursor（auth.md §6.1 禁止「items 空、total 非 0」）。
	//    请求更细时（`2026/11/sub`）LIKE 天然落在授权子树内，不必改。
	if !scope.Unrestricted() && prefix == scope.Prefix() {
		filter.PrefixAtSegment = true
	}

	list, err := h.svc.List(r.Context(), filter)
	if err != nil {
		h.writeError(w, err)
		return
	}
	items := make([]assetResponse, 0, len(list.Items))
	for _, item := range list.Items {
		// 防御性过滤：不在授权目录内的资产不可见。
		if !scope.Allows(h.relPath(item)) {
			continue
		}
		items = append(items, h.assetResponse(item))
	}
	h.writeJSON(w, http.StatusOK, assetListResponse{Items: items, Total: list.Total, NextCursor: list.NextCursor})
}

// ---------------------------------------------------------------------------
// 端点：上传
// ---------------------------------------------------------------------------

// parseKinds 解析 kind 查询参数：**逗号分隔、可多值**（如 `video,audio`）。
//
// 空串 ⇒ nil（不限）。
// ⚠️ 任一分量不认识就报错，**不静默忽略**：静默会把「写错一个字母」变成
// 「返回全部」，客户端很难发现筛选没生效。
func parseKinds(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	out := make([]string, 0, 2)
	for _, part := range strings.Split(raw, ",") {
		kind := strings.TrimSpace(part)
		if kind == "" {
			continue
		}
		// ⚠️ 白名单只有 model.AllKinds 一处（这里不再抄一份 map）。
		if _, ok := model.ParseKind(kind); !ok {
			return nil, errors.New("httpapi: 未知的 kind " + kind)
		}
		out = append(out, kind)
	}
	return out, nil
}

// acquireUploadSlot 取一个上传槽位；请求被取消时返回 false（调用方直接返回）。
//
// ⚠️ 用**阻塞等待**而不是回一个限流错误：契约里没有「限流」错误码，回 500 会污染
//    5xx 指标、回 503 又没有稳定 code。阻塞期间不读 body，排队本身不涨内存 ——
//    这是背压；连接数与速率的上限交给部署层（nginx `limit_conn` / `limit_req`）。
func (h *handler) acquireUploadSlot(r *http.Request) bool {
	select {
	case h.uploadSlots <- struct{}{}:
		return true
	case <-r.Context().Done():
		return false
	}
}

func (h *handler) uploadAsset(w http.ResponseWriter, r *http.Request) {
	claims, err := h.authenticate(r, auth.ScopeWrite)
	if err != nil {
		h.writeError(w, err)
		return
	}
	// 鉴权先做（未授权请求不占槽位），再取上传槽位，**然后**才读 body。
	// 排队期间不读 body ⇒ 内存不随排队长度上涨（背压，不是丢弃）。
	if !h.acquireUploadSlot(r) {
		// 请求已被取消（客户端走了）：没有可写的响应对象，直接返回。
		return
	}
	defer func() { <-h.uploadSlots }()

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		if isTooLarge(err) {
			h.writeError(w, errs.New(errs.CodeTooLarge, map[string]any{"max_bytes": maxBodyBytes}))
			return
		}
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"reason": "invalid_multipart"}))
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}

	part := firstFile(r.MultipartForm.File["file"])
	if part == nil {
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "file"}))
		return
	}
	values := r.MultipartForm.Value
	alt := firstValue(values["alt"])
	filename := firstValue(values["filename"])
	derivatives := firstValue(values["derivatives"])
	// folder 缺省 = 根；不存在时由领域层隐式创建（R14）。
	folder := firstValue(values["folder"])
	switch derivatives {
	case "", "sync", "async":
	default:
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "derivatives"}))
		return
	}
	if filename == "" {
		filename = part.Filename
	}

	file, err := part.Open()
	if err != nil {
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "file"}))
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		if isTooLarge(err) {
			h.writeError(w, errs.New(errs.CodeTooLarge, map[string]any{"max_bytes": maxBodyBytes}))
			return
		}
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "file"}))
		return
	}

	asset, err := h.svc.Upload(r.Context(), model.UploadInput{
		Filename:    filename,
		Alt:         alt,
		ContentType: part.Header.Get("Content-Type"),
		Data:        data,
		Folder:      folder,
		MaxBytes:    0, // <=0 ⇒ 用领域层的默认上限（由领域层判 too_large）
		Derivatives: derivatives,
		// 授权的存储目录前缀（空 = 不受限）。落盘位置由领域层生成（R1：YYYY/MM），
		// 所以「这次上传会落到哪」只有在领域层才知道 ⇒ 把前缀作为**数据**传下去，
		// 由领域层在写盘之前判定。⚠️ 不要在这里自己算 YYYY/MM：那是 R1 的第二份实现。
		ScopePrefix: auth.NewScope(claims).Prefix(),
	})
	if err != nil {
		h.audit(r.Context(), claims.Subject, "", "asset.upload", errCode(err))
		h.writeError(w, err)
		return
	}
	h.audit(r.Context(), claims.Subject, asset.ID, "asset.upload", "ok")
	h.writeJSON(w, http.StatusCreated, h.assetResponse(asset))
}

// ---------------------------------------------------------------------------
// 端点：详情 / 改名 / 删除 / 直传地址
// ---------------------------------------------------------------------------

func (h *handler) getAsset(w http.ResponseWriter, r *http.Request) {
	claims, err := h.authenticate(r, auth.ScopeRead)
	if err != nil {
		h.writeError(w, err)
		return
	}
	asset, err := h.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeError(w, err)
		return
	}
	if !auth.NewScope(claims).Allows(h.relPath(asset)) {
		// 不在授权目录内 ⇒ 视为不存在（不泄露存在性）。
		h.writeError(w, errs.New(errs.CodeNotFound, nil))
		return
	}
	h.writeJSON(w, http.StatusOK, h.assetResponse(asset))
}

func (h *handler) patchAsset(w http.ResponseWriter, r *http.Request) {
	claims, err := h.authenticate(r, auth.ScopeWrite)
	if err != nil {
		h.writeError(w, err)
		return
	}
	id := r.PathValue("id")

	var body struct {
		Filename *string `json:"filename"`
		Alt      *string `json:"alt"`
		// Folder 是**移动**（R14）：只改逻辑归类，storage_path 与 url 都不变。
		Folder *string `json:"folder"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPatchBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&body); err != nil {
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"reason": "invalid_json"}))
		return
	}

	// ⚠️ 授权判定**在读之前**就做不了（要先知道 storage_path），但必须**在写之前**做完。
	//    顺序：解码/参数（400）→ 授权（404）→ 动库。这样「参数坏」与「越界」的错误码不互串。
	scope := auth.NewScope(claims)
	if _, err := h.authorizeAsset(r, scope, id); err != nil {
		h.audit(r.Context(), claims.Subject, id, "asset.update", errCode(err))
		h.writeError(w, err)
		return
	}

	asset, err := h.svc.Patch(r.Context(), id, body.Filename, body.Alt, body.Folder)
	if err != nil {
		h.audit(r.Context(), claims.Subject, id, "asset.update", errCode(err))
		h.writeError(w, err)
		return
	}
	h.audit(r.Context(), claims.Subject, id, "asset.update", "ok")
	h.writeJSON(w, http.StatusOK, h.assetResponse(asset))
}

func (h *handler) deleteAsset(w http.ResponseWriter, r *http.Request) {
	claims, err := h.authenticate(r, auth.ScopeWrite)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if _, ok := r.URL.Query()["force"]; ok {
		// 契约：删除前查引用由宿主负责，本服务不接受 force。
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "force"}))
		return
	}
	id := r.PathValue("id")
	// 与改名同一条口径：越界 ⇒ 404（不泄露存在性），且**在删除之前**判。
	if _, err := h.authorizeAsset(r, auth.NewScope(claims), id); err != nil {
		h.audit(r.Context(), claims.Subject, id, "asset.delete", errCode(err))
		h.writeError(w, err)
		return
	}
	if err := h.svc.Delete(r.Context(), id); err != nil {
		h.audit(r.Context(), claims.Subject, id, "asset.delete", errCode(err))
		h.writeError(w, err)
		return
	}
	h.audit(r.Context(), claims.Subject, id, "asset.delete", "ok")
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) uploadURL(w http.ResponseWriter, r *http.Request) {
	// ⚠️ 授权仍是 asset:read，因为本端点**只返回公开媒体地址**（auth.md §3）。
	//    它不签发任何可写的东西 —— 改成 asset:write 反而会把「读权限能写」的错觉
	//    换成「写权限才能拿到一个只读地址」，两种都不对；正确做法是让响应自证只读
	//    （mode=read-only）并在 spec 里写清 v1 不提供替换能力。
	claims, err := h.authenticate(r, auth.ScopeRead)
	if err != nil {
		h.writeError(w, err)
		return
	}
	id := r.PathValue("id")
	asset, err := h.authorizeAsset(r, auth.NewScope(claims), id)
	if err != nil {
		h.writeError(w, err)
		return
	}
	target := uploadTarget{
		URL:       h.publicURL(asset),
		ExpiresAt: time.Now().Add(uploadURLTTL).UTC().Truncate(time.Second),
		Mode:      uploadTargetMode,
	}
	if asset.Mime != "" {
		target.Headers = map[string]string{"Content-Type": asset.Mime}
	}
	h.audit(r.Context(), claims.Subject, asset.ID, "asset.upload_url", "ok")
	h.writeJSON(w, http.StatusOK, target)
}

// ---------------------------------------------------------------------------
// 端点：素材文件夹（R13–R16）
// ---------------------------------------------------------------------------

// listFolders 列 parent 的**直接**子文件夹（R16）。parent 缺省 = 根。
func (h *handler) listFolders(w http.ResponseWriter, r *http.Request) {
	if _, err := h.authenticate(r, auth.ScopeRead); err != nil {
		h.writeError(w, err)
		return
	}
	q := r.URL.Query()
	kinds, kindErr := parseKinds(q.Get("kind"))
	if kindErr != nil {
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "kind"}))
		return
	}
	limit := defaultFolderLimit
	if raw := q.Get("limit"); raw != "" {
		n, convErr := strconv.Atoi(strings.TrimSpace(raw))
		if convErr != nil || n < 1 || n > maxFolderLimit {
			h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{
				"field": "limit", "min": 1, "max": maxFolderLimit,
			}))
			return
		}
		limit = n
	}
	list, err := h.svc.ListFolders(r.Context(), q.Get("parent"), kinds, limit)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, list)
}

// createFolder 创建文件夹（幂等 ＋ mkdir -p，R14）。已存在 ⇒ created:false，不是 409。
func (h *handler) createFolder(w http.ResponseWriter, r *http.Request) {
	claims, err := h.authenticate(r, auth.ScopeWrite)
	if err != nil {
		h.writeError(w, err)
		return
	}
	var body struct {
		Path *string `json:"path"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPatchBytes)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"reason": "invalid_json"}))
		return
	}
	if body.Path == nil {
		// openapi 里 path 是必填；缺字段与「传了空串」是两件事（空串 = 根）。
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "path"}))
		return
	}
	path, created, cerr := h.svc.CreateFolder(r.Context(), *body.Path)
	if cerr != nil {
		h.audit(r.Context(), claims.Subject, "", "folder.create", errCode(cerr))
		h.writeError(w, cerr)
		return
	}
	h.audit(r.Context(), claims.Subject, "", "folder.create", "ok")
	h.writeJSON(w, http.StatusOK, folderCreated{Path: path, Created: created})
}

// deleteFolder 删除空文件夹（R14）：非空 ⇒ 409 folder_not_empty。
func (h *handler) deleteFolder(w http.ResponseWriter, r *http.Request) {
	claims, err := h.authenticate(r, auth.ScopeWrite)
	if err != nil {
		h.writeError(w, err)
		return
	}
	q := r.URL.Query()
	if !q.Has("path") {
		// openapi 里 path 是必填（query 参数）。
		h.writeError(w, errs.New(errs.CodeInvalidRequest, map[string]any{"field": "path"}))
		return
	}
	if derr := h.svc.DeleteFolder(r.Context(), q.Get("path")); derr != nil {
		h.audit(r.Context(), claims.Subject, "", "folder.delete", errCode(derr))
		h.writeError(w, derr)
		return
	}
	h.audit(r.Context(), claims.Subject, "", "folder.delete", "ok")
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// 静态媒体托管
// ---------------------------------------------------------------------------

func (h *handler) serveMedia(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.PathValue("path"), "/")
	if !safeRelPath(rel) {
		h.writeError(w, errs.New(errs.CodeNotFound, nil))
		return
	}
	// ⚠️ 这里**不再**把整份文件读进内存（旧实现是 drv.Get + Write）：
	//    Driver.Open 给一个可寻址的流，交给 http.ServeContent ⇒
	//    Range / 206 / If-Modified-Since / 304 / Content-Length 全部由标准库实现。
	//    对 2C2G 的目标机，这一步把「并发请求的内存占用」从 O(文件大小) 降到 O(1)。
	rc, info, err := h.drv.Open(r.Context(), rel)
	if err != nil {
		switch {
		case isNotFound(err), errors.Is(err, storage.ErrInvalidPath), errors.Is(err, storage.ErrNotRegular):
			// 目录 / 越界路径 / 不存在：一律 404（R10：不列举目录，不泄露存在性）。
			h.writeError(w, errs.New(errs.CodeNotFound, nil))
		default:
			h.writeError(w, errs.New(errs.CodeStorageError, nil))
		}
		return
	}
	defer func() { _ = rc.Close() }()

	// 只按 Content-Type 头原样返回字节：不解析、不执行。
	ct := contentTypeFor(rel)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// 文档类强制下载：拓扑 B（宿主把 /media/ 代理到自己域名）下，避免用户上传的
	// PDF / Office 在宿主同源里被内联渲染。图片 / 视频 / 音频保持内联（面板要预览/播放）。
	if isDocumentContentType(ct) {
		w.Header().Set("Content-Disposition", "attachment")
	}
	// ⚠️ 默认可以长期缓存：落盘名是 ULID（R1）⇒ 内容不可变，换内容必然换文件名。
	//    没有它，翻页时整屏缩略图每次都要重下（面板一页 24 张）。
	//    部署方在网关加鉴权时必须覆盖（Options.MediaCacheControl）。
	w.Header().Set("Cache-Control", h.mediaCacheControl)
	http.ServeContent(w, r, path.Base(rel), info.ModTime(), rc)
}

// ---------------------------------------------------------------------------
// 兜底
// ---------------------------------------------------------------------------

func (h *handler) notFound(w http.ResponseWriter, r *http.Request) {
	h.writeError(w, errs.New(errs.CodeNotFound, nil))
}

func (h *handler) methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	h.writeError(w, errs.New(errs.CodeNotFound, map[string]any{"method": r.Method}))
}

// ---------------------------------------------------------------------------
// 鉴权
// ---------------------------------------------------------------------------

// authenticate 验签并检查 scope；失败时返回的 error 已是 errs.Error。
func (h *handler) authenticate(r *http.Request, scope string) (auth.Claims, error) {
	if h.verifier == nil {
		return auth.Claims{}, errs.New(errs.CodeUnauthenticated, map[string]any{"reason": "verifier_unavailable"})
	}
	raw := r.Header.Get("Authorization")
	if raw == "" {
		return auth.Claims{}, errs.New(errs.CodeUnauthenticated, map[string]any{"reason": "missing_token"})
	}
	fields := strings.Fields(raw)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return auth.Claims{}, errs.New(errs.CodeUnauthenticated, map[string]any{"reason": "invalid_authorization_header"})
	}
	claims, err := h.verifier.Verify(fields[1])
	if err != nil {
		var de *errs.Error
		if errors.As(err, &de) {
			return auth.Claims{}, de
		}
		return auth.Claims{}, errs.New(errs.CodeUnauthenticated, nil)
	}
	if !h.verifier.HasScope(claims, scope) {
		return auth.Claims{}, errs.New(errs.CodeForbidden, map[string]any{"required_scope": scope})
	}
	return claims, nil
}

// ---------------------------------------------------------------------------
// 响应编码
// ---------------------------------------------------------------------------

// errorBody 是所有非 2xx 响应的固定形状。
type errorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Detail  map[string]any `json:"detail,omitempty"`
}

// assetResponse 是资产响应体：在 model.Asset 之外附带可选的 base_url。
type assetResponse struct {
	model.Asset
	BaseURL string `json:"base_url,omitempty"`
}

// assetListResponse 是列表响应体。
type assetListResponse struct {
	Items      []assetResponse `json:"items"`
	Total      int             `json:"total"`
	NextCursor string          `json:"next_cursor,omitempty"`
}

// uploadTargetMode 是 UploadTarget.mode 的取值：本版只有「只读」这一种。
//
// ⚠️ 为什么要有这个字段：`/assets/{id}/upload-url` 在 v1 **不提供任何写入口**
// （没有接收 PUT/POST 的路由）。旧描述把它写成「用于替换文件的预签名直传地址」，
// 集成方照着实现必然失败。`mode=read-only` 让「这是只读目标」在响应里可见，
// 而不用读完整份 spec 才发现。
const uploadTargetMode = "read-only"

// uploadTarget 是 `POST /assets/{id}/upload-url` 的响应。
//
// v1 的真实语义：`url` 就是该资产的**公开媒体地址**（与列表里的 `url` 相同），
// `expires_at` 只是「建议何时重新取」的提示值 —— 服务端不校验它，URL 也不过期。
// 替换/直传能力留待 v2（spec/README.md §6）。
type uploadTarget struct {
	URL       string            `json:"url"`
	ExpiresAt time.Time         `json:"expires_at"`
	Headers   map[string]string `json:"headers,omitempty"`
	Mode      string            `json:"mode"`
}

// folderCreated 是创建文件夹的响应（R14）：created 表示这一次是否真的创建了。
type folderCreated struct {
	Path    string `json:"path"`
	Created bool   `json:"created"`
}

func (h *handler) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

// writeError 把任意错误翻译成契约形状的错误响应。
func (h *handler) writeError(w http.ResponseWriter, err error) {
	code, message, detail, status := classify(err)
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	h.writeJSON(w, status, errorBody{Code: code, Message: message, Detail: detail})
}

// classify 把错误映射成（错误码、中文文案、detail、HTTP 状态码）。
func classify(err error) (string, string, map[string]any, int) {
	if err == nil {
		return string(errs.CodeInvalidRequest), defaultMessage(errs.CodeInvalidRequest), nil, http.StatusBadRequest
	}
	var de *errs.Error
	if errors.As(err, &de) {
		message := de.Message
		if message == "" {
			message = defaultMessage(de.Code)
		}
		return string(de.Code), message, sanitizeDetail(de.Detail), errs.HTTPStatus(de.Code)
	}
	if isNotFound(err) {
		return string(errs.CodeNotFound), defaultMessage(errs.CodeNotFound), nil, http.StatusNotFound
	}
	// 其它内部错误：不把原文透给客户端。
	return string(errs.CodeStorageError), defaultMessage(errs.CodeStorageError), nil, http.StatusInternalServerError
}

// 错误码 → HTTP 状态码的映射只有 errs.HTTPStatus 一处（spec/errors.md §2）。
// ⚠️ 这里曾经有一份一模一样的 switch：两份都没错时看不出问题，
//    改一份而漏另一份时，「前端按 code 走、网关按状态码走」就会各说各话。

// defaultMessage 取该错误码的内置中文文案。
func defaultMessage(code errs.Code) string {
	if msg := errs.New(code, nil).Message; msg != "" {
		return msg
	}
	switch code {
	case errs.CodeInvalidRequest:
		return "请求参数不合法"
	case errs.CodeUnauthenticated:
		return "未认证或令牌已失效"
	case errs.CodeForbidden:
		return "没有该操作的权限"
	case errs.CodeNotFound:
		return "资产不存在"
	case errs.CodeNameTaken:
		return "同名资产已存在"
	case errs.CodeFolderNotEmpty:
		return "文件夹非空，不能删除"
	case errs.CodeUnsupportedType:
		return "不支持的文件类型"
	case errs.CodeSVGNotAllowed:
		return "不接受 SVG 文件"
	case errs.CodeTooLarge:
		return "文件超过大小上限"
	case errs.CodeCorruptImage:
		return "文件内容不是有效图片"
	case errs.CodeStorageError:
		return "存储操作失败"
	case errs.CodeDerivativeFailed:
		return "派生图生成失败"
	}
	return "请求处理失败"
}

// sensitiveDetailKeys 是不得出现在 detail 里的键（路径、凭据、令牌）。
var sensitiveDetailKeys = map[string]bool{
	"path": true, "abs_path": true, "absolute_path": true, "storage_path": true,
	"file_path": true, "filepath": true, "dir": true, "directory": true, "root": true,
	"token": true, "access_token": true, "refresh_token": true, "bearer": true,
	"secret": true, "key": true, "password": true, "credential": true, "authorization": true,
}

// sanitizeDetail 剔除 detail 里的绝对路径与凭据类内容。
func sanitizeDetail(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if sensitiveDetailKeys[strings.ToLower(k)] {
			continue
		}
		if s, ok := v.(string); ok && looksLikeAbsPath(s) {
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// looksLikeAbsPath 判断字符串是否像文件系统绝对路径。
func looksLikeAbsPath(s string) bool {
	if len(s) >= 3 && isLetter(s[0]) && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return true // Windows 盘符
	}
	for _, dir := range []string{"/home/", "/root/", "/var/", "/etc/", "/usr/", "/opt/", "/srv/", "/mnt/", "/private/", "/Users/", "/Volumes/"} {
		if strings.HasPrefix(s, dir) {
			return true
		}
	}
	return false
}

func isLetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// ---------------------------------------------------------------------------
// 资产视图
// ---------------------------------------------------------------------------

// assetResponse 组装单个资产的响应体（URL 走本层的公开前缀）。
func (h *handler) assetResponse(a model.Asset) assetResponse {
	out := assetResponse{Asset: a, BaseURL: h.baseURL}
	if url := h.publicURL(a); url != "" {
		out.URL = url
	}
	return out
}

// publicURL 给出资产的公开相对路径（/media/YYYY/MM/<ULID>.<ext>）。
func (h *handler) publicURL(a model.Asset) string {
	rel := h.relPath(a)
	if rel == "" {
		return a.URL
	}
	return h.publicPrefix + rel
}

// relPath 取出资产在存储里的相对路径（不含公开前缀）。
func (h *handler) relPath(a model.Asset) string {
	if a.StoragePath != "" {
		return strings.TrimPrefix(a.StoragePath, "/")
	}
	url := a.URL
	for _, prefix := range []string{h.publicPrefix, defaultPublicPrefix} {
		if strings.HasPrefix(url, prefix) {
			url = strings.TrimPrefix(url, prefix)
			break
		}
	}
	return strings.TrimPrefix(url, "/")
}

// authorizeAsset 取出资产并做**目录前缀**判定；越界按「不存在」处理（不泄露存在性）。
//
// ⚠️ 这是读写共用的那一道闸：删除 / 改名 / 直传 URL / 详情都走它。
//    `Scope` 之前只在读路径生效，写路径拿到 claims 后只塞审计日志 ——
//    一个只授权 `2026/11` 的令牌能删掉 `2026/12` 的资产（auth.md §6.1）。
func (h *handler) authorizeAsset(r *http.Request, scope auth.Scope, id string) (model.Asset, error) {
	asset, err := h.svc.Get(r.Context(), id)
	if err != nil {
		return model.Asset{}, err
	}
	if !scope.Allows(h.relPath(asset)) {
		return model.Asset{}, errs.New(errs.CodeNotFound, nil)
	}
	return asset, nil
}

// ---------------------------------------------------------------------------
// 审计
// ---------------------------------------------------------------------------

// audit 记录写操作审计日志：只记 request id / sub / asset_id / 动作 / 结果码，
// 绝不记令牌、共享密钥或文件绝对路径。
//
// request_id 与访问日志同源（都在 wrap 里生成）⇒ 一个写请求的两行日志能对上。
func (h *handler) audit(ctx context.Context, sub, assetID, action, result string) {
	slog.Info("asset audit",
		"request_id", requestIDFrom(ctx),
		"sub", sub,
		"asset_id", assetID,
		"action", action,
		"result", result,
		"at", time.Now().UTC().Format(time.RFC3339),
	)
}

// errCode 取错误的稳定码（审计用）。
func errCode(err error) string {
	if err == nil {
		return "ok"
	}
	var de *errs.Error
	if errors.As(err, &de) {
		return string(de.Code)
	}
	if isNotFound(err) {
		return string(errs.CodeNotFound)
	}
	return string(errs.CodeStorageError)
}

// ---------------------------------------------------------------------------
// 小工具
// ---------------------------------------------------------------------------

// normalizePrefix 规整公开前缀：非空、以 / 开头、以 / 结尾。
func normalizePrefix(prefix string) string {
	if prefix == "" {
		return defaultPublicPrefix
	}
	if !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return prefix
}

// hasDotDot 判断路径里有没有 ".." 段。
func hasDotDot(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// safeRelPath 判断相对存储路径是否安全（不含 ..、反斜杠、盘符、空段）。
func safeRelPath(rel string) bool {
	if rel == "" {
		return false
	}
	if strings.ContainsAny(rel, "\\:") {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// contentTypeFor 按扩展名给出 Content-Type（只认白名单类型，其余一律二进制流）。
func contentTypeFor(rel string) string {
	switch strings.ToLower(path.Ext(rel)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".pdf":
		return "application/pdf"
	case ".doc":
		return "application/msword"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xls":
		return "application/vnd.ms-excel"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	return "application/octet-stream"
}

// isDocumentContentType 判断是否为需要强制下载的文档类型。
//
// ⚠️ 只覆盖 contentTypeFor 会返回的文档类型：图片 / 视频 / 音频必须保持内联
//    （面板要直接 <img>/<video>/<audio> 预览），不能一刀切。
func isDocumentContentType(ct string) bool {
	switch ct {
	case "application/pdf",
		"application/msword",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.ms-excel",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return true
	}
	return false
}

// isTooLarge 判断错误是不是请求体超限。
func isTooLarge(err error) bool {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return true
	}
	return err != nil && strings.Contains(err.Error(), "request body too large")
}

// isNotFound 判断错误是不是「资源不存在」（驱动可能用两种哨兵）。
func isNotFound(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, store.ErrNotFound)
}

func firstFile(headers []*multipart.FileHeader) *multipart.FileHeader {
	if len(headers) == 0 {
		return nil
	}
	return headers[0]
}

func firstValue(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// statusRecorder 记录响应状态码（供访问日志用）。
type statusRecorder struct {
	http.ResponseWriter
	status int
	// panicked 表示这个请求的 handler 抛过未捕获的 panic（见 AccessLog.Panicked）。
	panicked bool
}

func (w *statusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// ReadFrom 把 `io.Copy` 的**优化路径**还给底层 writer（审计 F-20）。
//
// ⚠️ 不实现它的话，包一层 `ResponseWriter` 会静默丢掉 net/http 的 sendfile：
// `io.Copy` 看到目标不是 `io.ReaderFrom`，就退回用户态 32 KiB 循环 ——
// 每个媒体请求多一次内存拷贝，而这正是「媒体托管走流式」想避免的开销。
// 这个包装层是访问日志的载体，**每个**请求都会经过。
func (w *statusRecorder) ReadFrom(src io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	return io.Copy(w.ResponseWriter, src)
}

func (w *statusRecorder) statusCode() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}
