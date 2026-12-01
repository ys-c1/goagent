// Command evalaudit 跑通评测治理工单的完整示例：
// 生成 2000 条样本 / 200 个用户 -> 封存参考答案 -> 入口闸门 ->
// 四组划分键对照审计 -> 人工复核面板 -> 写出 results.json 与 Markdown 表格。
//
//	go run ./cmd/evalaudit --out artifacts/eval
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"goagent/eval"
)

func main() {
	var (
		outDir   = flag.String("out", "artifacts/eval", "产物输出目录")
		samples  = flag.Int("samples", 2000, "示例样本条数")
		users    = flag.Int("users", 200, "用户数")
		seed     = flag.Int64("seed", 20261202, "确定性随机种子")
		reviewN  = flag.Int("review-per-scenario", 40, "每个场景的人工复核面板条数")
		testFrac = flag.Float64("test-frac", 0.2, "留出比例")
	)
	flag.Parse()

	cfg := eval.AuditConfig{
		Samples:           *samples,
		Users:             *users,
		TestFrac:          *testFrac,
		Seed:              *seed,
		ReviewPerScenario: *reviewN,
		TopKGlobal:        4,
		TopKUser:          10,
	}

	// 与库内流程一致：先生成、先封存、先校验，再审计。
	started := time.Now()
	dataset, err := eval.Generate(cfg)
	if err != nil {
		fatal(err)
	}
	manifest, err := eval.SealDataset(dataset, cfg.Seed, started)
	if err != nil {
		fatal(err)
	}
	if err := eval.VerifyManifest(dataset, manifest); err != nil {
		fatal(err)
	}
	report, err := eval.AuditSealed(dataset, manifest, cfg, started)
	if err != nil {
		fatal(err)
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatal(err)
	}
	mustWrite := func(name string, fn func() error) {
		if err := fn(); err != nil {
			fatal(fmt.Errorf("写 %s 失败: %w", name, err))
		}
	}

	mustWrite("dataset.jsonl", func() error { return eval.WriteJSONL(filepath.Join(*outDir, "dataset.jsonl"), dataset) })
	mustWrite("gold_manifest.json", func() error { return eval.WriteManifestJSON(manifest, filepath.Join(*outDir, "gold_manifest.json")) })
	mustWrite("results.json", func() error { return eval.WriteJSON(filepath.Join(*outDir, "results.json"), report) })
	mustWrite("manual_review_panel.json", func() error {
		return eval.WriteJSON(filepath.Join(*outDir, "manual_review_panel.json"), report.HumanPanel)
	})

	tableMD := "# 四组划分键对照结果（由 `go run ./cmd/evalaudit` 生成）\n\n" +
		"## 划分键可用集合反解\n\n" + eval.RenderKeyCatalog(report) + "\n\n" +
		"## 主表：虚高幅度 vs 人工复核锚点\n\n" + eval.RenderMainTable(report) + "\n\n" +
		"## 场景分桶指标（全对率）\n\n" + eval.RenderScenarioTable(report) + "\n\n" +
		"## 虚高超一成的键（键 / 幅度 / 差值）\n\n" + eval.RenderFindings(report)
	mustWrite("split_key_table.md", func() error {
		return os.WriteFile(filepath.Join(*outDir, "split_key_table.md"), []byte(tableMD), 0o644)
	})

	fmt.Print(eval.RenderSummary(report))
	fmt.Printf("\n产物已写入 %s/\n", *outDir)
	fmt.Println("  - dataset.jsonl            示例集（2000 条，含全部候选键与封存哈希）")
	fmt.Println("  - gold_manifest.json       参考答案封存清单（SHA-256 + 清单哈希）")
	fmt.Println("  - results.json             完整机器可读结果")
	fmt.Println("  - manual_review_panel.json  240 条分层人工复核面板记录")
	fmt.Println("  - split_key_table.md       Markdown 对照表")

	if !report.Gate.Passed {
		fmt.Fprintln(os.Stderr, "警告：入口闸门未全部通过（详见 results.json -> gate）")
		os.Exit(2)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "evalaudit:", err)
	os.Exit(1)
}
