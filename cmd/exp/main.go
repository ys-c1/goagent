// Command exp 运行意图过滤对照实验并把结果写到 artifacts/。
package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"goagent/internal/exp"
)

const seed = 20261206

func main() {
	dir := "artifacts/exp"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(err)
	}
	res := exp.Run(seed)

	writeJSON(filepath.Join(dir, "metrics.json"), res)
	writeWrongCSV(filepath.Join(dir, "wrong_recall.csv"), res)
	writeAnnotCSV(filepath.Join(dir, "annotations.csv"), res)
	writeTierCSV(filepath.Join(dir, "tiers.csv"), res)
	writeCurveCSV(filepath.Join(dir, "classifier_curve.csv"), res)

	fmt.Printf("docs=%d chunks=%d queries=%d\n", res.DocCount, res.ChunkCount, res.QueryCount)
	fmt.Println("\n== 各同质度档：无意图摇摆 vs oracle 意图过滤 ==")
	fmt.Printf("%-4s %-6s %-10s %-10s %-12s %-10s %-10s\n", "档", "H", "实测同质度", "top1摇摆率", "topK off-type", "|margin|", "oracle命中")
	for _, t := range res.Tiers {
		fmt.Printf("%-4d %-6.2f %-10.3f %-10.3f %-12.3f %-10.4f %-10.3f\n",
			t.Tier, t.H, t.EmpiricalHomog, t.Top1SwingRate, t.TopKOffTypeRate, t.MeanAbsMargin, t.OracleStepHitRate)
	}
	fmt.Println("\n== 规则分类器 ==")
	fmt.Printf("准确率 %.3f；混淆矩阵（金标准->预测:条数）\n", res.RuleAcc)
	for _, c := range res.RuleConfusion {
		mark := ""
		if c.Gold != c.Pred {
			mark = "  <-- 误分"
		}
		fmt.Printf("  %s -> %s : %d%s\n", c.Gold, c.Pred, c.Count, mark)
	}
	fmt.Printf("\n同质度-摇摆率相关性：Pearson=%.3f Spearman=%.3f；同质度-offType Pearson=%.3f\n",
		res.HomogSwingPearson, res.HomogSwingSpearman, res.HomogOffPearson)
	fmt.Println("\n== 噪声分类器错误率扫描（端到端命中随分类准确率崩塌）==")
	for _, p := range res.NoisyCurve {
		fmt.Printf("误分率 %.2f  分类准确率 %.3f  端到端命中率 %.3f\n", p.ErrRate, p.ClassifierAcc, p.EndToEndHitRate)
	}
	fmt.Println("\n== 人工标注抽查（三态）==")
	fmt.Printf("抽样 %d 条；金标准标签核对一致 %d 条 (%.1f%%)；仅靠块文本可自证类型 %d 条 (%.1f%%)\n",
		res.AnnotTotal, res.AnnotGTMatch, res.AnnotGTRate*100,
		res.AnnotSelfEvid, res.AnnotSelfRate*100)
	fmt.Println("（自证率低 = 高同质度下类型标记被共享词稀释，无意图检索因此漂移）")
	fmt.Println("\n输出目录:", dir)
}

func writeJSON(path string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		fail(err)
	}
}

func writeWrongCSV(path string, res *exp.Result) {
	f, err := os.Create(path)
	if err != nil {
		fail(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"gold_type", "retrieved_type", "fired_field", "count", "share_of_wrong", "deviation_pp"})
	for _, r := range res.WrongRows {
		_ = w.Write([]string{
			r.GoldType, r.RetrievedType, r.FiredField,
			strconv.Itoa(r.Count),
			strconv.FormatFloat(r.ShareOfWrong, 'f', 4, 64),
			strconv.FormatFloat(r.DeviationPP, 'f', 2, 64),
		})
	}
	w.Flush()
}

func writeAnnotCSV(path string, res *exp.Result) {
	f, err := os.Create(path)
	if err != nil {
		fail(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"query", "gold_type", "retrieved_type", "fired_field", "chunk_id", "snippet", "groundtruth_match", "self_evident"})
	for _, a := range res.Annotations {
		_ = w.Write([]string{a.Query, a.GoldType, a.RetrievedType, a.FiredField, a.ChunkID, a.ChunkSnippet,
			strconv.FormatBool(a.GroundTruthMatch), strconv.FormatBool(a.SelfEvident)})
	}
	w.Flush()
}

func writeTierCSV(path string, res *exp.Result) {
	f, err := os.Create(path)
	if err != nil {
		fail(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"tier", "h", "empirical_homog", "top1_swing", "topk_offtype", "abs_margin", "oracle_hit"})
	for _, t := range res.Tiers {
		_ = w.Write([]string{
			strconv.Itoa(t.Tier),
			strconv.FormatFloat(t.H, 'f', 2, 64),
			strconv.FormatFloat(t.EmpiricalHomog, 'f', 4, 64),
			strconv.FormatFloat(t.Top1SwingRate, 'f', 4, 64),
			strconv.FormatFloat(t.TopKOffTypeRate, 'f', 4, 64),
			strconv.FormatFloat(t.MeanAbsMargin, 'f', 6, 64),
			strconv.FormatFloat(t.OracleStepHitRate, 'f', 4, 64),
		})
	}
	w.Flush()
}

func writeCurveCSV(path string, res *exp.Result) {
	f, err := os.Create(path)
	if err != nil {
		fail(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"err_rate", "classifier_acc", "end_to_end_hit"})
	for _, p := range res.NoisyCurve {
		_ = w.Write([]string{
			strconv.FormatFloat(p.ErrRate, 'f', 2, 64),
			strconv.FormatFloat(p.ClassifierAcc, 'f', 4, 64),
			strconv.FormatFloat(p.EndToEndHitRate, 'f', 4, 64),
		})
	}
	w.Flush()
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "exp failed:", err)
	os.Exit(1)
}
