// Package tmpl 是最小模板引擎：布局 + 具名插槽 + 片段 + 条件块。
package tmpl

import (
	"fmt"
	"regexp"
	"strings"

	"goweb/internal/model"
)

var (
	reSlot    = regexp.MustCompile(`\{\{slot:([a-zA-Z0-9_]+)\}\}`)
	rePartial = regexp.MustCompile(`\{\{partial:([a-zA-Z0-9_]+)\}\}`)
	reVar     = regexp.MustCompile(`\{\{([a-zA-Z0-9_.]+)\}\}`)
	reIf      = regexp.MustCompile(`\{\{#if ([a-zA-Z0-9_.]+)\}\}([\s\S]*?)\{\{/if\}\}`)
)

// Render 依次处理条件块、变量、片段、插槽；未提供的变量保留原样，便于发现漏填。
func Render(layout string, partials, slots map[string]string, page model.Page) (string, error) {
	if layout == "" {
		return "", fmt.Errorf("%w: 布局为空", model.ErrBadOption)
	}
	out := layout

	out = reIf.ReplaceAllStringFunc(out, func(m string) string {
		g := reIf.FindStringSubmatch(m)
		if truthy(page.Data[g[1]]) {
			return g[2]
		}
		return ""
	})

	out = reVar.ReplaceAllStringFunc(out, func(m string) string {
		g := reVar.FindStringSubmatch(m)[1]
		if g == "title" {
			return page.Title
		}
		if v, ok := page.Data[g]; ok {
			return fmt.Sprint(v)
		}
		return m
	})

	out = rePartial.ReplaceAllStringFunc(out, func(m string) string {
		name := rePartial.FindStringSubmatch(m)[1]
		if s, ok := partials[name]; ok {
			return s
		}
		return ""
	})

	out = reSlot.ReplaceAllStringFunc(out, func(m string) string {
		name := reSlot.FindStringSubmatch(m)[1]
		if s, ok := slots[name]; ok {
			return s
		}
		return ""
	})

	// 插槽内容里也可能带变量，再走一遍变量替换。
	out = reVar.ReplaceAllStringFunc(out, func(m string) string {
		g := reVar.FindStringSubmatch(m)[1]
		if g == "title" {
			return page.Title
		}
		if v, ok := page.Data[g]; ok {
			return fmt.Sprint(v)
		}
		return m
	})

	return out, nil
}

// SlotNames 按出现顺序返回布局里全部 {{slot:name}} 占位名（去重）。
// 供插槽契约（internal/slot）做“声明 vs 模板占位”的双向核对。
func SlotNames(layout string) []string {
	matches := reSlot.FindAllStringSubmatch(layout, -1)
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, g := range matches {
		name := g[1]
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return strings.TrimSpace(x) != ""
	case int:
		return x != 0
	}
	return true
}
