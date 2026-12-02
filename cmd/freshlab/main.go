// Command freshlab 一键运行工具结果时效（TTL）实验并写出全部数据产物。
//
//	go run ./cmd/freshlab -out artifacts/ttl-data
//
// 产物：study.json / group_summary.csv / baseline_summary.csv / window_summary.csv /
// call_log_G1..G4.csv / call_log_baselines.csv / age_curve.csv / ttl_sweep.csv /
// incident_timeline.csv / log_audit.json / log_audit_sample.csv / tables.md
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"goagent/internal/freshlab"
)

func main() {
	out := flag.String("out", "artifacts/ttl-data", "数据产物输出目录")
	flag.Parse()

	started := time.Now()
	ts := started.UTC().Format("2006-01-02T15:04:05Z")
	fmt.Printf("== freshlab TTL 时效实验 ==  started=%s  out=%s\n", ts, *out)

	res := freshlab.RunStudy(ts)
	if err := freshlab.WriteArtifacts(*out, res); err != nil {
		fmt.Fprintln(os.Stderr, "write artifacts failed:", err)
		os.Exit(1)
	}

	r := res.Range
	fmt.Printf("\n[区间反解] κ=%.2e/s  ε=%.2f%%  =>  T_max(误差右端)=%.1fs\n", r.Kappa, r.EpsBiz*100, r.TMaxErrorSec)
	fmt.Printf("           T_min(成本)=%.2fs  T_min(延迟SLA=%.0fms)=%.2fs  =>  取值范围 [%.1fs, %.1fs]，工程推荐 %.0f–%.0fs\n",
		r.TMinCostSec, r.LatSLAmeanMS, r.TMinLatencySec, r.TMinSec, r.TMaxErrorSec,
		r.RecommendedLowSec, r.RecommendedHighSec)
	if fits := freshlab.KappaFitFromGroups(res.Groups); len(fits) > 0 {
		fmt.Printf("[κ 拟合复核] G3 κ_fit=%.3e/s  G4 κ_fit=%.3e/s（声明 κ=%.0e/s）\n",
			fits["G3"], fits["G4"], freshlab.Kappa)
	}

	fmt.Printf("\n[四组有效期] (pooled R=%d 窗口, 配对流量)\n", res.Replicates)
	fmt.Printf("%-4s %-28s %8s %10s %10s %9s %10s %8s\n", "组", "工具", "TTL(s)", "决策数", "错误数", "错误率", "偏差pp", "判定")
	for _, g := range res.Groups {
		verdict := "在区间内"
		if g.OverRange {
			verdict = fmt.Sprintf("超期(TTL/Tmax=%.1f×)", g.TTLSec/r.TMaxErrorSec)
		}
		fmt.Printf("%-4s %-28s %8.0f %10d %10d %8.3f%% %+9.3f %s\n",
			g.Group, g.Tool, g.TTLSec, g.PooledOrders, g.PooledErrors, g.ErrorRate*100,
			g.DeviationPP, verdict)
	}

	fmt.Println("\n[基线]")
	for _, b := range res.Baselines {
		fmt.Printf("%-12s %-22s 决策=%d 错误=%d 错误率=%.3f%% 上游调用=%d 成本=%.3f元(总) 平均延迟=%.1fms 最大年龄=%.0fs\n",
			b.Group, b.Policy, b.PooledOrders, b.PooledErrors, b.ErrorRate*100,
			b.PooledRefreshes, b.PooledCostYuan, b.MeanLatMS, float64(b.MaxAgeMS)/1000)
	}

	fmt.Println("\n[事故脚本锚点] legacy 策略 t=600s 订单：")
	if row, ok := freshlab.IncidentAnchorRow(); ok {
		fmt.Printf("  %s\n", row.String())
	}
	for _, pr := range res.Incident {
		fmt.Printf("  %-14s 失败订单=%d 最大年龄=%.0fs 全对=%v\n",
			pr.Policy, pr.StaleFailures, float64(pr.MaxServedAgeMS)/1000, pr.AlwaysFresh)
	}

	fmt.Printf("\n[日志审计] all_pass=%v\n", res.Audit.AllPass)
	for _, a := range res.Audit.Groups {
		fmt.Printf("  %-12s rows=%-6d 年龄不一致=%d TTL违例=%d 版本不一致=%d 结局不一致=%d pass=%v\n",
			a.Group, a.Rows, a.AgeMismatches, a.TTLVIolations, a.VersionBad, a.OutcomeBad, a.AllPass)
	}

	// 挂到仓库既有 tools.Registry 上演示四个工具的编排（真实 Orchestrate 路径）。
	canonInput := freshlab.NewWindowInput(freshlab.SeedMaster)
	up := freshlab.NewUpstream(&canonInput, freshlab.SeedMaster+999)
	reg := freshlab.RegisterTools(up)
	results, err := freshlab.OrchestrateFour(reg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "registry orchestrate failed:", err)
		os.Exit(1)
	}
	fmt.Println("\n[tools.Registry 编排演示] 四个库存工具各调用一次：")
	for _, rr := range results {
		out := strings.ReplaceAll(rr.Out, "\n", " ")
		if len(out) > 96 {
			out = out[:96] + "..."
		}
		fmt.Printf("  %-28s err=%v out=%s\n", rr.Tool, rr.Err, out)
	}

	fmt.Printf("\n== done in %s; artifacts written to %s ==\n", time.Since(started).Round(time.Millisecond), *out)
}
