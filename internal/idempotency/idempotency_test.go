package idempotency

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeyStableAcrossTimestampAndSensitiveToScope(t *testing.T) {
	m1 := Materials{UserID: "u1", FormID: "order.create.v1", Token: "tok-1", PayloadFP: "fp", Timestamp: "t-1"}
	m2 := m1
	m2.Timestamp = "t-2" // 双击的两个请求时间戳不同
	m2.RequestID = "req-2"

	k1, k2 := FullKey(m1), FullKey(m2)
	if k1 != k2 {
		t.Fatalf("生产键不得包含时间戳/请求 ID，两次键应相同：%s vs %s", k1, k2)
	}
	if k1 == "" || len(k1) != 64 {
		t.Fatalf("应为 SHA-256 hex（64 字符），实得 %q", k1)
	}

	// 用户/表单/令牌变化都必须改变生产键。
	scopeCases := map[string]Materials{
		"user":  func() Materials { m := m1; m.UserID = "u2"; return m }(),
		"form":  func() Materials { m := m1; m.FormID = "invoice.apply.v1"; return m }(),
		"token": func() Materials { m := m1; m.Token = "tok-2"; return m }(),
	}
	for name, m := range scopeCases {
		if FullKey(m) == k1 {
			t.Fatalf("键缺少 %s 区分：字段变化后键未变", name)
		}
	}

	// 载荷指纹按设计不进 FullKey（它作为记录绑定做同键异体冲突检测）：
	// 仅载荷变化时 FullKey 不变，这样同令牌不同体能走到 ErrPayloadMismatch。
	mPayload := m1
	mPayload.PayloadFP = "fp2"
	if FullKey(mPayload) != k1 {
		t.Fatal("FullKey 不应包含载荷指纹；载荷一致性由 Store.Begin 校验")
	}
	// 显式把载荷纳入键的构造则必须对载荷敏感。
	if FullKeyWithPayload(m1) == FullKeyWithPayload(mPayload) {
		t.Fatal("FullKeyWithPayload 应对载荷变化敏感")
	}

	// 反例：时间戳键对双击必然不同。
	if TimestampOnlyKey(m1) == TimestampOnlyKey(m2) {
		t.Fatal("时间戳不同时，TimestampOnlyKey 必须不同（否则反例不成立）")
	}
}

func TestEncodeKeyNoAmbiguousConcat(t *testing.T) {
	// 长度前缀编码必须消除拼接歧义。
	a := EncodeKey(Part{Name: "ab", Value: "c"}, Part{Name: "x", Value: "y"})
	b := EncodeKey(Part{Name: "a", Value: "bc"}, Part{Name: "x", Value: "y"})
	if a == b {
		t.Fatal("不同字段切分不应得到相同键")
	}
}

func TestCanonicalFormDeterministic(t *testing.T) {
	f1 := map[string]string{"b": "2", "a": "1", "c": "3"}
	f2 := map[string]string{"c": "3", "a": "1", "b": "2"} // 不同 map 遍历顺序
	if string(CanonicalForm(f1)) != string(CanonicalForm(f2)) {
		t.Fatalf("规范化结果应与 map 顺序无关：\n%s\n%s", CanonicalForm(f1), CanonicalForm(f2))
	}
	if Fingerprint(CanonicalForm(f1)) != Fingerprint(CanonicalForm(f2)) {
		t.Fatal("指纹应一致")
	}
}

func TestStoreReplaySamePayloadAndConflict(t *testing.T) {
	st := NewStore(time.Hour)
	ctx := context.Background()
	key := FullKey(Materials{UserID: "u1", FormID: "order.create.v1", Token: "t1"})

	c1, err := st.Begin(ctx, key, "fp-1")
	if err != nil || !c1.Won {
		t.Fatalf("首次 Begin 应赢得执行权：%+v err=%v", c1, err)
	}
	if err := st.Complete(key, Outcome{OrderID: "ORD-1"}); err != nil {
		t.Fatal(err)
	}

	// 双击/重试：同键同体 → 回放。
	c2, err := st.Begin(ctx, key, "fp-1")
	if err != nil || c2.Won {
		t.Fatalf("重复请求应回放而非抢占：%+v err=%v", c2, err)
	}
	if c2.Record.Outcome.OrderID != "ORD-1" {
		t.Fatalf("应回放首次订单 ORD-1，实得 %q", c2.Record.Outcome.OrderID)
	}

	// 同键异体 → 冲突。
	_, err = st.Begin(ctx, key, "fp-2")
	if !errors.Is(err, ErrPayloadMismatch) {
		t.Fatalf("同键不同体应返回 ErrPayloadMismatch，实得 %v", err)
	}
}

func TestStoreConcurrentDoubleSubmitCreatesOnce(t *testing.T) {
	st := NewStore(time.Hour)
	key := FullKey(Materials{UserID: "u1", FormID: "order.create.v1", Token: "double"})
	ctx := context.Background()

	const n = 64
	var wg sync.WaitGroup
	start := make(chan struct{})
	var mu sync.Mutex
	var winners, replays, beginErrs atomic.Int64
	orderIDs := map[string]int{}

	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			c, err := st.Begin(ctx, key, "fp")
			if err != nil {
				beginErrs.Add(1)
				t.Errorf("Begin 出错: %v", err)
				return
			}
			if c.Won {
				winners.Add(1)
				// 模拟建单耗时，让其它协程进入在途等待。
				time.Sleep(20 * time.Millisecond)
				_ = st.Complete(key, Outcome{OrderID: "ORD-CONCURRENT"})
				return
			}
			replays.Add(1)
			mu.Lock()
			orderIDs[c.Record.Outcome.OrderID]++
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()

	if w := winners.Load(); w != 1 {
		t.Fatalf("并发同键应只有 1 个执行者，实得 %d", w)
	}
	if e := beginErrs.Load(); e != 0 {
		t.Fatalf("并发 Begin 出现 %d 个错误", e)
	}
	if r := replays.Load(); r != n-1 {
		t.Fatalf("其余 %d 个请求都应回放，实得回放 %d", n-1, r)
	}
	if len(orderIDs) != 1 || orderIDs["ORD-CONCURRENT"] != n-1 {
		t.Fatalf("所有回放必须指向同一订单：%v", orderIDs)
	}
}

func TestStoreFailReleasesClaimForRetry(t *testing.T) {
	st := NewStore(time.Hour)
	ctx := context.Background()
	key := "k-fail"

	c1, _ := st.Begin(ctx, key, "fp")
	if !c1.Won {
		t.Fatal("首次应 Winning")
	}
	st.Fail(key, errors.New("db down"))

	c2, err := st.Begin(ctx, key, "fp")
	if err != nil || !c2.Won {
		t.Fatalf("失败释放后重试应重新赢得执行权：%+v err=%v", c2, err)
	}
	_ = st.Complete(key, Outcome{OrderID: "ORD-RETRY"})
	c3, _ := st.Begin(ctx, key, "fp")
	if c3.Won || c3.Record.Outcome.OrderID != "ORD-RETRY" {
		t.Fatal("重试成功后应正常回放")
	}
}

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func TestStoreTTLExpiryAllowsNewExecution(t *testing.T) {
	clk := &fakeClock{now: time.Unix(1_700_000_000, 0)}
	st := NewStoreWithOptions(Options{TTL: time.Minute, Now: clk.Now})
	ctx := context.Background()
	key := "k-ttl"

	c1, err := st.Begin(ctx, key, "fp")
	if err != nil || !c1.Won {
		t.Fatalf("首次占用应成功：%+v err=%v", c1, err)
	}
	_ = st.Complete(key, Outcome{OrderID: "ORD-OLD"})
	clk.now = clk.now.Add(2 * time.Minute) // 超过 TTL

	c2, err := st.Begin(ctx, key, "fp")
	if err != nil || !c2.Won {
		t.Fatalf("过期记录应被清理并允许新执行：%+v err=%v", c2, err)
	}
	_ = st.Complete(key, Outcome{OrderID: "ORD-NEW"})
}

func TestStorePayloadCheckCanBeDisabled(t *testing.T) {
	st := NewStoreWithOptions(Options{TTL: time.Hour, CheckPayload: false})
	ctx := context.Background()
	key := "k-naive"
	c1, err := st.Begin(ctx, key, "fp-v1")
	if err != nil || !c1.Won {
		t.Fatalf("首次占用应成功：%+v err=%v", c1, err)
	}
	_ = st.Complete(key, Outcome{OrderID: "ORD-1"})
	c2, err := st.Begin(ctx, key, "fp-v2")
	if err != nil || c2.Won {
		t.Fatalf("关闭载荷校验时同键异体应回放旧结果：%+v err=%v", c2, err)
	}
	if c2.Record.Outcome.OrderID != "ORD-1" {
		t.Fatal("应回放 ORD-1（这正是朴素实现的错单风险）")
	}
}

func TestNewTokenUniqueness(t *testing.T) {
	a, b := NewToken(), NewToken()
	if a == "" || a == b {
		t.Fatalf("令牌应非空且唯一：%q %q", a, b)
	}
}
