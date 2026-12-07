// Package ssr 的压缩内联往返测试。
package ssr

import (
	"strings"
	"testing"
)

func TestInlineRoundTrip(t *testing.T) {
	s := Snapshot{"k": "v w", "x": "1", "long": strings.Repeat("商品", 50)}
	blob := Inline(s)
	if blob == "" {
		t.Fatal("内联串为空")
	}
	got, err := Uninline(blob)
	if err != nil {
		t.Fatal(err)
	}
	if Encode(got) != Encode(s) {
		t.Fatalf("往返不一致：%q vs %q", Encode(got), Encode(s))
	}
}

func TestInlineCompresses(t *testing.T) {
	s := Snapshot{"a": strings.Repeat("同前缀", 500)}
	raw := len(Encode(s))
	if n := len(Inline(s)); n >= raw {
		t.Fatalf("重复内容应被压缩：raw=%d inline=%d", n, n)
	}
	if CompressOf(Encode(s)) >= raw {
		t.Fatal("CompressOf 应小于原体积")
	}
}

func TestUninlineRejectsGarbage(t *testing.T) {
	if _, err := Uninline("###"); err == nil {
		t.Fatal("非法内联串应报错")
	}
}
