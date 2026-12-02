// 命令 align-demo 跑四组句数的引用对齐实验，并把结果落盘到 artifacts/align/。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"goagent/internal/align"
)

// groupJSON 是每组落盘的字段。
type groupJSON struct {
	Group        string         `json:"group"`
	N            int            `json:"n"`
	WholeMis     []int          `json:"whole_misaligned"`
	WholeRate    float64        `json:"whole_misaligned_rate"`
	WholeCalls   int            `json:"whole_calls"`
	PerMis       []int          `json:"per_aligned_misaligned"`
	PerCalls     int            `json:"per_aligned_calls"`
	RawMis       []int          `json:"per_raw_misaligned"`
	Withheld     int            `json:"withheld"`
	Sample       []int          `json:"spot_sample"`
	SpotMis      int            `json:"spot_misaligned"`
	DeviationPP  float64        `json:"deviation_pp"`
	WholeFailed  []string       `json:"whole_failed_conditions"`
	PerFailed    []string       `json:"per_failed_conditions"`
	WholeReviews []align.Review `json:"whole_reviews"`
	PerReviews   []align.Review `json:"per_reviews"`
}

// scanJSON 是句数扫描的一行。
type scanJSON struct {
	N          int     `json:"n"`
	WholeMis   int     `json:"whole_misaligned"`
	WholeRate  float64 `json:"whole_misaligned_rate"`
	WholeCalls int     `json:"whole_calls"`
	PerMis     int     `json:"per_aligned_misaligned"`
	PerCalls   int     `json:"per_aligned_calls"`
}

type metricsJSON struct {
	SpearmanRate  float64 `json:"spearman_n_vs_whole_rate"`
	PearsonRate   float64 `json:"pearson_n_vs_whole_rate"`
	SlopePerCalls float64 `json:"slope_per_calls"`
	Intercept     float64 `json:"intercept_per_calls"`
}

type dumpJSON struct {
	Chunks     int               `json:"chunks"`
	Sentences  int               `json:"sentences"`
	Groups     []int             `json:"groups"`
	Conditions []align.Condition `json:"conditions"`
	Rules      []align.Rule      `json:"rules"`
	Scan       []scanJSON        `json:"scan"`
	Metrics    metricsJSON       `json:"metrics"`
	GroupRows  []groupJSON       `json:"group_rows"`
}

func main() {
	outDir := "artifacts/align"
	if len(os.Args) > 1 {
		outDir = os.Args[1]
	}
	m := align.New()
	report := m.Report()
	fmt.Print(report)

	scan := m.Scan()
	ns, rates, perCalls, _ := align.ScanRows(scan)
	slope, intercept := align.LinearFit(ns, perCalls)
	dump := dumpJSON{
		Chunks: align.ChunkCount, Sentences: len(align.SampleSentences), Groups: align.Groups,
		Conditions: align.Conditions(), Rules: align.Rules,
		Metrics: metricsJSON{
			SpearmanRate: align.Spearman(ns, rates), PearsonRate: align.Pearson(ns, rates),
			SlopePerCalls: slope, Intercept: intercept,
		},
	}
	for _, c := range scan {
		dump.Scan = append(dump.Scan, scanJSON{
			N: c.N, WholeMis: c.Mis, WholeRate: c.Rate, WholeCalls: c.Calls,
			PerMis: c.PerMis, PerCalls: c.PerCalls,
		})
	}
	for gi, n := range align.Groups {
		r := m.RunGroup(n)
		dump.GroupRows = append(dump.GroupRows, groupJSON{
			Group: fmt.Sprintf("G%d", gi+1), N: r.N,
			WholeMis: r.WholeMis, WholeRate: align.Rate(len(r.WholeMis), r.N), WholeCalls: r.Whole.Calls,
			PerMis: r.PerMis, PerCalls: r.Per.Calls,
			RawMis: r.RawMis, Withheld: r.Withheld,
			Sample: r.Sample, SpotMis: r.WholeRevMis, DeviationPP: r.WholeDevPP,
			WholeFailed: r.WholeFailed, PerFailed: r.PerFailed,
			WholeReviews: r.WholeReviews, PerReviews: r.PerReviews,
		})
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "mkdir:", err)
		os.Exit(1)
	}
	b, err := json.MarshalIndent(dump, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "marshal:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(outDir, "results.json"), append(b, '\n'), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(outDir, "run_output.txt"), []byte(report), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		os.Exit(1)
	}
	fmt.Printf("\n落盘：%s/results.json, %s/run_output.txt\n", outDir, outDir)
}
