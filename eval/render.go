package eval

import (
	"fmt"
	"strings"
)

func pct1(frac float64) string { return fmt.Sprintf("%.1f%%", frac*100) }
func pp1(v float64) string     { return fmt.Sprintf("%+.1f pp", v) }
func rel1(v float64) string    { return fmt.Sprintf("%+.1f%%", v) }

func catalogMap(r *AuditReport) map[string]KeyCatalogEntry {
	m := map[string]KeyCatalogEntry{}
	for _, e := range r.KeyCatalog {
		m[e.Key] = e
	}
	return m
}

// RenderKeyCatalog 渲染“划分键可用集合”反解表。
func RenderKeyCatalog(r *AuditReport) string {
	var b strings.Builder
	b.WriteString("| 候选划分键 | 含义 | 粒度 | 键值数 | 用户数 | 一键多用户 | 一用户多键值 | 用户维度1:1 | 入口判定 |\n")
	b.WriteString("|---|---|---|---:|---:|---:|---:|:---:|---|\n")
	for _, e := range r.KeyCatalog {
		uniq := "否"
		allow := "拦截"
		if e.UserDimensionUnique {
			uniq = "是"
		}
		if e.AllowedForUserSplit {
			allow = "放行"
		}
		b.WriteString(fmt.Sprintf("| `%s` | %s | %s | %d | %d | %d | %d | %s | **%s** |\n",
			e.Key, e.Label, e.Grain, e.DistinctValues, e.DistinctUsers,
			e.KeyValuesManyUsers, e.UsersManyKeys, uniq, allow))
	}
	return b.String()
}

// RenderMainTable 渲染四组划分键的虚高对照主表。
func RenderMainTable(r *AuditReport) string {
	cat := catalogMap(r)
	var b strings.Builder
	b.WriteString("| 划分键 | 粒度 | 键值数 | 跨侧用户数 | 评测侧泄漏样本占比 | 自动指标：场景宏全对率 | 场景宏槽位召回 | 人工复核锚点 | 虚高(绝对) | 虚高(相对锚点) | 超一成 |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|:---:|\n")
	for _, run := range r.Runs {
		kv := cat[run.Key].DistinctValues
		flag := "—"
		if run.Over10Pct {
			flag = "**是**"
		}
		b.WriteString(fmt.Sprintf("| `%s` | %s | %d | %d | %s | **%s** | %s | %s | %s | %s | %s |\n",
			run.Key, run.Grain, kv, run.Split.CrossSideUsers, pct1(run.Split.LeakTestFrac),
			pct1(run.MacroExact), pct1(run.MacroSlotRecall), pct1(run.HumanAnchorExact),
			pp1(run.InflationPP), rel1(run.InflationRelPct), flag))
	}
	return b.String()
}

// RenderScenarioTable 渲染分场景桶的全对率（指标按场景分桶）。
func RenderScenarioTable(r *AuditReport) string {
	var b strings.Builder
	header := "| 场景桶 |"
	for _, run := range r.Runs {
		header += fmt.Sprintf(" `%s` 全对率（n） |", run.Key)
	}
	header += " 人工复核率（user_id 面板，n=40/桶） |\n"
	b.WriteString(header)
	sep := "|---|" + strings.Repeat("---:|", len(r.Runs)+1) + "\n"
	b.WriteString(sep)
	for _, sd := range Scenarios {
		row := fmt.Sprintf("| %s（%s） |", sd.ID, sd.Name)
		var reviewAcc float64
		reviewN := 0
		haveReview := false
		for _, run := range r.Runs {
			m := scenarioMetric(run, sd.ID)
			row += fmt.Sprintf(" %s（n=%d） |", pct1(m.ExactAcc), m.N)
			if run.Key == ProductionKey && m.ReviewN > 0 {
				reviewAcc = m.ReviewAcc
				reviewN = m.ReviewN
				haveReview = true
			}
		}
		if haveReview {
			row += fmt.Sprintf(" %s（n=%d） |", pct1(reviewAcc), reviewN)
		} else {
			row += " — |"
		}
		b.WriteString(row + "\n")
	}
	return b.String()
}

func scenarioMetric(run KeyRun, scenario string) ScenarioMetric {
	for _, m := range run.ByScenario {
		if m.Scenario == scenario {
			return m
		}
	}
	return ScenarioMetric{}
}

// RenderFindings 渲染虚高超一成的键清单（键、幅度、差值）。
func RenderFindings(r *AuditReport) string {
	if len(r.FindingsOver10) == 0 {
		return "没有划分键的相对虚高超过 10%。\n"
	}
	var b strings.Builder
	b.WriteString("| 划分键 | 粒度 | 虚高幅度（相对人工复核锚点） | 虚高幅度（绝对百分点） | 与合法 `user_id` 切分的差值 | 报告全对率 | 人工锚点 | 跨侧用户 | 泄漏样本占比 |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, f := range r.FindingsOver10 {
		b.WriteString(fmt.Sprintf("| `%s` | %s | **%s** | **%s** | **%s** | %s | %s | %d | %s |\n",
			f.Key, f.Grain, rel1(f.InflationRelPct), pp1(f.InflationPP), pp1(f.DeltaVsUserPP),
			pct1(f.ReportedExact), pct1(f.HumanAnchor), f.CrossSideUsers, pct1(f.LeakTestFrac)))
	}
	return b.String()
}

// RenderSummary 是 stdout 摘要。
func RenderSummary(r *AuditReport) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("审计完成：samples=%d users=%d seed=%d 生成于 %s\n",
		r.Config.Samples, r.Config.Users, r.Config.Seed, r.GeneratedAt))
	b.WriteString(fmt.Sprintf("入口闸门：seal=%v provenance=%v key_guard(%s)=%v no_user_overlap=%v passed=%v\n\n",
		r.Gate.SealVerified, r.Gate.ProvenanceOK, r.Gate.ProductionKey,
		r.Gate.KeyGuardOK, r.Gate.NoUserOverlap, r.Gate.Passed))
	b.WriteString(RenderMainTable(r))
	b.WriteString("\n虚高超一成的键：\n")
	for _, f := range r.FindingsOver10 {
		b.WriteString(fmt.Sprintf("- %s：相对虚高 %.1f%%，绝对 %+.1f pp，较 user_id 切分 %+.1f pp（跨侧用户 %d，泄漏样本 %.1f%%）\n",
			f.Key, f.InflationRelPct, f.InflationPP, f.DeltaVsUserPP, f.CrossSideUsers, f.LeakTestFrac*100))
	}
	return b.String()
}
