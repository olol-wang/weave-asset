// Package media 实现资产库的核心规则：校验链、落盘、命名、派生图与元数据编排。
//
// 校验顺序由契约固定（openapi：魔数 → 二次解码 → 体积 → EXIF 剥离 → 派生图）。
//
// Rules 里的开关是**反向控制**用的：把某条规则的实现关掉，契约向量里
// 以它为 decider 的用例必须变红 —— 这证明那条规则确实被检验过。
package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gitee.com/juzee_admin/weave-asset/server/derive"
	"gitee.com/juzee_admin/weave-asset/server/errs"
	"gitee.com/juzee_admin/weave-asset/server/model"
	"gitee.com/juzee_admin/weave-asset/server/pathscope"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

// DefaultMaxBytes 是默认体积上限（R6：图片 / 文档 / 音频 20 MiB）。
const DefaultMaxBytes = 20 * 1024 * 1024

// DefaultMaxBytesByKind 是 R6 的**默认分档**（v0.4.0）。
//
// 只有视频单独一档：它比图片大一个数量级，共用 20 MiB 要么挡死视频、
// 要么把图片的闸放到没有意义。⚠️ 50 MiB 必须小于 HTTP 层的请求体硬上限
// （`httpapi.maxBodyBytes` = 64 MiB），否则视频会先被 413 挡住、走不到 `too_large`。
var DefaultMaxBytesByKind = map[string]int64{
	string(model.KindImage):    20 * 1024 * 1024,
	string(model.KindDocument): 20 * 1024 * 1024,
	string(model.KindAudio):    20 * 1024 * 1024,
	string(model.KindVideo):    50 * 1024 * 1024,
}

// DefaultPublicPrefix 是媒体公开路径前缀。
const DefaultPublicPrefix = "/media/"

// MaxAltRunes 是替代文本（alt）的最大长度（R17）。
//
// ⚠️ 单位是 **rune（Unicode 码点）**，不是字节：1000 个汉字（3000 字节）是合法的。
//    超限 ⇒ invalid_request{field:"alt", max_length:1000}。
// ⚠️ 这是契约常量：改它等于改判定语义（spec/README §5 ⇒ major）。
const MaxAltRunes = 1000

// Rules 是各条规则的开关。默认全部开启。
type Rules struct {
	ExtNormalize   bool // R1 扩展名归一（.jpeg ⇒ .jpg）
	ULIDName       bool // R1 落盘名是 ULID
	DirFormat      bool // R1 目录是 YYYY/MM
	KindFromMime   bool // R3 类型由 mime 推导
	// KindMulti：R3 的**筛选口径** —— kind 可多值，多值之间是「或」（v0.4.0）。
	// 关掉 ⇒ 多值退化成「只取第一个」，用来证伪 `list-kinds-union`。
	KindMulti      bool
	Whitelist      bool // R4 类型白名单（含 SVG 显式拒绝）
	MagicImage     bool // R5.1 图片魔数
	SecondDecode   bool // R5.2 图片二次解码
	MagicVideo     bool // R5.1 视频魔数（v0.4.0）
	MagicAudio     bool // R5.1 音频魔数（v0.4.0）
	MagicDocument  bool // R5.3 文档魔数
	SizeLimit      bool // R6 体积上限
	// SizePerKind：R6 的体积上限**按 kind 分档**（v0.4.0）。关掉 ⇒ 退回单一阈值。
	SizePerKind bool
	// SecondDecodeVideo 是 **R5.4 的反事实开关**（默认 false，正常路径永不启用）。
	//
	// 存在的唯一理由：让「视频/音频不二次解码」这条规则**可被证伪**。
	// 「不做某事」没有实现可删 ⇒ 反向控制无法通过删代码完成；把反面写成一个开关，
	// 变异时打开它（对所有视频/音频强制解码 ⇒ 必然失败）⇒ 探针才会红。
	SecondDecodeVideo bool
	// DeriveNonImage 是 **D4 的反事实开关**（默认 false，正常路径永不启用）。
	//
	// 同理：打开它就假装「非图片也需要派生图」，让 sync 上传视频留下
	// derivative_error ⇒ `video-no-derivatives` 的断言才会红。
	DeriveNonImage bool
	ExifStrip      bool // R7 EXIF 剥离
	Sha256         bool // R8 sha256 记录
	FilenameClean  bool // R9 展示名清洗
	RenameKeepsURL bool // R2 改名不改寻址
	KeywordSearch  bool // R11 关键词检索
	RelativeURL    bool // R12 相对 URL
	DerivativeName bool // D1 派生图命名
	NoUpscale      bool // D2 只缩小不放大
	WebPToPNG      bool // D3 转码例外（WebP ⇒ PNG）

	// —— v0.5.0 素材文件夹（R13–R16）——
	//
	// 下面五个都是**契约规则开关，供 cmd/contract 的 -mutations 反证用**。
	// 正常部署一律保持「默认值」（全部 false），它们不对外暴露成部署配置。

	// FolderNormalizeDisabled：R13 的反事实开关。
	// true ⇒ 跳过路径规范化（`\a//b/./c` 原样入库）⇒ `folder-path-normalized` 变红。
	FolderNormalizeDisabled bool
	// FolderDeleteAllowNonEmpty：R14「只允许删空文件夹」的反事实开关。
	// true ⇒ 允许删非空文件夹 ⇒ `folder-delete-nonempty` 的 409 断言变红。
	FolderDeleteAllowNonEmpty bool
	// FolderCountAllKinds：R16「asset_count 按 kind 的子树口径」的反事实开关。
	// true ⇒ /folders 计数忽略 kind（既不过滤也不区分类型）⇒ `folders-list-kind-aware` 变红。
	FolderCountAllKinds bool
	// ListIgnoreOffset：R15 的反事实开关。
	// true ⇒ offset 当 0 处理 ⇒ `list-offset-pagination` 的切片断言变红。
	ListIgnoreOffset bool
	// ListAllowCursorOffset：R15「cursor 与 offset 二选一」的反事实开关。
	// true ⇒ 不拒绝两者同时出现（且不报 cursor_offset_conflict）。
	ListAllowCursorOffset bool
	// FolderCreateNotIdempotent：R14「创建文件夹幂等」的反事实开关。
	// true ⇒ 已存在也报 created=true ⇒ `folder-create-idempotent` 的第二次创建变红。
	FolderCreateNotIdempotent bool
	// FolderNoImplicitCreate：R14「上传时隐式建目录」的反事实开关。
	// true ⇒ 上传只给资产挂 folder、不建 `folders` 行 ⇒ `folder-implicit-on-upload` 变红。
	FolderNoImplicitCreate bool

	// —— v0.6.0 排序（R15 扩展）——
	//
	// 下面四个同样是**契约规则开关，供 cmd/contract 的 -mutations 反证用**。
	// 正常部署一律保持默认值（全部 false）。

	// ListSortInvalidFallback：白名单外**不报错**、静默回退缺省的反事实开关。
	// true ⇒ `list-sort-invalid` / `list-order-invalid` 变红。
	ListSortInvalidFallback bool
	// ListSortIgnored：忽略 sort（一律按 created_at）的反事实开关。
	// true ⇒ `list-sort-filename-bytes` / `list-sort-byte-size` 变红。
	ListSortIgnored bool
	// ListOrderIgnored：忽略 order（一律 desc）的反事实开关。
	// true ⇒ `list-sort-default-created-desc` 的 asc 断言变红。
	ListOrderIgnored bool
	// ListSortAllowCursor：R15「自定义排序不能配 cursor」的反事实开关。
	// true ⇒ 不报 sort_cursor_conflict ⇒ `list-sort-cursor-conflict` 变红。
	ListSortAllowCursor bool

	// —— v0.7.0 alt 长度上限（R17）——
	//
	// AltLimitDisabled：R17 的反事实开关（默认 false，正常路径永不启用）。
	// true ⇒ 不检查 alt 长度 ⇒ `alt-too-long` 变红。
	AltLimitDisabled bool
}

// DefaultRules 返回全部开启的规则集。
func DefaultRules() Rules {
	return Rules{
		ExtNormalize: true, ULIDName: true, DirFormat: true,
		KindFromMime: true, KindMulti: true, Whitelist: true,
		MagicImage: true, SecondDecode: true,
		MagicVideo: true, MagicAudio: true, MagicDocument: true,
		// SizePerKind / SecondDecodeVideo / DeriveNonImage：
		// 前两个默认开/关如注释，第三个恒关 —— 它们是反向控制的开关，不是部署选项。
		SizePerKind: true, SecondDecodeVideo: false, DeriveNonImage: false,
		SizeLimit: true, ExifStrip: true, Sha256: true, FilenameClean: true,
		RenameKeepsURL: true, KeywordSearch: true, RelativeURL: true,
		DerivativeName: true, NoUpscale: true, WebPToPNG: true,
		// 文件夹相关五个开关的正常值都是 false（见各自的注释）。
		FolderNormalizeDisabled:   false,
		FolderDeleteAllowNonEmpty: false,
		FolderCountAllKinds:       false,
		ListIgnoreOffset:          false,
		ListAllowCursorOffset:     false,
		FolderCreateNotIdempotent: false,
		FolderNoImplicitCreate:    false,
		// R17 的反事实开关正常值也是 false（见字段注释）。
		AltLimitDisabled: false,
	}
}

// DeriveFunc 是派生图生成的注入点（测试可替换它以模拟失败）。
type DeriveFunc func(ctx context.Context, data []byte, mime string, srcWidth int) ([]derive.Image, error)

// Options 是服务配置。
type Options struct {
	// MaxBytes 是默认体积上限（<=0 ⇒ DefaultMaxBytes）。
	MaxBytes int64
	// MaxBytesByKind 按 kind 覆盖体积上限（R6 的「分档」）。
	//
	// key 用 `model.Kind` 的字面值（image / video / audio / document / other）；
	// 未列出的 kind 回落到 MaxBytes。
	// ⚠️ v0.4.0 之前只有单一上限 —— 视频比图片大一个数量级，共用一档要么挡死视频、
	// 要么把图片的闸放到没有意义。
	MaxBytesByKind map[string]int64
	// DisableKindLimits 关掉 R6 的分档，退回「所有 kind 共用 MaxBytes」。
	//
	// 部署方**显式**设了 WEAVE_ASSET_MAX_BYTES 时用它：一个数就是全局上限，
	// 不该因为视频单独一档而失效（否则「设 20 MiB」在视频上变成 50 MiB）。
	DisableKindLimits bool
	// DefaultDerivatives 是派生图默认时机："async"（默认）或 "sync"。
	DefaultDerivatives string
	// PublicPrefix 是媒体公开路径前缀。
	PublicPrefix string
	// Rules 是规则开关；nil ⇒ DefaultRules()。
	Rules *Rules
	// Now 是时钟（测试可注入）。
	Now func() time.Time
	// Derive 是派生图生成器；nil ⇒ 默认实现。
	Derive DeriveFunc
	// Logger 是日志器。
	Logger *slog.Logger
	// Workers 是异步派生图的并发数（低配机器要限）。
	Workers int
}

// Service 是资产领域的核心服务。
type Service struct {
	st    store.Store
	drv   storage.Driver
	opts  Options
	rules Rules

	q        *taskQueue
	wg       sync.WaitGroup
	stopOnce sync.Once
}

// asyncTask 是一次异步派生图任务。
type asyncTask struct {
	asset model.Asset
	data  []byte
	mime  string
	width int
}

// 异步派生图的三个时间常数。
//
// ⚠️ 入队**不等同于**生成完：这里是「多久还没塞进队列就算这次塞不进去」。
//    用有界阻塞换掉「满就丢」——丢的时候调用方什么也看不到，资产会永久停在 pending。
const (
	enqueueTimeout = 2 * time.Second
	// taskTimeout 是单张图的生成上限。
	//
	// 它同时是「停机能不能等得住」的界：Stop 会等队列排空，没有这个上限，
	// 一张卡住的图就会拖住整个进程。30 秒对「解码 + 三档缩放 + 落盘」很宽松，
	// 而容器停止的宽限期通常只有 10 秒 ⇒ 来不及的资产留在 pending，
	// 下次启动的 RecoverPending 会补（state 机就是为此存在的）。
	taskTimeout = 30 * time.Second
	// sweepInterval 是「补扫 pending」的间隔。
	//
	// ⚠️ 这不是给队列擦屁股的补丁，而是**状态机的要求**：`pending` 表示
	//    「还没生成好」，那它就应当在没有外部触发的情况下自己往前走。
	//    只有启动时扫一次 ⇒ 运行期间任何一次入队失败都会永久停在 pending。
	sweepInterval = 10 * time.Minute
)

// taskQueue 是异步派生图的入队口。
//
// ⚠️ 三条不变量（旧的 `chan` + `close` 实现三条都破了）：
//  1. **停机不丢**：`done` 关闭后 worker 先把队里剩下的跑完再退。
//  2. **不 panic**：channel 从不 close ⇒ 并发 Upload 不可能打到已关闭的 channel。
//  3. **不重复**：同一个资产在队列里 / 正在跑时，第二次入队直接返回。
type taskQueue struct {
	tasks    chan asyncTask
	done     chan struct{}
	inflight sync.Map // assetID → struct{}
}

func newTaskQueue(capacity int) *taskQueue {
	if capacity < 1 {
		capacity = 1
	}
	return &taskQueue{tasks: make(chan asyncTask, capacity), done: make(chan struct{})}
}

// push 入队；返回 error 时**没有**入队（调用方要据此决定怎么记）。
func (q *taskQueue) push(task asyncTask, timeout time.Duration) error {
	if _, loaded := q.inflight.LoadOrStore(task.asset.ID, struct{}{}); loaded {
		return nil // 已经在队列里或在跑：幂等，不重复生成
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case q.tasks <- task:
		return nil
	case <-q.done:
		q.inflight.Delete(task.asset.ID)
		return errQueueStopped
	case <-timer.C:
		q.inflight.Delete(task.asset.ID)
		return errQueueFull
	}
}

// finish 表示这个资产的任务已经结束（成功或失败都算）。
func (q *taskQueue) finish(assetID string) { q.inflight.Delete(assetID) }

var (
	// errQueueFull 表示队列在 timeout 内一直没腾出位置。
	errQueueFull = errors.New("media: 派生图队列已满")
	// errQueueStopped 表示服务正在停机。
	errQueueStopped = errors.New("media: 服务已停止，不再接新任务")
)

// New 造一个服务。
func New(st store.Store, drv storage.Driver, opts Options) *Service {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = DefaultMaxBytes
	}
	// R6 的默认分档（v0.4.0）。调用方没给分档 ⇒ 用 spec 的默认值，
	// 否则 `MaxBytes`（20 MiB）会连视频一起卡住 —— 那等于把「按 kind 分档」这条规则
	// 在部署层悄悄退化成单一阈值。
	if len(opts.MaxBytesByKind) == 0 && !opts.DisableKindLimits {
		opts.MaxBytesByKind = DefaultMaxBytesByKind
	}
	if opts.DefaultDerivatives == "" {
		opts.DefaultDerivatives = "async"
	}
	if opts.PublicPrefix == "" {
		opts.PublicPrefix = DefaultPublicPrefix
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Workers <= 0 {
		opts.Workers = 2
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	rules := DefaultRules()
	if opts.Rules != nil {
		rules = *opts.Rules
	}
	s := &Service{
		st:    st,
		drv:   drv,
		opts:  opts,
		rules: rules,
		// 容量按 worker 数放大：2 个 worker ⇒ 8 个缓冲位。
		// 目标机只有 2 核，队列再长也只是把内存堆起来（任务里带着原始字节）。
		q: newTaskQueue(opts.Workers * 4),
	}
	if s.opts.Derive == nil {
		// 默认派生图生成器：把「只缩小不放大」（D2）这条规则传下去 ——
		// 不传的话，这条规则就从未被实现，反向控制也证伪不了它。
		//
		// ⚠️ MaxPixels 显式传 detect 的同一条闸：两处用同一个值，
		//    而不是各自写 4000×4000（那样调一处就会让两条闸不一致）。
		s.opts.Derive = func(ctx context.Context, data []byte, mime string, srcWidth int) ([]derive.Image, error) {
			return derive.Generate(ctx, data, mime, srcWidth, derive.Options{
				NoUpscale: s.rules.NoUpscale,
				WebPToPNG: s.rules.WebPToPNG,
				MaxPixels: maxPixels,
			})
		}
	}
	return s
}

// Rules 返回当前规则开关（反向控制用它构造变异体）。
func (s *Service) Rules() Rules { return s.rules }

// Driver 返回底层存储驱动（HTTP 层托管媒体字节时要用）。
func (s *Service) Driver() storage.Driver { return s.drv }

// limitFor 返回某个 kind 的体积上限（R6 的「分档」）。
//
// 优先级：Options.MaxBytesByKind[kind] > Options.MaxBytes > DefaultMaxBytes。
// ⚠️ 调用点必须**在类型判定之后** —— 这次上传的 kind 就是选档依据。
func (s *Service) limitFor(kind model.Kind) int64 {
	if s.rules.SizePerKind && !s.opts.DisableKindLimits {
		if v, ok := s.opts.MaxBytesByKind[string(kind)]; ok && v > 0 {
			return v
		}
	}
	if s.opts.MaxBytes > 0 {
		return s.opts.MaxBytes
	}
	return DefaultMaxBytes
}

// Start 启动异步派生图 worker（并把 context 的取消接到 Stop 上）。
//
// ⚠️ worker **不**自己盯 `ctx.Done()`：那样停机时它们会先退，队里剩下的任务就丢了。
//    它们只盯 `q.done`，收到之后先把队列排空再退。
func (s *Service) Start(ctx context.Context) {
	for i := 0; i < s.opts.Workers; i++ {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			for {
				select {
				case task := <-s.q.tasks:
					s.runAsyncTask(task)
				case <-s.q.done:
					s.drain()
					return
				}
			}
		}()
	}
	// 停机由 context 触发：调用方只需要 cancel，不必记得再调 Stop。
	go func() {
		<-ctx.Done()
		s.Stop()
	}()
	// 补扫：让 pending 在没有外部触发时也能自己往前走（见 sweepInterval 的注释）。
	go s.sweep(ctx)
}

// drain 把队列里已经排上的任务跑完（停机路径）。
func (s *Service) drain() {
	for {
		select {
		case task := <-s.q.tasks:
			s.runAsyncTask(task)
		default:
			return
		}
	}
}

// sweep 定时补扫卡在 pending 的资产。
func (s *Service) sweep(ctx context.Context) {
	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := s.RecoverPending(ctx)
			if err != nil {
				s.opts.Logger.Warn("补扫待生成的派生图失败", "err", err)
				continue
			}
			if n > 0 {
				s.opts.Logger.Info("补扫：已重新排队待生成的派生图", "count", n)
			}
		}
	}
}

// Stop 停止 worker：关掉入队口，等在途与排队的任务跑完（幂等）。
//
// ⚠️ 旧实现是 `close(tasks)` 之后立刻 `wg.Wait()`，而 worker 的 select 里
//    `ctx.Done()` 通常先命中（调用方正是在 ctx 已取消时才调 Stop）⇒ 排队任务被丢掉，
//    回写还用着已取消的 ctx ⇒ 写库必失败。现在两个毛病都没有了。
func (s *Service) Stop() {
	s.stopOnce.Do(func() { close(s.q.done) })
	s.wg.Wait()
}

// RecoverPending 捞出**卡在 pending 的资产**并重新排队生成派生图。
//
// 场景：服务重启 / worker 崩了 ⇒ 上一轮没跑完的异步派生图永远停在 pending，
// 详情里 `derivatives` 一直为空。启动时调一次就能补齐（幂等：覆盖同名派生图）。
//
// 返回重新排队的条数。
func (s *Service) RecoverPending(ctx context.Context) (int, error) {
	items, _, _, err := s.st.List(ctx, model.ListFilter{
		State: string(model.StatePending),
		Limit: 500,
	})
	if err != nil {
		return 0, fmt.Errorf("media: 捞 pending 资产失败: %w", err)
	}
	count := 0
	for _, asset := range items {
		// 原图还在存储里 ⇒ 重新读出来重跑派生图。
		// ⚠️ 这里需要**整份字节**（要解码），所以用 storage.ReadAll 而不是 Open 流：
		//    「要全部字节」是调用方的需求，不是 Driver 的能力（见 storage 包注释）。
		data, gerr := storage.ReadAll(ctx, s.drv, asset.StoragePath)
		if gerr != nil {
			s.opts.Logger.Error("恢复派生图失败：读不出原图", "asset_id", asset.ID, "err", gerr)
			continue
		}
		width := 0
		if asset.Width != nil {
			width = *asset.Width
		}
		// ⚠️ 入队失败**不算恢复成功**：资产继续留在 pending，下一轮补扫还会再来。
		if perr := s.q.push(asyncTask{asset: asset, data: data, mime: asset.Mime, width: width}, enqueueTimeout); perr != nil {
			s.opts.Logger.Warn("恢复派生图时入队失败（下次补扫重试）", "asset_id", asset.ID, "err", perr)
			continue
		}
		count++
	}
	if count > 0 {
		s.opts.Logger.Info("已重新排队待生成的派生图", "count", count)
	}
	return count, nil
}

// Upload 执行一次上传。
func (s *Service) Upload(ctx context.Context, in model.UploadInput) (model.Asset, error) {
	// 前置：alt 长度（R17）—— 必须在任何副作用（隐式建目录 / 写盘）之前拒掉。
	if err := s.checkAlt(in.Alt); err != nil {
		return model.Asset{}, err
	}

	now := s.opts.Now()

	// ⓪ 素材文件夹（R13 / R14）：先规范化再校验，避免把非法路径写进库。
	//
	// ⚠️ 与 PATCH 的**移动**语义刻意不同：上传是一次新写入 ⇒ 目标不存在时
	// **隐式创建**（与 POST /folders 同一条 mkdir -p 口径）。
	folder, err := s.normalizeFolder(in.Folder)
	if err != nil {
		return model.Asset{}, err
	}
	if folder != "" && !s.rules.FolderNoImplicitCreate {
		if _, err := s.st.EnsureFolder(ctx, folder); err != nil {
			return model.Asset{}, errs.New(errs.CodeStorageError, map[string]any{"stage": "folder"})
		}
	}

	// ① 魔数 → ② 二次解码 → ③ 白名单
	det, err := s.detectType(in.Data, in.Filename)
	if err != nil {
		return model.Asset{}, err
	}

	// ④ 体积（写盘之前拒绝）
	//
	// ⚠️ 上限**必须在类型判定之后**才算：R6 是按 kind 分档的，这时才知道用哪一档
	//    （见 spec/rules.md R6 的「判定时机」—— 提前到魔数之前就退化成单一阈值）。
	//    请求级 in.MaxBytes 仍可一次性覆盖所有档位（契约程序用它压阈值）。
	maxBytes := s.limitFor(det.Kind)
	if in.MaxBytes > 0 {
		maxBytes = in.MaxBytes
	}
	if s.rules.SizeLimit && int64(len(in.Data)) > maxBytes {
		return model.Asset{}, errs.New(errs.CodeTooLarge, map[string]any{
			"max_bytes":    maxBytes,
			"actual_bytes": len(in.Data),
		})
	}

	// ⑤ EXIF 剥离（R7）：保留字节口径，图像数据一个字节都不改。
	data := in.Data
	if s.rules.ExifStrip && det.IsImage {
		stripped, serr := StripEXIF(data, det.Mime)
		if serr != nil {
			return model.Asset{}, errs.New(errs.CodeStorageError, map[string]any{"stage": "exif"})
		}
		data = stripped
	}

	// ⑥ sha256（R8）：对「剥离 EXIF 之后、生成派生图之前」的字节计算。
	sum := ""
	if s.rules.Sha256 {
		h := sha256.Sum256(data)
		sum = hex.EncodeToString(h[:])
	}

	// ⑦ 落盘名与目录（R1）
	ext := det.Ext
	if !s.rules.ExtNormalize {
		ext = extOf(in.Filename)
		if ext == "" {
			ext = det.Ext
		}
	}
	dir := storageDir(now)
	if !s.rules.DirFormat {
		dir = strings.ReplaceAll(dir, "/", "-")
	}
	name, err := storageName(now, ext)
	if err != nil {
		return model.Asset{}, errs.New(errs.CodeStorageError, map[string]any{"stage": "naming"})
	}
	if !s.rules.ULIDName {
		name = sanitizeFilename(in.Filename, "asset") + ext
	}
	relPath := path.Join(dir, name)

	// ⑦.5 令牌的存储目录授权（auth.md §6.1）。
	//
	// ⚠️ 判定必须在这里：落盘位置是 R1 生成的（`YYYY/MM`），调用方在写请求里
	//    根本给不出这个路径 —— 所以它只能把**授权范围**作为数据传进来。
	// ⚠️ 越界用 forbidden 而不是 not_found：这次还没有资产，不存在「泄露存在性」；
	//    调用方拿到 403 才知道是令牌范围问题，而不是文件坏了。
	if !withinScope(in.ScopePrefix, relPath) {
		return model.Asset{}, errs.New(errs.CodeForbidden, map[string]any{
			"reason": "outside_scope",
		})
	}

	// ⑧ 展示名（R9）：只影响展示，不参与寻址。
	filename := sanitizeFilename(in.Filename, strings.TrimSuffix(name, path.Ext(name)))
	if !s.rules.FilenameClean {
		filename = in.Filename
	}

	// ⑨ 写盘
	if err := s.drv.Put(ctx, relPath, data); err != nil {
		return model.Asset{}, errs.New(errs.CodeStorageError, map[string]any{"stage": "put"})
	}

	// ⑩ 派生图（可能在后面异步补齐）
	asset := model.Asset{		ID:          strings.TrimSuffix(name, path.Ext(name)),
		URL:         s.publicURL(relPath),
		Filename:    filename,
		Mime:        det.Mime,
		Kind:        det.Kind,
		ByteSize:    int64(len(data)),
		SHA256:      sum,
		Folder:      folder,
		State:       model.StateReady,
		CreatedAt:   now.UTC(),
		StoragePath: relPath,
	}
	if det.Width > 0 {
		w, h := det.Width, det.Height
		asset.Width, asset.Height = &w, &h
	}
	if s.rules.KindFromMime {
		asset.Kind = kindOf(det.Mime)
	} else {
		asset.Kind = model.KindOther
	}
	if in.Alt != "" {
		alt := in.Alt
		asset.Alt = &alt
	}

	// ⑨ 派生图（D1–D4）。
	//
	// ⚠️ **D4：只对图片**。视频 / 音频直接 ready —— 不进 pending、不排队、
	//    也不留 derivative_error（「不需要」不是「失败」）。
	//    ⚠️ 不要靠 generateDerivatives 里「width<=0 ⇒ 跳过」这条副作用兜底：
	//    那是「量不到尺寸」的语义，以后给视频补尺寸解析时就会静默开始生成派生图。
	needsDerivatives := det.Kind == model.KindImage
	if s.rules.DeriveNonImage {
		// 反向控制的变异：假装「非图片也需要派生图」。
		needsDerivatives = true
	}
	mode := in.Derivatives
	if mode == "" {
		mode = s.opts.DefaultDerivatives
	}
	switch {
	case !needsDerivatives:
		asset.State = model.StateReady
	case mode == "sync":
		derivs, derr := s.generateDerivatives(ctx, asset, data, det.Mime, det.Width)
		asset.Derivatives = derivs
		if derr != nil {
			// 失败不回滚原图（derivatives.md §6）。
			asset.State = model.StateReady
			asset.DerivativeError = derivativeErrorInfo()
		}
	default:
		asset.State = model.StatePending
	}

	// ⑪ 入库
	if err := s.st.Insert(ctx, asset); err != nil {
		return model.Asset{}, errs.New(errs.CodeStorageError, map[string]any{"stage": "insert"})
	}

	if needsDerivatives && mode != "sync" {
		// ⚠️ 入队失败（队列满 / 正在停机）**不是错误**：原图已经入库，资产停在
		//    `pending` 是诚实的 —— 它就是还没生成好。补扫（sweepInterval）会再来一次，
		//    所以这里不再需要「丢弃 + 永久 pending」这种沉默的失败方式。
		if perr := s.q.push(asyncTask{asset: asset, data: data, mime: det.Mime, width: det.Width}, enqueueTimeout); perr != nil {
			s.opts.Logger.Warn("派生图入队失败，资产保持 pending（补扫会重试）",
				"asset_id", asset.ID, "err", perr)
		}
	}
	return asset, nil
}

// checkAlt 校验替代文本长度（R17）：最多 MaxAltRunes 个 rune。
//
// ⚠️ 空串合法（= 没有替代文本）；必须用 RuneCountInString 而不是 len ——
//    按字节算会把「1000 个汉字」（3000 字节）误判成超限。
// ⚠️ AltLimitDisabled 是反向控制开关，正常路径恒 false。
func (s *Service) checkAlt(alt string) error {
	if alt == "" || s.rules.AltLimitDisabled {
		return nil
	}
	n := utf8.RuneCountInString(alt)
	if n <= MaxAltRunes {
		return nil
	}
	return errs.New(errs.CodeInvalidRequest, map[string]any{
		"field":         "alt",
		"max_length":    MaxAltRunes,
		"actual_length": n,
	})
}

// generateDerivatives 生成派生图并落盘。
//
// ⚠️ 命名规则**只有这一处**（生成与删除共用）。
func (s *Service) generateDerivatives(ctx context.Context, asset model.Asset, data []byte, mime string, width int) ([]model.Derivative, error) {
	// D4：派生图**只对图片**生成。显式判 kind，不靠 width<=0 兜底（见 derivatives.md §1.1）。
	if asset.Kind != model.KindImage {
		if !s.rules.DeriveNonImage {
			return nil, nil
		}
		// 反向控制的变异：假装非图片也该有派生图 ⇒ 必然失败（没有解码器）。
		// 这条 error 会让 `video-no-derivatives` 的 derivative_error_absent 断言变红。
		return nil, fmt.Errorf("派生图只支持图片：kind=%s", asset.Kind)
	}
	if width <= 0 {
		return nil, nil
	}
	images, err := s.opts.Derive(ctx, data, mime, width)
	if err != nil {
		return nil, err
	}
	var out []model.Derivative
	for _, img := range images {
		rel := s.derivativePath(asset.StoragePath, img.Width, img.Ext)
		if err := s.drv.Put(ctx, rel, img.Data); err != nil {
			return nil, fmt.Errorf("写派生图失败: %w", err)
		}
		out = append(out, model.Derivative{
			Width:    img.Width,
			URL:      s.publicURL(rel),
			Mime:     img.Mime,
			ByteSize: int64(len(img.Data)),
		})
	}
	return out, nil
}

// derivativePath 计算派生图的相对路径：与原图同目录、同词干。
func (s *Service) derivativePath(storagePath string, width int, ext string) string {
	dir, name := path.Split(storagePath)
	stem := strings.TrimSuffix(name, path.Ext(name))
	sep := "_"
	if !s.rules.DerivativeName {
		sep = "-"
	}
	return path.Join(dir, fmt.Sprintf("%s%s%d%s", stem, sep, width, ext))
}

// derivativeStoredPaths 列出某资产**已经落盘**的派生图相对路径（删除时一并收掉）。
//
// ⚠️ 唯一来源是库里记录的 `derivatives`：URL → 相对路径。**不要**在这里按原图的
//    扩展名重算命名 —— 那会成为第二份命名规则，而 WebP 的派生图是 `.png`、原图是
//    `.webp`：重算出来的三个路径全都落空，删除接口返回 204，磁盘上却仍留着
//    320/768/1600 三个**公开可读**的文件（spec/derivatives.md §2 要求「一并收掉」）。
func (s *Service) derivativeStoredPaths(ctx context.Context, asset model.Asset) []string {
	if len(asset.Derivatives) > 0 {
		out := make([]string, 0, len(asset.Derivatives))
		for _, d := range asset.Derivatives {
			rel := s.relFromPublicURL(d.URL)
			if rel == "" {
				s.opts.Logger.Warn("派生图地址无法还原为存储路径，跳过删除",
					"asset_id", asset.ID, "url", d.URL)
				continue
			}
			out = append(out, rel)
		}
		return out
	}
	// 兜底：派生图已落盘、但还没回写库 —— 异步任务在 Put 之后、UpdateState 之前
	// 崩溃，且用户在补扫（10 分钟）之前就删了这条资产。这里只做「同目录 ＋ 同词干
	// 前缀」匹配，**不重算**档位与扩展名（那等于再引入一份命名规则）。
	// ⚠️ 非图片（R5.4 / D4 不生成派生图）不扫目录，省掉一次无意义的 List。
	if asset.Kind != model.KindImage || asset.StoragePath == "" {
		return nil
	}
	dir, name := path.Split(asset.StoragePath)
	dir = strings.TrimSuffix(dir, "/")
	if dir == "" {
		return nil
	}
	stem := strings.TrimSuffix(name, path.Ext(name)) + "_"
	files, err := s.drv.List(ctx, dir)
	if err != nil {
		s.opts.Logger.Warn("删除派生图失败：列目录", "asset_id", asset.ID, "dir", dir, "err", err)
		return nil
	}
	out := make([]string, 0, len(files))
	for _, rel := range files {
		if strings.HasPrefix(path.Base(rel), stem) {
			out = append(out, rel)
		}
	}
	return out
}

// relFromPublicURL 把资产 URL 还原成存储相对路径（只剥前缀，不猜文件名）。
//
// ⚠️ `derivatives` 列里存的是**生成当时**的 URL（资产本身的 URL 是读时按当前前缀
//    重拼的，派生图不是）⇒ 这里同时认当前前缀与契约默认前缀，避免改过 public prefix
//    的部署在删除时一个都还原不出来。绝对地址（R12 变异 / 老数据）只取路径部分。
func (s *Service) relFromPublicURL(raw string) string {
	if raw == "" {
		return ""
	}
	u := raw
	if i := strings.Index(u, "://"); i >= 0 {
		if parsed, err := url.Parse(u); err == nil {
			u = parsed.Path
		} else if j := strings.Index(u[i+3:], "/"); j >= 0 {
			u = u[i+3+j:]
		} else {
			return ""
		}
	}
	for _, prefix := range []string{s.opts.PublicPrefix, DefaultPublicPrefix} {
		if !strings.HasPrefix(u, prefix) {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(u, prefix), "/")
		// 防御：只接受干净的存储相对路径（与 storage.resolve 的口径一致）。
		if rel == "" || strings.Contains(rel, "..") || strings.ContainsAny(rel, "\\:") {
			return ""
		}
		return rel
	}
	return ""
}

// publicURL 把内部路径变成对外的相对 URL（R12：不存域名）。
func (s *Service) publicURL(relPath string) string {
	if !s.rules.RelativeURL {
		// 反向控制的变异：返回绝对地址（违反 R12）。
		return "https://cdn.example.com" + s.opts.PublicPrefix + relPath
	}
	return s.opts.PublicPrefix + relPath
}

// derivativeErrorInfo 造「派生图失败」的记录（同步 / 异步两条路径共用）。
//
// ⚠️ code 与文案只有 errs 一处：两条路径各自硬编码时，改契约文案不会同步到这里，
//    库里写出的 `derivative_error.message` 就会与其它错误响应不一致。
func derivativeErrorInfo() *model.ErrorInfo {
	e := errs.New(errs.CodeDerivativeFailed, nil)
	return &model.ErrorInfo{Code: string(e.Code), Message: e.Message}
}

// runAsyncTask 处理一次异步派生图任务。
//
// ⚠️ 上下文由**这里**造，不用调用方的：worker 往往是在停机路径上跑完队列的，
//    那时调用方的 ctx 早已取消 ⇒ 用它会连「把状态写回库」都失败，
//    资产就永远停在 pending（这正是旧实现的毛病）。
func (s *Service) runAsyncTask(task asyncTask) {
	defer s.q.finish(task.asset.ID)
	ctx, cancel := context.WithTimeout(context.Background(), taskTimeout)
	defer cancel()

	derivs, derr := s.generateDerivatives(ctx, task.asset, task.data, task.mime, task.width)
	updated := task.asset
	updated.State = model.StateReady
	if derr != nil {
		// 失败不回滚原图。
		updated.DerivativeError = derivativeErrorInfo()
		s.opts.Logger.Error("派生图生成失败", "asset_id", task.asset.ID, "err", derr)
	} else {
		updated.Derivatives = derivs
	}
	if sw, ok := s.st.(store.StateWriter); ok {
		if err := sw.UpdateState(ctx, updated.ID, updated.State, updated.Derivatives, updated.DerivativeError); err != nil {
			s.opts.Logger.Error("回写派生图状态失败", "asset_id", updated.ID, "err", err)
		}
	}
}

// List 列资产。
func (s *Service) List(ctx context.Context, f model.ListFilter) (model.AssetList, error) {
	// R15：cursor 与 offset **二选一**；同时出现 ⇒ invalid_request。
	//
	// ⚠️ 这条判定放在 service 而不是 httpapi：`ListAllowCursorOffset` 是契约开关，
	// 必须在 service 层被真正读取，否则 -mutations 的 `list-offset-cursor-conflict`
	// 反证不成立（关掉等于没关）。
	if !s.rules.ListAllowCursorOffset && f.Cursor != "" && f.OffsetSet {
		return model.AssetList{}, folderError(ReasonCursorOffsetConflict)
	}
	if s.rules.ListIgnoreOffset {
		// 反向控制的变异：offset 当 0（返回首页）。
		f.Offset, f.OffsetSet = 0, false
	}
	// R15（v0.6.0）：排序参数收敛成白名单枚举。
	//
	// ⚠️ 判定同样放 service 而不是 httpapi：`ListSortInvalidFallback` 等开关
	// 必须在 service 层被真正读取，否则 -mutations 的排序反证不成立。
	sortKey, orderBy, serr := s.normalizeSort(f.Sort, f.Order)
	if serr != nil {
		return model.AssetList{}, serr
	}
	// R15：游标编码的是 `created_at DESC` 下的位置 ⇒ 自定义排序配 cursor 必须拒绝。
	// ⚠️ 这里用**收敛后的请求值**判定（变异开关只影响最终 ORDER BY，不影响冲突语义），
	// 否则 `ListSortIgnored` 会把 `list-sort-cursor-conflict` 一起带红 —— 那就不是「恰好」了。
	if !s.rules.ListSortAllowCursor && f.Cursor != "" &&
		(sortKey != model.SortCreatedAt || orderBy != model.OrderDesc) {
		return model.AssetList{}, folderError(ReasonSortCursorConflict)
	}
	if s.rules.ListSortIgnored {
		// 反向控制的变异：sort 当缺省。
		sortKey = model.SortCreatedAt
	}
	if s.rules.ListOrderIgnored {
		// 反向控制的变异：order 当缺省。
		orderBy = model.OrderDesc
	}
	f.Sort, f.Order = sortKey, orderBy
	// folder 三档语义由指针表达（nil / "" / "a/b"），这里只做 R13 规范化。
	if f.Folder != nil {
		norm, err := s.normalizeFolder(*f.Folder)
		if err != nil {
			return model.AssetList{}, err
		}
		f.Folder = &norm
	}
	if !s.rules.KeywordSearch {
		f.Query = ""
	}
	// R3 的筛选口径：多值之间是「或」。
	//
	// 反向控制的变异：关掉 KindMulti ⇒ 只取第一个取值 ⇒
	// `kind=video,audio` 会少一半结果，`list-kinds-union` 的 total 断言变红。
	if !s.rules.KindMulti && len(f.Kinds) > 1 {
		f.Kinds = f.Kinds[:1]
	}
	items, total, next, err := s.st.List(ctx, f)
	if err != nil {
		// cursor 解不开是**调用方输入错误**（errors.md §2「分页参数非法」）⇒ 400，
		// 不是 500 storage_error：后者会让面板按「可重试」无限重发同一个坏游标。
		if errors.Is(err, store.ErrInvalidCursor) {
			return model.AssetList{}, errs.New(errs.CodeInvalidRequest, map[string]any{
				"field": "cursor",
			})
		}
		return model.AssetList{}, errs.New(errs.CodeStorageError, nil)
	}
	if items == nil {
		items = []model.Asset{}
	}
	// URL 不入库（部署方前缀可能变）⇒ 读出来时按当前前缀重新拼。
	for i := range items {
		items[i].URL = s.publicURL(items[i].StoragePath)
	}
	return model.AssetList{Items: items, Total: total, NextCursor: next}, nil
}

// normalizeSort 把请求里的 sort/order 收敛成白名单枚举（R15 / v0.6.0）。
//
// 空串 = 缺省（`created_at` / `desc`）。白名单外 ⇒ `invalid_request` ＋ `detail.field`
// （指明是哪个参数非法），**不静默回退默认值** —— 拼错 `sort=sise` 却拿到
// 「看起来正常」的列表，比直接报错更难查。
func (s *Service) normalizeSort(rawSort, rawOrder string) (string, string, error) {
	sortKey, orderBy := rawSort, rawOrder
	if sortKey == "" {
		sortKey = model.SortCreatedAt
	}
	if orderBy == "" {
		orderBy = model.OrderDesc
	}
	validSort := sortKey == model.SortCreatedAt ||
		sortKey == model.SortFilename || sortKey == model.SortByteSize
	validOrder := orderBy == model.OrderAsc || orderBy == model.OrderDesc
	if s.rules.ListSortInvalidFallback {
		// 反向控制的变异：非法值静默回退缺省。
		if !validSort {
			sortKey = model.SortCreatedAt
		}
		if !validOrder {
			orderBy = model.OrderDesc
		}
		return sortKey, orderBy, nil
	}
	if !validSort {
		return "", "", errs.New(errs.CodeInvalidRequest, map[string]any{"field": "sort"})
	}
	if !validOrder {
		return "", "", errs.New(errs.CodeInvalidRequest, map[string]any{"field": "order"})
	}
	return sortKey, orderBy, nil
}

// Get 取资产详情。
func (s *Service) Get(ctx context.Context, id string) (model.Asset, error) {
	a, err := s.st.Get(ctx, id)
	if err != nil {
		return model.Asset{}, errs.New(errs.CodeNotFound, nil)
	}
	a.URL = s.publicURL(a.StoragePath)
	return a, nil
}

// Patch 改展示名 / alt / 所属素材文件夹。
//
// ⚠️ 改名**不改寻址**（R2）；改 folder 也不改 —— folder 是**逻辑归类**（R13）：
// storage_path 与 url 都保持原样，已发布内容不会失效。
//
// ⚠️ folder 是**移动**：目标必须已存在 ⇒ 否则 `invalid_request`
// （`detail.reason = folder_not_found`）。与上传的「隐式创建」刻意不同 ——
// 上传是一次新写入，移动是改既有记录，移到一个拼错的目录应当报错而不是悄悄造空目录。
// 空串 = 移到根（根恒存在）。
func (s *Service) Patch(ctx context.Context, id string, filename *string, alt *string, folder *string) (model.Asset, error) {
	current, err := s.st.Get(ctx, id)
	if err != nil {
		return model.Asset{}, errs.New(errs.CodeNotFound, nil)
	}
	// R17：alt 超限在动库之前拒掉（与上传同一条口径）。
	if alt != nil {
		if err := s.checkAlt(*alt); err != nil {
			return model.Asset{}, err
		}
	}
	newFilename := current.Filename
	if filename != nil {
		if s.rules.FilenameClean {
			newFilename = sanitizeFilename(*filename, current.Filename)
		} else {
			newFilename = *filename
		}
	}
	var newFolder *string
	if folder != nil {
		norm, ferr := s.normalizeFolder(*folder)
		if ferr != nil {
			return model.Asset{}, ferr
		}
		if norm != "" {
			exists, eerr := s.st.FolderExists(ctx, norm)
			if eerr != nil {
				return model.Asset{}, errs.New(errs.CodeStorageError, nil)
			}
			if !exists {
				return model.Asset{}, folderError(ReasonFolderNotFound)
			}
		}
		newFolder = &norm
	}
	updated, err := s.st.UpdateMeta(ctx, id, &newFilename, alt, newFolder)
	if err != nil {
		return model.Asset{}, errs.New(errs.CodeStorageError, nil)
	}
	// URL 不入库 ⇒ 按当前公开前缀重拼。
	updated.URL = s.publicURL(updated.StoragePath)
	if !s.rules.RenameKeepsURL {
		// 反向控制的变异：改名连寻址一起改了（违反 R2）。
		dir, oldName := path.Split(current.StoragePath)
		stem := strings.TrimSuffix(oldName, path.Ext(oldName))
		ext := path.Ext(oldName)
		newStem := strings.TrimSuffix(sanitizeFilename(newFilename, stem), path.Ext(sanitizeFilename(newFilename, stem)))
		updated.StoragePath = path.Join(dir, newStem+ext)
		updated.URL = s.publicURL(updated.StoragePath)
	}
	return updated, nil
}

// Delete 删资产：原图 ＋ 派生图一并收掉，元数据行删除。
func (s *Service) Delete(ctx context.Context, id string) error {
	current, err := s.st.Get(ctx, id)
	if err != nil {
		return errs.New(errs.CodeNotFound, nil)
	}
	for _, rel := range s.derivativeStoredPaths(ctx, current) {
		if derr := s.drv.Delete(ctx, rel); derr != nil {
			s.opts.Logger.Warn("删除派生图失败", "rel", rel, "err", derr)
		}
	}
	if derr := s.drv.Delete(ctx, current.StoragePath); derr != nil {
		return errs.New(errs.CodeStorageError, nil)
	}
	if derr := s.st.Delete(ctx, id); derr != nil {
		return errs.New(errs.CodeStorageError, nil)
	}
	return nil
}

// ---------------------------------------------------------------------------
// 素材文件夹（R13 / R14 / R16）
// ---------------------------------------------------------------------------

// normalizeFolder 是 R13 规范化的**唯一入口**（Upload / Patch / List / 文件夹端点都走它）。
//
// ⚠️ 它包一层 `FolderNormalizeDisabled`：那条规则是反向控制开关，
// 只有 service 读得到 ⇒ 规范化不能散落在 httpapi 里（否则开关关掉也证伪不了）。
func (s *Service) normalizeFolder(raw string) (string, error) {
	if s.rules.FolderNormalizeDisabled {
		return raw, nil
	}
	return NormalizeFolder(raw)
}

// withinScope 判断生成的存储路径是否落在令牌授权的目录前缀内。
//
// ⚠️ 判定本身在 pathscope 里（唯一实现）。这里只是把 UploadInput 的字段喂进去：
//    前缀为空 = 不受限；边界按路径段算（`2026/1` 不放行 `2026/11/...`）。
func withinScope(prefix, relPath string) bool { return pathscope.Within(prefix, relPath) }

// CreateFolder 创建素材文件夹（R14）：幂等 ＋ 隐式建祖先。
//
// 返回规范化后的路径与「这一次是否真的创建了」。已存在 ⇒ created=false，
// **不是** 409 —— 宿主的上传流程会把「目录已存在」当正常路径。
func (s *Service) CreateFolder(ctx context.Context, raw string) (string, bool, error) {
	path, err := s.normalizeFolder(raw)
	if err != nil {
		return "", false, err
	}
	if path == "" {
		// 根不是可创建对象（空串 = 不属于任何文件夹）⇒ 幂等地返回 created=false。
		return "", false, nil
	}
	created, cerr := s.st.EnsureFolder(ctx, path)
	if cerr != nil {
		return "", false, errs.New(errs.CodeStorageError, map[string]any{"stage": "folder"})
	}
	if s.rules.FolderCreateNotIdempotent {
		created = true
	}
	return path, created, nil
}

// DeleteFolder 删除**空**文件夹（R14）。
//
// 有直属资产或有任何子文件夹 ⇒ `folder_not_empty`（409）。⚠️ **不做级联删除**：
// 引用检查属宿主（auth.md §6），服务看不见引用。
func (s *Service) DeleteFolder(ctx context.Context, raw string) error {
	path, err := s.normalizeFolder(raw)
	if err != nil {
		return err
	}
	if path == "" {
		// 根删不掉：它不是 folders 表里的记录。
		return folderError(ReasonFolderInvalidPath)
	}
	derr := s.st.DeleteFolder(ctx, path)
	if derr == nil {
		return nil
	}
	if de, ok := errs.As(derr); ok {
		if de.Code == errs.CodeFolderNotEmpty && s.rules.FolderDeleteAllowNonEmpty {
			// 反向控制的变异：允许删非空 ⇒ 只删文件夹行（资产留着，成了无归属的
			// folder 值）。正常路径永远不会走到这里。
			if ferr := s.st.ForceDeleteFolder(ctx, path); ferr != nil {
				return errs.New(errs.CodeStorageError, nil)
			}
			return nil
		}
		// folder_not_empty 等契约错误原样透出（HTTP 层按 code 定状态码）。
		return de
	}
	if errors.Is(derr, store.ErrNotFound) {
		return errs.New(errs.CodeNotFound, nil)
	}
	return errs.New(errs.CodeStorageError, nil)
}

// ListFolders 列 parent 的**直接**子文件夹（R16）。
//
// kind 给了 ⇒ 只返回「子树内存在匹配资产」的文件夹，asset_count 按子树口径只数匹配的；
// 未给 ⇒ 返回全部直接子级，asset_count 是子树总数。
func (s *Service) ListFolders(ctx context.Context, parent string, kinds []string, limit int) (model.FolderList, error) {
	norm, err := s.normalizeFolder(parent)
	if err != nil {
		return model.FolderList{}, err
	}
	ks := kinds
	if s.rules.FolderCountAllKinds {
		// 反向控制的变异：计数忽略 kind（既不过滤也不区分类型）。
		ks = nil
	}
	list, lerr := s.st.ListFolders(ctx, norm, ks, limit)
	if lerr != nil {
		return model.FolderList{}, errs.New(errs.CodeStorageError, nil)
	}
	if list.Items == nil {
		list.Items = []model.Folder{}
	}
	return list, nil
}
