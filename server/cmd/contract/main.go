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
	File             string      `json:"file"`
	SubmittedName    string      `json:"submitted_filename"`
	Alt              string      `json:"alt"`
	MaxBytes         int64       `json:"max_bytes"`
	Derivatives      string      `json:"derivatives"`
	Expect           expectation `json:"expect"`
}

type thenSpec struct {
	Op     string      `json:"op"`
	Body   patchBody   `json:"body"`
	Query  string      `json:"q"`
	Kind   string      `json:"kind"`
	Prefix string      `json:"prefix"`
	Expect expectation `json:"expect"`
}

type patchBody struct {
	Filename *string `json:"filename"`
	Alt      *string `json:"alt"`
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
		stored, gerr := drv.Get(ctx, asset.StoragePath)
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
		switch op.Op {
		case "patch":
			if !haveLast {
				fail("then %d：没有可改的资产", i)
				continue
			}
			before := last.URL
			asset, perr := svc.Patch(ctx, last.ID, op.Body.Filename, op.Body.Alt)
			if perr != nil {
				fail("then %d：改展示名失败: %v", i, perr)
				continue
			}
			last = asset
			if op.Expect.Filename != "" && asset.Filename != op.Expect.Filename {
				fail("then %d：filename 期望 %q，实际 %q", i, op.Expect.Filename, asset.Filename)
			}
			if op.Expect.URLUnchanged != nil {
				same := asset.URL == before
				if same != *op.Expect.URLUnchanged {
					fail("then %d：url_unchanged 期望 %v，实际 %v（改名前 %q，改名后 %q）", i, *op.Expect.URLUnchanged, same, before, asset.URL)
				}
			}
		case "list":
			list, lerr := svc.List(ctx, model.ListFilter{
				Query:  op.Query,
				Kinds:  splitKinds(op.Kind),
				Prefix: op.Prefix,
				Limit:  200,
			})
			if lerr != nil {
				fail("then %d：列表失败: %v", i, lerr)
				continue
			}
			if op.Expect.Total != nil && list.Total != *op.Expect.Total {
				fail("then %d（q=%q）：total 期望 %d，实际 %d", i, op.Query, *op.Expect.Total, list.Total)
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
	{"R2", "R2", "改名连寻址一起改",
		[]string{"rename-keeps-url"},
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
