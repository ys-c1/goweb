package ssr

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// WarmTarget 是一个预热目标：某个版本化键材料 + 该首屏的渲染函数。
// Render 收到的是按设备档位裁剪后的快照，与正式读路径 GetOrRender 完全一致。
type WarmTarget struct {
	Spec   KeySpec
	Render func(trimmed Snapshot) (string, error)
}

// WarmFailure 记录一个预热失败的目标。
type WarmFailure struct {
	Key  string
	Path string
	Tier Tier
	Err  error
}

// WarmReport 是一批预热的结果。
type WarmReport struct {
	Planned         int
	Succeeded       int
	Failed          []WarmFailure
	Duration        time.Duration
	Keys            []string
	RenderDurations []time.Duration // 与成功目标顺序对应
}

// DeployResult 是一次“失效 + 预热”发布的完整核对凭证。
type DeployResult struct {
	From        Build
	To          Build
	Invalidated []string // 随旧构建号/旧路由版本失效的键集合（排序）
	Warm        WarmReport
	Current     Build
	DeployedAt  time.Time
}

// Rollout 把版本指针、版本缓存与“失效+预热”编排成一次发布动作。
//
// 推荐顺序（Deploy 即此顺序）：
//  1. 先用新版本身份把全部目标键预热进缓存——此时旧版本指针仍在服务，
//     新旧键命名空间互不相交，预热期间用户继续命中旧热键；
//  2. 原子切换 Current 版本指针——此后新请求计算出的新键全部已热；
//  3. 失效旧发布的键集合（构建号或路由版本命中即删）——释放空间并杜绝回退命中。
//
// 若先失效再预热，预热窗口内的首批首屏会全部冷渲染（“首屏先冷一阵”），
// 该代价在 internal/cacheaudit 的对照实验中被量化。
type Rollout struct {
	cache *Cache
	now   func() time.Time

	mu      sync.RWMutex
	current Build
}

// NewRollout 绑定缓存与当前版本。
func NewRollout(cache *Cache, current Build) *Rollout {
	return &Rollout{cache: cache, current: current, now: time.Now}
}

// Cache 返回底层缓存。
func (r *Rollout) Cache() *Cache { return r.cache }

// Current 返回当前生效版本。
func (r *Rollout) Current() Build {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.current
}

// SetCurrent 直接切换版本指针（测试与外部发布系统接管时使用）。
func (r *Rollout) SetCurrent(b Build) {
	r.mu.Lock()
	r.current = b
	r.mu.Unlock()
}

// Warm 顺序预热一批目标，返回报告。即使个别渲染失败也继续其余目标
// （预热是加速手段，单个失败不应阻断发布；失败清单交给调用方重试/告警）。
func (r *Rollout) Warm(next Build, targets []WarmTarget) WarmReport {
	rep := WarmReport{Planned: len(targets), Failed: []WarmFailure{}, Keys: []string{}}
	start := r.now()
	for _, t := range targets {
		spec := t.Spec
		spec.Build = next // 版本身份以本次发布为准，防止调用方填错
		key := Key(spec)
		rs := r.now()
		var body string
		var err error
		if t.Render != nil {
			body, err = t.Render(spec.Trimmed())
		} else {
			err = fmt.Errorf("预热渲染函数为空")
		}
		d := r.now().Sub(rs)
		if err != nil {
			rep.Failed = append(rep.Failed, WarmFailure{
				Key: key, Path: spec.Path, Tier: spec.Tier(), Err: err,
			})
			continue
		}
		r.cache.Set(spec, body)
		rep.Succeeded++
		rep.Keys = append(rep.Keys, key)
		rep.RenderDurations = append(rep.RenderDurations, d)
	}
	rep.Duration = r.now().Sub(start)
	sort.Strings(rep.Keys)
	return rep
}

// Deploy 执行一次完整发布：预热新版本 → 切换版本指针 → 失效旧键集合。
// 预热存在失败时仍切换指针（失败键在正式读路径上会按需冷渲染并回填，
// 与普通缓存未命中语义一致），失败清单在结果中返回以便补偿预热。
func (r *Rollout) Deploy(next Build, targets []WarmTarget) (*DeployResult, error) {
	if !next.Valid() {
		return nil, fmt.Errorf("%w: 目标版本不合法: %q", ErrInvalidKeySpec, next.String())
	}
	r.mu.RLock()
	from := r.current
	r.mu.RUnlock()

	warm := r.Warm(next, targets)

	r.mu.Lock()
	r.current = next
	r.mu.Unlock()

	invalidated := r.cache.InvalidateRelease(from)

	return &DeployResult{
		From:        from,
		To:          next,
		Invalidated: invalidated,
		Warm:        warm,
		Current:     next,
		DeployedAt:  r.now(),
	}, nil
}
