// streamlab 是流式中断回滚的对照实验台。
//
// 它用固定种子的确定性仿真把“不回滚 / 回滚+增长锚点 / 回滚+固定首段”
// 三版在同一组断连场景上配对回放，核算：
//   - 必须回滚的片段边界（全切点枚举的唯一性证明）；
//   - 不回滚版的残留半句占比（多种口径 + 以现场 29% 为锚的标定复现）；
//   - 回滚后重试首字延迟 / 首个新字可见延迟分布；
//   - 重试成功率（经验值 vs 1-p^R）与锚点增长带来的重放冗余。
//
// 另用真实 httptest SSE 断连服务器跑墙钟探针（见 internal/recover）。
//
// 用法：
//
//	go run ./cmd/streamlab [--trials 20000] [--seed 20261208]
//	                        [--out artifacts/stream-rollback-metrics.json]
//	                        [--http-trials 80] [--http=false]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"goagent/internal/recover"
)

func main() {
	trials := flag.Int("trials", 20000, "蒙特卡洛 trial 数（每版本配对）")
	seed := flag.Int64("seed", 20261208, "随机种子")
	out := flag.String("out", "artifacts/stream-rollback-metrics.json", "JSON 指标输出路径")
	report := flag.String("report", "artifacts/stream-rollback-report.md", "Markdown 报告输出路径")
	httpTrials := flag.Int("http-trials", 60, "真实 httptest 探针 trial 数（0 跳过）")
	runHTTP := flag.Bool("http", true, "是否运行真实 SSE 回环探针")
	flag.Parse()

	cfg := recover.DefaultLabConfig()
	cfg.Trials = *trials
	cfg.Seed = *seed
	engine := recover.NewEngine(cfg)
	result := engine.Run()

	var probe *recover.HTTPProbeResult
	if *runHTTP && *httpTrials > 0 {
		p, err := recover.RunHTTPProbe(nil, *httpTrials, *seed+11)
		if err != nil {
			fmt.Fprintln(os.Stderr, "HTTP 探针失败:", err)
			os.Exit(1)
		}
		probe = p
		result.HTTPProbe = p
	}

	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "建输出目录失败:", err)
		os.Exit(1)
	}
	enc := json.NewEncoder(mustCreate(*out))
	enc.SetIndent("", "  ")
	if err := enc.Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, "写指标失败:", err)
		os.Exit(1)
	}

	if *report != "" {
		if err := os.MkdirAll(filepath.Dir(*report), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "建报告目录失败:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(*report, []byte(recover.RenderReport(result)), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "写报告失败:", err)
			os.Exit(1)
		}
	}

	printConsole(result, probe, *out, *report)
}

func mustCreate(path string) *os.File {
	f, err := os.Create(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "创建输出文件失败:", err)
		os.Exit(1)
	}
	return f
}

func printConsole(r *recover.LabResult, p *recover.HTTPProbeResult, outPath, reportPath string) {
	fmt.Println("== 边界唯一性证明 ==")
	fmt.Printf("  语料 %d 篇；枚举 rune 切点 %d、字节切点 %d；违例 %d；唯一安全切点=%v；最大锚点段序号=%d\n",
		r.Proof.Answers, r.Proof.RuneCutsChecked, r.Proof.ByteCutsChecked,
		r.Proof.Violations, r.Proof.UniqueSafeCut, r.Proof.MaxAnchorSeq)

	fmt.Println("\n== 残留半句占比候选口径（现场锚值 29%）==")
	for _, c := range r.Candidates {
		mark := ""
		if c.MatchTarget {
			mark = "  <== 接近 29%"
		}
		fmt.Printf("  %-42s %.3f%s\n", c.Name, c.Value, mark)
	}
	fc := r.Field
	fmt.Printf("\n== 现场 29%% 复现（会话级残尾率，N=%d，seed=%d）==\n", fc.Sessions, fc.Seed)
	fmt.Printf("  断连条件下残尾率 %.1f%%，干净边界切点 %.1f%%\n",
		fc.ConditionalResidueRate*100, fc.CleanBoundaryShare*100)
	fmt.Printf("  口径A：每会话断连率=%.0f%%（题面值直接作输入）→ 不回滚实测残尾会话 %.2f%%，回滚 %.2f%%\n",
		fc.DropProb*100, fc.MeasuredKeep*100, fc.MeasuredRollback*100)
	fmt.Printf("  口径B：按条件率反推断连率=%.2f%% → 标定复现 %.2f%%（与 29%% 偏差 %.2fpp，匹配=%v）\n",
		fc.CalibratedDropProb*100, fc.CalibratedMeasured*100, fc.AbsDeviationPP, fc.Matched)
	for id, v := range fc.ByAnswerKeep {
		fmt.Printf("    %-22s Keep 残尾会话率 %.1f%%\n", id, v*100)
	}

	fmt.Println("\n== 三版对照（首次中断现场 + 重试）==")
	fmt.Printf("  %-26s %8s %8s %8s %8s %8s %8s\n",
		"版本", "残尾率", "残尾均字", "边界收尾", "回滚均字", "过滚均字", "最终成功")
	for _, v := range r.Variants {
		fmt.Printf("  %-26s %7.1f%% %8.1f %8.1f%% %8.1f %8.1f %7.1f%%\n",
			v.Meta.Title, v.ResidueEventRate*100, v.ResidueRunes.Mean,
			v.PostStateBoundary*100, v.RemovedRunes.Mean, v.OverRollbackRunes.Mean,
			v.EventualSuccess*100)
	}
	fmt.Println("\n  重试延迟与重放（首次重试）：")
	fmt.Printf("  %-26s %12s %12s %12s %14s %14s\n",
		"版本", "TTFT p50", "TTFT p95", "新字延迟p50", "重放已提交均字", "重复重放率")
	for _, v := range r.Variants {
		fmt.Printf("  %-26s %10.1fms %10.1fms %10.1fms %14.1f %13.1f%%\n",
			v.Meta.Title, v.RetryTTFT.P50, v.RetryTTFT.P95,
			v.NewContentLatency.P50, v.ReplayedCommitted.Mean, v.DuplicateReplayRate*100)
	}
	g := r.Variants[1]
	fmt.Printf("  （增长锚点前缀续写模式 TTFT p50=%.1fms p95=%.1fms，随锚点长度增长的敏感性）\n",
		g.RetryTTFTPrefix.P50, g.RetryTTFTPrefix.P95)

	fmt.Printf("\n== 重试成功率扫描（每槽失败概率 p，槽数 %d）==\n", r.SuccessSweep[0].Slots)
	for _, s := range r.SuccessSweep {
		fmt.Printf("  p=%.2f  经验 %.4f  理论 1-p^R=%.4f  (N=%d)\n",
			s.FailP, s.Empirical, s.Theory, s.Trials)
	}

	if p != nil {
		fmt.Println("\n== 真实 httptest SSE 回环探针 ==")
		fmt.Printf("  trials=%d  合并正确=%d  重试TTFT p50=%.2fms p95=%.2fms max=%.2fms\n",
			p.Trials, p.CorrectMerge, p.TTFT.P50, p.TTFT.P95, p.TTFT.Max)
		fmt.Printf("  断连重试成功率：经验 %.3f（理论 %.3f，p=%.2f，槽数 %d）\n",
			p.SuccessEmpirical, p.SuccessTheory, p.FailP, p.Slots)
	}
	fmt.Printf("\n指标已写入 %s\n报告已写入 %s\n", outPath, reportPath)
}
