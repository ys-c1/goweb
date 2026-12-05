package frag

import (
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"

	"goweb/internal/model"
)

// TestSharedCrossTalk 对照模式：共享字典下后写覆盖前写，必然串数据。
// 加锁是为了让共享 map 的并发访问不触发 Go 的 fatal（真实事故里是无锁竞争），
// 串数据本身由"同一引用 + 覆盖"决定，与锁无关。
func TestSharedCrossTalk(t *testing.T) {
	const rounds = 200
	var crossed int
	for n := 0; n < rounds; n++ {
		base := map[string]any{"slot": ""}
		var mu sync.Mutex
		written := sync.WaitGroup{}
		written.Add(2)
		read := make(chan struct{})

		r, err := New(Shared, 0, []Fragment{
			{Name: "rec", Fn: func(d map[string]any) (string, error) {
				mu.Lock()
				d["slot"] = "rec"
				mu.Unlock()
				written.Done()
				<-read
				mu.Lock()
				got := d["slot"].(string)
				mu.Unlock()
				return got, nil
			}},
			{Name: "cart", Fn: func(d map[string]any) (string, error) {
				mu.Lock()
				d["slot"] = "cart"
				mu.Unlock()
				written.Done()
				<-read
				mu.Lock()
				got := d["slot"].(string)
				mu.Unlock()
				return got, nil
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			written.Wait() // 两个片段都写完，再同时放行回读，放大覆盖窗口
			close(read)
		}()
		out, err := r.Render(base)
		if err != nil {
			t.Fatal(err)
		}
		// 两个片段回读同一个 slot，共享时结果必然相同（都等于后写者），至少一个读到的不是自己写的值。
		if out["rec"] == out["cart"] && (out["rec"] != "rec" || out["cart"] != "cart") {
			crossed++
		}
	}
	if crossed == 0 {
		t.Fatal("共享模式应稳定复现串数据，实际为零，测试失效")
	}
	t.Logf("共享模式串数据占比：%d/%d = %.0f%%", crossed, rounds, float64(crossed)*100/rounds)
}

// TestIsolatedNoCrossTalk 隔离模式：每个片段拿到独立字典，任何轮次都不串。
func TestIsolatedNoCrossTalk(t *testing.T) {
	const rounds = 200
	for n := 0; n < rounds; n++ {
		base := map[string]any{"slot": ""}
		written := sync.WaitGroup{}
		written.Add(2)
		read := make(chan struct{})

		r, err := New(Isolated, 0, []Fragment{
			{Name: "rec", Fn: func(d map[string]any) (string, error) {
				d["slot"] = "rec"
				written.Done()
				<-read
				return d["slot"].(string), nil
			}},
			{Name: "cart", Fn: func(d map[string]any) (string, error) {
				d["slot"] = "cart"
				written.Done()
				<-read
				return d["slot"].(string), nil
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			written.Wait()
			close(read)
		}()
		out, err := r.Render(base)
		if err != nil {
			t.Fatal(err)
		}
		if out["rec"] != "rec" || out["cart"] != "cart" {
			t.Fatalf("第 %d 轮串数据：%v", n, out)
		}
	}
}

// TestSharedCrossTalkNaturalTiming 观测写窗口可交错时的共享串数据率。
// 写后让出调度（Gosched）打开"写→读"窗口，让另一片段有机会插入覆盖；
// 锁只护住单次 map 访问，不覆盖整个窗口，既不触发并发写 fatal，又产生真实交错。
//
// 关键点：串数据率 = 写窗口的重叠率，由调度与业务耗时决定，没有固定值
// （线上实测约三成；本测试把窗口拉到最满，故接近满发）。只要窗口能重叠就会污染，
// 而隔离模式在任何重叠率下都为零，这才是要锁死的结论。比例只观测、不硬断言。
func TestSharedCrossTalkNaturalTiming(t *testing.T) {
	const rounds = 500
	var crossed int
	for n := 0; n < rounds; n++ {
		base := map[string]any{"slot": ""}
		var mu sync.Mutex
		writeThenRead := func(d map[string]any, mine string) string {
			mu.Lock()
			d["slot"] = mine
			mu.Unlock()
			runtime.Gosched() // 让出，给另一片段插入覆盖的机会
			mu.Lock()
			got := d["slot"].(string)
			mu.Unlock()
			return got
		}
		r, err := New(Shared, 0, []Fragment{
			{Name: "rec", Fn: func(d map[string]any) (string, error) {
				return writeThenRead(d, "rec"), nil
			}},
			{Name: "cart", Fn: func(d map[string]any) (string, error) {
				return writeThenRead(d, "cart"), nil
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		out, err := r.Render(base)
		if err != nil {
			t.Fatal(err)
		}
		if out["rec"] != "rec" || out["cart"] != "cart" {
			crossed++
		}
	}
	pct := float64(crossed) * 100 / rounds
	if crossed == 0 {
		t.Fatal("写窗口可交错时共享模式应观察到串数据，实际为零，测试失效")
	}
	t.Logf("写窗口高重叠下共享串数据率：%d/%d = %.1f%%（重叠率决定比例；隔离模式恒为 0）", crossed, rounds, pct)
}

// TestBaseUntouched 隔离模式下片段对副本的写入不能回灌到底表。
func TestBaseUntouched(t *testing.T) {
	base := map[string]any{"slot": "origin", "nested": map[string]any{"k": "v"}}
	r, err := New(Isolated, 0, []Fragment{
		{Name: "f", Fn: func(d map[string]any) (string, error) {
			d["slot"] = "changed"
			d["nested"].(map[string]any)["k"] = "changed"
			return "ok", nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Render(base); err != nil {
		t.Fatal(err)
	}
	if base["slot"] != "origin" || base["nested"].(map[string]any)["k"] != "v" {
		t.Fatalf("底表被污染：%v", base)
	}
}

// TestDeepCopyBelowThreshold 小数据走深拷贝：嵌套 map 也是独立副本。
func TestDeepCopyBelowThreshold(t *testing.T) {
	base := map[string]any{"nested": map[string]any{"k": "v"}}
	r, err := New(Isolated, 100, []Fragment{
		{Name: "a", Fn: func(d map[string]any) (string, error) {
			d["nested"].(map[string]any)["k"] = "a"
			return "a", nil
		}},
		{Name: "b", Fn: func(d map[string]any) (string, error) {
			d["nested"].(map[string]any)["k"] = "b"
			return "b", nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Render(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || base["nested"].(map[string]any)["k"] != "v" {
		t.Fatalf("深拷贝应隔离嵌套且不改底表：out=%v base=%v", out, base)
	}
}

// TestShallowCopyAboveThreshold 大数据降级浅拷贝：顶层隔离，嵌套按约定只读。
func TestShallowCopyAboveThreshold(t *testing.T) {
	base := map[string]any{"slot": "", "big": makeBig(300)}
	r, err := New(Isolated, 10, []Fragment{
		{Name: "a", Fn: func(d map[string]any) (string, error) {
			d["slot"] = "a"
			return d["slot"].(string), nil
		}},
		{Name: "b", Fn: func(d map[string]any) (string, error) {
			d["slot"] = "b"
			return d["slot"].(string), nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Render(base)
	if err != nil {
		t.Fatal(err)
	}
	if out["a"] != "a" || out["b"] != "b" {
		t.Fatalf("浅拷贝下顶层 key 也必须隔离：%v", out)
	}
	if base["slot"] != "" {
		t.Fatalf("底表顶层被改：%v", base)
	}
}

// TestSizeThreshold 直接核对节点计数，确认阈值分档与设计一致。
func TestSizeThreshold(t *testing.T) {
	small := map[string]any{"a": 1, "b": map[string]any{"c": 2}}
	if n := sizeOf(small); n != 4 { // map + a叶子 + 内层map + c叶子
		t.Fatalf("小数据节点数应为 4，实为 %d", n)
	}
	if n := sizeOf(makeBig(300)); n <= DefaultNodeThreshold {
		t.Fatalf("大数据节点数应超阈值，实为 %d", n)
	}
}

// TestJoinErrors 多个片段失败时错误被聚合并保留，成功片段仍返回。
func TestJoinErrors(t *testing.T) {
	boom := errors.New("boom")
	r, err := New(Isolated, 0, []Fragment{
		{Name: "ok", Fn: func(map[string]any) (string, error) { return "yes", nil }},
		{Name: "bad", Fn: func(map[string]any) (string, error) { return "", boom }},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Render(nil)
	if err == nil || !strings.Contains(err.Error(), "bad") || !errors.Is(err, boom) {
		t.Fatalf("应聚合 bad 的错误，实为 %v", err)
	}
	if out["ok"] != "yes" {
		t.Fatalf("成功片段应照常返回：%v", out)
	}
}

// TestNewRejects 入参校验。
func TestNewRejects(t *testing.T) {
	if _, err := New(Isolated, 0, nil); !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("空片段应报参数错，实为 %v", err)
	}
	if _, err := New(Isolated, 0, []Fragment{{Name: "x", Fn: nil}}); !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("空函数应报参数错，实为 %v", err)
	}
	if _, err := New(Isolated, 0, []Fragment{
		{Name: "x", Fn: func(map[string]any) (string, error) { return "", nil }},
		{Name: "x", Fn: func(map[string]any) (string, error) { return "", nil }},
	}); !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("重名应报参数错，实为 %v", err)
	}
}

// makeBig 造一个节点数可控的大字典：顶层挂 n 个叶子。
func makeBig(n int) map[string]any {
	m := make(map[string]any, n)
	for i := 0; i < n; i++ {
		m[string(rune('a'+i%26))+itoa(i)] = i
	}
	return m
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
