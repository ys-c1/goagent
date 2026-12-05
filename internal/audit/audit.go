// Package audit 生成“正文与表格分头生成”的对照语料，跑自洽校验与统一核对，
// 统计分叉率、复核抽检与扫描开销。
package audit

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"goagent/internal/numeric"
)

// 语料里的两个示例数值：正文基准 3%，表格漂移值 15%。
const (
	Canonical = "3%"
	Drifted   = "15%"
)

// Case 是一份回答。
type Case struct {
	ID   string
	K    int // 数值出现总数（正文 + 表格）
	Text string
}

// Detail 是一条分叉记录，带上数值个数与占比偏差。
type Detail struct {
	CaseID   string  `json:"case"`
	K        int     `json:"k"`
	Field    string  `json:"field"`
	Count    int     `json:"count"`     // 该字段数值出现个数
	DeltaPct float64 `json:"delta_pct"` // 相对正文的占比偏差
	DeltaPts float64 `json:"delta_pts"` // 百分点差
	Body     string  `json:"body"`
	Table    string  `json:"table"`
}

// GroupResult 是一组（同一数值个数）的统计。
type GroupResult struct {
	K               int
	Answers         int
	Occs            int
	Divergent       int
	ConflictFields  int
	ConflictByField map[string]int
	Replaced        int
	AfterConflicts  int
	Details         []Detail
	ScanPerAnswer   time.Duration
	RepairPerAnswer time.Duration
	Bytes           int
}

// Rate 是分叉答案占比。
func (g GroupResult) Rate() float64 {
	if g.Answers == 0 {
		return 0
	}
	return float64(g.Divergent) / float64(g.Answers)
}

// FieldRate 是分叉字段数占“回答数×字段数”的比例。
func (g GroupResult) FieldRate(fields int) float64 {
	if g.Answers == 0 || fields == 0 {
		return 0
	}
	return float64(g.ConflictFields) / float64(g.Answers*fields)
}

// Result 是一次全量审计。
type Result struct {
	Groups []GroupResult
	Fields []numeric.Field
	Cases  [][]Case
	Bytes  int
}

// GroupKs 是四组数值个数；每组 100 份回答。
var GroupKs = []int{8, 16, 32, 64}

// PerFieldFactor 是每个字段在每段（正文或表格）重复出现的次数系数：
// k 个数值分给 4 个字段、2 个位置，故每个字段在每段出现 m=k/8 次。
const fieldsN = 4

// Generate 生成一组回答：正文一次生成、内部一致（3%）；
// 表格逐格独立生成，每格以概率 p 漂移成 15%。
//
// 分头生成的模型正是“表格单元格独立抽样”：正文基准与表格各自生成，
// 表格每格以 p 独立漂移。只要 p>0，任一份回答至少一格漂移的概率
// 1-(1-p)^{k/2} > 0；k 增大（格数增加）时该概率单调上升。
func Generate(seed int64, k, n int, p float64) []Case {
	if k%(fieldsN*2) != 0 || k < fieldsN*2 {
		panic("k 必须是 8 的倍数")
	}
	m := k / (fieldsN * 2) // 每个字段在正文、表格各出现 m 次
	// 同一 k 组内使用互不重叠的随机流，避免不同组共享结果。
	rng := rand.New(rand.NewSource(seed + int64(k)*101))
	out := make([]Case, 0, n)
	for i := 0; i < n; i++ {
		var b strings.Builder
		for rep := 0; rep < m; rep++ {
			for _, f := range numeric.DefaultFields() {
				fmt.Fprintf(&b, "%s %s。", phrase(f.Name), Canonical)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n| 项目 | 增长 | 份额 | 留存 | 超时 |\n")
		b.WriteString("| --- | --- | --- | --- | --- |\n")
		for r := 1; r <= m; r++ {
			fmt.Fprintf(&b, "| 第%d次 |", r)
			for c := 0; c < fieldsN; c++ {
				v := Canonical
				if rng.Float64() < p {
					v = Drifted
				}
				fmt.Fprintf(&b, " %s |", v)
			}
			b.WriteString("\n")
		}
		out = append(out, Case{ID: fmt.Sprintf("k%d-%03d", k, i+1), K: k, Text: b.String()})
	}
	return out
}

func phrase(field string) string {
	switch field {
	case "增长":
		return "增长率为"
	case "份额":
		return "份额为"
	case "留存":
		return "留存率为"
	case "超时":
		return "超时率为"
	default:
		return field + "为"
	}
}

// PredictRate 是分头生成模型下的理论分叉率：表格共有 k/2 个独立单元格，
// 每格漂移概率 p，零分叉需全部不漂移，故 1-(1-p)^(k/2)。
//
// 证明：设某份回答有 n=k/2 个独立表格格，每格独立且以概率 p 取漂移值。
// 正文固定为基准 3%，表格只要有一格不等于基准即分叉。表格全不漂移的概率
// 为 (1-p)^n，故分叉概率为 1-(1-p)^n。n=k/2 随 k 线性增大，
// 而 1-(1-p)^n 对 n 严格递增（0<p<1），所以分叉率与数值出现次数正相关：
// 每多一格，分叉概率乘上不漂移因子 (1-p) 之外还新增一格风险，单调不减且严格增。
func PredictRate(k int, p float64) float64 {
	return 1 - math.Pow(1-p, float64(k/2))
}

// Run 跑四组语料的校验、统一核对与计时。p 是表格单格漂移概率。
func Run(seed int64, answers int, p float64) Result {
	var res Result
	for _, k := range GroupKs {
		cs := Generate(seed, k, answers, p)
		res.Cases = append(res.Cases, cs)
		gr := GroupResult{K: k, Answers: len(cs), ConflictByField: map[string]int{}}
		for _, c := range cs {
			gr.Occs += c.K
			gr.Bytes += len(c.Text)
			before := numeric.Analyze(c.Text, numeric.DefaultFields())
			if len(before.Conflicts) > 0 {
				gr.Divergent++
				gr.ConflictFields += len(before.Conflicts)
				for _, cf := range before.Conflicts {
					gr.ConflictByField[cf.Field]++
					gr.Details = append(gr.Details, Detail{
						CaseID: c.ID, K: c.K, Field: cf.Field, Count: cf.Count,
						DeltaPct: cf.DeltaPct, DeltaPts: cf.DeltaPts,
						Body: joinOcc(cf.Body), Table: joinOcc(cf.Table),
					})
				}
			}
			rep := numeric.Reconcile(c.Text, numeric.DefaultFields())
			gr.Replaced += rep.Replaced
			gr.AfterConflicts += len(rep.After.Conflicts)
		}
		sort.SliceStable(gr.Details, func(i, j int) bool {
			if gr.Details[i].CaseID != gr.Details[j].CaseID {
				return gr.Details[i].CaseID < gr.Details[j].CaseID
			}
			return gr.Details[i].Field < gr.Details[j].Field
		})
		gr.ScanPerAnswer, gr.RepairPerAnswer = bench(cs)
		res.Bytes += gr.Bytes
		res.Groups = append(res.Groups, gr)
	}
	// 字段集合：在语料里正文与表格都出现的字段。
	var all []numeric.Answer
	for _, cs := range res.Cases {
		for _, c := range cs {
			all = append(all, numeric.Split(c.Text))
		}
	}
	res.Fields = numeric.ReusedFields(all, numeric.DefaultFields())
	return res
}

func joinOcc(os []numeric.Occ) string {
	parts := make([]string, 0, len(os))
	for _, o := range os {
		parts = append(parts, o.Text)
	}
	return strings.Join(parts, ",")
}

// bench 测单份回答的校验扫描与“核对+改写+复检”耗时。
func bench(cs []Case) (scan, repair time.Duration) {
	if len(cs) == 0 {
		return 0, 0
	}
	const target = 120 * time.Millisecond
	scan = measure(target, func() {
		for _, c := range cs {
			numeric.Analyze(c.Text, numeric.DefaultFields())
		}
	}) / time.Duration(len(cs))
	repair = measure(target, func() {
		for _, c := range cs {
			numeric.Reconcile(c.Text, numeric.DefaultFields())
		}
	}) / time.Duration(len(cs))
	return scan, repair
}

func measure(target time.Duration, fn func()) time.Duration {
	start := time.Now()
	reps := 0
	for time.Since(start) < target || reps < 3 {
		fn()
		reps++
	}
	return time.Since(start) / time.Duration(reps)
}

// ReviewRow 是人工抽检的一行。
type ReviewRow struct {
	CaseID    string  `json:"case"`
	K         int     `json:"k"`
	BodyVals  string  `json:"body_vals"`
	TableVals string  `json:"table_vals"`
	Diverged  bool    `json:"diverged"`
	Field     string  `json:"field"`
	Count     int     `json:"count"`     // 首个分叉字段的数值个数
	DeltaPct  float64 `json:"delta_pct"` // 首个分叉字段的占比偏差
	DeltaPts  float64 `json:"delta_pts"` // 百分点差
	Detail    string  `json:"detail"`
	Text      string  `json:"text"` // 原始回答全文，供人工逐条复核
}

// Sample 从每组抽 n 份回答供人工复核，按 CaseID 排序。
//
// 抽样是分层的：先取至多 n/2 份“已判分叉”的回答（不足则全取），
// 再用随机选取的其余回答补足 n 份。这样每组抽检里都必然出现分叉样本，
// 人工复核能逐条核对“数值个数、字段、占比偏差”三列。
func Sample(groups [][]Case, seed int64, n int) []ReviewRow {
	rng := rand.New(rand.NewSource(seed + 991))
	var rows []ReviewRow
	for _, cs := range groups {
		// 先按确定性种子打乱全集，再从前半取分叉、从其余补一致/其他。
		cp := append([]Case(nil), cs...)
		rng.Shuffle(len(cp), func(i, j int) { cp[i], cp[j] = cp[j], cp[i] })
		var diverge, rest []Case
		for _, c := range cp {
			if len(numeric.Analyze(c.Text, numeric.DefaultFields()).Conflicts) > 0 {
				diverge = append(diverge, c)
			} else {
				rest = append(rest, c)
			}
		}
		wantDiverge := n / 2
		if wantDiverge > len(diverge) {
			wantDiverge = len(diverge)
		}
		picked := append([]Case(nil), diverge[:wantDiverge]...)
		need := n - len(picked)
		if need > len(rest) {
			need = len(rest)
		}
		picked = append(picked, rest[:need]...)
		cp = picked
		sort.Slice(cp, func(i, j int) bool { return cp[i].ID < cp[j].ID })
		for _, c := range cp {
			rep := numeric.Analyze(c.Text, numeric.DefaultFields())
			row := ReviewRow{CaseID: c.ID, K: c.K, Text: c.Text}
			for _, o := range numeric.Extract(numeric.Split(c.Text), numeric.DefaultFields()) {
				if o.Sec == numeric.Body {
					row.BodyVals += o.Text + " "
				} else {
					row.TableVals += o.Text + " "
				}
			}
			row.BodyVals = strings.TrimSpace(row.BodyVals)
			row.TableVals = strings.TrimSpace(row.TableVals)
			if len(rep.Conflicts) > 0 {
				row.Diverged = true
				row.Field = rep.Conflicts[0].Field
				row.Count = rep.Conflicts[0].Count
				row.DeltaPct = rep.Conflicts[0].DeltaPct
				row.DeltaPts = rep.Conflicts[0].DeltaPts
				row.Detail = rep.Conflicts[0].String()
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// SweepRow 是多种子稳健性的一行：同一 k 下重复 seeds 份 100 条语料的分叉统计。
type SweepRow struct {
	K         int
	Seeds     int
	Answers   int
	Divergent int
	Occs      int
	MeanRate  float64
	StdRate   float64
	MinRate   float64
	MaxRate   float64
	Predicted float64
}

// Sweep 用若干互相独立的种子重复生成同一 k 组，统计分叉率的均值与极差，
// 用来证明“分叉率随数值个数上升”不是单次抽样的偶然。
func Sweep(seedBase int64, seeds, answers int, p float64) []SweepRow {
	out := make([]SweepRow, 0, len(GroupKs))
	for _, k := range GroupKs {
		rates := make([]float64, 0, seeds)
		row := SweepRow{K: k, Seeds: seeds, Answers: answers, Predicted: PredictRate(k, p)}
		for s := 0; s < seeds; s++ {
			cs := Generate(seedBase+int64(s)*7919, k, answers, p)
			d := 0
			for _, c := range cs {
				if len(numeric.Analyze(c.Text, numeric.DefaultFields()).Conflicts) > 0 {
					d++
				}
			}
			rate := float64(d) / float64(answers)
			rates = append(rates, rate)
			row.Divergent += d
			row.Occs += k * answers
		}
		row.MeanRate = mean(rates)
		row.StdRate = std(rates, row.MeanRate)
		row.MinRate, row.MaxRate = rates[0], rates[0]
		for _, r := range rates {
			if r < row.MinRate {
				row.MinRate = r
			}
			if r > row.MaxRate {
				row.MaxRate = r
			}
		}
		out = append(out, row)
	}
	return out
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	return sum(xs) / float64(len(xs))
}

func sum(xs []float64) float64 {
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s
}

func std(xs []float64, m float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	v := 0.0
	for _, x := range xs {
		v += (x - m) * (x - m)
	}
	return math.Sqrt(v / float64(len(xs)-1))
}

// Pearson 计算两组数的相关系数；组均值随 k 增长时为正相关。
func Pearson(xs, ys []float64) float64 {
	if len(xs) != len(ys) || len(xs) < 2 {
		return 0
	}
	mx, my := mean(xs), mean(ys)
	num, dx, dy := 0.0, 0.0, 0.0
	for i := range xs {
		ax, ay := xs[i]-mx, ys[i]-my
		num += ax * ay
		dx += ax * ax
		dy += ay * ay
	}
	if dx == 0 || dy == 0 {
		return 0
	}
	return num / math.Sqrt(dx*dy)
}

// Presence 说明某字段在探针回答的两段里是否各自出现数值。
type Presence struct {
	Name       string
	Body       bool
	Table      bool
	InFieldSet bool
}

// FieldProbe 用一份显式探针回答确定字段集合：
// 增长/份额/留存/超时在正文与表格都出现；毛利率只在正文；客单价只在表格。
// 返回出现矩阵与最终入集字段名。
func FieldProbe() ([]Presence, []string) {
	const text = "增长 3%。份额 3%。留存 3%。超时 3%。毛利率 40%。\n\n" +
		"| 项目 | 增长 | 份额 | 留存 | 超时 | 客单价 |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 值 | 3% | 3% | 3% | 3% | 88 |\n"
	cands := append(numeric.DefaultFields(),
		numeric.Field{Name: "毛利率", Aliases: []string{"毛利率"}},
		numeric.Field{Name: "客单价", Aliases: []string{"客单价"}},
	)
	reused := numeric.ReusedFields([]numeric.Answer{numeric.Split(text)}, cands)
	inSet := map[string]bool{}
	for _, f := range reused {
		inSet[f.Name] = true
	}
	var rows []Presence
	for _, f := range cands {
		f := f
		rows = append(rows, Presence{
			Name: f.Name, Body: numeric.Hits(text, f, numeric.Body),
			Table: numeric.Hits(text, f, numeric.Table), InFieldSet: inSet[f.Name],
		})
	}
	return rows, fieldNamesOf(reused)
}

func fieldNamesOf(fs []numeric.Field) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, f.Name)
	}
	return out
}

// OpeningExample 是题面示例：正文“增长两成”，表格“百分之十八”。
func OpeningExample() numeric.Repair {
	return numeric.Reconcile("增长两成。\n\n| 指标 | 增长 |\n| --- | --- |\n| 值 | 18% |\n", numeric.DefaultFields())
}
