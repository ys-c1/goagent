// Command codelab 是「工具返回码 202 语义分类」证据实验室：
// 用固定设计矩阵生成 8 个示例工具（4 组 × 2）× 200 次 = 1600 条调用日志，
// 运行零/非零二分策略与逐工具语义契约的对照对账、误判明细、重试账本、
// 维护成本计量与 409 漂移实验，把全部机器底稿写到 -out 目录，并执行钉死断言。
//
// 用法：
//
//	go run ./cmd/codelab -out artifacts/toolcode_lab
package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"goagent/internal/toolcode"
)

func main() {
	out := flag.String("out", "artifacts/toolcode_lab", "输出目录")
	flag.Parse()

	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "codelab 失败:", err)
		os.Exit(1)
	}
}

func run(outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	tools := toolcode.DesignTools()
	if probs := toolcode.MatrixCheck(tools); len(probs) > 0 {
		return fmt.Errorf("设计矩阵校验失败: %v", probs)
	}
	cat := toolcode.DefaultCatalog()
	recs := toolcode.BuildRecords(tools)
	rep := toolcode.Analyze(tools, cat, recs)
	checks := toolcode.RunChecks(tools, cat, recs, rep)
	allPass := true
	for _, c := range checks {
		if !c.Pass {
			allPass = false
		}
	}

	// 漂移实验：假想工具新增码 409（第六种码，不进入五种码主日志）。
	drift := runDrift()

	outputs := []string{}
	write := func(name string, fn func() error) {
		if err := fn(); err != nil {
			panic(fmt.Sprintf("写 %s 失败: %v", name, err))
		}
		outputs = append(outputs, name)
	}

	write("tool_call_log.jsonl", func() error { return writeJSONL(filepath.Join(outDir, "tool_call_log.jsonl"), recs) })
	write("tool_code_matrix.csv", func() error { return writeMatrixCSV(filepath.Join(outDir, "tool_code_matrix.csv"), rep) })
	write("group_comparison.csv", func() error { return writeGroupCSV(filepath.Join(outDir, "group_comparison.csv"), rep) })
	write("tool_comparison.csv", func() error { return writeToolCSV(filepath.Join(outDir, "tool_comparison.csv"), rep) })
	write("misjudgments.csv", func() error { return writeMisjudgeCSV(filepath.Join(outDir, "misjudgments.csv"), rep) })
	write("spec_catalog.csv", func() error { return writeSpecCSV(filepath.Join(outDir, "spec_catalog.csv"), cat) })
	write("maintenance_cost.csv", func() error { return writeMaintenanceCSV(filepath.Join(outDir, "maintenance_cost.csv"), rep) })
	write("retry_ledger.csv", func() error { return writeLedgerCSV(filepath.Join(outDir, "retry_ledger.csv"), rep) })
	write("drift_experiment.csv", func() error { return writeDriftCSV(filepath.Join(outDir, "drift_experiment.csv"), drift) })

	result := map[string]any{
		"task":         "tool-returncode-202-semantic-contract",
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"reproducible": "计数矩阵为固定设计（非随机抽样）；任何环境重跑计数与断言相同",
		"config": map[string]any{
			"n_groups":        4,
			"n_tools":         8,
			"calls_per_tool":  toolcode.CallsPerTool,
			"total_calls":     len(recs),
			"codes":           toolcode.AllCodes(),
			"nonzero_codes":   toolcode.NonZeroCodes,
			"retryable_codes": rep.Catalog.RetryableCodes,
			"retryable_count": rep.Catalog.RetryableCount,
		},
		"groups":       toolcode.Groups(),
		"matrix":       tools,
		"tool_stats":   rep.ToolStats,
		"group_stats":  rep.GroupStats,
		"misjudgments": rep.Misjudges,
		"confusion":    rep.Confusion,
		"ledger":       rep.Ledger,
		"catalog":      rep.Catalog,
		"drift":        drift,
		"assertions":   checks,
		"all_pass":     allPass,
		"outputs":      outputs,
	}
	write("sim_result.json", func() error { return writeJSON(filepath.Join(outDir, "sim_result.json"), result) })

	printRunLog(outDir, tools, rep, drift, checks, allPass, outputs)

	if !allPass {
		return fmt.Errorf("存在未通过断言")
	}
	fmt.Printf("\n[OK] 实验室全部 %d 项断言 PASS，产物写入 %s\n", len(checks), outDir)
	return nil
}

// ── 漂移实验 ────────────────────────────────────────────────────────────────

type driftRow struct {
	Scenario    string `json:"scenario"`
	Tool        string `json:"tool"`
	Code        int    `json:"code"`
	Registered  bool   `json:"registered"`
	Calls       int    `json:"calls"`
	Class       string `json:"class"`
	Action      string `json:"action"`
	BinaryLabel string `json:"binary_label"`
	Note        string `json:"note"`
}

func runDrift() []driftRow {
	const n = 20
	cat := toolcode.DefaultCatalog()
	// 登记前：409 未在逐工具说明中。
	_, classBefore, actionBefore := cat.Classify("create_ticket", 409)
	before := driftRow{
		Scenario: "before-registration", Tool: "create_ticket", Code: 409,
		Registered: false, Calls: n, Class: string(classBefore), Action: string(actionBefore),
		BinaryLabel: "failure（code!=0 一律失败并重试）",
		Note:        "二分策略无需改规则但把 409 与 202/400/503 压成同一失败；语义目录缺口被 fail-closed 暴露",
	}
	// 维护动作：在工具说明与目录中补一条 409 语义（冲突可带版本号/幂等键重试）并加测试。
	_ = cat.Register(toolcode.Spec{
		Group: "G3", Tool: "create_ticket", Code: 409,
		Class: toolcode.ClassRetryable, Retryable: true, Action: toolcode.ActionRetry,
		Meaning: "冲突（乐观锁版本过期/重复请求）", Hint: "刷新状态、带版本号与同一幂等键重试",
	})
	_, classAfter, actionAfter := cat.Classify("create_ticket", 409)
	after := driftRow{
		Scenario: "after-registration", Tool: "create_ticket", Code: 409,
		Registered: true, Calls: n, Class: string(classAfter), Action: string(actionAfter),
		BinaryLabel: "failure（二分仍无法区分其可重试语义）",
		Note:        "补 1 条 Spec + 文档码表行 + 分类测试后，语义分类正确放行重试；这就是语义方案的维护成本",
	}
	return []driftRow{before, after}
}

// ── CSV / JSON 写出 ────────────────────────────────────────────────────────

func writeJSONL(path string, recs []toolcode.Record) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, r := range recs {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func writeCSV(path string, header []string, rows [][]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write(header); err != nil {
		return err
	}
	if err := w.WriteAll(rows); err != nil {
		return err
	}
	w.Flush()
	return w.Error()
}

func pct(x float64) string { return strconv.FormatFloat(x*100, 'f', 2, 64) + "%" }
func pp(x float64) string  { return strconv.FormatFloat(x, 'f', 2, 64) }
func i(n int) string       { return strconv.Itoa(n) }

func writeMatrixCSV(path string, rep toolcode.Report) error {
	header := []string{"group", "tool", "title", "calls", "code_0", "code_202", "code_400", "code_403", "code_429", "code_503"}
	rows := make([][]string, 0, len(rep.ToolStats))
	for _, s := range rep.ToolStats {
		rows = append(rows, []string{
			s.GroupID, s.Tool, s.Title, i(s.N),
			i(s.Codes[0]), i(s.Codes[202]), i(s.Codes[400]), i(s.Codes[403]), i(s.Codes[429]), i(s.Codes[503]),
		})
	}
	// 合计行。
	rows = append(rows, []string{
		"TOTAL", "8 tools", "", i(sumN(rep)),
		i(rep.ColumnSums[0]), i(rep.ColumnSums[202]), i(rep.ColumnSums[400]),
		i(rep.ColumnSums[403]), i(rep.ColumnSums[429]), i(rep.ColumnSums[503]),
	})
	return writeCSV(path, header, rows)
}

func sumN(rep toolcode.Report) int {
	n := 0
	for _, s := range rep.ToolStats {
		n += s.N
	}
	return n
}

func writeGroupCSV(path string, rep toolcode.Report) error {
	header := []string{"group", "group_name", "tools", "calls", "nonzero_calls", "async_202",
		"true_failure", "binary_misjudged", "async_share_pct", "binary_failure_share_pct",
		"true_failure_share_pct", "deviation_pp"}
	rows := make([][]string, 0, len(rep.GroupStats)+1)
	for _, g := range rep.GroupStats {
		rows = append(rows, []string{
			g.GroupID, g.Group, strings.Join(g.Tools, "+"), i(g.N), i(g.NonZero), i(g.Async),
			i(g.TrueError), i(g.Misjudged), pct(g.AsyncShare), pct(g.BinaryFailureShare),
			pct(g.TrueFailureShare), pp(g.DeviationPP),
		})
	}
	cf := rep.Confusion
	rows = append(rows, []string{
		"TOTAL", "四组合计", "8 tools", i(cf.N), i(cf.BinaryFailureVerdicts), i(cf.FP),
		i(cf.TP), i(cf.FP), pct(cf.AsyncShare), pct(float64(cf.BinaryFailureVerdicts) / float64(cf.N)),
		pct(float64(cf.TP) / float64(cf.N)), pp(mathAbsPP(rep)),
	})
	return writeCSV(path, header, rows)
}

// mathAbsPP 返回总体偏差（百分点）= |非零占比 − 真实失败占比|*100 = FP/N*100。
func mathAbsPP(rep toolcode.Report) float64 {
	cf := rep.Confusion
	return round2Float(float64(cf.FP) / float64(cf.N) * 100)
}

func round2Float(v float64) float64 { return float64(int(v*100+0.5)) / 100 }

func writeToolCSV(path string, rep toolcode.Report) error {
	header := []string{"group", "tool", "title", "calls", "code_0", "code_202", "code_400", "code_403",
		"code_429", "code_503", "nonzero_calls", "async_202", "true_failure", "retryable_calls",
		"permanent_calls", "binary_misjudged", "async_share_pct", "binary_failure_share_pct",
		"true_failure_share_pct", "deviation_pp"}
	rows := make([][]string, 0, len(rep.ToolStats))
	for _, s := range rep.ToolStats {
		rows = append(rows, []string{
			s.GroupID, s.Tool, s.Title, i(s.N),
			i(s.Codes[0]), i(s.Codes[202]), i(s.Codes[400]), i(s.Codes[403]), i(s.Codes[429]), i(s.Codes[503]),
			i(s.NonZero), i(s.Async), i(s.TrueError), i(s.RetryableCalls), i(s.PermanentCalls),
			i(s.Misjudged), pct(s.AsyncShare), pct(s.BinaryFailureShare), pct(s.TrueFailureShare), pp(s.DeviationPP),
		})
	}
	return writeCSV(path, header, rows)
}

func writeMisjudgeCSV(path string, rep toolcode.Report) error {
	header := []string{"group", "group_name", "tool", "code", "misjudged_calls", "tool_calls",
		"code_share_pp", "binary_failure_share_pct", "true_failure_share_pct", "deviation_pp", "consequence"}
	rows := make([][]string, 0, len(rep.Misjudges))
	for _, c := range rep.Misjudges {
		rows = append(rows, []string{
			c.GroupID, c.Group, c.Tool, i(c.Code), i(c.MisjudgedCalls), i(c.ToolCalls),
			pp(c.CodeSharePP), pp(c.BinaryFailureShare), pp(c.TrueFailureShare), pp(c.DeviationPP), c.Consequence,
		})
	}
	return writeCSV(path, header, rows)
}

func writeSpecCSV(path string, cat *toolcode.Catalog) error {
	header := []string{"group", "tool", "code", "class", "retryable", "action", "meaning", "hint"}
	rows := make([][]string, 0, len(cat.Specs()))
	for _, s := range cat.Specs() {
		rows = append(rows, []string{
			s.Group, s.Tool, i(s.Code), string(s.Class), strconv.FormatBool(s.Retryable),
			string(s.Action), s.Meaning, s.Hint,
		})
	}
	return writeCSV(path, header, rows)
}

func writeMaintenanceCSV(path string, rep toolcode.Report) error {
	c := rep.Catalog
	header := []string{"metric", "value", "detail"}
	rows := [][]string{
		{"binary_rule", "1 predicate", "零/非零二分：code==0 成功，否则失败；无需任何工具语义条目"},
		{"binary_per_tool_semantic_entries", "0", "规则全局统一，但无法区分 202 异步受理与真实失败"},
		{"semantic_catalog_entries", i(c.Entries), "逐工具 (tool,code) 语义说明条目总数（分类器数据源）"},
		{"zero_code_entries", i(c.ZeroEntries), "8 个工具各 1 条码 0 成功语义"},
		{"nonzero_bindings", i(c.NonZeroBindings), "矩阵中实际出现的 工具×非零码 绑定（覆盖五种码）"},
		{"distinct_nonzero_codes", i(c.DistinctNonZeroCodes), "202/400/403/429/503"},
		{"full_vocabulary_entries_per_tool", "6", "若每个工具都登记完整码域：码 0 + 五种非零码"},
		{"full_vocabulary_max_total", i(c.FullVocabularyMax), "8 工具 × 6 = 48 条（上界；本次最小实际契约为 36 条）"},
		{"new_tool_maintenance", "1 + k entries", "新增工具须登记码 0 及其返回码、写工具说明、加分类测试；本次平均每工具 3.5 个非零绑定"},
		{"new_code_maintenance", "+1 entry", "工具新增/变更一个码须 +1 Spec + 文档码表行 + 测试；漏登记时分类器 fail-closed 为 unknown"},
		{"drift_409_unregistered_calls", "20", "漂移实验：create_ticket 新增 409，未登记时 20 次调用全部 unknown/escalate"},
		{"retryable_set_cardinality", i(c.RetryableCount), fmt.Sprintf("R=%v；集合基数等于语义可重试码种数", c.RetryableCodes)},
	}
	return writeCSV(path, header, rows)
}

func writeLedgerCSV(path string, rep toolcode.Report) error {
	L := rep.Ledger
	header := []string{"policy", "original_calls", "extra_attempts", "total_invocations",
		"duplicate_async_jobs", "poll_calls", "wasted_permanent_retries", "blind_retryable_retries",
		"async_false_failure_verdicts", "recovered_retryable_calls", "misjudged_calls"}
	rows := [][]string{
		{
			"binary_zero_nonzero", i(L.OriginalCalls), i(L.BinaryExtraAttempts), i(L.BinaryTotalInvocations),
			i(L.DuplicateAsyncJobs), "0", i(L.WastedPermanentRetries), i(L.BlindRetryableRetries),
			i(L.AsyncFalseFailureVerdicts), i(L.RecoveredRetryable), i(L.AsyncFalseFailureVerdicts),
		},
		{
			"semantic_per_tool_catalog", i(L.OriginalCalls), i(L.SemanticExtraAttempts), i(L.SemanticTotalInvocations),
			"0", i(L.PollCalls), "0", i(L.SemanticExtraAttempts),
			"0", i(L.RecoveredRetryable), "0",
		},
	}
	return writeCSV(path, header, rows)
}

func writeDriftCSV(path string, rows []driftRow) error {
	header := []string{"scenario", "tool", "code", "registered", "calls", "class", "action", "binary_label", "note"}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{
			r.Scenario, r.Tool, i(r.Code), strconv.FormatBool(r.Registered), i(r.Calls),
			r.Class, r.Action, r.BinaryLabel, r.Note,
		})
	}
	return writeCSV(path, header, out)
}

// ── 控制台运行底稿 ─────────────────────────────────────────────────────────

func printRunLog(outDir string, tools []toolcode.ToolDesign, rep toolcode.Report, drift []driftRow, checks []toolcode.Check, allPass bool, outputs []string) {
	var b strings.Builder
	fmt.Fprintf(&b, "================ toolcode evidence lab ================\n")
	fmt.Fprintf(&b, "out=%s  tools=%d groups=%d records=%d\n", outDir, len(tools), len(toolcode.Groups()), len(rep.Records))

	fmt.Fprintf(&b, "\n[1] 计数矩阵（每行一个示例工具，每工具 %d 次）\n", toolcode.CallsPerTool)
	fmt.Fprintln(&b, "group tool                 c0    c202 c400 c403 c429 c503 | total")
	for _, s := range rep.ToolStats {
		fmt.Fprintf(&b, "%-5s %-18s %5d %5d %4d %4d %4d %4d | %5d\n",
			s.GroupID, s.Tool, s.Codes[0], s.Codes[202], s.Codes[400], s.Codes[403], s.Codes[429], s.Codes[503], s.N)
	}
	cs := rep.ColumnSums
	fmt.Fprintf(&b, "TOTAL %-18s %5d %5d %4d %4d %4d %4d | %5d\n",
		"", cs[0], cs[202], cs[400], cs[403], cs[429], cs[503], sumN(rep))

	fmt.Fprintf(&b, "\n[2] 恒等式与混淆矩阵（正类=真实失败）\n")
	cf := rep.Confusion
	fmt.Fprintf(&b, "TP=%d FP(202误判)=%d TN(c0)=%d FN=%d\n", cf.TP, cf.FP, cf.TN, cf.FN)
	fmt.Fprintf(&b, "误判率 ε = FP/N = %d/%d = %.4f (%.2f%%)\n", cf.FP, cf.N, cf.FalseFailureRate, cf.FalseFailureRate*100)
	fmt.Fprintf(&b, "异步返回占比 p202 = %d/%d = %.4f (%.2f%%)  => ε == p202: %v\n",
		cf.FP, cf.N, cf.AsyncShare, cf.AsyncShare*100, cf.FalseFailureRate == cf.AsyncShare)
	fmt.Fprintf(&b, "模型失败判定总数=%d，其中假警报=%d，条件假警报率=%.2f%%\n",
		cf.BinaryFailureVerdicts, cf.FP, cf.ConditionalFalseAlarm*100)
	fmt.Fprintf(&b, "反方向（非零全判成功）错误率 = %.2f%%（牺牲全部真实错误）\n", cf.BinaryOrientationFlipError*100)

	fmt.Fprintf(&b, "\n[3] 四组工具对照（二分判定 vs 调用日志真值）\n")
	fmt.Fprintln(&b, "group name      calls nonzero 202 trueErr misjudge async%  binFail% trueFail%  devPP")
	for _, g := range rep.GroupStats {
		fmt.Fprintf(&b, "%-5s %-8s %5d %6d %4d %7d %8d %7.2f %8.2f %9.2f %6.2f\n",
			g.GroupID, g.Group, g.N, g.NonZero, g.Async, g.TrueError, g.Misjudged,
			g.AsyncShare*100, g.BinaryFailureShare*100, g.TrueFailureShare*100, g.DeviationPP)
	}

	fmt.Fprintf(&b, "\n[4] 误判明细（工具 / 码值 / 占比偏差）\n")
	for _, c := range rep.Misjudges {
		fmt.Fprintf(&b, "  %s %-15s code=%d misjudged=%d/%d codeShare=%.1fpp binFail=%.1f%% trueFail=%.1f%% deviation=%.1fpp\n",
			c.GroupID, c.Tool, c.Code, c.MisjudgedCalls, c.ToolCalls, c.CodeSharePP,
			c.BinaryFailureShare, c.TrueFailureShare, c.DeviationPP)
	}

	fmt.Fprintf(&b, "\n[5] 可重试错误集合与维护计量\n")
	fmt.Fprintf(&b, "R = %v  |R|=%d（语义可重试码种数）\n", rep.Catalog.RetryableCodes, rep.Catalog.RetryableCount)
	fmt.Fprintf(&b, "目录条目=%d（零码 %d + 非零绑定 %d）；全码位文档上界=%d\n",
		rep.Catalog.Entries, rep.Catalog.ZeroEntries, rep.Catalog.NonZeroBindings, rep.Catalog.FullVocabularyMax)

	fmt.Fprintf(&b, "\n[6] 重试账本\n")
	L := rep.Ledger
	fmt.Fprintf(&b, "binary   : invocations=%d extra=%d dupJobs=%d wastedPermanent=%d false202=%d recovered=%d\n",
		L.BinaryTotalInvocations, L.BinaryExtraAttempts, L.DuplicateAsyncJobs, L.WastedPermanentRetries,
		L.AsyncFalseFailureVerdicts, L.RecoveredRetryable)
	fmt.Fprintf(&b, "semantic : invocations=%d extra=%d dupJobs=0 polls=%d wastedPermanent=0 false202=0 recovered=%d\n",
		L.SemanticTotalInvocations, L.SemanticExtraAttempts, L.PollCalls, L.RecoveredRetryable)

	fmt.Fprintf(&b, "\n[7] 409 漂移实验（维护成本演示）\n")
	for _, d := range drift {
		fmt.Fprintf(&b, "  %-20s registered=%-5v calls=%d class=%s action=%s\n",
			d.Scenario, d.Registered, d.Calls, d.Class, d.Action)
	}

	fmt.Fprintf(&b, "\n[8] 断言（%d 项）\n", len(checks))
	passN := 0
	for _, c := range checks {
		mark := "PASS"
		if c.Pass {
			passN++
		} else {
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "  [%s] %s\n        expected: %s\n        actual:   %s\n", mark, c.Name, c.Expected, c.Actual)
	}
	fmt.Fprintf(&b, "\n断言通过 %d/%d；all_pass=%v\n", passN, len(checks), allPass)
	fmt.Fprintf(&b, "产物文件: %s\n", strings.Join(outputs, ", "))

	fmt.Print(b.String())
}
