package order

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"goweb/internal/route"
)

// LegacyMatch 是修复前 internal/route.match（基线提交 373dec4）语义的冻结复现：
// 把路径当纯文本按 '/' 切段，段数不等即不匹配，参数段原样绑定、不做任何解码。
// 审计用它来复现线上故障，避免直接依赖 git 历史。
func LegacyMatch(pattern, path string) ([]route.Param, bool) {
	ps := strings.Split(strings.Trim(pattern, "/"), "/")
	xs := strings.Split(strings.Trim(path, "/"), "/")
	if len(ps) != len(xs) {
		return nil, false
	}
	var out []route.Param
	for i, p := range ps {
		if key, ok := strings.CutPrefix(p, ":"); ok {
			if xs[i] == "" {
				return nil, false
			}
			out = append(out, route.Param{Key: key, Value: xs[i]})
			continue
		}
		if p != xs[i] {
			return nil, false
		}
	}
	return out, true
}

// Row 是一个订单在“旧链路 vs 新链路”下的完整审计记录。
type Row struct {
	Seq              int    `json:"seq"`
	OrderNo          string `json:"order_no"`
	ContainsSlash    bool   `json:"contains_slash"`
	SlashCount       int    `json:"slash_count"`
	LegacyURL        string `json:"legacy_url"`
	PatternSegments  int    `json:"pattern_segments"`
	ActualSegments   int    `json:"actual_segments"`
	LegacyMatched    bool   `json:"legacy_matched"`
	LegacyBoundValue string `json:"legacy_bound_value,omitempty"`
	FailureReason    string `json:"failure_reason,omitempty"`
	NewURL           string `json:"new_encoded_url"`
	NewMatched       bool   `json:"new_matched"`
	NewRecovered     string `json:"new_recovered_order_no"`
	RoundTripOK      bool   `json:"roundtrip_ok"`
	CacheKey         string `json:"cache_key"`
	LegacyRawKeyLen  int    `json:"legacy_raw_path_key_len"`
	EncodedPathLen   int    `json:"encoded_path_len"`
	HashKeyLen       int    `json:"hash_key_len"`
}

// Stats 是审计的汇总指标，所有“三成 / 必然 / 集合大小”的结论都由它给出。
type Stats struct {
	GeneratedAt string `json:"generated_at"`

	CorpusSize         int     `json:"corpus_size"`
	SlashOrders        int     `json:"slash_orders"`
	SlashRatio         float64 `json:"slash_ratio"`
	OneSlashOrders     int     `json:"one_slash_orders"`
	TwoSlashOrders     int     `json:"two_slash_orders"`
	TotalEmbeddedSlash int     `json:"total_embedded_slashes"`

	LegacyMatched        int `json:"legacy_matched"`
	LegacyBroken         int `json:"legacy_broken"`
	BrokenWithSlash      int `json:"broken_with_slash"`
	BrokenWithoutSlash   int `json:"broken_without_slash"`
	SlashGroupTotal      int `json:"slash_group_total"`
	SlashGroupLegacyFail int `json:"slash_group_legacy_fail"`
	CleanGroupTotal      int `json:"clean_group_total"`
	CleanGroupLegacyFail int `json:"clean_group_legacy_fail"`

	// SlashFailRate 应为 1：不编码时含分隔符的参数必然错配。
	SlashSeparatorFailRate float64 `json:"slash_separator_fail_rate"`
	CleanFailRate          float64 `json:"clean_fail_rate"`

	NewMatched     int `json:"new_matched"`
	NewRoundTripOK int `json:"new_roundtrip_ok"`

	PathParamFieldCount    int      `json:"path_param_field_count"`
	RequiredEncodeFields   []string `json:"required_encode_fields"`
	RequiredEncodeFieldCnt int      `json:"required_encode_field_count"`

	CacheKeysUnique        int `json:"cache_keys_unique"`
	CacheKeyCollisions     int `json:"cache_key_collisions"`
	MaxLegacyRawKeyLen     int `json:"max_legacy_raw_path_key_len"`
	MaxEncodedPathLen      int `json:"max_encoded_path_len"`
	EncodingExpansionBytes int `json:"encoding_expansion_bytes_total"`
	HashKeyLen             int `json:"hash_key_len"`

	StressSlashCount     int  `json:"stress_long_id_slash_count"`
	StressRawPathLen     int  `json:"stress_raw_path_len"`
	StressEncodedPathLen int  `json:"stress_encoded_path_len"`
	StressHashKeyLen     int  `json:"stress_hash_key_len"`
	StressKeyBounded     bool `json:"stress_hash_key_constant_len"`
}

// Result 是一次完整审计的结果。
type Result struct {
	Stats  Stats `json:"stats"`
	Rows   []Row `json:"rows"`
	Broken []Row `json:"broken_orders"`
}

// RunAudit 跑完整对照审计：固定语料 → 旧算法复现 → 新按段编解码 →
// 哈希缓存键 → 汇总统计。
func RunAudit() *Result {
	orders := DemoOrders()
	r := route.New()
	if _, err := r.Add(DetailPattern); err != nil {
		panic(err) // 模式是常量，注册不会失败
	}
	required := RequiredEncodeFields(orders)

	res := &Result{Rows: make([]Row, 0, len(orders))}
	keySet := make(map[string]struct{}, len(orders))
	var maxRaw, maxEnc, expansion int

	for _, o := range orders {
		slashN := SlashCount(o.OrderNo)
		// 旧链路：直接字符串拼接，不判断是否需要编码。
		legacyURL := "/orders/" + o.OrderNo
		patSegs := len(route.SplitSegments(DetailPattern))
		actSegs := len(route.SplitSegments(legacyURL))

		legacyParams, legacyOK := LegacyMatch(DetailPattern, legacyURL)
		bound := ""
		if legacyOK {
			for _, p := range legacyParams {
				if p.Key == "orderId" {
					bound = p.Value
				}
			}
		}
		reason := ""
		if !legacyOK {
			switch {
			case actSegs != patSegs:
				reason = fmt.Sprintf(
					"段数错配：模式 %d 段，实际切出 %d 段；订单号含 %d 个 '/'，未编码时额外切出 %d 段，详情路由永远无法命中",
					patSegs, actSegs, slashN, slashN)
			default:
				reason = "静态段或参数段不匹配"
			}
		}

		// 新链路：按段编码构造 + 路由器逐段解码。
		newURL, err := route.BuildPath(DetailPattern, map[string]string{"orderId": o.OrderNo})
		if err != nil {
			panic(err)
		}
		_, params, newOK, blocked := r.Resolve(newURL)
		recovered := ""
		for _, p := range params {
			if p.Key == "orderId" {
				recovered = p.Value
			}
		}
		roundTrip := newOK && !blocked && recovered == o.OrderNo

		key := CacheKey(newURL)
		keySet[key] = struct{}{}
		rawLen, encLen := len(legacyURL), len(newURL)
		if rawLen > maxRaw {
			maxRaw = rawLen
		}
		if encLen > maxEnc {
			maxEnc = encLen
		}
		expansion += encLen - rawLen // 每个 '/' 编码净增 2 字节

		row := Row{
			Seq:              o.Seq,
			OrderNo:          o.OrderNo,
			ContainsSlash:    slashN > 0,
			SlashCount:       slashN,
			LegacyURL:        legacyURL,
			PatternSegments:  patSegs,
			ActualSegments:   actSegs,
			LegacyMatched:    legacyOK,
			LegacyBoundValue: bound,
			FailureReason:    reason,
			NewURL:           newURL,
			NewMatched:       newOK,
			NewRecovered:     recovered,
			RoundTripOK:      roundTrip,
			CacheKey:         key,
			LegacyRawKeyLen:  rawLen,
			EncodedPathLen:   encLen,
			HashKeyLen:       len(key),
		}
		res.Rows = append(res.Rows, row)
		if !legacyOK {
			res.Broken = append(res.Broken, row)
		}
	}

	// 压力样本：24 个分隔符的极端编号，验证哈希键长度与路径长度脱钩。
	longNo := strings.Repeat("X/", 24) + "END"
	longRaw := "/orders/" + longNo
	longEnc, err := route.BuildPath(DetailPattern, map[string]string{"orderId": longNo})
	if err != nil {
		panic(err)
	}
	longKey := CacheKey(longEnc)

	st := Stats{
		GeneratedAt:            time.Now().UTC().Format(time.RFC3339),
		CorpusSize:             len(orders),
		PathParamFieldCount:    len(DetailPathFields),
		RequiredEncodeFields:   required,
		RequiredEncodeFieldCnt: len(required),
		CacheKeysUnique:        len(keySet),
		CacheKeyCollisions:     len(orders) - len(keySet),
		MaxLegacyRawKeyLen:     maxRaw,
		MaxEncodedPathLen:      maxEnc,
		EncodingExpansionBytes: expansion,
		HashKeyLen:             HashKeyLen,
		StressSlashCount:       SlashCount(longNo),
		StressRawPathLen:       len(longRaw),
		StressEncodedPathLen:   len(longEnc),
		StressHashKeyLen:       len(longKey),
		StressKeyBounded:       len(longKey) == HashKeyLen,
	}
	for _, row := range res.Rows {
		if row.ContainsSlash {
			st.SlashOrders++
			st.TotalEmbeddedSlash += row.SlashCount
			if row.SlashCount == 1 {
				st.OneSlashOrders++
			} else if row.SlashCount == 2 {
				st.TwoSlashOrders++
			}
			st.SlashGroupTotal++
			if !row.LegacyMatched {
				st.SlashGroupLegacyFail++
				st.BrokenWithSlash++
			}
		} else {
			st.CleanGroupTotal++
			if !row.LegacyMatched {
				st.CleanGroupLegacyFail++
				st.BrokenWithoutSlash++
			}
		}
		if row.LegacyMatched {
			st.LegacyMatched++
		} else {
			st.LegacyBroken++
		}
		if row.NewMatched {
			st.NewMatched++
		}
		if row.RoundTripOK {
			st.NewRoundTripOK++
		}
	}
	st.SlashRatio = float64(st.SlashOrders) / float64(st.CorpusSize)
	if st.SlashGroupTotal > 0 {
		st.SlashSeparatorFailRate = float64(st.SlashGroupLegacyFail) / float64(st.SlashGroupTotal)
	}
	if st.CleanGroupTotal > 0 {
		st.CleanFailRate = float64(st.CleanGroupLegacyFail) / float64(st.CleanGroupTotal)
	}
	res.Stats = st
	return res
}

// CSVHeader 是两张 CSV 表的列头。
var CSVHeader = []string{
	"seq", "order_no", "contains_slash", "slash_count",
	"legacy_url_unencoded", "pattern_segments", "actual_segments",
	"legacy_matched", "legacy_bound_value", "failure_reason",
	"new_encoded_url", "new_matched", "new_recovered_order_no", "roundtrip_ok",
	"cache_key_sha256", "legacy_raw_key_len", "encoded_path_len", "hash_key_len",
}

// CSVRow 把一行审计记录转成 CSV 字符串切片。
func CSVRow(r Row) []string {
	return []string{
		strconv.Itoa(r.Seq), r.OrderNo, strconv.FormatBool(r.ContainsSlash), strconv.Itoa(r.SlashCount),
		r.LegacyURL, strconv.Itoa(r.PatternSegments), strconv.Itoa(r.ActualSegments),
		strconv.FormatBool(r.LegacyMatched), r.LegacyBoundValue, r.FailureReason,
		r.NewURL, strconv.FormatBool(r.NewMatched), r.NewRecovered, strconv.FormatBool(r.RoundTripOK),
		r.CacheKey, strconv.Itoa(r.LegacyRawKeyLen), strconv.Itoa(r.EncodedPathLen), strconv.Itoa(r.HashKeyLen),
	}
}

// BrokenCSVHeader 是“出错编号表”的精简列头。
var BrokenCSVHeader = []string{
	"seq", "order_no", "slash_count", "legacy_url", "pattern_segments",
	"actual_segments", "failure_reason", "new_encoded_url",
}

// BrokenCSVRow 转出错编号表的一行。
func BrokenCSVRow(r Row) []string {
	return []string{
		strconv.Itoa(r.Seq), r.OrderNo, strconv.Itoa(r.SlashCount), r.LegacyURL,
		strconv.Itoa(r.PatternSegments), strconv.Itoa(r.ActualSegments),
		r.FailureReason, r.NewURL,
	}
}
