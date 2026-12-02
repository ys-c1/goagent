package freshlab

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// WriteArtifacts 把 StudyResult 落到 outDir（data 目录）：JSON + 全部 CSV + 自动表。
func WriteArtifacts(outDir string, res *StudyResult) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	// study.json
	jb, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "study.json"), jb, 0o644); err != nil {
		return err
	}

	// 四组汇总
	if err := writeCSV(filepath.Join(outDir, "group_summary.csv"),
		[]string{"group", "tool", "business", "ttl_sec", "pooled_orders", "stale_errors",
			"error_rate_pct", "eps_pct", "deviation_pp", "relative_deviation_pct",
			"over_range", "rate_over_eps", "ttl_over_tmax_pct",
			"upstream_calls", "cache_hits", "hit_rate_pct", "pooled_cost_yuan",
			"mean_cost_per_window_yuan", "mean_latency_ms",
			"canon_p50_ms", "canon_p95_ms", "canon_p99_ms", "max_age_ms", "mean_age_ms",
			"errors_per_window_mean", "errors_per_window_sd", "audit_all_pass"},
		func() [][]string {
			rows := make([][]string, 0, len(res.Groups))
			for _, g := range res.Groups {
				rows = append(rows, []string{
					g.Group, g.Tool, g.Business, f(g.TTLSec, 0), strconv.Itoa(g.PooledOrders),
					strconv.Itoa(g.PooledErrors), f(g.ErrorRate*100, 4), f(EpsBiz*100, 2),
					f(g.DeviationPP, 3), f(g.RelativeDevPct, 1),
					strconv.FormatBool(g.OverRange), strconv.FormatBool(g.RateOverEps), f(g.TTLOverTMaxPct, 1),
					strconv.Itoa(g.PooledRefreshes), strconv.Itoa(g.PooledHits),
					f(float64(g.PooledHits)/float64(g.PooledOrders)*100, 3),
					f(g.PooledCostYuan, 4), f(g.MeanCostPerWin, 4), f(g.MeanLatMS, 3),
					strconv.FormatInt(g.CanonP50LatMS, 10), strconv.FormatInt(g.CanonP95LatMS, 10),
					strconv.FormatInt(g.CanonP99LatMS, 10), strconv.FormatInt(g.MaxAgeMS, 10),
					f(g.MeanAgeMS, 2), f(g.ErrPerWinMean, 2), f(g.ErrPerWinSD, 2),
					strconv.FormatBool(g.AuditAllPass),
				})
			}
			return rows
		}()); err != nil {
		return err
	}

	// 基线汇总
	if err := writeCSV(filepath.Join(outDir, "baseline_summary.csv"),
		[]string{"group", "policy", "ttl_ms", "pooled_orders", "stale_errors", "error_rate_pct",
			"deviation_vs_eps_pp", "relative_deviation_pct", "upstream_calls", "cache_hits",
			"pooled_cost_yuan", "mean_cost_per_window_yuan", "mean_latency_ms",
			"canon_p95_ms", "canon_p99_ms", "max_age_ms", "mean_age_ms",
			"errors_per_window_mean", "errors_per_window_sd", "audit_all_pass"},
		func() [][]string {
			rows := make([][]string, 0, len(res.Baselines))
			for _, b := range res.Baselines {
				rows = append(rows, []string{
					b.Group, b.Policy, strconv.FormatInt(b.TTLMS, 10), strconv.Itoa(b.PooledOrders),
					strconv.Itoa(b.PooledErrors), f(b.ErrorRate*100, 4), f(b.DeviationPP, 3),
					f(b.RelativeDevPct, 1), strconv.Itoa(b.PooledRefreshes), strconv.Itoa(b.PooledHits),
					f(b.PooledCostYuan, 4), f(b.MeanCostPerWin, 4), f(b.MeanLatMS, 3),
					strconv.FormatInt(b.CanonP95LatMS, 10), strconv.FormatInt(b.CanonP99LatMS, 10),
					strconv.FormatInt(b.MaxAgeMS, 10), f(b.MeanAgeMS, 2),
					f(b.ErrPerWinMean, 2), f(b.ErrPerWinSD, 2), strconv.FormatBool(b.AuditAllPass),
				})
			}
			return rows
		}()); err != nil {
		return err
	}

	// 窗口台账
	ledgerRows := make([][]string, 0, len(res.Ledger))
	for _, w := range res.Ledger {
		ledgerRows = append(ledgerRows, []string{
			strconv.Itoa(w.Rep), strconv.FormatInt(w.Seed, 10), w.Group, w.Policy,
			strconv.FormatInt(w.TTLMS, 10), strconv.Itoa(w.N), strconv.Itoa(w.StaleErrors),
			strconv.Itoa(w.Refreshes), strconv.Itoa(w.Hits), f(w.CostYuan, 5),
			f(w.MeanLatMS, 3), strconv.FormatInt(w.P95LatMS, 10),
			strconv.FormatInt(w.MaxAgeMS, 10), f(w.MeanAgeMS, 2),
		})
	}
	if err := writeCSVFile(filepath.Join(outDir, "window_summary.csv"),
		[]string{"rep", "seed", "group", "policy", "ttl_ms", "orders", "stale_errors",
			"upstream_calls", "cache_hits", "cost_yuan", "mean_latency_ms", "p95_latency_ms",
			"max_served_age_ms", "mean_served_age_ms"}, ledgerRows); err != nil {
		return err
	}

	// 四组逐调用日志（canonical 窗口 r=0）
	for _, g := range []string{"G1", "G2", "G3", "G4"} {
		recs := res.CanonLogs[g]
		rows := make([][]string, 0, len(recs))
		for _, r := range recs {
			rows = append(rows, callRecordRow(r))
		}
		if err := writeCSVFile(filepath.Join(outDir, "call_log_"+g+".csv"), CallRecordHeader, rows); err != nil {
			return err
		}
	}
	// 基线日志（legacy + always 合并）
	var baseRecs []CallRecord
	for _, g := range []string{"BASE-LEGACY", "BASE-ALWAYS"} {
		baseRecs = append(baseRecs, res.CanonLogs[g]...)
	}
	baseRows := make([][]string, 0, len(baseRecs))
	for _, r := range baseRecs {
		baseRows = append(baseRows, callRecordRow(r))
	}
	if err := writeCSVFile(filepath.Join(outDir, "call_log_baselines.csv"), CallRecordHeader, baseRows); err != nil {
		return err
	}

	// 年龄曲线
	ageRows := make([][]string, 0, len(res.AgeCurve))
	for _, p := range res.AgeCurve {
		ageRows = append(ageRows, []string{
			f(p.AgeSec, 1), f(p.AnalyticP, 6), f(p.EmpiricalP, 6),
			strconv.Itoa(p.ProbeSamples), p.TTLMark,
		})
	}
	if err := writeCSVFile(filepath.Join(outDir, "age_curve.csv"),
		[]string{"age_sec", "analytic_p_err", "empirical_p_err", "probe_samples", "ttl_mark"}, ageRows); err != nil {
		return err
	}

	// TTL 扫描
	sweepRows := make([][]string, 0, len(res.Sweep))
	for _, s := range res.Sweep {
		sweepRows = append(sweepRows, []string{
			f(s.TTLSec, 0), strconv.Itoa(s.PooledN), strconv.Itoa(s.PooledErrors),
			f(s.EmpRate, 6), f(s.AnalyticRate, 6), strconv.Itoa(s.RefreshCalls),
		})
	}
	if err := writeCSVFile(filepath.Join(outDir, "ttl_sweep.csv"),
		[]string{"ttl_sec", "pooled_n", "pooled_errors", "emp_rate", "analytic_rate_kT2", "refresh_calls"}, sweepRows); err != nil {
		return err
	}

	// 事故时间线
	incRows := [][]string{}
	for _, pr := range res.Incident {
		for _, r := range pr.Rows {
			incRows = append(incRows, []string{
				r.OrderID, strconv.FormatInt(r.TMS, 10), r.Policy, strconv.FormatInt(r.TTLMS, 10),
				r.CacheState, strconv.FormatBool(r.OutputStamped), strconv.FormatInt(r.FetchedAtMS, 10),
				strconv.FormatInt(r.ServedAgeMS, 10), strconv.FormatInt(r.LatencyMS, 10),
				strconv.FormatInt(r.SnapAvailable, 10), strconv.FormatInt(r.TruthAvailable, 10),
				r.Decision, r.Outcome,
			})
		}
	}
	if err := writeCSVFile(filepath.Join(outDir, "incident_timeline.csv"),
		[]string{"order_id", "t_ms", "policy", "ttl_ms", "cache_state", "output_stamped",
			"fetched_at_ms", "served_age_ms", "latency_ms", "snap_available", "truth_available",
			"decision", "outcome"}, incRows); err != nil {
		return err
	}

	// 审计 JSON + 抽查样本 CSV
	ajb, _ := json.MarshalIndent(res.Audit, "", "  ")
	if err := os.WriteFile(filepath.Join(outDir, "log_audit.json"), ajb, 0o644); err != nil {
		return err
	}
	sampleRows := [][]string{}
	for _, a := range res.Audit.Groups {
		for _, c := range a.SampleChecks {
			sampleRows = append(sampleRows, []string{
				c.OrderID, c.Group, c.Policy, strconv.FormatInt(c.TMS, 10),
				strconv.FormatInt(c.ServedAgeLogged, 10), strconv.FormatInt(c.ServedAgeRecomp, 10),
				strconv.FormatBool(c.AgeMatch), strconv.FormatBool(c.TTLInvariant),
				strconv.FormatBool(c.VersionConsistent), strconv.FormatBool(c.StaleOutcomeMatch),
				strconv.FormatBool(c.AllPass),
			})
		}
	}
	if err := writeCSVFile(filepath.Join(outDir, "log_audit_sample.csv"),
		[]string{"order_id", "group", "policy", "t_ms", "served_age_logged_ms",
			"served_age_recomputed_ms", "age_match", "ttl_invariant", "version_consistent",
			"stale_outcome_match", "all_pass"}, sampleRows); err != nil {
		return err
	}

	// 自动表 tables.md
	if err := os.WriteFile(filepath.Join(outDir, "tables.md"), []byte(RenderTables(res)), 0o644); err != nil {
		return err
	}
	return nil
}

// CallRecordHeader 是调用日志 CSV 的列头（与 audit 脚本约定一致）。
var CallRecordHeader = []string{
	"group", "tool", "rep", "seed", "order_seq", "order_id", "t_ms", "decision_ms",
	"policy", "ttl_ms", "cache_state", "output_stamped", "snapshot_fetched_at_ms",
	"served_age_ms", "call_latency_ms", "upstream_calls", "cost_yuan",
	"snap_version", "truth_version", "qty", "stale", "outcome",
}

func callRecordRow(r CallRecord) []string {
	return []string{
		r.Group, r.Tool, strconv.Itoa(r.Rep), strconv.FormatInt(r.Seed, 10),
		strconv.Itoa(r.OrderSeq), r.OrderID, strconv.FormatInt(r.TMS, 10),
		strconv.FormatInt(r.DecisionMS, 10), r.Policy, strconv.FormatInt(r.TTLMS, 10),
		r.CacheState, strconv.FormatBool(r.OutputStamped),
		strconv.FormatInt(r.SnapshotFetchedAtMS, 10), strconv.FormatInt(r.ServedAgeMS, 10),
		strconv.FormatInt(r.CallLatencyMS, 10), strconv.Itoa(r.UpstreamCalls),
		f(r.CostYuan, 5), strconv.FormatInt(r.SnapVersion, 10),
		strconv.FormatInt(r.TruthVersion, 10), strconv.Itoa(r.Qty),
		strconv.Itoa(r.Stale), r.Outcome,
	}
}

func writeCSV(path string, header []string, rows [][]string) error {
	return writeCSVFile(path, header, rows)
}

func writeCSVFile(path string, header []string, rows [][]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write(header); err != nil {
		return err
	}
	for _, r := range rows {
		if err := w.Write(r); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func f(x float64, prec int) string {
	s := strconv.FormatFloat(x, 'f', prec, 64)
	// 只裁剪小数点后的多余 0，绝不能把整数 "10" 裁成 "1"。
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
	}
	return s
}

// RenderTables 生成自动 Markdown 表（报告数字的同源台账）。
func RenderTables(res *StudyResult) string {
	var b strings.Builder
	b.WriteString("# freshlab 自动结果表（由 `go run ./cmd/freshlab` 写出）\n\n")
	b.WriteString(fmt.Sprintf("- 生成参数：主种子 %d；复制窗口 R=%d；κ=%g/s；ε=%.2f%%；λ=%g/s；窗口 %dms\n",
		res.SeedMaster, res.Replicates, res.Config.Kappa, res.Config.EpsBiz*100, res.Config.OrderRate, res.Config.WindowMS))
	r := res.Range
	b.WriteString(fmt.Sprintf("- 反解区间：T_min=%.2fs（成本 %.2fs / 延迟 %.2fs） ≤ TTL ≤ T_max=%.2fs（ε 决定）；工程推荐带 %.0f–%.0fs\n\n",
		r.TMinSec, r.TMinCostSec, r.TMinLatencySec, r.TMaxErrorSec, r.RecommendedLowSec, r.RecommendedHighSec))

	b.WriteString("## 表1 四组有效期（四个库存工具）pooled " + strconv.Itoa(res.Replicates) + " 窗口\n\n")
	b.WriteString("| 组 | 工具 | TTL(s) | 决策数 | 过期错误数 | 错误率 | 对ε=1%偏差(pp) | 相对偏差 | 超区间? | 上游调用 | 命中率 | 成本(元,pooled) | 平均延迟(ms) | P95(canon,ms) | 最大年龄(s) |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|:---:|---:|---:|---:|---:|---:|---:|\n")
	for _, g := range res.Groups {
		b.WriteString(fmt.Sprintf("| %s | `%s` | %.0f | %d | **%d** | %.3f%% | %+.3f | %+.1f%% | %s | %d | %.2f%% | %.4f | %.2f | %d | %.0f |\n",
			g.Group, g.Tool, g.TTLSec, g.PooledOrders, g.PooledErrors, g.ErrorRate*100,
			g.DeviationPP, g.RelativeDevPct, yesNo(g.OverRange), g.PooledRefreshes,
			float64(g.PooledHits)/float64(g.PooledOrders)*100, g.PooledCostYuan, g.MeanLatMS,
			g.CanonP95LatMS, float64(g.MaxAgeMS)/1000))
	}

	b.WriteString("\n## 表2 两个极端基线（同一配对流量）\n\n")
	b.WriteString("| 基线 | 策略 | 决策数 | 过期错误数 | 错误率 | 对ε偏差(pp) | 上游调用 | 成本(元,pooled) | 平均延迟(ms) | P99(canon,ms) | 最大年龄(s) |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, bl := range res.Baselines {
		b.WriteString(fmt.Sprintf("| %s | `%s` | %d | **%d** | %.3f%% | %+.3f | %d | %.4f | %.2f | %d | %.1f |\n",
			bl.Group, bl.Policy, bl.PooledOrders, bl.PooledErrors, bl.ErrorRate*100,
			bl.DeviationPP, bl.PooledRefreshes, bl.PooledCostYuan, bl.MeanLatMS,
			bl.CanonP99LatMS, float64(bl.MaxAgeMS)/1000))
	}

	b.WriteString("\n## 表3 事故脚本对照（t=600s 十分钟锚点）\n\n")
	b.WriteString("| 策略 | 订单 | t(s) | 缓存行为 | 带时间戳 | 快照年龄(s) | 快照库存 | 真实库存 | 结局 |\n")
	b.WriteString("|---|---|---:|---|:---:|---:|---:|---:|---|\n")
	for _, pr := range res.Incident {
		for _, row := range pr.Rows {
			b.WriteString(fmt.Sprintf("| %s | %s | %.0f | %s | %v | %.0f | %d | %d | %s |\n",
				pr.Policy, row.OrderID, float64(row.TMS)/1000, row.CacheState,
				row.OutputStamped, float64(row.ServedAgeMS)/1000, row.SnapAvailable,
				row.TruthAvailable, row.Outcome))
		}
	}

	b.WriteString("\n## 表4 ε 敏感性（右端 T_max）\n\n")
	b.WriteString("| 业务容忍 ε | T_max(s) | 四组判定 |\n|---:|---:|---|\n")
	for _, s := range r.Sensitivity {
		b.WriteString(fmt.Sprintf("| %.2f%% | %.1f | %s |\n", s.Eps*100, s.TMaxSec, s.Classification))
	}

	b.WriteString("\n## 表5 调用日志审计\n\n")
	b.WriteString("| 日志组 | 记录行数 | 全量重算 | 年龄不一致 | TTL违例 | 版本不一致 | 结局不一致 | 结论 |\n")
	b.WriteString("|---|---:|:---:|---:|---:|---:|---:|:---:|\n")
	for _, a := range res.Audit.Groups {
		concl := "✅ 通过"
		if !a.AllPass {
			concl = "❌ 失败"
		}
		b.WriteString(fmt.Sprintf("| %s | %d | %d | %d | %d | %d | %d | %s |\n",
			a.Group, a.Rows, a.CheckedRows, a.AgeMismatches, a.TTLVIolations,
			a.VersionBad, a.OutcomeBad, concl))
	}
	b.WriteString("\n> 逐行日志见 `call_log_*.csv`；独立重算抽查见 `scripts/audit_call_logs.py` 与 `log_audit_sample.csv`。\n")
	return b.String()
}

func yesNo(b bool) string {
	if b {
		return "**是/超期**"
	}
	return "否"
}
