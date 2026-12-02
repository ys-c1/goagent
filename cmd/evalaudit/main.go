// Command evalaudit 输出错标影响审计报告（Markdown）。
package main

import (
	"fmt"
	"os"
	"strings"

	"goagent/internal/evalaudit"
)

var ns = []int{200, 5000}
var ps = []float64{0.01, 0.05}

const thresholdPP = 2.0

func main() {
	fmt.Print(Render())
}

// Render 生成完整报告。
func Render() string {
	validate()

	b := &builder{}
	b.h1("评测集错标审计报告")
	b.line("二分类评测，错标即标签取反且与模型预测独立；干净标签准确率 A0=0.80；单条复核 0.5 分钟。")
	b.line("复核记录为 %d 次蒙特卡洛均值，抽样复核为无放回抽样。", evalaudit.DefaultConfig(1, 0.01).Trials)
	b.blank()

	b.h2("1. 结论先行")
	b.bullet("期望偏移 Δ=(2A0−1)p，与错标率 p 成正比、与样本量 n 无关；A0=0.80 时每 1%% 错标使指标下降 0.60 个百分点。")
	b.bullet("小样本放大有两个来源：固定绝对错标条数时折算错标率 k/n 放大 25 倍；固定错标率时单次观测的标准差 ∝1/√n，p=1%% 下 n=200 的标准差是 n=5000 的 5 倍，单次偏移的 95%% 区间约 −5.0 到 +6.0 点，超 2 点的概率约三分之一。")
	b.bullet("期望偏移要超过 2 点，p 需达到 %.1f%%（=2/(2A0−1)）。本例的 1%% 与 5%% 四组中，只有 5%% 两组期望超阈值。", evalaudit.Analytic(evalaudit.DefaultConfig(1, 0)).ThresholdP*100)
	b.bullet("全量复核成本 = 单条成本 × n，随样本量线性上升；抽样复核只能保证“以 95%% 置信度至少检出 1 条”或把错标率估到指定精度，不能保证清干净。")
	b.bullet("噪声过滤只设 %d 个条件，与 %d 个可交叉验证信号一一对应；任一条件命中的召回率约 %.0f%%，需要复核的量压到全量的 3%%–6%%（p 越低占比越小）。", evalaudit.ConditionCount(), evalaudit.ConditionCount(), evalaudit.UnionRecall()*100)
	b.blank()

	b.h2("2. 偏移与错标率成正比")
	b.line("A'=(1−p)A0+p(1−A0)，故 Δ=(2A0−1)p：p 每增加 1 个百分点，偏移增加固定的 (2A0−1) 个百分点（此处 0.60）。")
	b.blank()
	b.table(
		[]string{"p", "理论偏移 pp", "实测偏移 pp", "标准差 pp", "超 2pp 概率"},
		pSweepRows(),
	)

	b.h2("3. 小样本放大")
	b.line("同一批 10 条错标放进不同规模的评测集，折算错标率相差 25 倍：")
	b.blank()
	b.table(
		[]string{"错标条数 k", "样本量 n", "折算错标率 p", "期望偏移 pp"},
		fixedCountRows(),
	)
	b.line("固定错标率 p=1%% 时，n 越小单次观测越分散：")
	b.blank()
	b.table(
		[]string{"n", "期望偏移 pp", "标准差 pp", "95% 区间 pp", "超 2pp 概率"},
		sameRateRows(),
	)
	b.line("同样 p=1%%，n=200 的标准差是 n=5000 的 5 倍、区间宽 5 倍；这就是“小样本上放大更明显”的观测层含义。期望偏移本身不随 n 变化。")
	b.blank()

	b.h2("4. 四组并列：指标偏移与复核记录")
	b.line("偏移表与复核记录分别用同一批模拟生成。")
	b.blank()
	b.table(
		[]string{"n", "p", "期望偏移 pp", "实测偏移 pp", "95% 区间 pp", "超2pp 概率"},
		mainGroupRows(),
	)
	b.blank()
	b.table(
		[]string{"n", "p", "方案", "复核条数", "检出错标", "成本(分)", "残留错标", "精确率", "召回率"},
		reviewRows(),
	)

	b.h2("5. 复核成本随样本量线性上升")
	b.table(
		[]string{"n", "全量复核条数", "全量成本(分)", "抽样条数(95%检出≥1)", "抽样成本(分)"},
		costRows(),
	)
	b.line("全量成本与 n 严格线性；仅检出 ≥1 条的抽样条数只由 p 决定、与 n 无关，上限为 n。但“检出至少一条”不等于清干净：p=1%%、n=5000 时抽 299 条只检出约 3 条，残留仍近 47 条。要把错标率估到 ±1%% 需抽 %d 条（p=1%%），±1%% 在 p=5%% 时需 %d 条。", evalaudit.SampleForMargin(0.01, 0.01, 1.96), evalaudit.SampleForMargin(0.05, 0.01, 1.96))
	b.blank()

	b.h2("6. 噪声过滤条件集合")
	b.line("条件数 = %d = 可交叉验证的信号数。每个条件必须两套独立计算一致才置位（交叉验证一致率用 Cohen κ 报告）。", evalaudit.ConditionCount())
	b.blank()
	b.table(
		[]string{"条件", "信号", "交叉验证方式", "TPR", "FPR"},
		signalRows(),
	)
	b.blank()
	b.table(
		[]string{"n", "p", "过滤规则", "复核条数", "检出错标", "成本(分)", "残留错标", "精确率", "召回率", "误报率"},
		filterRows(),
	)
	b.line("“任一条件命中”召回约 %.0f%%、误报约 %.2f%%，复核量压到全量的 3%%–6%%（p 越低占比越小）；代价是部分干净样本送审，p=1%% 时精确率约 0.32，p=5%% 时约 0.71。“≥2 条件命中”精确率高但召回仅约 48%%，残留更多。按召回优先选前者。",
		evalaudit.UnionRecall()*100, evalaudit.UnionFPR()*100,
	)
	b.blank()

	b.h2("7. 偏移超两点：错标率、条件与差值")
	b.line("阈值 %.0f 个百分点。列出期望偏移超阈值的组，以及单次观测 95%% 上界超阈值的组；差值为偏移减去阈值。", thresholdPP)
	b.blank()
	b.table(
		[]string{"n", "p", "偏移口径", "偏移 pp", "阈值 pp", "差值 pp", "错标率", "条件", "条件筛选后残差 pp"},
		flagRows(),
	)
	b.line("说明：n=200、p=1%% 组的期望偏移只有 0.60 点，是抽样波动使其 95%% 上界越过阈值，这正是“小样本放大”的表现；两组 5%% 的期望偏移 3.00 点则确实超阈值。")
	b.blank()

	b.h2("8. 口径与局限")
	b.bullet("TPR/FPR 为示例先验。落地时应在双标子集或既有裁决记录上估计，并报告每个信号两套计算的一致性。")
	b.bullet("模型假设错标与预测独立；若错标集中在模型本就不确定的样本上，实际偏移会小于公式值，需按分层重估。")
	b.bullet("实测偏移是单次评测的统计量，区间反映抽样波动，不代表系统偏差。结论反转通常来自单点落在区间端点；应报告区间与期望偏移，而非单点。")
	b.bullet("过滤只能降噪，不能替代复核；过滤后残留错标率约 0.14%%–0.75%%（见第 9 节），已低于 2 点偏移阈值所需的 3.3%%，剩余偏差由残差上的抽样复核兜底。")
	b.blank()

	b.h2("9. 复核记录样例（n=200 与 n=5000，p=5%）")
	b.line("全量复核 n=200 需 %.0f 分钟，n=5000 需 %.0f 分钟。", 200*0.5, 5000*0.5)
	b.blank()
	b.table(
		[]string{"n", "方案", "复核条数", "检出错标", "成本(分)", "残留错标", "残留错标率", "精确率", "召回率"},
		fivePercentRows(),
	)
	b.line("同一 p 下，n 增大只压窄偏移区间，不改变期望偏移；复核成本则随 n 线性增加。实践顺序：先用条件过滤把待查集压到 3%%–6%%，再在残差上抽样复核估错标率，避免全量复核。")
	return b.String()
}

type builder struct{ s strings.Builder }

func (b *builder) line(f string, a ...any) { fmt.Fprintf(&b.s, f+"\n", a...) }
func (b *builder) h1(t string)             { b.s.WriteString("# " + t + "\n\n") }
func (b *builder) h2(t string)             { b.s.WriteString("## " + t + "\n\n") }
func (b *builder) bullet(f string, a ...any) {
	b.s.WriteString("- " + fmt.Sprintf(f, a...) + "\n")
}
func (b *builder) blank()         { b.s.WriteString("\n") }
func (b *builder) String() string { return b.s.String() }

func (b *builder) table(head []string, rows [][]string) {
	b.s.WriteString("| " + strings.Join(head, " | ") + " |\n")
	b.s.WriteString("|" + strings.Join(repeat("---", len(head)), "|") + "|\n")
	for _, r := range rows {
		b.s.WriteString("| " + strings.Join(r, " | ") + " |\n")
	}
	b.s.WriteString("\n")
}

func repeat(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func pf(msg string, a ...any) string { return fmt.Sprintf(msg, a...) }

func pSweepRows() [][]string {
	var rows [][]string
	for _, pp := range []float64{0.01, 0.02, 0.03, 0.04, 0.05} {
		r := evalaudit.Simulate(evalaudit.DefaultConfig(5000, pp))
		rows = append(rows, []string{
			pf("%.0f%%", pp*100),
			pf("%.2f", r.Analytic.BiasDropPP),
			pf("%.2f", r.MeanDropPP),
			pf("%.2f", r.SDDropPP),
			pf("%.2f%%", r.POver2PP*100),
		})
	}
	return rows
}

func fixedCountRows() [][]string {
	rows := [][]string{
		{"10", "200", "5%", pf("%.2f", evalaudit.FixedCountBiasPP(0.8, 10, 200))},
		{"10", "5000", "0.2%", pf("%.2f", evalaudit.FixedCountBiasPP(0.8, 10, 5000))},
	}
	return rows
}

func sameRateRows() [][]string {
	var rows [][]string
	for _, n := range []int{200, 1000, 5000} {
		r := evalaudit.Simulate(evalaudit.DefaultConfig(n, 0.01))
		rows = append(rows, []string{
			pf("%d", n),
			pf("%.2f", r.Analytic.BiasDropPP),
			pf("%.2f", r.SDDropPP),
			pf("[%.2f, %.2f]", r.Lo95PP, r.Hi95PP),
			pf("%.2f%%", r.POver2PP*100),
		})
	}
	return rows
}

func mainGroupRows() [][]string {
	var rows [][]string
	for _, n := range ns {
		for _, pp := range ps {
			r := evalaudit.Simulate(evalaudit.DefaultConfig(n, pp))
			rows = append(rows, []string{
				pf("%d", n),
				pf("%.0f%%", pp*100),
				pf("%.2f", r.Analytic.BiasDropPP),
				pf("%.2f", r.MeanDropPP),
				pf("[%.2f, %.2f]", r.Lo95PP, r.Hi95PP),
				pf("%.2f%%", r.POver2PP*100),
			})
		}
	}
	return rows
}

func reviewRows() [][]string {
	var rows [][]string
	for _, n := range ns {
		for _, pp := range ps {
			r := evalaudit.Simulate(evalaudit.DefaultConfig(n, pp))
			for _, rec := range []evalaudit.ReviewRecord{r.Full, r.Sample} {
				rows = append(rows, []string{
					pf("%d", n), pf("%.0f%%", pp*100), rec.Name,
					pf("%.1f", rec.Reviewed), pf("%.1f", rec.Found),
					pf("%.1f", rec.CostMin), pf("%.1f", rec.Residual),
					pf("%.2f", rec.Precision), pf("%.2f", rec.Recall),
				})
			}
		}
	}
	return rows
}

func costRows() [][]string {
	var rows [][]string
	for _, n := range []int{200, 1000, 5000} {
		r := evalaudit.Simulate(evalaudit.DefaultConfig(n, 0.05))
		rows = append(rows, []string{
			pf("%d", n),
			pf("%.0f", r.Full.Reviewed),
			pf("%.0f", r.Full.CostMin),
			pf("%d", r.SampleReq),
			pf("%.0f", float64(r.SampleReq)*0.5),
		})
	}
	return rows
}

func signalRows() [][]string {
	var rows [][]string
	for _, s := range evalaudit.Signals {
		rows = append(rows, []string{s.ID, s.Name, s.CrossCheck, pf("%.2f", s.TPR), pf("%.3f", s.FPR)})
	}
	return rows
}

func filterRows() [][]string {
	var rows [][]string
	for _, n := range ns {
		for _, pp := range ps {
			r := evalaudit.Simulate(evalaudit.DefaultConfig(n, pp))
			for _, rec := range []evalaudit.ReviewRecord{r.AnyFilter, r.StrictFilter} {
				rows = append(rows, []string{
					pf("%d", n), pf("%.0f%%", pp*100), rec.Name,
					pf("%.1f", rec.Reviewed), pf("%.1f", rec.Found),
					pf("%.1f", rec.CostMin), pf("%.1f", rec.Residual),
					pf("%.2f", rec.Precision), pf("%.2f", rec.Recall), pf("%.2f", rec.FPRate),
				})
			}
		}
	}
	return rows
}

func flagRows() [][]string {
	var rows [][]string
	for _, n := range ns {
		for _, pp := range ps {
			r := evalaudit.Simulate(evalaudit.DefaultConfig(n, pp))
			conditions := "C1–C4 任一命中即置位"
			condImpact := r.AnyFilter.ResidualRate(n)
			if r.Analytic.BiasDropPP > thresholdPP {
				rows = append(rows, []string{
					pf("%d", n), pf("%.0f%%", pp*100), "期望",
					pf("%.2f", r.Analytic.BiasDropPP), pf("%.2f", thresholdPP),
					pf("%.2f", r.Analytic.BiasDropPP-thresholdPP), pf("%.0f%%", pp*100),
					conditions, pf("%.2f", condImpact),
				})
			}
			if r.POver2PP >= 0.10 && r.Hi95PP > thresholdPP {
				rows = append(rows, []string{
					pf("%d", n), pf("%.0f%%", pp*100), "单次观测 95% 上界",
					pf("%.2f", r.Hi95PP), pf("%.2f", thresholdPP),
					pf("%.2f", r.Hi95PP-thresholdPP), pf("%.0f%%", pp*100),
					conditions, pf("%.2f", condImpact),
				})
			}
		}
	}
	return rows
}

func fivePercentRows() [][]string {
	var rows [][]string
	for _, n := range []int{200, 5000} {
		r := evalaudit.Simulate(evalaudit.DefaultConfig(n, 0.05))
		recs := []evalaudit.ReviewRecord{r.Full, r.Sample, r.AnyFilter, r.StrictFilter}
		for _, rec := range recs {
			rows = append(rows, []string{
				pf("%d", n), rec.Name,
				pf("%.1f", rec.Reviewed), pf("%.1f", rec.Found),
				pf("%.1f", rec.CostMin), pf("%.1f", rec.Residual),
				pf("%.2f%%", rec.ResidualRate(n)),
				pf("%.2f", rec.Precision), pf("%.2f", rec.Recall),
			})
		}
	}
	return rows
}

func validate() {
	if err := evalaudit.ValidateConditions(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if evalaudit.ConditionCount() != len(evalaudit.Signals) {
		fmt.Fprintln(os.Stderr, "条件数与信号数不一致")
		os.Exit(1)
	}
}
