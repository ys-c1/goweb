package ssr

import (
	"errors"
	"testing"
)

func TestEncodeStable(t *testing.T) {
	a := Snapshot{"b": "2", "a": "1"}
	b := Snapshot{"a": "1", "b": "2"}
	if Encode(a) != Encode(b) {
		t.Fatalf("键序不同应同串：%q %q", Encode(a), Encode(b))
	}
	if CacheKey("/p", a) != CacheKey("/p", b) {
		t.Fatal("缓存键应与键序无关")
	}
}

func TestRoundTrip(t *testing.T) {
	s := Snapshot{"k": "v w", "x": "1"}
	raw := Encode(s)
	got, err := Decode(raw)
	if err != nil || got["k"] != "v w" {
		t.Fatalf("往返失败：%v %v", got, err)
	}
}

func TestDecodeReject(t *testing.T) {
	if _, err := Decode("no-equals"); err == nil {
		t.Fatal("缺等号应报错")
	}
}

func TestWarm(t *testing.T) {
	n := Warm([]string{"/a", "/b", "/c"}, func(p string) error {
		if p == "/b" {
			return errors.New("x")
		}
		return nil
	})
	if n != 2 {
		t.Fatalf("应成功 2 个，实为 %d", n)
	}
}
