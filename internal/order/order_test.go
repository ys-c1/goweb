package order

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"goweb/internal/idempotency"
)

func validFields() map[string]string {
	return map[string]string{
		"name":    "张三",
		"phone":   "13800138000",
		"sku":     "sku-a",
		"qty":     "2",
		"address": "北京市朝阳区测试路 1 号",
	}
}

func newTestService(t *testing.T, keyer idempotency.KeyFunc) (*Service, *Repository) {
	t.Helper()
	st := idempotency.NewStore(time.Hour)
	repo := NewRepository()
	return NewService(st, repo, keyer), repo
}

func TestCreateDoubleSubmitSameTokenOneOrder(t *testing.T) {
	svc, repo := newTestService(t, nil)
	ctx := context.Background()
	in := CreateInput{UserID: "ann", Token: "tok-1", Timestamp: "t1", Fields: validFields()}

	o1, replay1, err := svc.Create(ctx, in)
	if err != nil || replay1 {
		t.Fatalf("首次下单应成功且非回放：o=%v replay=%v err=%v", o1, replay1, err)
	}
	// 双击的第二击：时间戳不同，但令牌与内容相同。
	in2 := in
	in2.Timestamp = "t2-different"
	o2, replay2, err := svc.Create(ctx, in2)
	if err != nil || !replay2 {
		t.Fatalf("双击第二请求应回放：o=%v replay=%v err=%v", o2, replay2, err)
	}
	if o1.ID != o2.ID {
		t.Fatalf("两次响应必须是同一张订单：%s vs %s", o1.ID, o2.ID)
	}
	if repo.Count() != 1 {
		t.Fatalf("订单表应只有 1 条，实得 %d", repo.Count())
	}
}

func TestCreateRetryAfterTimeoutReusesToken(t *testing.T) {
	svc, repo := newTestService(t, nil)
	ctx := context.Background()
	in := CreateInput{UserID: "ann", Token: "tok-retry", Fields: validFields()}
	o1, _, err := svc.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	// 数秒后的网关重试：新时间戳、新 request-id，同一令牌同一请求体。
	in2 := in
	in2.Timestamp = time.Now().Add(3 * time.Second).Format(time.RFC3339Nano)
	in2.RequestID = "req-retry-2"
	o2, replay, err := svc.Create(ctx, in2)
	if err != nil || !replay || o2.ID != o1.ID {
		t.Fatalf("重试应回放首次订单：replay=%v o2=%v err=%v", replay, o2, err)
	}
	if repo.Count() != 1 {
		t.Fatalf("重试不得新建订单，count=%d", repo.Count())
	}
}

func TestConcurrentDoubleClickCreatesExactlyOne(t *testing.T) {
	svc, repo := newTestService(t, nil)
	const n = 32
	var wg sync.WaitGroup
	start := make(chan struct{})
	ids := make(chan string, n)
	replays := make(chan bool, n)
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			in := CreateInput{UserID: "ann", Token: "tok-race", Timestamp: "ts", Fields: validFields()}
			o, replay, err := svc.Create(context.Background(), in)
			if err != nil {
				errs <- err
				return
			}
			ids <- o.ID
			replays <- replay
		}(i)
	}
	close(start)
	wg.Wait()
	close(ids)
	close(replays)
	close(errs)
	for e := range errs {
		t.Fatalf("并发下单出错: %v", e)
	}
	first := ""
	created := 0
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatalf("并发请求返回了不同订单：%s != %s", id, first)
		}
	}
	for r := range replays {
		if !r {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("并发中应只有 1 个真正建单，实得 %d", created)
	}
	if repo.Count() != 1 {
		t.Fatalf("订单表应有 1 条，实得 %d", repo.Count())
	}
}

func TestSameTokenDifferentPayloadConflict(t *testing.T) {
	svc, repo := newTestService(t, nil)
	ctx := context.Background()
	f1 := validFields()
	svc.Create(ctx, CreateInput{UserID: "ann", Token: "tok-drift", Fields: f1})

	f2 := validFields()
	f2["qty"] = "9" // 同令牌但内容不同
	_, replay, err := svc.Create(ctx, CreateInput{UserID: "ann", Token: "tok-drift", Fields: f2})
	if !errors.Is(err, idempotency.ErrPayloadMismatch) {
		t.Fatalf("同键异体应冲突，replay=%v err=%v", replay, err)
	}
	if repo.Count() != 1 {
		t.Fatal("冲突不得建第二张单")
	}
}

func TestDifferentTokenSameContentIsDistinctOrder(t *testing.T) {
	// 用户刻意用相同内容再下一单：新令牌 → 新订单（正确语义，不能被自然键误杀）。
	svc, repo := newTestService(t, nil)
	ctx := context.Background()
	f := validFields()
	o1, _, err := svc.Create(ctx, CreateInput{UserID: "ann", Token: "tok-checkout-1", Fields: f})
	if err != nil {
		t.Fatal(err)
	}
	o2, replay, err := svc.Create(ctx, CreateInput{UserID: "ann", Token: "tok-checkout-2", Fields: f})
	if err != nil || replay {
		t.Fatalf("新下单意图应有新令牌并建单：replay=%v err=%v", replay, err)
	}
	if o1.ID == o2.ID || repo.Count() != 2 {
		t.Fatalf("应建两张订单：o1=%s o2=%s count=%d", o1.ID, o2.ID, repo.Count())
	}
}

func TestValidationFailureDoesNotConsumeToken(t *testing.T) {
	svc, repo := newTestService(t, nil)
	ctx := context.Background()
	bad := validFields()
	bad["phone"] = "123"
	_, _, err := svc.Create(ctx, CreateInput{UserID: "ann", Token: "tok-form", Fields: bad})
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Errs["phone"] == "" {
		t.Fatalf("应返回字段校验错误，实得 %v", err)
	}
	if repo.Count() != 0 {
		t.Fatal("校验失败不应建单")
	}
	// 修正后用同一令牌提交应成功（令牌未被占用）。
	o, replay, err := svc.Create(ctx, CreateInput{UserID: "ann", Token: "tok-form", Fields: validFields()})
	if err != nil || replay || o == nil {
		t.Fatalf("校验失败后同令牌重试应成功：o=%v replay=%v err=%v", o, replay, err)
	}
}

func TestMissingUserOrToken(t *testing.T) {
	svc, _ := newTestService(t, nil)
	ctx := context.Background()
	if _, _, err := svc.Create(ctx, CreateInput{Token: "t", Fields: validFields()}); !errors.Is(err, ErrNoUser) {
		t.Fatalf("缺用户应 ErrNoUser，实得 %v", err)
	}
	if _, _, err := svc.Create(ctx, CreateInput{UserID: "u", Fields: validFields()}); !errors.Is(err, ErrMissingToken) {
		t.Fatalf("缺令牌应 ErrMissingToken，实得 %v", err)
	}
}

func TestKeyAblationTimestampOnlyFailsDedup(t *testing.T) {
	// 用时间戳键：两次请求时间戳不同 → 两张订单（复现事故）。
	svc, repo := newTestService(t, idempotency.TimestampOnlyKey)
	ctx := context.Background()
	f := validFields()
	svc.Create(ctx, CreateInput{UserID: "ann", Token: "tok", Timestamp: "ts-1", Fields: f})
	_, replay, err := svc.Create(ctx, CreateInput{UserID: "ann", Token: "tok", Timestamp: "ts-2", Fields: f})
	if err != nil {
		t.Fatal(err)
	}
	if replay {
		t.Fatal("时间戳键不应去重")
	}
	if repo.Count() != 2 {
		t.Fatalf("时间戳键下应建 2 条订单，实得 %d", repo.Count())
	}
}
