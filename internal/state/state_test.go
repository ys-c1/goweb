// Package state 的测试：字段集合、分档裁剪、压缩体积与确定性对照。
package state

import (
	"fmt"
	"strings"
	"testing"

	"goweb/internal/catalog"
	"goweb/internal/ssr"
	"goweb/internal/tier"
)

func seed(t *testing.T) catalog.List {
	t.Helper()
	return catalog.Seed(300)
}

func TestMustFetchExcludesSelectorAndDetail(t *testing.T) {
	data := ProductData(seed(t))
	reg := ProductRegistry()
	plan, _, err := Build(reg, tier.Profile{Platform: tier.Web, Device: tier.Large}, data)
	if err != nil {
		t.Fatal(err)
	}
	must := plan.MustFetch()
	for _, k := range must {
		if strings.Contains(k, "specs") || strings.Contains(k, "desc") || strings.Contains(k, "imageAlt") {
			t.Fatalf("详情字段不应进首屏：%v", must)
		}
		if k == "supplier" || k == "warehouse" || k == "payment" {
			t.Fatalf("下拉字段不应进首屏：%v", must)
		}
	}
	if len(plan.OnDemand) != 5 {
		t.Fatalf("下拉字段应全部按需，实为 %v", plan.OnDemand)
	}
	if !strings.Contains(strings.Join(must, ","), "id") || !strings.Contains(strings.Join(must, ","), "price") {
		t.Fatalf("首屏必需字段缺失：%v", must)
	}
}

func TestSmallScreenHasFewerFields(t *testing.T) {
	data := ProductData(seed(t))
	reg := ProductRegistry()
	large, _, _ := Build(reg, tier.Profile{Platform: tier.Web, Device: tier.Large}, data)
	small, _, _ := Build(reg, tier.Profile{Platform: tier.Web, Device: tier.Small}, data)
	if len(small.RowFields) >= len(large.RowFields) {
		t.Fatalf("小屏行字段 %d 应少于大屏 %d", len(small.RowFields), len(large.RowFields))
	}
	for _, k := range large.RowFields {
		if k == "stock" || k == "tags" {
			if contains(small.RowFields, k) {
				t.Fatalf("小屏不应含 %q：%v", k, small.RowFields)
			}
		}
	}
}

func TestMiniNarrowerThanWeb(t *testing.T) {
	data := ProductData(seed(t))
	reg := ProductRegistry()
	web, _, _ := Build(reg, tier.Profile{Platform: tier.Web, Device: tier.Large}, data)
	mini, _, _ := Build(reg, tier.Profile{Platform: tier.Mini, Device: tier.Large}, data)
	if len(mini.RowFields) >= len(web.RowFields) {
		t.Fatalf("小程序行字段 %d 应少于 Web %d", len(mini.RowFields), len(web.RowFields))
	}
	if mini.InlineBytes >= web.InlineBytes {
		t.Fatalf("小程序内联体积 %d 应小于 Web %d", mini.InlineBytes, web.InlineBytes)
	}
}

func TestAllProfilesWithinBudget(t *testing.T) {
	data := ProductData(seed(t))
	reg := ProductRegistry()
	for _, p := range []tier.Profile{
		{Platform: tier.Web, Device: tier.Large},
		{Platform: tier.Web, Device: tier.Small},
		{Platform: tier.Mini, Device: tier.Large},
		{Platform: tier.Mini, Device: tier.Small},
	} {
		plan, snap, err := Build(reg, p, data)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if err := Verify(plan, data); err != nil {
			t.Fatalf("%s 校验失败：%v", p, err)
		}
		for k := range snap {
			if strings.HasPrefix(k, "opt.") {
				t.Fatalf("%s 首屏混入下拉字段 %q", p, k)
			}
			for _, d := range []string{"specs", "desc", "imageAlt"} {
				if strings.HasSuffix(k, "."+d) {
					t.Fatalf("%s 首屏混入详情字段 %q", p, k)
				}
			}
		}
	}
}

func TestCompressionKeepsLargeProfileUnderBudget(t *testing.T) {
	data := ProductData(seed(t))
	reg := ProductRegistry()
	plan, _, err := Build(reg, tier.Profile{Platform: tier.Web, Device: tier.Large}, data)
	if err != nil {
		t.Fatal(err)
	}
	if plan.RawBytes <= plan.InlineBytes {
		t.Fatalf("大档应体现压缩收益：raw=%d inline=%d", plan.RawBytes, plan.InlineBytes)
	}
	if plan.RawBytes < 1<<12 {
		t.Fatalf("对照条件不足：未压缩体积过小 %d", plan.RawBytes)
	}
}

func TestFullVsTrimmedDeterministic(t *testing.T) {
	data := ProductData(seed(t))
	reg := ProductRegistry()
	full := ssr.Snapshot(FullSnapshot(reg, data))
	plan, trimmed, err := Build(reg, tier.Profile{Platform: tier.Web, Device: tier.Large}, data)
	if err != nil {
		t.Fatal(err)
	}
	fullCost := DefaultCost()
	if fullCost.Transfer(len(ssr.Encode(full))) <= fullCost.Transfer(plan.InlineBytes) {
		t.Fatal("全量应显著大于裁剪")
	}
	// 同样的输入重复构建，结果必须逐字节相同。
	plan2, trimmed2, _ := Build(reg, tier.Profile{Platform: tier.Web, Device: tier.Large}, data)
	if ssr.Encode(trimmed) != ssr.Encode(trimmed2) || plan.InlineBytes != plan2.InlineBytes {
		t.Fatal("裁剪结果不确定")
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func ExampleBuild() {
	data := ProductData(catalog.Seed(100))
	plan, _, _ := Build(ProductRegistry(), tier.Profile{Platform: tier.Web, Device: tier.Small}, data)
	fmt.Println(strings.Join(plan.MustFetch(), ","))
	// Output: title,total,id,name,price,badge
}
