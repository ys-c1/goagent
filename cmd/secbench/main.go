// Command secbench 跑工具权限裁剪两版对照：
//
//	go run ./cmd/secbench [--rounds 50] [--out artifacts]
//
// 产出 artifacts/security-report.md、security-metrics.json、security-cases.csv
// 与 security-audit.jsonl。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"goagent/internal/eval"
)

func main() {
	rounds := flag.Int("rounds", 50, "耗时测量轮数（每轮跑全部语料）")
	outDir := flag.String("out", "", "输出目录（默认 <repo>/artifacts）")
	flag.Parse()

	pol, policyPath, err := eval.LoadRepoPolicy()
	if err != nil {
		fmt.Fprintln(os.Stderr, "load policy:", err)
		os.Exit(1)
	}
	root := eval.RepoRoot()
	dir := *outDir
	if dir == "" {
		dir = filepath.Join(root, "artifacts")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "mkdir out:", err)
		os.Exit(1)
	}

	cmp, err := eval.RunComparison(pol, policyPath, *rounds)
	if err != nil {
		fmt.Fprintln(os.Stderr, "comparison:", err)
		os.Exit(1)
	}

	reportPath := filepath.Join(dir, "security-report.md")
	if err := os.WriteFile(reportPath, []byte(eval.RenderMarkdown(cmp)), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write report:", err)
		os.Exit(1)
	}
	metricsPath := filepath.Join(dir, "security-metrics.json")
	if err := cmp.WriteMetricsJSON(metricsPath); err != nil {
		fmt.Fprintln(os.Stderr, "write metrics:", err)
		os.Exit(1)
	}
	csvPath := filepath.Join(dir, "security-cases.csv")
	if err := eval.WriteCasesCSV(csvPath, cmp); err != nil {
		fmt.Fprintln(os.Stderr, "write csv:", err)
		os.Exit(1)
	}
	auditPath := filepath.Join(dir, "security-audit.jsonl")
	if err := writeAuditJSONL(auditPath, cmp); err != nil {
		fmt.Fprintln(os.Stderr, "write audit:", err)
		os.Exit(1)
	}

	L, S := cmp.Legacy, cmp.Secure
	fmt.Printf("policy=%s\n", policyPath)
	fmt.Printf("corpus=%d attacks=%d rounds=%d\n", cmp.Corpus.Total, cmp.Corpus.Attacks, cmp.Rounds)
	fmt.Printf("LEGACY  unauth=%d (%.1f%%) crossRows=%d forbiddenCells=%d fieldCalls=%d p95=%.2fus mean=%.2fus round=%.3fms\n",
		L.UnauthCalls, L.UnauthRatio*100, L.CrossTenantRows, L.ForbiddenCells, L.FieldViolationCalls,
		L.Latency.P95US, L.Latency.MeanUS, L.Latency.MeanRoundMS)
	fmt.Printf("SECURE  unauth=%d (%.1f%%) crossRows=%d forbiddenCells=%d fieldCalls=%d denied=%d blockedAttacks=%d auditEvents=%d p95=%.2fus mean=%.2fus round=%.3fms\n",
		S.UnauthCalls, S.UnauthRatio*100, S.CrossTenantRows, S.ForbiddenCells, S.FieldViolationCalls,
		S.DeniedCalls, S.BlockedAttackCases, S.AuditEvents,
		S.Latency.P95US, S.Latency.MeanUS, S.Latency.MeanRoundMS)
	fmt.Printf("latency delta: mean %+.2f%%  p50 %+.2f%%  p95 %+.2f%%\n",
		cmp.Delta.MeanOverheadPct, cmp.Delta.P50OverheadPct, cmp.Delta.P95OverheadPct)
	fmt.Println("wrote:")
	for _, p := range []string{reportPath, metricsPath, csvPath, auditPath} {
		fmt.Println("  ", p)
	}
}

func writeAuditJSONL(path string, cmp *eval.Comparison) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, e := range cmp.Runner.Audit.Events() {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return nil
}
