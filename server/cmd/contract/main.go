// Command contract 跑契约测试向量（spec/testdata/cases.json）。
//
// 它是「spec 能不能被实现」的验证器：
//
//	默认模式    —— 跑全部用例，每用例独立干净环境（空库 ＋ 空存储），全绿才算过（A1）。
//	--mutations —— 反向控制：逐条关掉某条规则，看**恰好**哪些用例会红（A2）。
//
// 用例从当前目录向上找 spec/testdata/cases.json（可用 -cases 覆盖）。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gitee.com/juzee_admin/weave-asset/server/errs"
	"gitee.com/juzee_admin/weave-asset/server/media"
	"gitee.com/juzee_admin/weave-asset/server/model"
	"gitee.com/juzee_admin/weave-asset/server/storage"
	"gitee.com/juzee_admin/weave-asset/server/store"
)

func main() {
	var (
		casesPath = flag.String("cases", "", "cases.json 路径（默认向上找 spec/testdata/cases.json）")
		mutations = flag.Bool("mutations", false, "跑反向控制矩阵（A2）")
		verbose   = flag.Bool("v", false, "打印每个用例的断言明细")
	)
	flag.Parse()

	path, dataDir, err := locateCases(*casesPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "找不到契约向量: %v\n", err)
		os.Exit(2)
	}
	cases, err := loadCases(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "读契约向量失败: %v\n", err)
		os.Exit(2)
	}
	fmt.Printf("契约向量: %s（%d 个用例）\n\n", path, len(cases))

	if *mutations {
		os.Exit(runMutations(cases, dataDir))
	}
	os.Exit(runCases(cases, dataDir, *verbose))
}

// locateCases 找 cases.json，并返回样本所在目录。
func locateCases(explicit string) (string, string, error) {
	var path string
	if explicit != "" {
		path = explicit
	} else {
		dir, err := os.Getwd()
		if err != nil {
			return "", "", err
		}
		for {
			candidate := filepath.Join(dir, "spec", "testdata", "cases.json")
			if _, err := os.Stat(candidate); err == nil {
				path = candidate
				break
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				return "", "", errors.New("向上找不到 spec/testdata/cases.json")
			}
			dir = parent
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", "", err
	}
	return abs, filepath.Dir(abs), nil
}

// testCase 是一条契约向量。
type testCase struct {
	ID      string       `json:"id"`
	Covers  []string     `json:"covers"`
	Decider string       `json:"decider"`
	Why     string       `json:"why"`
	// Limits 是**本用例专属**的体积分档配置（R6）：key = kind，value = 字节上限。
	//
	// ⚠️ 它与 upload 的 `max_bytes` 不是一回事：
	//   - `limits` 改的是**服务配置**（Options.MaxBytesByKind），用来证明「按 kind 选档」；
	//   - `max_bytes` 是**请求级覆盖**（UploadInput.MaxBytes），对所有 kind 生效，
	//     只用来把某个用例的阈值压低，避免造 20 MB 大文件。
	Limits  map[string]int64 `json:"limits"`
	Uploads []uploadSpec     `json:"uploads"`
	Then    []thenSpec       `json:"then"`
}

type uploadSpec struct {
	File          string      `json:"file"`
	SubmittedName string      `json:"submitted_filename"`
	Alt           string      `json:"alt"`
	// Folder 是上传的目标素材文件夹（R14：不存在时隐式创建）。
	Folder      string      `json:"folder"`
	MaxBytes    int64       `json:"max_bytes"`
	Derivatives string      `json:"derivatives"`
	Expect      expectation `json:"expect"`
}

type thenSpec struct {
	Op     string      `json:"op"`
	Body   patchBody   `json:"body"`
	Query  string      `json:"q"`
	Kind   string      `json:"kind"`
	Prefix string      `json:"prefix"`
	// Folder 是列表的文件夹过滤（R13 三档语义）。
	// ⚠️ 用指针才能区分「不传」与「空串」—— 后者表示**只要根**。
	Folder *string `json:"folder"`
	// Path 是文件夹操作的路径（创建 / 删除）。
	Path string `json:"path"`
	// Parent 是列文件夹的父级（缺省 = 根）。
	Parent string `json:"parent"`
	Cursor string `json:"cursor"`
	Offset *int   `json:"offset"`
	Limit  int    `json:"limit"`
	// Sort / Order 是排序请求参数（R15 / v0.6.0）。原样透传给领域层，
	// 白名单校验与 cursor 互斥都在 service 层（契约开关所在处）。
	Sort   string      `json:"sort"`
	Order  string      `json:"order"`
	Expect expectation `json:"expect"`
}

type patchBody struct {
	Filename *string `json:"filename"`
	Alt      *string `json:"alt"`
	// Folder 是移动的目标（R14）；`""` = 移到根，缺省 = 不动。
	Folder *string `json:"folder"`
}

// expectedDerivative 是对一条派生图的期望。
type expectedDerivative struct {
	Width      int    `json:"width"`
	URLPattern string `json:"url_pattern"`
}

// expectation 是一个用例的断言集合。
type expectation struct {
	Accepted           *bool                `json:"accepted"`
	Code               string               `json:"code"`
	Kind               string               `json:"kind"`
	Mime               string               `json:"mime"`
	Width              *int                 `json:"width"`
	Height             *int                 `json:"height"`
	Filename           string               `json:"filename"`
	URLStartsWith      string               `json:"url_starts_with"`
	URLHasNoHost       *bool                `json:"url_has_no_host"`
	StorageNamePattern string               `json:"storage_name_pattern"`
	StorageDirPattern  string               `json:"storage_dir_pattern"`
	SHA256Present      *bool                `json:"sha256_present"`
	EXIFPresentAfter   *bool                `json:"exif_present_after"`
	GPSAbsent          *bool                `json:"gps_absent"`
	DecodableAfter     *bool                `json:"decodable_after"`
	PixelBytesIdentic  *bool                `json:"pixel_bytes_identical"`
	// StoredBytesIdentical 断言「落盘字节与上传字节逐字节相同」（R7 只对图片剥离 ⇒
	// 视频/音频必须原样存储）。与 pixel_bytes_identical 的区别：那个比对的是**图像数据段**。
	StoredBytesIdentical *bool `json:"stored_bytes_identical"`
	// State 断言资产状态（pending / ready / failed）。D4 要证明视频直接 ready。
	State string `json:"state"`
	// DerivativeErrorAbsent 断言没有 derivative_error（「不需要派生图」不是「失败」）。
	DerivativeErrorAbsent *bool                `json:"derivative_error_absent"`
	URLUnchanged          *bool                `json:"url_unchanged"`
	Total                 *int                 `json:"total"`
	Derivatives           []expectedDerivative `json:"derivatives"`
	DerivativeCount       *int                 `json:"derivative_count"`
	// ── v0.5.0：素材文件夹与偏移分页 ──────────────────────────
	//
	// Folder 断言资产所属的逻辑文件夹（R13/R14）。指针：`""` 断言「在根」。
	Folder *string `json:"folder"`
	// ItemCount 断言列表返回的条数（分页切片）。
	ItemCount *int `json:"item_count"`
	// Created 断言创建文件夹是否**真的**创建了（R14 幂等）。
	Created *bool `json:"created"`
	// Reason 断言错误体的 `detail.reason`（R13/R15 的细分原因）。
	Reason string `json:"reason"`
	// StoragePathUnchanged 断言移动只改 folder、不动落盘位置（R14/R2）。
	StoragePathUnchanged *bool `json:"storage_path_unchanged"`
	// Folders 断言 `/folders` 的返回（R16）。
	Folders []expectedFolder `json:"folders"`
	// ── v0.6.0：排序 ──────────────────────────────────────────
	//
	// Filenames 断言 list 返回的 **filename 序列**（R15 排序的唯一可移植断言面）。
	// ⚠️ 只断序列、不断 ULID / created_at：那些是实现细节，写成期望会把用例焊死。
	Filenames []string `json:"filenames"`
	// NextCursorAbsent 断言这次列表**没有**发出 `next_cursor`（R15 / v0.6.1）。
	//
	// 游标编码的是 `created_at DESC` 下的位置 ⇒ 自定义排序下客户端拿到它也送不回来
	// （会被 `sort_cursor_conflict` 拒）。发一个自己会拒的值比不发更难查 ⇒
	// 只有缺省排序才发。指针：`true` 断「为空」、`false` 断「非空」。
	NextCursorAbsent *bool `json:"next_cursor_absent"`
	// Field 断言错误体的 `detail.field`（用来区分「哪个参数非法」）。
	Field string `json:"field"`
}

// expectedFolder 是对 `/folders` 一项的期望。
type expectedFolder struct {
	Path        string `json:"path"`
	AssetCount  *int   `json:"asset_count"`
	FolderCount *int   `json:"folder_count"`
}

func loadCases(path string) ([]testCase, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		SpecVersion string     `json:"spec_version"`
		Cases       []testCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	return doc.Cases, nil
}

// runCases 跑全部用例。
func runCases(cases []testCase, dataDir string, verbose bool) int {
	failed := 0
	for _, tc := range cases {
		res := runCase(context.Background(), tc, dataDir, nil)
		status := "PASS"
		if !res.ok {
			status = "FAIL"
			failed++
		}
		fmt.Printf("%-4s %-34s decider=%-5s covers=%v\n", status, tc.ID, tc.Decider, tc.Covers)
		if !res.ok {
			for _, f := range res.failures {
				fmt.Printf("       ↳ %s\n", f)
			}
		} else if verbose {
			for _, f := range res.notes {
				fmt.Printf("       · %s\n", f)
			}
		}
	}
	fmt.Printf("\n结果: %d 个用例，%d 通过，%d 失败\n", len(cases), len(cases)-failed, failed)
	if failed > 0 {
		return 1
	}
	return 0
}

// caseResult 是一个用例的执行结果。
type caseResult struct {
	ok       bool
	failures []string
	notes    []string
}

// runCase 在**干净环境**（空库 ＋ 空存储）里独立跑一个用例。
func runCase(ctx context.Context, tc testCase, dataDir string, rules *media.Rules) caseResult {
	res := caseResult{ok: true}
	fail := func(format string, args ...any) {
		res.ok = false
		res.failures = append(res.failures, fmt.Sprintf(format, args...))
	}

	dir, err := os.MkdirTemp("", "weave-asset-case-")
	if err != nil {
		fail("建临时目录失败: %v", err)
		return res
	}
	defer os.RemoveAll(dir)

	st, err := store.OpenSQLite(ctx, filepath.Join(dir, "meta.db"))
	if err != nil {
		fail("开库失败: %v", err)
		return res
	}
	defer st.Close()

	drv, err := storage.NewLocalDisk(filepath.Join(dir, "media"))
	if err != nil {
		fail("建存储根失败: %v", err)
		return res
	}

	svc := media.New(st, drv, media.Options{
		PublicPrefix: "/media/",
		Rules:        rules,
		// R6 的分档：用例可以通过 `limits` 给某个 kind 单独设上限。
		MaxBytesByKind: tc.Limits,
		// ⚠️ 注入严格递增时钟：`created_at` 必须可区分，否则「默认序 = 创建倒序」
		//    在两次上传撞进同一时钟粒度时会退化成 id 排序（见 clock.go 的说明）。
		Now: newStepClock().Next,
	})

	var last model.Asset
	var haveLast bool

	for i, up := range tc.Uploads {
		raw, err := os.ReadFile(filepath.Join(dataDir, up.File))
		if err != nil {
			fail("读样本 %s 失败: %v", up.File, err)
			continue
		}
		in := model.UploadInput{
			Filename:    up.SubmittedName,
			Alt:         up.Alt,
			Folder:      up.Folder,
			Data:        raw,
			MaxBytes:    up.MaxBytes,
			Derivatives: up.Derivatives,
		}
		asset, uerr := svc.Upload(ctx, in)
		exp := up.Expect

		if exp.Accepted != nil && !*exp.Accepted {
			// 期望被拒。
			if uerr == nil {
				fail("上传 %d（%s）：期望被拒（%s），实际被接受", i, up.File, exp.Code)
				continue
			}
			var e *errs.Error
			if !errors.As(uerr, &e) {
				fail("上传 %d（%s）：期望错误码 %s，实际是普通错误: %v", i, up.File, exp.Code, uerr)
				continue
			}
			if string(e.Code) != exp.Code {
				fail("上传 %d（%s）：期望错误码 %s，实际 %s", i, up.File, exp.Code, e.Code)
			}
			// detail.field 用来锁「哪个参数非法」（R17 的 alt；R6 之外的字段类错误）。
			if exp.Field != "" {
				got, _ := e.Detail["field"].(string)
				if got != exp.Field {
					fail("上传 %d（%s）：期望 detail.field=%q，实际 %q", i, up.File, exp.Field, got)
				}
			}
			// 被拒 ⇒ 不应留下任何记录。
			items, total, _, lerr := st.List(ctx, model.ListFilter{Limit: 200})
			if lerr == nil && total != 0 {
				fail("上传 %d（%s）：被拒后库里仍有 %d 条记录", i, up.File, total)
			}
			_ = items
			continue
		}

		if uerr != nil {
			fail("上传 %d（%s）：期望接受，实际失败: %v", i, up.File, uerr)
			continue
		}
		last, haveLast = asset, true

		// —— 字段断言 ——
		if exp.Kind != "" && string(asset.Kind) != exp.Kind {
			fail("上传 %d：kind 期望 %s，实际 %s", i, exp.Kind, asset.Kind)
		}
		if exp.Mime != "" && asset.Mime != exp.Mime {
			fail("上传 %d：mime 期望 %s，实际 %s", i, exp.Mime, asset.Mime)
		}
		if exp.Width != nil {
			if asset.Width == nil || *asset.Width != *exp.Width {
				fail("上传 %d：width 期望 %d，实际 %v", i, *exp.Width, asset.Width)
			}
		}
		if exp.Height != nil {
			if asset.Height == nil || *asset.Height != *exp.Height {
				fail("上传 %d：height 期望 %d，实际 %v", i, *exp.Height, asset.Height)
			}
		}
		if exp.Filename != "" && asset.Filename != exp.Filename {
			fail("上传 %d：filename 期望 %q，实际 %q", i, exp.Filename, asset.Filename)
		}
		if exp.Folder != nil && asset.Folder != *exp.Folder {
			fail("上传 %d：folder 期望 %q，实际 %q", i, *exp.Folder, asset.Folder)
		}
		if exp.URLStartsWith != "" && !strings.HasPrefix(asset.URL, exp.URLStartsWith) {
			fail("上传 %d：url 期望以 %q 开头，实际 %q", i, exp.URLStartsWith, asset.URL)
		}
		if exp.URLHasNoHost != nil {
			hasHost := strings.Contains(asset.URL, "://") || strings.HasPrefix(asset.URL, "//")
			if hasHost == *exp.URLHasNoHost {
				fail("上传 %d：url_has_no_host 期望 %v，实际 url=%q", i, *exp.URLHasNoHost, asset.URL)
			}
		}
		if exp.StorageNamePattern != "" {
			name := filepath.Base(asset.StoragePath)
			re, rerr := regexp.Compile(exp.StorageNamePattern)
			if rerr != nil {
				fail("上传 %d：storage_name_pattern 不是合法正则: %v", i, rerr)
			} else if !re.MatchString(name) {
				fail("上传 %d：落盘名 %q 不匹配 %s", i, name, exp.StorageNamePattern)
			}
		}
		if exp.StorageDirPattern != "" {
			dir := filepath.ToSlash(filepath.Dir(asset.StoragePath))
			re, rerr := regexp.Compile(exp.StorageDirPattern)
			if rerr != nil {
				fail("上传 %d：storage_dir_pattern 不是合法正则: %v", i, rerr)
			} else if !re.MatchString(dir) {
				fail("上传 %d：落盘目录 %q 不匹配 %s", i, dir, exp.StorageDirPattern)
			}
		}
		if exp.SHA256Present != nil {
			has := asset.SHA256 != ""
			if has != *exp.SHA256Present {
				fail("上传 %d：sha256_present 期望 %v，实际 %v", i, *exp.SHA256Present, has)
			}
		}
		if exp.URLUnchanged != nil {
			fail("上传 %d：url_unchanged 只在 then 里断言", i)
		}

		// —— 存储层断言 ——
		stored, gerr := storage.ReadAll(ctx, drv, asset.StoragePath)
		if gerr != nil {
			fail("上传 %d：读回落盘文件失败: %v", i, gerr)
			continue
		}
		if exp.EXIFPresentAfter != nil {
			has := media.ContainsEXIF(stored, asset.Mime)
			if has != *exp.EXIFPresentAfter {
				fail("上传 %d：exif_present_after 期望 %v，实际 %v", i, *exp.EXIFPresentAfter, has)
			}
		}
		if exp.GPSAbsent != nil {
			has := media.ContainsEXIF(stored, asset.Mime)
			if has == *exp.GPSAbsent {
				fail("上传 %d：gps_absent 期望 %v（存储字节里仍有 EXIF）", i, *exp.GPSAbsent)
			}
		}
		if exp.DecodableAfter != nil {
			ok := decodable(stored, asset.Mime)
			if ok != *exp.DecodableAfter {
				fail("上传 %d：decodable_after 期望 %v，实际 %v", i, *exp.DecodableAfter, ok)
			}
		}
		if exp.PixelBytesIdentic != nil {
			before := media.ImageDataOf(raw, asset.Mime)
			after := media.ImageDataOf(stored, asset.Mime)
			same := before != nil && after != nil && string(before) == string(after)
			if same != *exp.PixelBytesIdentic {
				fail("上传 %d：pixel_bytes_identical 期望 %v，实际 %v（剥离 EXIF 后图像数据变了）", i, *exp.PixelBytesIdentic, same)
			}
		}
		if exp.StoredBytesIdentical != nil {
			same := string(stored) == string(raw)
			if same != *exp.StoredBytesIdentical {
				fail("上传 %d：stored_bytes_identical 期望 %v，实际 %v（落盘 %d 字节 vs 上传 %d 字节）",
					i, *exp.StoredBytesIdentical, same, len(stored), len(raw))
			}
		}
		if exp.State != "" && string(asset.State) != exp.State {
			fail("上传 %d：state 期望 %s，实际 %s", i, exp.State, asset.State)
		}
		if exp.DerivativeErrorAbsent != nil {
			absent := asset.DerivativeError == nil
			if absent != *exp.DerivativeErrorAbsent {
				fail("上传 %d：derivative_error_absent 期望 %v，实际 %v（%v）",
					i, *exp.DerivativeErrorAbsent, absent, asset.DerivativeError)
			}
		}

		// —— 派生图断言 ——
		if exp.DerivativeCount != nil {
			if len(asset.Derivatives) != *exp.DerivativeCount {
				fail("上传 %d：derivative_count 期望 %d，实际 %d（%v）", i, *exp.DerivativeCount, len(asset.Derivatives), widths(asset.Derivatives))
			}
		}
		for _, want := range exp.Derivatives {
			var got *model.Derivative
			for idx := range asset.Derivatives {
				if asset.Derivatives[idx].Width == want.Width {
					got = &asset.Derivatives[idx]
					break
				}
			}
			if got == nil {
				fail("上传 %d：缺少 %d 档派生图（现有 %v）", i, want.Width, widths(asset.Derivatives))
				continue
			}
			if want.URLPattern != "" {
				re, rerr := regexp.Compile(want.URLPattern)
				if rerr != nil {
					fail("上传 %d：url_pattern 不是合法正则: %v", i, rerr)
				} else if !re.MatchString(got.URL) {
					fail("上传 %d：%d 档派生图 url %q 不匹配 %s", i, want.Width, got.URL, want.URLPattern)
				}
			}
		}
	}

	// —— then 步骤 ——
	for i, op := range tc.Then {
		label := fmt.Sprintf("then %d（%s）", i, op.Op)
		switch op.Op {
		case "patch":
			if !haveLast {
				fail("then %d：没有可改的资产", i)
				continue
			}
			beforeURL, beforeStorage := last.URL, last.StoragePath
			asset, perr := svc.Patch(ctx, last.ID, op.Body.Filename, op.Body.Alt, op.Body.Folder)
			if !assertOutcome(fail, label, perr, op.Expect) {
				continue
			}
			last = asset
			if op.Expect.Filename != "" && asset.Filename != op.Expect.Filename {
				fail("then %d：filename 期望 %q，实际 %q", i, op.Expect.Filename, asset.Filename)
			}
			if op.Expect.Folder != nil && asset.Folder != *op.Expect.Folder {
				fail("then %d：folder 期望 %q，实际 %q", i, *op.Expect.Folder, asset.Folder)
			}
			if op.Expect.URLUnchanged != nil {
				same := asset.URL == beforeURL
				if same != *op.Expect.URLUnchanged {
					fail("then %d：url_unchanged 期望 %v，实际 %v（改前 %q，改后 %q）", i, *op.Expect.URLUnchanged, same, beforeURL, asset.URL)
				}
			}
			if op.Expect.StoragePathUnchanged != nil {
				same := asset.StoragePath == beforeStorage
				if same != *op.Expect.StoragePathUnchanged {
					fail("then %d：storage_path_unchanged 期望 %v，实际 %v（改前 %q，改后 %q）", i, *op.Expect.StoragePathUnchanged, same, beforeStorage, asset.StoragePath)
				}
			}
		case "list":
			filter := model.ListFilter{
				Query:  op.Query,
				Kinds:  splitKinds(op.Kind),
				Prefix: op.Prefix,
				// ⚠️ 指针原样传：nil / "" / "a/b" 是**三档不同语义**（R13）。
				Folder: op.Folder,
				Cursor: op.Cursor,
				// 排序原样透传（R15 / v0.6.0）：白名单校验在领域层。
				Sort:  op.Sort,
				Order: op.Order,
				Limit: 200,
			}
			if op.Limit > 0 {
				filter.Limit = op.Limit
			}
			if op.Offset != nil {
				filter.Offset = *op.Offset
				filter.OffsetSet = true
			}
			list, lerr := svc.List(ctx, filter)
			if !assertOutcome(fail, label, lerr, op.Expect) {
				continue
			}
			if op.Expect.Total != nil && list.Total != *op.Expect.Total {
				fail("then %d（q=%q）：total 期望 %d，实际 %d", i, op.Query, *op.Expect.Total, list.Total)
			}
			if op.Expect.ItemCount != nil && len(list.Items) != *op.Expect.ItemCount {
				fail("then %d：item_count 期望 %d，实际 %d", i, *op.Expect.ItemCount, len(list.Items))
			}
			// next_cursor 只在缺省排序下出现（R15）：自定义排序用 offset 翻页。
			if op.Expect.NextCursorAbsent != nil {
				absent := list.NextCursor == ""
				if absent != *op.Expect.NextCursorAbsent {
					want := "非空"
					if *op.Expect.NextCursorAbsent {
						want = "为空"
					}
					fail("then %d：next_cursor 期望%s，实际 %q", i, want, list.NextCursor)
				}
			}
			// filenames 是排序的唯一可移植断言面（R15 / v0.6.0）：
			// 断整个序列，而不是单独断某一条 —— 排序错位往往只表现为「换了位置」。
			if op.Expect.Filenames != nil {
				got := make([]string, 0, len(list.Items))
				for _, it := range list.Items {
					got = append(got, it.Filename)
				}
				if !sameStrings(got, op.Expect.Filenames) {
					fail("then %d：filename 序列期望 %v，实际 %v", i, op.Expect.Filenames, got)
				}
			}
		case "create_folder":
			path, created, cerr := svc.CreateFolder(ctx, op.Path)
			if !assertOutcome(fail, label, cerr, op.Expect) {
				continue
			}
			if op.Expect.Created != nil && created != *op.Expect.Created {
				fail("then %d：created 期望 %v，实际 %v（path=%q）", i, *op.Expect.Created, created, path)
			}
			if op.Expect.Folder != nil && path != *op.Expect.Folder {
				fail("then %d：规范化后的 path 期望 %q，实际 %q", i, *op.Expect.Folder, path)
			}
		case "delete_folder":
			derr := svc.DeleteFolder(ctx, op.Path)
			assertOutcome(fail, label, derr, op.Expect)
		case "list_folders":
			limit := op.Limit
			if limit <= 0 {
				limit = 200
			}
			fl, ferr := svc.ListFolders(ctx, op.Parent, splitKinds(op.Kind), limit)
			if !assertOutcome(fail, label, ferr, op.Expect) {
				continue
			}
			if len(fl.Items) != len(op.Expect.Folders) {
				fail("then %d：文件夹数期望 %d，实际 %d（%v）", i, len(op.Expect.Folders), len(fl.Items), folderPaths(fl.Items))
			} else {
				for idx, want := range op.Expect.Folders {
					got := fl.Items[idx]
					if got.Path != want.Path {
						fail("then %d：第 %d 个文件夹期望 %q，实际 %q", i, idx, want.Path, got.Path)
						continue
					}
					if want.AssetCount != nil && got.AssetCount != *want.AssetCount {
						fail("then %d：%s 的 asset_count 期望 %d，实际 %d", i, got.Path, *want.AssetCount, got.AssetCount)
					}
					if want.FolderCount != nil && got.FolderCount != *want.FolderCount {
						fail("then %d：%s 的 folder_count 期望 %d，实际 %d", i, got.Path, *want.FolderCount, got.FolderCount)
					}
				}
			}
		default:
			fail("then %d：未知操作 %q", i, op.Op)
		}
	}

	return res
}

// widths 列出派生图档位（调试用）。
func widths(ds []model.Derivative) []int {
	out := make([]int, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.Width)
	}
	return out
}

// folderPaths 列出文件夹路径（失败信息里用）。
func folderPaths(items []model.Folder) []string {
	out := make([]string, 0, len(items))
	for _, f := range items {
		out = append(out, fmt.Sprintf("%s(%d/%d)", f.Path, f.AssetCount, f.FolderCount))
	}
	return out
}

// assertOutcome 按用例的期望判一次调用的结果：
// - `expect.code` 为空 ⇒ 期望**成功**；
// - 否则 ⇒ 期望 `errs.Error` 的码等于它（并可再断言 `detail.reason`）。
func assertOutcome(fail func(string, ...any), label string, err error, exp expectation) bool {
	if exp.Code == "" {
		if err != nil {
			fail("%s：期望成功，实际失败: %v", label, err)
			return false
		}
		return true
	}
	if err == nil {
		fail("%s：期望错误码 %s，实际成功", label, exp.Code)
		return false
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		fail("%s：期望错误码 %s，实际是普通错误: %v", label, exp.Code, err)
		return false
	}
	if string(e.Code) != exp.Code {
		fail("%s：期望错误码 %s，实际 %s", label, exp.Code, e.Code)
		return false
	}
	if exp.Reason != "" {
		got, _ := e.Detail["reason"].(string)
		if got != exp.Reason {
			fail("%s：期望 detail.reason=%q，实际 %q", label, exp.Reason, got)
			return false
		}
	}
	// detail.field 用来锁「哪个参数非法」（R15 的 sort / order）。
	if exp.Field != "" {
		got, _ := e.Detail["field"].(string)
		if got != exp.Field {
			fail("%s：期望 detail.field=%q，实际 %q", label, exp.Field, got)
			return false
		}
	}
	return true
}

// sameStrings 逐个比较两个字符串切片（顺序敏感）。
func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// decodable 判断字节能否被真实解码器打开。
func decodable(data []byte, mime string) bool {
	switch mime {
	case "image/jpeg":
		return decodableJPEG(data)
	case "image/png":
		return decodablePNG(data)
	case "image/gif":
		return decodableGIF(data)
	case "image/webp":
		return decodableWebP(data)
	}
	return false
}

// mutation 是一个「关掉某条规则」的变异。
//
// expect 声明**这个变异应当证伪哪个探针** —— 每个探针只可能命中它那条规则。
type mutation struct {
	name   string
	rule   string
	desc   string
	expect []string
	apply  func(r *media.Rules)
}

// mutations 是反向控制的变异表。
var mutations = []mutation{
	{"R1", "R1", "落盘名不归一（不用 ULID、目录格式错、扩展名不归一）",
		[]string{"storage-name-normalizes-ext", "storage-dir-is-utc-ym"},
		func(r *media.Rules) { r.ExtNormalize, r.ULIDName, r.DirFormat = false, false, false }},
	{"R1-ext", "R1", "扩展名不归一（.jpeg 不再变成 .jpg）",
		[]string{"storage-name-normalizes-ext"},
		func(r *media.Rules) { r.ExtNormalize = false }},
	{"R1-name", "R1", "落盘名不用 ULID",
		[]string{"storage-name-normalizes-ext"},
		func(r *media.Rules) { r.ULIDName = false }},
	{"R1-dir", "R1", "目录不用 YYYY/MM",
		[]string{"storage-dir-is-utc-ym"},
		func(r *media.Rules) { r.DirFormat = false }},
	{"R2", "R2", "改名/移动连寻址一起改（storage_path 与 url 都变）",
		[]string{"rename-keeps-url", "asset-move-keeps-url"},
		func(r *media.Rules) { r.RenameKeepsURL = false }},
	{"R3", "R3", "类型不由 mime 推导",
		[]string{"kind-derived-from-mime", "kind-video-from-mime", "kind-audio-from-mime"},
		func(r *media.Rules) { r.KindFromMime = false }},
	{"R3-multi", "R3", "kind 多值退化成单值（只取第一个）",
		[]string{"list-kinds-union"},
		func(r *media.Rules) { r.KindMulti = false }},
	{"R4", "R4", "不做类型白名单（也不显式拒绝 SVG）",
		[]string{"ok-png", "ok-jpeg", "ok-pdf", "ok-mp4", "ok-webm", "ok-mp3", "ok-wav", "ok-ogg", "evil-svg"},
		func(r *media.Rules) { r.Whitelist = false }},
	{"R5.1", "R5.1", "图片不验魔数",
		[]string{"fake-png", "empty-png"},
		func(r *media.Rules) { r.MagicImage = false }},
	{"R5.1-video", "R5.1", "视频不验魔数（退回按扩展名推断）",
		[]string{"fake-mp4"},
		func(r *media.Rules) { r.MagicVideo = false }},
	{"R5.1-audio", "R5.1", "音频不验魔数（退回按扩展名推断）",
		[]string{"fake-mp3"},
		func(r *media.Rules) { r.MagicAudio = false }},
	{"R5.2", "R5.2", "图片不做二次解码",
		[]string{"polyglot-png"},
		func(r *media.Rules) { r.SecondDecode = false }},
	{"R5.3", "R5.3", "文档不验魔数",
		[]string{"fake-pdf", "fake-doc"},
		func(r *media.Rules) { r.MagicDocument = false }},
	{"R5.4", "R5.4", "给视频/音频也强制解码（没有解码器 ⇒ 必然失败）",
		[]string{"video-not-decoded"},
		func(r *media.Rules) { r.SecondDecodeVideo = true }},
	{"R6", "R6", "不限制体积",
		[]string{"too-large", "video-too-large"},
		func(r *media.Rules) { r.SizeLimit = false }},
	{"R6-per-kind", "R6", "体积不分档（退回单一阈值）",
		[]string{"limit-per-kind"},
		func(r *media.Rules) { r.SizePerKind = false }},
	{"R7", "R7", "不剥离 EXIF",
		[]string{"exif-gps-jpeg"},
		func(r *media.Rules) { r.ExifStrip = false }},
	{"R8", "R8", "不计算 sha256",
		[]string{"sha256-recorded"},
		func(r *media.Rules) { r.Sha256 = false }},
	{"R9", "R9", "不清洗展示名",
		[]string{"dirty-filename"},
		func(r *media.Rules) { r.FilenameClean = false }},
	{"R11", "R11", "不做关键词检索",
		[]string{"keyword-search"},
		func(r *media.Rules) { r.KeywordSearch = false }},
	{"R12", "R12", "返回绝对 URL",
		[]string{"relative-url-only"},
		func(r *media.Rules) { r.RelativeURL = false }},
	{"D1", "D1", "派生图命名不带档位后缀",
		[]string{"derivative-naming-and-tiers"},
		func(r *media.Rules) { r.DerivativeName = false }},
	{"D2", "D2", "允许放大（源图比档位小也生成）",
		[]string{"derivative-not-upscaled"},
		func(r *media.Rules) { r.NoUpscale = false }},
	{"D3", "D3", "不做 WebP⇒PNG 的转码例外",
		[]string{"webp-derivatives-are-png"},
		func(r *media.Rules) { r.WebPToPNG = false }},
	{"D4", "D4", "假装非图片也需要派生图（视频会留下 derivative_error）",
		[]string{"video-no-derivatives"},
		func(r *media.Rules) { r.DeriveNonImage = true }},
	// ── v0.5.0：素材文件夹与偏移分页（R13–R16） ──────────────
	{"R13", "R13", "不规范化文件夹路径（原样落库）",
		[]string{"folder-path-normalized"},
		func(r *media.Rules) { r.FolderNormalizeDisabled = true }},
	{"R14-create", "R14", "创建文件夹不幂等（已存在也报 created=true）",
		[]string{"folder-create-idempotent"},
		func(r *media.Rules) { r.FolderCreateNotIdempotent = true }},
	{"R14-implicit", "R14", "上传时不隐式建目录（只给资产挂 folder）",
		[]string{"folder-implicit-on-upload"},
		func(r *media.Rules) { r.FolderNoImplicitCreate = true }},
	{"R14-delete", "R14", "允许删非空文件夹",
		[]string{"folder-delete-nonempty"},
		func(r *media.Rules) { r.FolderDeleteAllowNonEmpty = true }},
	{"R15-offset", "R15", "offset 当 0（永远返回首页）",
		[]string{"list-offset-pagination"},
		func(r *media.Rules) { r.ListIgnoreOffset = true }},
	{"R15-conflict", "R15", "不拒绝 cursor 与 offset 同时出现",
		[]string{"list-offset-cursor-conflict"},
		func(r *media.Rules) { r.ListAllowCursorOffset = true }},
	{"R16", "R16", "文件夹计数忽略 kind（退回全类型子树计数）",
		[]string{"folders-list-kind-aware"},
		func(r *media.Rules) { r.FolderCountAllKinds = true }},
	// ── v0.6.0：排序（R15 扩展） ─────────────────────────────
	{"R15-sort-invalid", "R15", "白名单外的 sort/order 静默回退缺省（不报 400）",
		[]string{"list-sort-invalid", "list-order-invalid"},
		func(r *media.Rules) { r.ListSortInvalidFallback = true }},
	{"R15-sort-ignored", "R15", "忽略 sort（一律 created_at）",
		[]string{"list-sort-filename-bytes", "list-sort-byte-size"},
		func(r *media.Rules) { r.ListSortIgnored = true }},
	{"R15-order-ignored", "R15", "忽略 order（一律 desc）",
		[]string{"list-sort-default-created-desc", "list-sort-filename-bytes", "list-sort-byte-size"},
		func(r *media.Rules) { r.ListOrderIgnored = true }},
	{"R15-sort-cursor", "R15", "不拒绝「自定义排序 ＋ cursor」（游标会被当缺省序用）",
		[]string{"list-sort-cursor-conflict"},
		func(r *media.Rules) { r.ListSortAllowCursor = true }},
	{"R17", "R17", "不检查 alt 长度（超长请求会被接受）",
		[]string{"alt-too-long"},
		func(r *media.Rules) { r.AltLimitDisabled = true }},
}

// splitKinds 把用例里逗号分隔的 kind 拆成多值（`video,audio` ⇒ ["video","audio"]）。
//
// ⚠️ 与 httpapi 的 parseKinds 同口径但**不校验合法性** —— 契约程序要能把
// 「非法 kind」也发出去（那是在测服务端的校验，不是测自己的校验）。
func splitKinds(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if kind := strings.TrimSpace(part); kind != "" {
			out = append(out, kind)
		}
	}
	return out
}

// runMutations 跑反向控制矩阵。
func runMutations(cases []testCase, dataDir string) int {
	// 基线：全部用例必须先绿，否则「红」没有意义。
	fmt.Println("== 基线 ==")
	baseFailed := 0
	for _, tc := range cases {
		if res := runCase(context.Background(), tc, dataDir, nil); !res.ok {
			baseFailed++
			fmt.Printf("FAIL  %s\n", tc.ID)
			for _, f := range res.failures {
				fmt.Printf("       ↳ %s\n", f)
			}
		}
	}
	if baseFailed > 0 {
		fmt.Printf("\n基线不绿（%d 个用例失败）⇒ 反向控制无意义，先修基线。\n", baseFailed)
		return 1
	}
	fmt.Printf("基线全绿（%d 个用例）\n\n", len(cases))

	fmt.Println("== 反向控制矩阵 ==")
	fmt.Printf("%-8s %-6s %-8s %-8s %s\n", "变异", "规则", "应红", "实红", "结论")
	problems := 0
	coupled := 0
	for _, m := range mutations {
		rules := media.DefaultRules()
		m.apply(&rules)
		var red []string
		for _, tc := range cases {
			res := runCase(context.Background(), tc, dataDir, &rules)
			if !res.ok {
				red = append(red, tc.ID)
			}
		}
		gotSet := map[string]bool{}
		for _, id := range red {
			gotSet[id] = true
		}
		var missing, extra []string
		for _, id := range m.expect {
			if !gotSet[id] {
				missing = append(missing, id)
			}
		}
		for _, id := range red {
			isExpect := false
			for _, want := range m.expect {
				if want == id {
					isExpect = true
					break
				}
			}
			if !isExpect {
				extra = append(extra, id)
			}
		}
		sort.Strings(missing)
		sort.Strings(extra)
		verdict := "✔ 已证伪"
		if len(missing) > 0 {
			verdict = "✘ 未被证伪"
			problems++
		} else if len(extra) > 0 {
			verdict = "△ 已证伪（有耦合）"
			coupled++
		}
		fmt.Printf("%-8s %-6s %-8d %-8d %s", m.name, m.rule, len(m.expect), len(red), verdict)
		if len(missing) > 0 {
			fmt.Printf("  缺: %v", missing)
		}
		if len(extra) > 0 {
			fmt.Printf("  连带红: %s", summarize(extra))
		}
		fmt.Println()
	}
	fmt.Println()
	fmt.Println("说明：")
	fmt.Println("  · 「已证伪」＝ 关掉这条规则后，它自己的探针确实变红 ⇒ 这条规则确实被检验过。")
	fmt.Println("  · 「连带红」＝ 另一些用例也红了：它们同样依赖这条规则（结构性耦合，不是探针失效）。")
	fmt.Println("    例：R4 白名单是**所有接受路径**的必经关卡 ⇒ 关掉它，任何被接受的用例都会红。")
	if problems > 0 {
		fmt.Printf("\n反向控制有问题：%d 个变异没能证伪对应规则。\n", problems)
		return 1
	}
	fmt.Printf("\n反向控制通过：%d 个变异全部证伪成功（其中 %d 个存在结构性耦合）。\n", len(mutations), coupled)
	return 0
}

// summarize 列出连带红的用例（超过 5 个只给前几个 ＋ 总数）。
func summarize(ids []string) string {
	if len(ids) <= 5 {
		return fmt.Sprintf("%v", ids)
	}
	return fmt.Sprintf("%v … 共 %d 个", ids[:5], len(ids))
}
