package order

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goweb/internal/route"
)

func TestCorpusHasExactlyThirtyPercentSlashIDs(t *testing.T) {
	orders := DemoOrders()
	if len(orders) != CorpusSize {
		t.Fatalf("语料规模应为 %d，实为 %d", CorpusSize, len(orders))
	}
	slash, one, two, totalSlash := 0, 0, 0, 0
	seen := map[string]bool{}
	for _, o := range orders {
		if seen[o.OrderNo] {
			t.Fatalf("订单号重复：%s", o.OrderNo)
		}
		seen[o.OrderNo] = true
		n := SlashCount(o.OrderNo)
		totalSlash += n
		if n > 0 {
			slash++
			switch n {
			case 1:
				one++
			case 2:
				two++
			default:
				t.Fatalf("语料只应含 1~2 个斜杠，%s 含 %d 个", o.OrderNo, n)
			}
		}
	}
	if slash != 30 || float64(slash)/float64(CorpusSize) != SlashRatioTarget {
		t.Fatalf("含斜杠订单应为 30 个（三成），实为 %d（占比 %.2f）", slash, float64(slash)/CorpusSize)
	}
	if one != 15 || two != 15 {
		t.Fatalf("单斜杠/双斜杠分布应为 15/15，实为 %d/%d", one, two)
	}
	if totalSlash != 45 {
		t.Fatalf("内嵌斜杠总数应为 45，实为 %d", totalSlash)
	}
}

// TestLegacyInevitableMismatch 把“不编码时含分隔符的参数必然错配”
// 从统计断言升级为逐单 + 段计数的确定性证明。
func TestLegacyInevitableMismatch(t *testing.T) {
	orders := DemoOrders()
	for _, o := range orders {
		legacyURL := "/orders/" + o.OrderNo
		_, ok := LegacyMatch(DetailPattern, legacyURL)
		k := SlashCount(o.OrderNo)

		// 段计数恒等式：实际段数 = 2 + k（模式 2 段，每个内嵌斜杠多切一段）。
		if got := len(route.SplitSegments(legacyURL)); got != 2+k {
			t.Fatalf("%s 实际段数应为 2+%d=%d，实为 %d", o.OrderNo, k, 2+k, got)
		}
		if k > 0 && ok {
			t.Fatalf("含 %d 个斜杠的 %s 在旧算法下不应匹配，却匹配成功", k, o.OrderNo)
		}
		if k == 0 && !ok {
			t.Fatalf("无斜杠编号 %s 在旧算法下应匹配", o.OrderNo)
		}
	}

	// 审计汇总必须与逐单结论一致。
	res := RunAudit()
	st := res.Stats
	if st.LegacyBroken != 30 || st.BrokenWithSlash != 30 || st.BrokenWithoutSlash != 0 {
		t.Fatalf("旧链路错配统计错误：broken=%d withSlash=%d without=%d",
			st.LegacyBroken, st.BrokenWithSlash, st.BrokenWithoutSlash)
	}
	if st.SlashSeparatorFailRate != 1.0 || st.CleanFailRate != 0 {
		t.Fatalf("失败率应为 1.0/0，实为 %.2f/%.2f", st.SlashSeparatorFailRate, st.CleanFailRate)
	}
	if len(res.Broken) != 30 {
		t.Fatalf("出错编号表应有 30 行，实为 %d", len(res.Broken))
	}
	for _, rw := range res.Broken {
		if !rw.ContainsSlash || rw.LegacyMatched {
			t.Fatalf("出错表混入了不该有的行：%+v", rw)
		}
	}
}

func TestNewSegmentWiseChainRecoversAll(t *testing.T) {
	r := route.New()
	_, _ = r.Add(DetailPattern)
	for _, o := range DemoOrders() {
		built, err := route.BuildPath(DetailPattern, map[string]string{"orderId": o.OrderNo})
		if err != nil {
			t.Fatal(err)
		}
		// 构造结果的段数必须与模式一致——编码没有制造新分隔符。
		if len(route.SplitSegments(built)) != len(route.SplitSegments(DetailPattern)) {
			t.Fatalf("编码后段数漂移：%s -> %s", o.OrderNo, built)
		}
		_, params, ok, blocked := r.Resolve(built)
		if !ok || blocked {
			t.Fatalf("新链路应命中：%s -> %s ok=%v blocked=%v", o.OrderNo, built, ok, blocked)
		}
		if len(params) != 1 || params[0].Value != o.OrderNo {
			t.Fatalf("原值还原失败：%s -> params=%+v", o.OrderNo, params)
		}
	}
	res := RunAudit()
	if res.Stats.NewMatched != 100 || res.Stats.NewRoundTripOK != 100 {
		t.Fatalf("新链路应 100/100 命中且往返成功，实为 matched=%d roundtrip=%d",
			res.Stats.NewMatched, res.Stats.NewRoundTripOK)
	}
}

func TestRequiredEncodeFieldSet(t *testing.T) {
	got := RequiredEncodeFields(DemoOrders())
	if len(got) != 1 || got[0] != "orderId" {
		t.Fatalf("必须编码集合应为 {orderId}，实为 %v", got)
	}
	if res := RunAudit(); res.Stats.RequiredEncodeFieldCnt != len(got) ||
		res.Stats.PathParamFieldCount != 1 {
		t.Fatalf("统计中的字段集合基数错误：%+v", res.Stats)
	}

	// 通用判定：目录里再加一个取值干净的字段和一个含分隔符的字段，
	// 集合大小必须等于“可能含分隔符的字段数”。
	fields := []PathField{
		{Key: "orderId", Label: "订单号", Value: func(o Order) string { return o.OrderNo }},
		{Key: "userId", Label: "用户号", Value: func(o Order) string { return o.ID }},
		{Key: "trackingNo", Label: "运单号", Value: func(o Order) string {
			if o.Seq == 1 {
				return "SF/CN/001"
			}
			return "SF" + fmt.Sprintf("%04d", o.Seq)
		}},
	}
	set := SeparatorFields(fields, DemoOrders())
	if len(set) != 2 || set[0] != "orderId" || set[1] != "trackingNo" {
		t.Fatalf("应圈定 orderId、trackingNo 两个字段，实为 %v", set)
	}
}

func TestCacheKeyAlgorithm(t *testing.T) {
	// 定长、确定性、字符集收敛。
	k1 := CacheKey("/orders/SO%2F2026%2F0001")
	k2 := CacheKey("/orders/SO%2F2026%2F0001")
	if k1 != k2 {
		t.Fatal("同一规范路径的缓存键必须稳定")
	}
	if len(k1) != HashKeyLen || !strings.HasPrefix(k1, CacheKeyPrefix) {
		t.Fatalf("键长/前缀错误：len=%d key=%s", len(k1), k1)
	}
	if strings.ContainsAny(k1[len(CacheKeyPrefix):], "/%") {
		t.Fatalf("哈希键不应再含路径分隔符或转义符：%s", k1)
	}
	if CacheKey("/orders/SO%2F2026%2F0002") == k1 {
		t.Fatal("不同路径必须得到不同键")
	}

	// 语料 100 个规范路径零碰撞，且所有键等长。
	res := RunAudit()
	keys := map[string]struct{}{}
	for _, rw := range res.Rows {
		if len(rw.CacheKey) != HashKeyLen {
			t.Fatalf("行键长度不一致：%d", len(rw.CacheKey))
		}
		keys[rw.CacheKey] = struct{}{}
	}
	if len(keys) != 100 || res.Stats.CacheKeyCollisions != 0 {
		t.Fatalf("100 个键应唯一，unique=%d collisions=%d", len(keys), res.Stats.CacheKeyCollisions)
	}

	// 极端长编号：路径键会无限变长，哈希键恒定。
	st := res.Stats
	if !st.StressKeyBounded || st.StressHashKeyLen != HashKeyLen ||
		st.StressEncodedPathLen <= st.StressRawPathLen {
		t.Fatalf("压力样本键长约束错误：%+v", st)
	}

	// Cache 存取语义。
	c := NewCache()
	if _, hit := c.Get("/orders/a"); hit {
		t.Fatal("空缓存不应命中")
	}
	c.Set("/orders/a", `{"ok":true}`)
	if v, hit := c.Get("/orders/a"); !hit || v != `{"ok":true}` {
		t.Fatalf("缓存存取错误：v=%q hit=%v", v, hit)
	}
	if c.Len() != 1 {
		t.Fatalf("缓存条目数应为 1，实为 %d", c.Len())
	}
	c.Delete("/orders/a")
	if _, hit := c.Get("/orders/a"); hit || c.Len() != 0 {
		t.Fatal("删除后不应命中")
	}
}

func TestHTTPDetailEndToEndWithEncodedSlash(t *testing.T) {
	svc := NewDetailService(func(orderNo string) (Order, error) {
		return Order{OrderNo: orderNo, Customer: "安用户0001", Status: "已发货"}, nil
	})
	srv := httptest.NewServer(svc)
	defer srv.Close()
	client := srv.Client()

	// 1) 修复后的编码链接：%2F 必须穿过 HTTP 解析与路由，还原出带斜杠的订单号。
	url := srv.URL + "/orders/SO%2F2026%2F0001"
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("编码链接应 200，实为 %d body=%s", resp.StatusCode, body)
	}
	var got Order
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("响应不是合法订单 JSON：%v body=%s", err, body)
	}
	if got.OrderNo != "SO/2026/0001" {
		t.Fatalf("端到端还原订单号错误：%q", got.OrderNo)
	}
	if resp.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("首次应 MISS，实为 %s", resp.Header.Get("X-Cache"))
	}

	// 2) 第二次请求命中哈希键缓存。
	resp2, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.Header.Get("X-Cache") != "HIT" {
		t.Fatalf("第二次应 HIT，实为 %s", resp2.Header.Get("X-Cache"))
	}

	// 3) 旧的裸斜杠链接（未编码）：切段后段数不等，必须 404。
	resp3, err := client.Get(srv.URL + "/orders/SO/2026/0001")
	if err != nil {
		t.Fatal(err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusNotFound {
		t.Fatalf("裸斜杠旧链接应 404，实为 %d", resp3.StatusCode)
	}
}

func TestWriteArtifacts(t *testing.T) {
	dir := t.TempDir()
	res := RunAudit()
	if err := WriteArtifacts(dir, res); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"broken-orders.csv", "orders-audit.csv", "stats.json", "audit-result.json", "REPORT.md"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("产物缺失 %s: %v", name, err)
		}
	}
	md, err := os.ReadFile(filepath.Join(dir, "REPORT.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(md)
	if strings.Contains(text, "%!F") || strings.Contains(text, "MISSING") {
		t.Fatalf("REPORT.md 存在 fmt 格式残留：\n%s", text)
	}
	if !strings.Contains(text, "SO%2F2026%2F0001") || !strings.Contains(text, "30%") {
		t.Fatal("REPORT.md 应包含正确的 %2F 编码样例与三成统计")
	}
}
