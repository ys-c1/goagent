// 本文件把四组实验、条件判定与人工复核抽检整理成可复算的行。
package align

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"goagent/internal/retrieve"
)

// Row 是一组句数下的实测结果。
type Row struct {
	N            int
	Sentences    []Sentence
	Whole        Result
	Per          Result // 完整按句对齐（含 R4 弃引）
	Raw          Result // 按句检索但不做 R4：无条件引用头号片段
	WholeMis     []int
	PerMis       []int
	RawMis       []int
	Withheld     int // 因证据不足而弃引的句数
	WholeChecks  []CheckResult
	PerChecks    []CheckResult
	WholeFailed  []string
	PerFailed    []string
	Sample       []int
	WholeReviews []Review
	PerReviews   []Review
	WholeRevMis  int
	PerRevMis    int
	WholeDevPP   float64 // 自动口径错位率 − 抽检复核错位率（百分点）
	PerDevPP     float64
}

// Measured 持有一次实验用的检索器。
type Measured struct{ ix *retrieve.Index }

// New 用示例语料建检索器。
func New() *Measured { return &Measured{ix: Index()} }

// Index 暴露底层检索器，便于测试直接复用。
func (m *Measured) Index() *retrieve.Index { return m.ix }

// RunGroup 跑句数为 n 的一组：整体引用与逐句引用各一次，并做条件判定与抽检复核。
func (m *Measured) RunGroup(n int) Row {
	sents := Suffix(n)
	whole := WholeResult(m.ix, Question, sents)
	per := PerSentenceAlignedResult(m.ix, sents)
	raw := PerSentenceResult(m.ix, sents)
	wholeMis := Misaligned(whole, sents)
	perMis := Misaligned(per, sents)
	rawMis := Misaligned(raw, sents)
	wholeChecks := Check(m.ix, whole, sents)
	perChecks := Check(m.ix, per, sents)
	sample := SpotSample(sents)
	wholeRev, wholeRevMis := SpotReview(whole, sents, sample)
	perRev, perRevMis := SpotReview(per, sents, sample)
	r := Row{
		N: n, Sentences: sents,
		Whole: whole, Per: per, Raw: raw,
		WholeMis: wholeMis, PerMis: perMis, RawMis: rawMis,
		Withheld:    countWithheld(per),
		WholeChecks: wholeChecks, PerChecks: perChecks,
		WholeFailed:  FailedConditionIDs(wholeChecks),
		PerFailed:    FailedConditionIDs(perChecks),
		Sample:       sample,
		WholeReviews: wholeRev, PerReviews: perRev,
		WholeRevMis: wholeRevMis, PerRevMis: perRevMis,
	}
	r.WholeDevPP = (Rate(len(wholeMis), n) - Rate(wholeRevMis, len(sample))) * 100
	r.PerDevPP = (Rate(len(perMis), n) - Rate(perRevMis, len(sample))) * 100
	return r
}

// countWithheld 数出被弃引的句子。
func countWithheld(res Result) int {
	n := 0
	for _, c := range res.Cites {
		if c.Chunk == 0 {
			n++
		}
	}
	return n
}

// CountRow 是句数扫描的一行。
type CountRow struct {
	N        int
	Mis      int
	Rate     float64
	Calls    int // 整体引用的检索调用次数
	PerMis   int
	PerCalls int
}

// Scan 对 n = 2..12 各跑一次，用于证明整体引用的错位率随句数单调上升、
// 逐句检索调用数随句数线性上升。
func (m *Measured) Scan() []CountRow {
	var out []CountRow
	for n := 2; n <= len(SampleSentences); n++ {
		sents := Suffix(n)
		w := WholeResult(m.ix, Question, sents)
		p := PerSentenceAlignedResult(m.ix, sents)
		out = append(out, CountRow{
			N: n, Mis: MisalignedCount(w, sents), Rate: Rate(MisalignedCount(w, sents), n),
			Calls: w.Calls, PerMis: MisalignedCount(p, sents), PerCalls: p.Calls,
		})
	}
	return out
}

// Spearman 计算两个等长样本的斯皮尔曼秩相关系数。
func Spearman(xs, ys []float64) float64 {
	rx, ry := ranks(xs), ranks(ys)
	n := float64(len(xs))
	var num float64
	for i := range rx {
		num += (rx[i] - (n+1)/2) * (ry[i] - (n+1)/2)
	}
	var dx, dy float64
	for i := range rx {
		a := rx[i] - (n+1)/2
		b := ry[i] - (n+1)/2
		dx += a * a
		dy += b * b
	}
	if dx == 0 || dy == 0 {
		return 0
	}
	return num / math.Sqrt(dx*dy)
}

func ranks(xs []float64) []float64 {
	type pair struct {
		v float64
		i int
	}
	ps := make([]pair, len(xs))
	for i, v := range xs {
		ps[i] = pair{v, i}
	}
	sort.Slice(ps, func(a, b int) bool { return ps[a].v < ps[b].v })
	out := make([]float64, len(xs))
	i := 0
	for i < len(ps) {
		j := i
		for j+1 < len(ps) && ps[j+1].v == ps[i].v {
			j++
		}
		rank := float64(i+j)/2 + 1
		for k := i; k <= j; k++ {
			out[ps[k].i] = rank
		}
		i = j + 1
	}
	return out
}

// Pearson 计算皮尔逊相关系数。
func Pearson(xs, ys []float64) float64 {
	n := float64(len(xs))
	var sx, sy float64
	for i := range xs {
		sx += xs[i]
		sy += ys[i]
	}
	mx, my := sx/n, sy/n
	var num, dx, dy float64
	for i := range xs {
		a, b := xs[i]-mx, ys[i]-my
		num += a * b
		dx += a * a
		dy += b * b
	}
	if dx == 0 || dy == 0 {
		return 0
	}
	return num / math.Sqrt(dx*dy)
}

// LinearFit 返回最小二乘斜率与截距。
func LinearFit(xs, ys []float64) (slope, intercept float64) {
	n := float64(len(xs))
	var sx, sy, sxx, sxy float64
	for i := range xs {
		sx += xs[i]
		sy += ys[i]
		sxx += xs[i] * xs[i]
		sxy += xs[i] * ys[i]
	}
	slope = (n*sxy - sx*sy) / (n*sxx - sx*sx)
	intercept = (sy - slope*sx) / n
	return
}

// Groups 是四组示例句数：端点取 3 与 12，中间取 6 与 9。
var Groups = []int{3, 6, 9, 12}

// ScanRows 把扫描结果转成浮点切片，便于求相关与拟合。
func ScanRows(scan []CountRow) (ns, rates, perCalls, wholeCalls []float64) {
	for _, c := range scan {
		ns = append(ns, float64(c.N))
		rates = append(rates, c.Rate)
		perCalls = append(perCalls, float64(c.PerCalls))
		wholeCalls = append(wholeCalls, float64(c.Calls))
	}
	return
}

// Report 把四组结果排成可读文本，用于命令行与日志留档。
func (m *Measured) Report() string {
	var b strings.Builder
	scan := m.Scan()
	ns, rates, perCalls, _ := ScanRows(scan)
	slope, intercept := LinearFit(ns, perCalls)
	fmt.Fprintf(&b, "【一】整体挂引用的错位随句数增长（片段 %d 块，问题级检索只取头号）\n", ChunkCount)
	b.WriteString("句数  整体错位条数  整体错位率  整体调用  逐句错位  逐句调用\n")
	for _, c := range scan {
		fmt.Fprintf(&b, "%4d  %12d  %10.4f  %8d  %8d  %8d\n", c.N, c.Mis, c.Rate, c.Calls, c.PerMis, c.PerCalls)
	}
	fmt.Fprintf(&b, "Spearman(句数, 整体错位率)=%.4f  Pearson=%.4f\n", Spearman(ns, rates), Pearson(ns, rates))
	fmt.Fprintf(&b, "逐句调用 = %.4f×句数 + %.4f\n\n", slope, intercept)

	fmt.Fprintf(&b, "【二】四组句数（%s）的错位与人工抽检\n", GroupNs)
	b.WriteString("组   句数  整体错位  整体错位率  抽检句       抽检错位  占比偏差(pp)  未满足条件       逐句错位  弃引  逐句调用\n")
	for gi, n := range Groups {
		r := m.RunGroup(n)
		fmt.Fprintf(&b, "G%-2d %4d  %8d  %10.4f  %-12s %8d  %+12.2f  %-16s %8d  %4d  %8d\n",
			gi+1, r.N, len(r.WholeMis), Rate(len(r.WholeMis), r.N),
			JoinInts(r.Sample), r.WholeRevMis, r.WholeDevPP,
			strings.Join(r.WholeFailed, ","), len(r.PerMis), r.Withheld, r.Per.Calls)
		for _, rv := range r.WholeReviews {
			fmt.Fprintf(&b, "     复核 句%d「%s」引用块%d「%s」判 %s 缺证据词 %s\n",
				rv.Sentence, rv.Text, rv.Cited, rv.CitedText, rv.Verdict, rv.Missing)
			switch rv.Verdict {
			case "错位":
				if rv.Gold == 0 {
					fmt.Fprintf(&b, "        └ 引用块%d不含该句主题（二元组重合 %.2f / 单字 %.2f），该句本无依据，应弃引\n",
						rv.Cited, rv.BigramOv, rv.UnigramOv)
				} else {
					fmt.Fprintf(&b, "        └ 引用块%d不含该句主题（二元组重合 %.2f / 单字 %.2f），应引金标块%d「%s」\n",
						rv.Cited, rv.BigramOv, rv.UnigramOv, rv.Gold, rv.GoldText)
				}
			case "正确弃引":
				fmt.Fprintf(&b, "        └ 该句无依据，正确弃引（引用片段缺失证据词 %s）\n", rv.Missing)
			}
		}
	}
	b.WriteString("\n")

	fmt.Fprintf(&b, "【三】按句对齐的复核抽检（完整对齐：R2/R3 + R4 弃引）\n")
	b.WriteString("组   句数  抽检句        抽检判定\n")
	for gi, n := range Groups {
		r := m.RunGroup(n)
		fmt.Fprintf(&b, "G%-2d %4d  %-12s ", gi+1, r.N, JoinInts(r.Sample))
		for i, rv := range r.PerReviews {
			if i > 0 {
				b.WriteString("，")
			}
			fmt.Fprintf(&b, "句%d=%s", rv.Sentence, rv.Verdict)
		}
		b.WriteString("\n")
		for _, rv := range r.PerReviews {
			if rv.Cited == 0 {
				fmt.Fprintf(&b, "     弃引 句%d「%s」无依据（缺失 %s）\n", rv.Sentence, rv.Text, rv.Missing)
			}
		}
	}
	b.WriteString("\n")

	fmt.Fprintf(&b, "【四】引用对齐的条件集合（%d 条规则 / %d 条条件）\n", len(Rules), len(Conditions()))
	for i := range Rules {
		fmt.Fprintf(&b, "%s(%s): %s\n", Conditions()[i].ID, Rules[i].ID, Conditions()[i].Check)
	}
	b.WriteString("\n各组的条件判定：\n")
	for gi, n := range Groups {
		r := m.RunGroup(n)
		fmt.Fprintf(&b, "G%d n=%d 整体未满足=%v 逐句未满足=%v 全对齐=%v\n",
			gi+1, r.N, r.WholeFailed, r.PerFailed, len(r.PerFailed) == 0)
	}
	return b.String()
}
