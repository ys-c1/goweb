// Package catalog 生成演示用的商品表：整表列表 + 详情 + 下拉选项。
package catalog

import (
	"fmt"
	"sort"
)

// Item 是一件商品。
type Item struct {
	ID       string
	Title    string
	Price    int
	Specs    string
	Desc     string
	Stock    int
	Tags     []string
	ImageAlt string
}

// List 是商品表形状的容器。
type List struct {
	Items []Item
	// Options 只被下拉框用到的数据：分类、供应商、仓库等筛选枚举。
	Options map[string][]string
}

// Seed 生成 n 件商品的演示表；每件的详情/规格字段都被拉长，模拟整表序列化后的大体积。
func Seed(n int) List {
	cats := []string{"数码", "家居", "服饰", "食品", "图书", "运动", "美妆", "母婴"}
	suppliers := make([]string, 0, 40)
	for i := 0; i < 40; i++ {
		suppliers = append(suppliers, fmt.Sprintf("供应商-%02d", i))
	}
	warehouses := []string{"华东仓", "华南仓", "华北仓", "西南仓", "海外仓"}
	statuses := []string{"在售", "预售", "缺货", "下架"}
	payments := []string{"在线支付", "货到付款", "分期免息", "企业转账"}

	items := make([]Item, 0, n)
	for i := 0; i < n; i++ {
		items = append(items, Item{
			ID:    fmt.Sprintf("SKU%05d", i),
			Title: fmt.Sprintf("%s优选第 %d 号", cats[i%len(cats)], i+1),
			Price: 99 + (i*37)%9000,
			// 规格与详情只在详情页可见，首屏列表用不到。
			Specs: fmt.Sprintf("颜色:%s;尺码:%s;材质:%s", cats[(i+1)%len(cats)], []string{"S", "M", "L", "XL"}[i%4], []string{"棉", "涤纶", "真丝", "混纺"}[i%4]),
			Desc:  fmt.Sprintf("这是第 %d 号商品的详情文案，包含卖点、参数、售后说明与长尾关键词。", i+1),
			Stock: (i * 7) % 500,
			Tags:  []string{statuses[i%len(statuses)], payments[i%len(payments)]},
			// 图片替代文本同样只在详情/无障碍场景使用。
			ImageAlt: fmt.Sprintf("第 %d 号商品主图：%s", i+1, cats[i%len(cats)]),
		})
	}
	return List{
		Items: items,
		Options: map[string][]string{
			"category":  cats,
			"supplier":  suppliers,
			"warehouse": warehouses,
			"status":    statuses,
			"payment":   payments,
		},
	}
}

// SortByPrice 返回按价格升序的副本视图，便于演示"同一份数据不同视图"。
func (l List) SortByPrice() []Item {
	out := append([]Item(nil), l.Items...)
	sort.Slice(out, func(i, j int) bool { return out[i].Price < out[j].Price })
	return out
}

// FirstN 返回前 n 件，模拟首屏只展示第一页。
func (l List) FirstN(n int) []Item {
	if n > len(l.Items) {
		n = len(l.Items)
	}
	return l.Items[:n]
}
