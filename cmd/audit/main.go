// Command audit 跑四组数值个数×100 份回答的分叉审计，输出 Markdown 报告与人工抽检清单。
//
//	go run ./cmd/audit -o artifacts/audit/report.md
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"goagent/internal/audit"
	"goagent/internal/numeric"
)

func main() {
	seed := flag.Int64("seed", 20261206, "随机种子")
	n := flag.Int("n", 100, "每组回答数")
	p := flag.Float64("p", 0.03, "表格单格漂移概率")
	sample := flag.Int("sample", 5, "人工复核抽样数")
	reps := flag.Int("reps", 20, "稳健性重复的种子数")
	dir := flag.String("dir", "artifacts/audit", "输出目录")
	flag.Parse()

	res := audit.Run(*seed, *n, *p)
	rows := audit.Sample(res.Cases, *seed, *sample)
	sweep := audit.Sweep(*seed, *reps, *n, *p)
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fatal(err)
	}
	if err := writeMarkdown(*dir+"/report.md", res, rows, sweep, *p); err != nil {
		fatal(err)
	}
	if err := writeJSON(*dir+"/details.json", res, rows, *seed, *p, *seed, *reps); err != nil {
		fatal(err)
	}
	fmt.Printf("已写入 %s/report.md 与 details.json（%d 份回答，%d 条分叉明细）\n",
		*dir, len(res.Groups)*res.Groups[0].Answers, countDetails(res))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "audit:", err)
	os.Exit(1)
}

func countDetails(res audit.Result) int {
	n := 0
	for _, g := range res.Groups {
		n += len(g.Details)
	}
	return n
}

func writeMarkdown(path string, res audit.Result, rows []audit.ReviewRow, sweep []audit.SweepRow, p float64) error {
	var b strings.Builder
	b.WriteString("# 数值分叉审计\n\n")
	fmt.Fprintf(&b, "语料：每组 100 份回答；示例数值 正文 `3%%`、表格漂移值 `15%%`；表格单格漂移概率 p=%.2f。\n", p)
	fmt.Fprintf(&b, "自洽校验字段集合：%s（共 %d 个，全部为正文与表格复用的字段）。\n\n", fieldNames(res.Fields), len(res.Fields))

	b.WriteString("## 一、分头生成的分叉率随数值个数增长\n\n")
	b.WriteString("| 数值个数 k | 回答数 | 数值出现总数 | 分叉回答数 | 分叉率 | 理论 1-(1-p)^(k/2) | 分叉字段数 | 字段分叉率 |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, g := range res.Groups {
		fmt.Fprintf(&b, "| %d | %d | %d | %d | %.1f%% | %.1f%% | %d | %.1f%% |\n",
			g.K, g.Answers, g.Occs, g.Divergent, g.Rate()*100,
			audit.PredictRate(g.K, p)*100, g.ConflictFields, g.FieldRate(len(res.Fields))*100)
	}

	b.WriteString("\n### 1.1 多种子稳健性（同一 k 重复 20 份 100 条语料）\n\n")
	b.WriteString("| 数值个数 k | 重复份数 | 回答数 | 分叉总数 | 均值 | 标准差 | 区间 | 理论 | 单调性 |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for i, s := range sweep {
		mono := "—"
		if i > 0 {
			if s.MeanRate > sweep[i-1].MeanRate {
				mono = "↑"
			} else {
				mono = "✗"
			}
		}
		fmt.Fprintf(&b, "| %d | %d | %d | %d | %.1f%% | %.2f 个百分点 | [%.1f%%, %.1f%%] | %.1f%% | %s |\n",
			s.K, s.Seeds, s.Seeds*s.Answers, s.Divergent, s.MeanRate*100, s.StdRate*100,
			s.MinRate*100, s.MaxRate*100, s.Predicted*100, mono)
	}
	corr := audit.Pearson(groupKs(sweep), meanRates(sweep))
	fmt.Fprintf(&b, "\n分叉率均值与数值个数的 Pearson 相关系数 r=%.3f（越接近 1 = 正相关越强）。\n\n", corr)
	b.WriteString("\n## 二、统一核对的消差效果与延迟\n\n")
	b.WriteString("统一核对 = 扫描全篇 + 表格对齐正文 + 复检；扫描 = 仅分析正文与表格并比对。\n\n")
	b.WriteString("| 数值个数 k | 核对前分叉回答 | 改写单元格 | 核对后分叉条数 | 单份扫描 | 单份核对 | 增量耗时 |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, g := range res.Groups {
		inc := g.RepairPerAnswer - g.ScanPerAnswer
		fmt.Fprintf(&b, "| %d | %d | %d | %d | %s µs | %s µs | %s µs |\n",
			g.K, g.Divergent, g.Replaced, g.AfterConflicts,
			us(g.ScanPerAnswer), us(g.RepairPerAnswer), signDur(inc))
	}

	b.WriteString("\n## 三、分叉明细（数值个数、字段与占比偏差）\n\n")
	b.WriteString("「数值个数」= 该字段在正文与表格里的数值出现总数（同字段多次出现合计一条）；\n")
	b.WriteString("「占比偏差」= |表格值 − 正文值| / 正文值；「百分点差」= 分值差 × 100。\n\n")
	b.WriteString("每组最多列出 10 条；单份回答中的重合字段合计一条。\n\n")
	for _, g := range res.Groups {
		b.WriteString("### k=" + fmt.Sprint(g.K) + "\n\n")
		b.WriteString("| 回答 | 字段 | 数值个数 | 正文 | 表格 | 占比偏差 | 百分点差 |\n")
		b.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
		shown := g.Details
		if len(shown) > 10 {
			shown = shown[:10]
		}
		for _, d := range shown {
			fmt.Fprintf(&b, "| %s | %s | %d | %s | %s | %.1f%% | %.2f |\n",
				d.CaseID, d.Field, d.Count, d.Body, d.Table, d.DeltaPct, d.DeltaPts)
		}
		if len(g.Details) > len(shown) {
			fmt.Fprintf(&b, "\n其余 %d 条见 details.json。\n", len(g.Details)-len(shown))
		}
		b.WriteString("\n")
	}

	b.WriteString("## 四、人工复核抽检\n\n")
	b.WriteString("每组抽 5 份，标注「分叉/一致」。抽查提示：正文均为 3%；表格出现 15% 即为分叉。\n\n")
	b.WriteString("| 回答 | 数值个数 k | 正文值 | 表格值 | 判定 | 分叉字段 | 字段数值个数 | 占比偏差 | 百分点差 |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, r := range rows {
		verdict := "一致"
		if r.Diverged {
			verdict = "分叉"
		}
		f, count, d, pts := "-", "-", "-", "-"
		if r.Diverged {
			f = r.Field
			count = fmt.Sprintf("%d", r.Count)
			d = fmt.Sprintf("%.1f%%", r.DeltaPct)
			pts = fmt.Sprintf("%.2f", r.DeltaPts)
		}
		fmt.Fprintf(&b, "| %s | %d | %s | %s | %s | %s | %s | %s | %s |\n",
			r.CaseID, r.K, r.BodyVals, r.TableVals, verdict, f, count, d, pts)
	}

	b.WriteString("\n## 五、字段集合的确定\n\n")
	fmt.Fprintf(&b, "字段集合取「正文与表格都出现数值」的字段，共 %d 个：%s。\n", len(res.Fields), fieldNames(res.Fields))
	pres, names := audit.FieldProbe()
	_ = names
	var inSet, outSet []string
	b.WriteString("\n探针回答（一份同时含正文与表格的样例）逐字段核对：\n\n")
	b.WriteString("| 字段 | 正文出现 | 表格出现 | 入集 |\n| --- | --- | --- | --- |\n")
	for _, p := range pres {
		mark := func(v bool) string {
			if v {
				return "是"
			}
			return "否"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", p.Name, mark(p.Body), mark(p.Table), mark(p.InFieldSet))
		if p.InFieldSet {
			inSet = append(inSet, p.Name)
		} else {
			outSet = append(outSet, p.Name)
		}
	}
	fmt.Fprintf(&b, "\n入集 %d 个：%s；不入集 %d 个：%s（各缺一段，没有可比的第二个值）。\n",
		len(inSet), joinNames(inSet), len(outSet), joinNames(outSet))
	b.WriteString("只出现在正文或只出现在表格的字段（如毛利率、客单价）不进入集合；\n")
	b.WriteString("集合大小 = 跨段落复用的数值字段数。\n")
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func joinNames(ns []string) string {
	if len(ns) == 0 {
		return "（无）"
	}
	return strings.Join(ns, "、")
}

func groupKs(ss []audit.SweepRow) []float64 {
	out := make([]float64, 0, len(ss))
	for _, s := range ss {
		out = append(out, float64(s.K))
	}
	return out
}

func meanRates(ss []audit.SweepRow) []float64 {
	out := make([]float64, 0, len(ss))
	for _, s := range ss {
		out = append(out, s.MeanRate)
	}
	return out
}

func fieldNames(fs []numeric.Field) string {
	var parts []string
	for _, f := range fs {
		parts = append(parts, f.Name)
	}
	return strings.Join(parts, "、")
}

func us(d time.Duration) string { return fmt.Sprintf("%.0f", float64(d.Microseconds())) }

func signDur(d time.Duration) string {
	s := us(d)
	if d >= 0 {
		return "+" + s
	}
	return s
}

func writeJSON(path string, res audit.Result, rows []audit.ReviewRow, seedBase int64, p float64, sweepSeed int64, reps int) error {
	type group struct {
		K               int            `json:"k"`
		Answers         int            `json:"answers"`
		Occs            int            `json:"occs"`
		Divergent       int            `json:"divergent"`
		Rate            float64        `json:"rate"`
		Predicted       float64        `json:"predicted"`
		ConflictFields  int            `json:"conflict_fields"`
		Replaced        int            `json:"replaced_cells"`
		AfterConflicts  int            `json:"after_conflicts"`
		ScanMicros      float64        `json:"scan_us_per_answer"`
		RepairMicros    float64        `json:"repair_us_per_answer"`
		Bytes           int            `json:"bytes"`
		ConflictByField map[string]int `json:"conflict_by_field"`
		Details         []audit.Detail `json:"details"`
	}
	type out struct {
		Seed   int64             `json:"seed"`
		P      float64           `json:"p"`
		Fields []string          `json:"fields"`
		Groups []group           `json:"groups"`
		Sample []audit.ReviewRow `json:"review_sample"`
		Sweep  []audit.SweepRow  `json:"sweep"`
	}
	var o out
	o.Seed = seedBase
	o.P = p
	o.Sweep = audit.Sweep(sweepSeed, reps, res.Groups[0].Answers, p)
	for _, g := range res.Groups {
		o.Groups = append(o.Groups, group{
			K: g.K, Answers: g.Answers, Occs: g.Occs, Divergent: g.Divergent,
			Rate: g.Rate(), Predicted: audit.PredictRate(g.K, p),
			ConflictFields: g.ConflictFields, Replaced: g.Replaced,
			AfterConflicts: g.AfterConflicts, ScanMicros: float64(g.ScanPerAnswer.Microseconds()),
			RepairMicros: float64(g.RepairPerAnswer.Microseconds()), Bytes: g.Bytes,
			ConflictByField: g.ConflictByField, Details: g.Details,
		})
	}
	for _, f := range res.Fields {
		o.Fields = append(o.Fields, f.Name)
	}
	o.Sample = rows
	data, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
