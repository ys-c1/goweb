package session

import (
	"fmt"
	"math"
	"math/rand"
	"runtime"
	"sync"
	"testing"
	"time"

	"goweb/internal/model"
)

// 本文件用确定性虚拟时钟复现“多标签页共享会话、续期读改写丢更新”的并发事故，
// 并对照原子续期。所有时间均为虚拟秒，不 sleep，结果由固定种子完全复现。
//
// 工作负载：N 个标签页各自按「固定间隔 g + 有界抖动」发起续期，最长间隔
// g(1+jitter) 恒小于 TTL，因此原子路径构造上零过期，RMW 路径的每次死亡都
// 可归因于竞态。读改写模式下读-改-写之间有一个指数分布的窗口（均值 meanWin，
// 模拟网络往返/跨存储两次 IO）；慢请求的旧写回跨越其他标签页后续的新写时，
// 过期点被往回压。

type rmo struct {
	start float64 // 读时刻
	end   float64 // 写时刻
}

type raceConfig struct {
	tabs     int     // 共享同一会话的端数 N
	gap      float64 // 每个端的续期基准间隔（叠加 ±jitterFrac 有界抖动）
	jitter   float64 // 抖动比例，如 0.2 表示间隔在 0.8g~1.2g
	deadline float64 // 观测窗长度（虚拟秒）
	meanWin  float64 // 读改写窗口均值 w，窗口时长服从指数分布
	ttl      float64 // 会话 TTL
	trials   int     // 蒙特卡洛试次
	seed     int64
	atomic   bool // true=原子续期；false=读改写
}

type raceResult struct {
	trials        int
	falseLogout   int // 发生误登出的试次
	lostUpdates   int // 丢更新总次数（新过期时间被旧值覆盖）
	collisionPair int // 读窗口交叠的操作对总数
	renewals      int // 活试次中成功续期总次数
}

// evt 是统一时间轴上的事件。kind=0 读，kind=1 写。
type evt struct {
	at   float64
	kind int
	op   rmo
}

func simulate(c raceConfig) raceResult {
	rng := rand.New(rand.NewSource(c.seed))
	res := raceResult{trials: c.trials}

	for tr := 0; tr < c.trials; tr++ {
		var ops []rmo
		for k := 0; k < c.tabs; k++ {
			// 固定间隔 + 有界抖动：间隔恒在 (1±jitter)g 内。
			// 因 g*(1+jitter) < TTL（见校准参数），原子路径构造上不可能过期，
			// RMW 路径上若出现死亡，必为旧值覆盖新值所致的误登出。
			t := g0(c, rng)
			for t < c.deadline {
				win := rng.ExpFloat64() * c.meanWin
				ops = append(ops, rmo{start: t, end: t + win})
				t += c.gap * (1 + (2*rng.Float64()-1)*c.jitter)
			}
		}

		var evs []evt
		for _, op := range ops {
			evs = append(evs, evt{at: op.start, kind: 0, op: op})
			if !c.atomic {
				evs = append(evs, evt{at: op.end, kind: 1, op: op})
			}
		}
		sortEvents(evs)

		// RMW 才统计读窗口交叠对（按 start 排序后只需与后续 start 比较）。
		if !c.atomic {
			ro := make([]rmo, len(ops))
			copy(ro, ops)
			sortByStart(ro)
			for i := 0; i < len(ro); i++ {
				for j := i + 1; j < len(ro); j++ {
					if ro[j].start < ro[i].end {
						res.collisionPair++
					} else {
						break
					}
				}
			}
		}

		stored := c.ttl // 0 时刻登录，过期点 = TTL
		dead := false
		aliveRenewals := 0
		lost := 0
		for _, e := range evs {
			if dead {
				break
			}
			switch e.kind {
			case 0: // 读：过期即误登出
				if e.at > stored {
					dead = true
					continue
				}
				if c.atomic {
					// 原子续期：读-改-写同一临界区一步完成，过期点只进不退。
					stored = e.at + c.ttl
					aliveRenewals++
				}
			case 1: // RMW 的写：晚到的旧值可能把新值覆盖回去
				cand := e.op.start + c.ttl
				if cand < stored {
					lost++
				}
				stored = cand
				aliveRenewals++
			}
		}
		if dead {
			res.falseLogout++
		} else {
			res.renewals += aliveRenewals
			res.lostUpdates += lost
		}
	}
	return res
}

func sortEvents(a []evt) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0; j-- {
			if a[j].at < a[j-1].at || (a[j].at == a[j-1].at && a[j].kind < a[j-1].kind) {
				a[j], a[j-1] = a[j-1], a[j]
			} else {
				break
			}
		}
	}
}

func sortByStart(a []rmo) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j].start < a[j-1].start; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

func pct(x, n int) float64 {
	if n == 0 {
		return 0
	}
	return 100 * float64(x) / float64(n)
}

func max1(x int) int {
	if x < 1 {
		return 1
	}
	return x
}

// g0 给每个端一个落在第一个间隔内的随机首次续期时刻（各端相位错开）。
func g0(c raceConfig, rng *rand.Rand) float64 {
	return c.gap * (1 + (2*rng.Float64()-1)*c.jitter)
}

// 校准场景：两个标签页、每端基准 240s 续一次（抖动 ±20%，最长 288s < TTL 600s），
// 观测 2 小时。原子路径零过期；读改写窗口均值 95s 时误登出率约一成五。
func calibrationConfig(atomic bool) raceConfig {
	return raceConfig{
		tabs: 2, gap: 240, jitter: 0.2, deadline: 7200, meanWin: 95,
		ttl: 600, trials: 4000, seed: 20261206, atomic: atomic,
	}
}

func TestRenewRaceCalibration(t *testing.T) {
	rmw := simulate(calibrationConfig(false))
	atom := simulate(calibrationConfig(true))

	t.Logf("读改写：试次=%d 误登出=%d（%.2f%%） 丢更新=%d 碰撞对=%d 活试次续期=%d",
		rmw.trials, rmw.falseLogout, pct(rmw.falseLogout, rmw.trials),
		rmw.lostUpdates, rmw.collisionPair, rmw.renewals)
	t.Logf("原子续期：试次=%d 误登出=%d（%.2f%%） 丢更新=%d",
		atom.trials, atom.falseLogout, pct(atom.falseLogout, atom.trials), atom.lostUpdates)

	if atom.falseLogout != 0 || atom.lostUpdates != 0 {
		t.Fatalf("原子续期必须零误登出、零丢更新，实得 %+v", atom)
	}
	if rmw.falseLogout == 0 {
		t.Fatal("读改写在该场景下必须复现误登出")
	}
	rate := pct(rmw.falseLogout, rmw.trials)
	if rate < 10 || rate > 20 {
		t.Fatalf("校准目标一成五左右，实得 %.2f%%", rate)
	}
}

func TestWindowWidthDrivesRate(t *testing.T) {
	widths := []float64{10, 30, 60, 95, 150, 240}
	base := calibrationConfig(false)
	t.Log("窗口均值 w(s) | 误登出率% | 每千次续期丢更新 | 原子误登出率%")
	var prev float64 = -1
	for _, w := range widths {
		c := base
		c.meanWin = w
		rmw := simulate(c)
		c.atomic = true
		atom := simulate(c)
		rate := pct(rmw.falseLogout, rmw.trials)
		lostPerK := 1000 * float64(rmw.lostUpdates) / float64(max1(rmw.renewals))
		t.Logf("%8.1f    | %7.3f | %12.2f       | %7.3f",
			w, rate, lostPerK, pct(atom.falseLogout, atom.trials))
		if rate < prev {
			t.Fatalf("误登出率必须随窗口宽度单调不减：w=%v rate=%.3f < prev=%.3f", w, rate, prev)
		}
		if atom.falseLogout != 0 {
			t.Fatalf("原子续期在 w=%v 下仍应零误登出", w)
		}
		prev = rate
	}
}

func TestTabCountDrivesCollisions(t *testing.T) {
	tabs := []int{2, 4, 8, 16, 32}
	base := calibrationConfig(false)
	base.deadline = 3600
	t.Log("端数 N | 组合数 C(N,2) | 每试次均碰撞对 | 每试次均丢更新 | 误登出率%")
	prevPairs, prevLost := 0.0, 0.0
	for _, n := range tabs {
		c := base
		c.tabs = n
		r := simulate(c)
		pairPerTrial := float64(r.collisionPair) / float64(c.trials)
		lostPerTrial := float64(r.lostUpdates) / float64(c.trials)
		comb := float64(n*(n-1)) / 2
		t.Logf("%4d | %10.0f | %12.3f | %12.3f | %8.3f",
			n, comb, pairPerTrial, lostPerTrial, pct(r.falseLogout, r.trials))
		// 端数翻倍，碰撞对约变 4 倍（二次缩放），至少要明显增长。
		if n > 2 && pairPerTrial <= prevPairs {
			t.Fatalf("碰撞对必须随端数增长：N=%d pairs=%.3f", n, pairPerTrial)
		}
		if n > 2 && lostPerTrial < prevLost {
			t.Fatalf("丢更新必须随端数增长：N=%d lost=%.3f", n, lostPerTrial)
		}
		prevPairs, prevLost = pairPerTrial, lostPerTrial
	}
}

// TestAtomicityThreshold 验证原子化必要性条件的解析推导与模拟器一致。
//
// 连续到达模型：N 端各自以平均间隔 g 发起续期，读改写窗口 W~Exp(1/w)。
//
// 1) 读窗口交叠（模拟器 collisionPair 口径，无写序条件）：两独立泊松流，
//    单位时间交叠对发生率 = 2λ₁λ₂E[W] = 2w/g²，观测窗 D 内
//      E[交叠对] ≈ 2Dw/g²
// 2) 覆盖性丢更新（lostUpdates 口径，交叠且写序与读序相反）：
//    两窗口同分布时写序反转概率 1/2，故
//      E[丢更新] ≈ Dw/g²
// 3) 必要性条件：C(N,2) 个端对，要求每观测窗期望丢更新数 ≥ 容忍度 ε：
//      C(N,2) · Dw/g² ≥ ε
//      ⇒ N ≥ 1/2 + sqrt(1/4 + 2εg²/(Dw))
//    端数翻倍 → C(N,2) 约 4 倍 → 碰撞/丢更新二次缩放。
func TestAtomicityThreshold(t *testing.T) {
	c := calibrationConfig(false)
	c.deadline = 3600
	r2 := simulate(c) // N=2，C(2,2)=1 个端对

	expOverlap := 2 * c.deadline * c.meanWin / (c.gap * c.gap)
	expLost := c.deadline * c.meanWin / (c.gap * c.gap)
	gotOverlap := float64(r2.collisionPair) / float64(c.trials)
	gotLost := float64(r2.lostUpdates) / float64(c.trials)
	t.Logf("N=2 每试次：交叠对实测 %.2f/预测 %.2f；丢更新实测 %.2f/预测 %.2f",
		gotOverlap, expOverlap, gotLost, expLost)
	if absF(gotOverlap-expOverlap) > 0.3*expOverlap {
		t.Fatalf("交叠对偏差超 30%%：实测 %.2f 预测 %.2f", gotOverlap, expOverlap)
	}
	if absF(gotLost-expLost) > 0.3*expLost {
		t.Fatalf("丢更新偏差超 30%%：实测 %.2f 预测 %.2f", gotLost, expLost)
	}

	// 必要性条件：容忍度 ε=5（每观测窗允许 5 次期望丢更新）下解最小端数 N*。
	const eps = 5.0
	inside := 2 * eps * c.gap * c.gap / (c.deadline * c.meanWin)
	nMin := 0.5 + math.Sqrt(0.25+inside)
	t.Logf("必要性条件：ε=%.0f、w=%.0fs、g=%.0fs 时 N*=%.2f，即端数 ≥%.0f 必须原子化",
		eps, c.meanWin, c.gap, nMin, math.Ceil(nMin))

	// 二次缩放：N 翻倍，碰撞/丢更新应显著增长并与 C(N,2)（4 倍）同阶。
	// 有限观测窗下边界效应使小 N 段实测倍率在 3~5.5 之间，故只做同阶+单调断言。
	var prevOverlap, prevLost float64
	for _, n := range []int{2, 4, 8} {
		cn := c
		cn.tabs = n
		rn := simulate(cn)
		ov := float64(rn.collisionPair) / float64(cn.trials)
		lo := float64(rn.lostUpdates) / float64(cn.trials)
		comb := float64(n*(n-1)) / 2
		t.Logf("N=%d C(N,2)=%.0f：每试次交叠 %.2f、丢更新 %.2f、误登出 %.2f%%",
			n, comb, ov, lo, pct(rn.falseLogout, rn.trials))
		if n > 2 && (ov <= prevOverlap || lo <= prevLost) {
			t.Fatalf("N=%d 碰撞量必须随端数严格增长", n)
		}
		prevOverlap, prevLost = ov, lo
	}
	// 2→8（端数 4 倍、C(N,2) 16 倍）的总缩放必须达到一个数量级以上。
	c2, c8 := c, c
	c2.tabs, c8.tabs = 2, 8
	r2x, r8 := simulate(c2), simulate(c8)
	fullScale := float64(r8.collisionPair) / float64(max1(r2x.collisionPair))
	t.Logf("N 2→8 交叠对总缩放 %.1f 倍（C(N,2) 理论 16 倍）", fullScale)
	if fullScale < 10 {
		t.Fatalf("碰撞量二次缩放量级不对，实得 %.1f 倍", fullScale)
	}
}

func absF(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
// 高竞争续期下既不能误报过期，也不能丢更新导致提前死亡。
func TestProductionStoreConcurrent(t *testing.T) {
	st := New(10 * time.Second)
	id := st.Create("alice")

	const goroutines, loops = 32, 2000
	var wg sync.WaitGroup
	var bad int64
	var mu sync.Mutex
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < loops; i++ {
				if err := st.Renew(id); err != nil {
					mu.Lock()
					bad++
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if bad != 0 {
		t.Fatalf("长 TTL 下并发续期不应有失败，实得 %d 次", bad)
	}
	if _, err := st.Get(id); err != nil {
		t.Fatalf("续期后会话应存活：%v", err)
	}
	if st.Len() != 1 {
		t.Fatalf("会话表应只剩 1 条，实得 %d", st.Len())
	}
}

// rmwHarness 是对照用的非原子读改写：读、写各持一次锁，改在锁外。
type rmwHarness struct {
	ttl time.Duration
	mu  sync.Mutex
	m   map[string]time.Time
}

func newRMWHarness(ttl time.Duration) *rmwHarness {
	return &rmwHarness{ttl: ttl, m: map[string]time.Time{}}
}

func (h *rmwHarness) create() string {
	id := "s"
	h.mu.Lock()
	h.m[id] = time.Now().Add(h.ttl)
	h.mu.Unlock()
	return id
}

func (h *rmwHarness) renew(id string) {
	h.mu.Lock()
	exp := h.m[id]
	_ = exp
	h.mu.Unlock()
	next := time.Now().Add(h.ttl)
	h.mu.Lock()
	h.m[id] = next
	h.mu.Unlock()
}

// BenchmarkRenewContention 对照原子续期与读改写在不同竞争度下的单次耗时。
// 闭环负载（goroutine 无间隙续期），各自采样延迟并汇总 p50/p95。
func BenchmarkRenewContention(b *testing.B) {
	levels := []int{1, 2, 4, 8, 16, 32, 64, 128, 256}
	for _, n := range levels {
		b.Run(fmt.Sprintf("atomic/%d", n), func(b *testing.B) {
			st := New(time.Hour)
			id := st.Create("u")
			closedLoop(b, n, func() { _ = st.Renew(id) })
		})
		b.Run(fmt.Sprintf("readmodifywrite/%d", n), func(b *testing.B) {
			h := newRMWHarness(time.Hour)
			id := h.create()
			closedLoop(b, n, func() { h.renew(id) })
		})
	}
}

// holdStore 模拟带真实存储 IO 持锁时间的会话表：临界区内 spin hold。
// 进程内 map 的临界区只有百纳秒级（见 BenchmarkRenewContention/atomic），
// 而 Redis/DB 往返是微秒级，锁排队只在这个量级才可见。
type holdStore struct {
	hold time.Duration
	mu   sync.Mutex
	exp  time.Time
}

func (h *holdStore) renewAtomic(id string) {
	h.mu.Lock()
	spin(h.hold)
	h.exp = time.Now().Add(time.Hour)
	h.mu.Unlock()
}

func (h *holdStore) renewRMW(id string) {
	h.mu.Lock()
	_ = h.exp
	spin(h.hold / 2)
	h.mu.Unlock()
	spin(h.hold / 2) // 两次 IO 之间的无锁读改写窗口
	next := time.Now().Add(time.Hour)
	h.mu.Lock()
	spin(h.hold / 2)
	h.exp = next
	h.mu.Unlock()
}

func spin(d time.Duration) {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
	}
}

// BenchmarkRenewWithIOHold 在注入存储持锁时间后测锁竞争：
// 找原子续期相对无竞争基线的延迟翻倍点，并与读改写对照。
func BenchmarkRenewWithIOHold(b *testing.B) {
	levels := []int{1, 2, 4, 8, 16, 32, 64, 128}
	for _, hold := range []time.Duration{500 * time.Nanosecond, 2 * time.Microsecond} {
		for _, n := range levels {
			b.Run(fmt.Sprintf("atomic/hold=%v/n=%d", hold, n), func(b *testing.B) {
				h := &holdStore{hold: hold, exp: time.Now().Add(time.Hour)}
				closedLoop(b, n, func() { h.renewAtomic("s") })
			})
			b.Run(fmt.Sprintf("readmodifywrite/hold=%v/n=%d", hold, n), func(b *testing.B) {
				h := &holdStore{hold: hold, exp: time.Now().Add(time.Hour)}
				closedLoop(b, n, func() { h.renewRMW("s") })
			})
		}
	}
}

// closedLoop 跑固定时长的闭环竞争，上报单次操作 p50/p95 延迟（纳秒）。
func closedLoop(b *testing.B, goroutines int, fn func()) {
	const runFor = 15 * time.Millisecond
	var wg sync.WaitGroup
	results := make(chan sample, goroutines)
	stop := make(chan struct{})
	b.ResetTimer()
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var lat []int64
			for {
				select {
				case <-stop:
					results <- quantiles(lat)
					return
				default:
					t0 := time.Now()
					fn()
					lat = append(lat, time.Since(t0).Nanoseconds())
					runtime.Gosched() // 让出 P，避免闭环把定时器 goroutine 饿死
				}
			}
		}()
	}
	time.Sleep(runFor)
	close(stop)
	wg.Wait()
	close(results)
	var p50s, p95s []int64
	for r := range results {
		p50s = append(p50s, r.p50)
		p95s = append(p95s, r.p95)
	}
	b.ReportMetric(float64(avgInt64(p50s)), "p50-ns/op")
	b.ReportMetric(float64(avgInt64(p95s)), "p95-ns/op")
	b.StopTimer()
}

type sample struct{ p50, p95 int64 }

func quantiles(xs []int64) sample {
	cp := append([]int64(nil), xs...)
	for i := 1; i < len(cp); i++ {
		for j := i; j > 0 && cp[j] < cp[j-1]; j-- {
			cp[j], cp[j-1] = cp[j-1], cp[j]
		}
	}
	if len(cp) == 0 {
		return sample{}
	}
	return sample{p50: cp[len(cp)/2], p95: cp[len(cp)*95/100]}
}

func avgInt64(xs []int64) int64 {
	var s int64
	for _, x := range xs {
		s += x
	}
	return s / int64(len(xs))
}

// TestRenewMissingSession：生产 Renew 的错误路径也要符合 model 约定。
func TestRenewMissingSession(t *testing.T) {
	st := New(time.Minute)
	if err := st.Renew("ghost"); err != model.ErrNoSession {
		t.Fatalf("不存在的会话应返回 ErrNoSession，实得 %v", err)
	}
}
