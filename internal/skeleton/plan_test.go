package skeleton

import (
	"strings"
	"testing"
)

func TestOrderedByPriorityStable(t *testing.T) {
	spec, err := NewSpec(
		Block{Name: "footer", Label: "页脚", Priority: PriorityFooter, Geom: Geom{Real: Box{Height: 88}, Skel: Box{Height: 88}}},
		Block{Name: "nav", Label: "导航", Priority: PriorityChrome, Geom: Geom{Real: Box{Height: 64}, Skel: Box{Height: 64}}},
		Block{Name: "feed-a", Label: "列表A", Priority: PrioritySecondary, Geom: Geom{Real: Box{Height: 100}, Skel: Box{Height: 100}}},
		Block{Name: "feed-b", Label: "列表B", Priority: PrioritySecondary, Geom: Geom{Real: Box{Height: 100}, Skel: Box{Height: 100}}},
		Block{Name: "hero", Label: "主视觉", Priority: PriorityHero, Geom: Geom{Real: Box{Height: 260}, Skel: Box{Height: 260}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	got := spec.OrderNames()
	want := []string{"nav", "hero", "feed-a", "feed-b", "footer"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("优先级顺序错误：got %v want %v", got, want)
	}
	if idx := spec.PriorityIndex("feed-b"); idx != 3 {
		t.Fatalf("feed-b 应在优先级序下标 3，实为 %d", idx)
	}
	tiers := spec.Tiers()
	if len(tiers) != 4 { // 100 / 90 / 70(两块同层) / 10
		t.Fatalf("应分 4 层，实为 %d：%+v", len(tiers), tiers)
	}
	if len(tiers[2].Blocks) != 2 || tiers[2].Name == "" {
		t.Fatalf("P1 次级层应含两块且有层名：%+v", tiers[2])
	}
}

func TestSpecValidation(t *testing.T) {
	good := Block{Name: "a", Label: "A", Geom: Geom{Real: Box{Height: 10}, Skel: Box{Height: 10}}}
	cases := []struct {
		name string
		bs   []Block
	}{
		{"空名", []Block{{Label: "x", Geom: Geom{Real: Box{Height: 1}, Skel: Box{Height: 1}}}}},
		{"空标签", []Block{{Name: "x", Geom: Geom{Real: Box{Height: 1}, Skel: Box{Height: 1}}}}},
		{"重名", []Block{good, {Name: "a", Label: "B", Geom: Geom{Real: Box{Height: 1}, Skel: Box{Height: 1}}}}},
		{"零高度", []Block{{Name: "x", Label: "X", Geom: Geom{Real: Box{Height: 0}, Skel: Box{Height: 1}}}}},
	}
	for _, c := range cases {
		if _, err := NewSpec(c.bs...); err == nil {
			t.Fatalf("%s 应报错", c.name)
		}
	}
}

func TestOrderViewsSorts(t *testing.T) {
	views := []PageView{
		{Block: Block{Name: "low", Priority: 10}, State: StateReady, HTML: "<p>low</p>"},
		{Block: Block{Name: "high", Priority: 100}, State: StateLoading, HTML: "skel"},
	}
	ordered := OrderViews(views)
	if ordered[0].Block.Name != "high" || ordered[1].Block.Name != "low" {
		t.Fatalf("视图应按优先级排序：%s,%s", ordered[0].Block.Name, ordered[1].Block.Name)
	}
}
