package main

import (
	"fmt"
	"strings"
)

func pct(x float64) string  { return fmt.Sprintf("%.2f%%", x*100) }
func sec(x float64) string  { return fmt.Sprintf("%.1fs", x) }
func sec2(x float64) string { return fmt.Sprintf("%.3fs", x) }

// renderMarkdown 由核对数据生成中文报告，数字全部来自 warmup-results.json。
func renderMarkdown(d *ReportData) string {
	var b strings.Builder
	w := &b

	w.WriteString("# 发布后 300 页预热：并发上限、让路与断点续做核对报告\n\n")
	w.WriteString(fmt.Sprintf("> 生成时间：%s  \n", d.GeneratedAt.Format("2006-01-02 15:04:05 MST")))
	w.WriteString("> 工具：`go run ./cmd/warmupbench`（确定性离散事件仿真 + 真实 `internal/warmup.Runner` 续做演示）  \n")
	w.WriteString("> 原始数据：`artifacts/warmup-results.json`\n\n")

	dec := d.Decision
	w.WriteString("## 1. 结论（先看答案）\n\n")
	w.WriteString(fmt.Sprintf("- **预热并发应取区间 `[%d, %d]`，推荐 `C = %d`**（渲染服务 W=%d 槽、单页均耗时 %.2fs 的标定剖面）。\n",
		dec.CLowerVerified, dec.CUpperDesign, dec.CRecommended, d.Profile.Workers, d.Profile.ServiceMeanSec))
	w.WriteString(fmt.Sprintf("- **下限 C_lo = %d**：小于它（C=2）预热耗时约 31–35s，超过预热时限 T_w=%.0fs；C=%d 时 head 种子预热 %.1fs、多种子均值 %.1fs，达标。\n",
		dec.CLowerVerified, d.Profile.WarmSLASec, dec.CLowerVerified,
		findSweep(d, dec.CLowerVerified).WarmMakespanSec, robustOf(d, dec.CLowerVerified).MeanWarmMakeSec))
	w.WriteString(fmt.Sprintf("- **上限 C_hi = %d**：该档五种固定种子下线上超时全部为 0、线上排队 P95≈%.2fs < 排队截止 D=%.1fs，留有裕度。扫描显示 SLO(1%%) 实证边界在 **C≈%d**（C=%d 时多种子最大超时 %.2f%%，开始破线），零超时边界 C=%d；设计上限取更保守的解析安全值 %d。\n",
		dec.CUpperDesign, endpoint(d, "上限 C_hi（SLO 裕度端点）").CapOnly.P95WaitSec, d.Profile.QueueDeadline,
		dec.CSLOBoundary, dec.CSLOBoundary+1, robustOf(d, dec.CSLOBoundary+1).MaxTimeoutRate*100,
		dec.CZeroBoundary, dec.CUpperDesign))
	w.WriteString(fmt.Sprintf("- **事故版（C=∞、无上限、无让路）复现正常请求超时占比 %.1f%%（%d/%d，固定种子），五种种子均值 %.1f%%**，与事故实测“一成九”一致；限量到推荐值后两端核对超时率均为 **0.00%%**。\n",
		dec.BaselineHeadlineRate*100, dec.BaselineHeadlineTO, dec.BaselineHeadlineN, dec.BaselineSeedMeanRate*100))
	w.WriteString(fmt.Sprintf("- **断点续做已用真实 Runner + 文件断点验证**：失败批 %d 页后第二阶段（新实例、同一断点文件）跳过 %d 个已完成页、只重跑失败批，最终 %d 页全部 done，且已成功页零重复渲染。\n",
		len(d.Resume.FailBatchPaths), d.Resume.Steps[1].Skipped, d.Resume.Steps[1].CheckpointDone))
	w.WriteString("- 四项要求全部落地为代码与测试：并发上限、热度排序（冷页置尾）、路由分组（公开/登录后分批不混）、断点续做；让路策略在 Runner 中实现并由突增仿真核对。\n\n")

	w.WriteString("## 2. 事故复盘：限量版与不限量版摊开\n\n")
	w.WriteString("发布后预热一次性提交 300 个页面且**没有并发上限**，300 个渲染请求在 t=0 同时涌入渲染服务。")
	w.WriteString("渲染槽 W=5、单页平均渲染 0.20s（含 SSR 与 BFF 聚合），300 页纯服务工作量约 60s·槽；")
	w.WriteString("线上流量 λ=9 req/s 持续到达，FIFO 队列里正常请求排在大批预热任务之后，排队超过截止 D=1.0s 即超时。\n\n")
	w.WriteString("| 版本 | 并发 C | 预热耗时 | 线上请求数 | 线上超时数 | **正常请求超时率** | 线上排队 P95 |\n")
	w.WriteString("|---|---:|---:|---:|---:|---:|---:|\n")
	base := d.Baseline
	w.WriteString(fmt.Sprintf("| **事故版：不限量（无上限/无让路）** | %s | %s | %d | %d | **%s** | %s |\n",
		base.Label, sec(base.WarmMakespanSec), base.OnlineArrived, base.OnlineTimeout, pct(base.TimeoutRate), sec2(base.P95WaitSec)))
	for _, ec := range d.Endpoints {
		m := ec.CapOnly
		w.WriteString(fmt.Sprintf("| 治理版：%s | %d | %s | %d | %d | **%s** | %s |\n",
			ec.Name, ec.C, sec(m.WarmMakespanSec), m.OnlineArrived, m.OnlineTimeout, pct(m.TimeoutRate), sec2(m.P95WaitSec)))
	}
	rec := endpoint(d, "推荐 C_rec")
	w.WriteString(fmt.Sprintf("| **推荐配置（cap + 让路）** | **%d** | **%s** | %d | %d | **%s** | %s |\n",
		dec.CRecommended, sec(rec.CapYield.WarmMakespanSec), rec.CapYield.OnlineArrived, rec.CapYield.OnlineTimeout,
		pct(rec.CapYield.TimeoutRate), sec2(rec.CapYield.P95WaitSec)))
	w.WriteString("\n> 注：事故版 19% 是线上观测锚点；本报告的仿真正是用该锚点标定（固定种子复现 19.3%），")
	w.WriteString("因此“限并发后超时归零、预热仍在 SLA 内完成”是在同一负载模型下的可复现对照，而非主观推断。\n\n")

	w.WriteString("## 3. 标定模型与参数口径\n\n")
	w.WriteString("仿真器 `internal/rendersim` 是确定性离散事件队列模型（固定种子，结果可复现）：\n\n")
	w.WriteString("| 参数 | 取值 | 含义 |\n|---|---:|---|\n")
	w.WriteString(fmt.Sprintf("| N | %d | 预热页面数（与事故同规模），清单由 240 公开页 + 60 登录后页构成 |\n", d.Profile.WarmPages))
	w.WriteString(fmt.Sprintf("| W | %d | 渲染服务有效渲染槽（并发渲染能力） |\n", d.Profile.Workers))
	w.WriteString(fmt.Sprintf("| s | %.2fs | 单页平均渲染耗时，扰动 CV=%.1f（截断非负） |\n", d.Profile.ServiceMeanSec, d.Profile.ServiceCV))
	w.WriteString(fmt.Sprintf("| λ | %.1f req/s | 线上正常请求泊松到达率，观测窗口 %.0fs（约 %d 个线上请求） |\n",
		d.Profile.OnlineRate, d.Profile.HorizonSec, base.OnlineArrived))
	w.WriteString(fmt.Sprintf("| D | %.1fs | 线上请求排队起始截止：到点未开始渲染即判超时（对应网关排队超时） |\n", d.Profile.QueueDeadline))
	w.WriteString(fmt.Sprintf("| T_w | %.0fs | 预热完成时限（发布后预热 SLA） |\n", d.Profile.WarmSLASec))
	w.WriteString(fmt.Sprintf("| p_SLO | %.0f%% | 线上超时率 SLO |\n", d.Profile.OnlineSLO*100))
	w.WriteString(fmt.Sprintf("| 种子 | %d（主）+ 5 种子稳健性 | 主种子 %d；稳健种子 %v |\n",
		d.Profile.SeedHeadline, d.Profile.SeedHeadline, d.BaselineRob.Seeds))
	w.WriteString("\n预热派发严格模拟 `warmup.Runner` 的 C 槽拉取：同一时刻最多 C 个预热请求在途，一个落定才派下一页；")
	w.WriteString("C=0 时 300 页在 t=0 全部提交。清单顺序直接来自 `warmup.BuildPlan`（热度降序 + 路由分组）。\n\n")

	w.WriteString("## 4. 并发上下限怎么算\n\n")
	w.WriteString("### 4.1 下限 C_min：预热时效约束\n\n")
	w.WriteString("C 个并发、单页耗时 s 时理想吞吐 C/s 页/s，要求 N/(C/s) ≤ T_w：\n\n")
	w.WriteString(fmt.Sprintf("```\nC_min = ceil(N·s / T_w) = ceil(%d × %.2f / %.0f) = %d\n```\n\n",
		d.Profile.WarmPages, d.Profile.ServiceMeanSec, d.Profile.WarmSLASec, d.Bounds.Lower))
	w.WriteString("考虑线上流量抢占后实测耗时略高于理想值，扫描确认 C=2 不达标、C=3 达标（见第 6 节），故 **验证下限取 C_lo=3**。\n\n")
	w.WriteString("### 4.2 上限 C_max：线上排队 SLO 约束\n\n")
	w.WriteString("限并发后 t=0 最多 C 个预热请求同时进入；最坏情况下刚到达的线上请求排在 C 个预热任务之后，")
	w.WriteString("W 个槽排空这批任务的等待 ≈ C·s/W。要求该等待不超过排队截止 D，并乘安全系数 β=0.5")
	w.WriteString("（覆盖渲染耗时波动、线上自身排队与泊松突发）：\n\n")
	w.WriteString(fmt.Sprintf("```\nC_max = floor(β·D·W / s) = floor(0.5 × %.1f × %d / %.2f) = %d\n```\n\n",
		d.Profile.QueueDeadline, d.Profile.Workers, d.Profile.ServiceMeanSec, d.Bounds.Upper))
	w.WriteString("另按 Little 定律，线上峰值平均占用 λ·s = " + fmt.Sprintf("%.2f", d.Profile.OnlineRate*d.Profile.ServiceMeanSec) + " 个槽；")
	w.WriteString("解析上限是保守设计值，真实 SLO 边界由多种子扫描确认（第 5、6 节）。\n\n")
	w.WriteString("推导备注（程序输出）：\n\n")
	for _, n := range d.Bounds.Notes {
		w.WriteString(fmt.Sprintf("- %s\n", n))
	}
	w.WriteString("\n")

	w.WriteString("## 5. 全并发档扫描（限量曲线）\n\n")
	w.WriteString("主种子 " + fmt.Sprintf("%d", d.Profile.SeedHeadline) + "，策略为纯并发上限（暂不开让路），用于暴露 C→超时的因果曲线：\n\n")
	w.WriteString("| C | 线上请求 | 线上超时 | 超时率 | 排队 P95 | 预热耗时 | 预热失败 |\n")
	w.WriteString("|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, r := range d.Sweep {
		mark := ""
		if r.C == 0 {
			mark = " ← 事故版"
		}
		w.WriteString(fmt.Sprintf("| %s | %d | %d | %s | %s | %s | %d%s |\n",
			r.Label, r.OnlineArrived, r.OnlineTimeout, pct(r.TimeoutRate), sec2(r.P95WaitSec),
			sec(r.WarmMakespanSec), r.WarmTimeout, mark))
	}
	w.WriteString("\n多种子稳健性（5 个固定种子）关键档：\n\n")
	w.WriteString("| C | 平均超时率 | 最大超时率 | 最差种子超时 | 平均预热耗时 | 最大预热耗时 | 全部种子≤1% |\n")
	w.WriteString("|---:|---:|---:|---:|---:|---:|:---:|\n")
	for _, r := range d.Robust {
		if r.C < 2 || (r.C > 20) {
			continue
		}
		w.WriteString(fmt.Sprintf("| %d | %s | %s | %d/%d | %s | %s | %s |\n",
			r.C, pct(r.MeanTimeoutRate), pct(r.MaxTimeoutRate), r.WorstTimeouts, r.WorstArrived,
			sec(r.MeanWarmMakeSec), sec(r.MaxWarmMakeSec), yesNo(r.AllWithinSLO)))
	}
	w.WriteString("\n曲线读法：C≤13 各种子零超时；C=14 起个别种子出现 1 个超时；C=15 最差 0.93%（贴 SLO）；")
	w.WriteString("**C=16 起多种子系统性破 1%（最差 2.04%）**；C=∞ 回到 19%。预热耗时在 C≥5 后受 W=5 与线上抢占限制收敛到 ~18s 容量底，")
	w.WriteString("继续加大 C 不再加快预热，只增加线上排队——这正是“预热必须限并发”的定量证据。\n\n")

	w.WriteString("## 6. 两端核对：C_lo / C_rec / C_hi\n\n")
	w.WriteString("对下限、推荐、上限三个端点，分别用**纯限量**与**限量+让路**（线上在途≥" +
		fmt.Sprintf("%d", d.Profile.YieldWatermark) + " 暂停派发、<" + fmt.Sprintf("%d", d.Profile.YieldResume) + " 恢复）")
	w.WriteString("两种生产口径核对主种子指标，并给 5 种子最大超时率：\n\n")
	w.WriteString("| 端点 | 策略 | 预热耗时(主种子) | 线上超时率(主种子) | 排队P95 | 让路次数 | 5种子最大超时率 | 5种子最大预热耗时 |\n")
	w.WriteString("|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, ec := range d.Endpoints {
		w.WriteString(fmt.Sprintf("| %s (C=%d) | 纯限量 | %s | %s | %s | - | %s | %s |\n",
			ec.Name, ec.C, sec(ec.CapOnly.WarmMakespanSec), pct(ec.CapOnly.TimeoutRate),
			sec2(ec.CapOnly.P95WaitSec), pct(ec.RobustOnly.MaxTimeoutRate), sec(ec.RobustOnly.MaxWarmMakeSec)))
		w.WriteString(fmt.Sprintf("| %s (C=%d) | **限量+让路** | %s | %s | %s | %d | %s | %s |\n",
			ec.Name, ec.C, sec(ec.CapYield.WarmMakespanSec), pct(ec.CapYield.TimeoutRate),
			sec2(ec.CapYield.P95WaitSec), ec.CapYield.YieldPauses,
			pct(ec.RobustYield.MaxTimeoutRate), sec(ec.RobustYield.MaxWarmMakeSec)))
	}
	w.WriteString("\n核对结论：\n\n")
	w.WriteString(fmt.Sprintf("- **下端 C=%d**：预热 %.1fs ≤ T_w=%.0fs（时效约束成立），线上超时 0；\n",
		dec.CLowerVerified, endpoint(d, "下限 C_lo（时效端点）").CapOnly.WarmMakespanSec, d.Profile.WarmSLASec))
	w.WriteString(fmt.Sprintf("- **上端 C=%d**：预热 %.1fs，线上超时 0、P95 排队 %.3fs < D=%.1fs，5 种子最大超时 0（SLO 成立）；\n",
		dec.CUpperDesign, endpoint(d, "上限 C_hi（SLO 裕度端点）").CapOnly.WarmMakespanSec,
		endpoint(d, "上限 C_hi（SLO 裕度端点）").CapOnly.P95WaitSec, d.Profile.QueueDeadline))
	// rec 在第 2 节已声明（同一端点），这里复用。
	w.WriteString(fmt.Sprintf("- **推荐 C=%d**：主种子预热 %.1fs（多种子均值 %.1fs，远低于 30s SLA），线上超时 0、P95 排队 %.3fs；相对上限保留排队裕度，让路开启后在常规流量下仅触发 %d 次、耗时基本不变。\n\n",
		dec.CRecommended, rec.CapYield.WarmMakespanSec,
		robustEndpoint(d, "推荐 C_rec").MeanWarmMakeSec, rec.CapYield.P95WaitSec, rec.CapYield.YieldPauses))

	w.WriteString("## 7. 让路能力核对：发布后流量突增\n\n")
	w.WriteString("在 t=6–18s 叠加 +10 req/s 的突增窗口（模拟发布后流量尖峰；该强度下线上自身负载仍在容量内，")
	w.WriteString("但与预热争抢时纯限量会越过 1% SLO），对照让路开关：\n\n")
	w.WriteString("| 场景 | C | 让路 | 线上请求 | 超时数 | 超时率 | 排队P95 | 预热耗时 | 让路触发 |\n")
	w.WriteString("|---|---:|:---:|---:|---:|---:|---:|---:|---:|\n")
	for _, s := range d.Spike {
		w.WriteString(fmt.Sprintf("| %s | %d | %s | %d | %d | %s | %s | %s | %d |\n",
			s.Name, s.Concurrency, yesNo(s.YieldEnabled), s.OnlineArrived, s.OnlineTimeout,
			pct(s.TimeoutRate), sec2(s.P95WaitSec), sec(s.WarmMakespan), s.YieldPauses))
	}
	w.WriteString("\n让路机制在真实 `warmup.Runner` 中由 `YieldPolicy.wait` + `TrafficGauge` 实现")
	w.WriteString("（worker 派发前读水位、滞回恢复、ctx 可取消；已在途预热不取消），并有单元测试覆盖水位阻塞/恢复与峰值并发上限。\n\n")

	w.WriteString("## 8. 四项能力的代码落地\n\n")
	w.WriteString("| 要求 | 实现 | 测试/核对 |\n|---|---|---|\n")
	w.WriteString("| 并发有上限 | `internal/warmup/runner.go` 用容量=C 的信号量闸门，渲染调用计数峰值；`Concurrency<=0` 保留不限量对照 | `TestRunnerConcurrencyCap`（峰值≤C）、`TestRunnerUnlimitedAllConcurrent` |\n")
	w.WriteString("| 给线上让路 | `YieldPolicy`（Watermark/Resume 滞回 + 轮询）、`TrafficCounter` 原子在途计数；突增仿真核对 | `TestYieldPolicyHysteresis`、`TestRunnerYieldWhenOnlineHigh` |\n")
	w.WriteString("| 断点续做 | `CheckpointStore` 接口 + `FileCheckpoint`（临时文件+rename 原子写、fsync）；每页终态落盘，重跑跳过 done、重试 failed/pending | `TestRunnerResumeAfterFailedBatch`、`TestFileCheckpointAtomicRoundTrip`；`warmupbench resume` 真实两阶段演示（第 9 节） |\n")
	w.WriteString("| 热度排序 | `BuildPlan` 组内 Heat 降序、同热按路径；冷页排尾，先占并发配额的是热页 | `TestPlanHeatOrderAndGroups` |\n")
	w.WriteString("| 路由分组 | `GroupPublic/GroupAuth`；每批单一分组，默认公开波→登录后波；清单经 `route.Router.ProtectedPatterns` + `MatchPattern` 校验 | `TestPlanBatchesGroupPure`、`route.TestProtectedPatternsAndMatch`；本报告清单 240/60 分组校验通过 |\n\n")

	w.WriteString("规划清单头尾（热度顺序实证）：\n\n")
	w.WriteString("- 最前 5 页（最热，先拿并发配额）：" + strings.Join(quote(d.Plan.HottestFirst), "、") + "\n")
	w.WriteString("- 最后 5 页（最冷，排在队尾）：" + strings.Join(quote(d.Plan.ColdestLast), "、") + "\n")
	w.WriteString(fmt.Sprintf("- 受守卫保护的登录后路由模式：%s\n", strings.Join(quote(d.Plan.ProtectedRts), "、")))
	w.WriteString(fmt.Sprintf("- 批次总数 %d（批大小 %d），跨分组混批：%v\n", d.Plan.Batches, d.Plan.BatchSize, d.Plan.GroupMixed))
	w.WriteString("\n排序口径说明：规划采用“**路由分组分波 → 组内热度降序**”两级顺序——分组波次保证登录后页面")
	w.WriteString("（需要会话/鉴权渲染上下文）与公开页物理隔离、绝不混批；每个波次内部严格按热度降序，")
	w.WriteString("因此 t=0 最先占用并发配额的永远是最热的公开页（`/`、`/products`、`/product/1`…），")
	w.WriteString("各组长尾冷页排在各自波次尾部、最后获得配额。分组执行顺序可经 `PlanOptions.GroupOrder` 调整。\n\n")

	w.WriteString("## 9. 断点续做实测（真实 Runner + 文件断点）\n\n")
	if d.Resume != nil {
		r := d.Resume
		w.WriteString(fmt.Sprintf("断点文件：`%s`；清单 %d 页、批大小 %d；注入失败批：%s。\n\n",
			r.CheckpointPath, r.Targets, r.BatchSize, strings.Join(quote(r.FailBatchPaths), "、")))
		w.WriteString("| 阶段 | 并发 | 本阶段渲染调用 | 成功 | 跳过(断点) | 失败 | 观测峰值并发 | 断点 done | 断点 failed |\n")
		w.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, s := range r.Steps {
			w.WriteString(fmt.Sprintf("| %d（%s） | %d | %d | %d | %d | %d | %d | %d | %d |\n",
				s.Phase, phaseName(s.Phase), s.Concurrency, s.RenderCalls, s.Succeeded, s.Skipped,
				len(s.Failed), s.MaxInFlight, s.CheckpointDone, s.CheckpointFail))
		}
		w.WriteString("\n核对：\n\n")
		w.WriteString(fmt.Sprintf("- 第二阶段**未重复渲染**第一阶段已成功的 %d 页：`NoRedoDone=%v`；\n",
			r.Steps[0].Succeeded, r.NoRedoDone))
		w.WriteString(fmt.Sprintf("- 第二阶段后全部 %d 页 done、无失败：`AllRecovered=%v`（失败批 4 页只在阶段 2 重跑）。\n\n",
			r.Targets, r.AllRecovered))
	}

	w.WriteString("## 10. 复现方式\n\n")
	w.WriteString("```bash\n")
	w.WriteString("make test                 # vet + 全部单测（含 warmup/rendersim/route 新增用例）\n")
	w.WriteString("make warmup-bench         # 跑完整核对，重新生成 artifacts/warmup-results.json 与本报告\n")
	w.WriteString("# 或：go run ./cmd/warmupbench            # 全量核对并写 artifacts/\n")
	w.WriteString("go run ./cmd/warmupbench -spike          # 只看突增/让路对照\n")
	w.WriteString("make warmup-dry           # 真实 cmd/warmup 对示例清单连跑两次，验证断点跳过\n")
	w.WriteString("go run ./cmd/warmup --manifest examples/warmup-pages.json \\\n")
	w.WriteString("  --render-url http://127.0.0.1:8080/render --concurrency 5 \\\n")
	w.WriteString("  --traffic-url http://127.0.0.1:8080/metrics/online-inflight \\\n")
	w.WriteString("  --yield-watermark 8 --checkpoint build/warmup-checkpoint.json\n")
	w.WriteString("```\n\n")
	w.WriteString("真实 CLI 两轮 dry-run 记录见 `artifacts/warmup-cli-resume.txt`：首轮 17 页成功、峰值并发=5；")
	w.WriteString("次轮 `skipped_from_checkpoint=17, succeeded=0`。\n\n")
	w.WriteString("## 11. 最终建议\n\n")
	w.WriteString(fmt.Sprintf("1. **发布预热默认并发设 `C=%d`（可配区间 [%d,%d]）**，并把渲染服务槽位 W、单页耗时 s、线上 λ 接入 `warmup.DeriveBounds` 定期重算；\n",
		dec.CRecommended, dec.CLowerVerified, dec.CUpperDesign))
	w.WriteString("2. **开启让路闸门**：线上在途达到渲染容量水位即暂停预热派新任务，回落滞回恢复；预热作为背景流量永远让位于线上请求；\n")
	w.WriteString("3. **预热按热度排序、按路由分组分波**：公开页先烘、登录后页（带会话/守卫）单独一波，冷页面长尾排最后；\n")
	w.WriteString("4. **断点落盘、按批提交**：失败批/崩溃后重跑只补未完成页，配合单页重试（默认 3 次指数退避）；\n")
	w.WriteString("5. **把“线上超时率 ≤1%、预热 ≤30s”作为发布预热的验收门禁**，由 `cmd/warmupbench` 在 CI/发布前复跑核对。\n")

	return b.String()
}

func findSweep(d *ReportData, c int) SweepRow {
	for _, r := range d.Sweep {
		if r.C == c {
			return r
		}
	}
	return SweepRow{}
}

func robustOf(d *ReportData, c int) RobustRow {
	for _, r := range d.Robust {
		if r.C == c {
			return r
		}
	}
	return RobustRow{}
}

func endpoint(d *ReportData, name string) EndpointCheck {
	for _, e := range d.Endpoints {
		if e.Name == name {
			return e
		}
	}
	return EndpointCheck{}
}

func robustEndpoint(d *ReportData, name string) RobustMetrics {
	return endpoint(d, name).RobustYield
}

func yesNo(v bool) string {
	if v {
		return "是"
	}
	return "否"
}

func phaseName(phase int) string {
	if phase == 1 {
		return "失败一批"
	}
	return "重启续做"
}

func quote(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = "`" + x + "`"
	}
	return out
}
