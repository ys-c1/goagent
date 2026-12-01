package eval

import (
	"math"
	"sort"

	"goagent/internal/retrieve"
)

// 两条对照臂：baseline 只用查询原词；expanded 追加给定来源的同义词。
const (
	ArmBaseline = "baseline"
	ArmExpanded = "expanded"
)

// K 是评测截断深度，与 api.DefaultOptions().TopK 一致。
const K = 3

// CaseResult 是一问的检索结果，便于逐条复核。
type CaseResult struct {
	Topic     string   `json:"topic"`
	Level     int      `json:"level"`
	LevelName string   `json:"level_name"`
	Query     string   `json:"query"`
	Method    string   `json:"method"`
	Arm       string   `json:"arm"`
	Terms     []string `json:"-"`
	Hits      []string `json:"hits"`
	Relevant  []string `json:"relevant"`
	Returned  int      `json:"returned"`
	Matched   int      `json:"matched"`
	Unrelated int      `json:"unrelated"`
	Recall    float64  `json:"recall"`
	Precision float64  `json:"precision"`
}

// LevelStats 是按改写程度聚合的指标。
type LevelStats struct {
	Level     int     `json:"level"`
	LevelName string  `json:"level_name"`
	Cases     int     `json:"cases"`
	Recall    float64 `json:"recall"`
	Precision float64 `json:"precision"`  // 命中相关块 / 返回块数，返回为空记 0
	Unrelated float64 `json:"unrelated"`  // 每条查询带回的无关块数
	WithNoise int     `json:"with_noise"` // 至少带回一个无关块的查询数
}

// ArmReport 是一条对照臂的全部结果。
type ArmReport struct {
	Arm    string       `json:"arm"`
	Levels []LevelStats `json:"levels"`
	Recall float64      `json:"recall"`
	Noise  float64      `json:"unrelated"`
	Cases  []CaseResult `json:"cases"`
}

// Drop 是一条掉超过阈值的问法。
type Drop struct {
	Topic      string  `json:"topic"`
	Level      string  `json:"level"`
	LevelNum   int     `json:"level_num"`
	Query      string  `json:"query"`
	Method     string  `json:"method"`
	Recall     float64 `json:"recall"`
	Original   float64 `json:"topic_original_recall"`
	LossPP     float64 `json:"loss_pp"`      // 相对同意图原问的召回损失（百分点）
	LevelDevPP float64 `json:"level_dev_pp"` // 相对同档平均的占比偏差（百分点）
}

// Result 是整个评测的输出。
type Result struct {
	K           int         `json:"k"`
	Arms        []ArmReport `json:"arms"`
	Sources     []string    `json:"sources"`
	Correlation float64     `json:"level_recall_correlation"` // 逐问：档位 vs 召回（Pearson）
	Spearman    float64     `json:"level_recall_spearman"`    // 同上的秩相关，适配有序档位
	Drops       []Drop      `json:"drops"`
}

// DropThresholdPP 是"掉超两成"的阈值：相对同意图原问损失大于 20 个百分点。
const DropThresholdPP = 20

func relevantSet(ids []string) map[string]bool {
	m := map[string]bool{}
	for _, id := range ids {
		m[id] = true
	}
	return m
}

func scoreCase(topic Topic, v Variant, arm string, hitIDs []string) CaseResult {
	rel := relevantSet(topic.Relevant)
	matched, unrelated := 0, 0
	for _, id := range hitIDs {
		if rel[id] {
			matched++
		} else {
			unrelated++
		}
	}
	recall, precision := 0.0, 0.0
	if len(topic.Relevant) > 0 {
		recall = float64(matched) / float64(len(topic.Relevant))
	}
	if len(hitIDs) > 0 {
		precision = float64(matched) / float64(len(hitIDs))
	}
	return CaseResult{
		Topic: topic.ID, Level: int(v.Level), LevelName: v.Level.String(),
		Query: v.Query, Method: v.Method, Arm: arm,
		Hits: hitIDs, Relevant: topic.Relevant,
		Returned: len(hitIDs), Matched: matched, Unrelated: unrelated,
		Recall: recall, Precision: precision,
	}
}

func runArm(ix *retrieve.Index, arm string, srcs []SourceName) ArmReport {
	rep := ArmReport{Arm: arm}
	byLevel := map[int]*LevelStats{}
	for li := LevelOriginal; li <= LevelHeavy; li++ {
		byLevel[int(li)] = &LevelStats{Level: int(li), LevelName: li.String()}
	}
	for _, topic := range Topics {
		for _, v := range topic.Variants {
			var queryTerms []string
			if arm == ArmBaseline {
				queryTerms = retrieve.Terms(v.Query)
			} else {
				queryTerms = Expand(v.Query, srcs...)
			}
			hits := ix.ExpandedSearch(queryTerms, K)
			ids := make([]string, len(hits))
			for i, h := range hits {
				ids[i] = h.Chunk.ID
			}
			c := scoreCase(topic, v, arm, ids)
			c.Terms = queryTerms
			rep.Cases = append(rep.Cases, c)
			ls := byLevel[int(v.Level)]
			ls.Cases++
			ls.Recall += c.Recall
			ls.Precision += c.Precision
			ls.Unrelated += float64(c.Unrelated)
			if c.Unrelated > 0 {
				ls.WithNoise++
			}
		}
	}
	for li := LevelOriginal; li <= LevelHeavy; li++ {
		ls := byLevel[int(li)]
		if ls.Cases > 0 {
			n := float64(ls.Cases)
			ls.Recall /= n
			ls.Precision /= n
			ls.Unrelated /= n
		}
		rep.Levels = append(rep.Levels, *ls)
		rep.Recall += ls.Recall
		rep.Noise += ls.Unrelated
	}
	rep.Recall /= float64(len(rep.Levels))
	rep.Noise /= float64(len(rep.Levels))
	return rep
}

// Run 跑完整评测。
func Run() Result {
	ix := retrieve.NewIndex(Corpus)
	base := runArm(ix, ArmBaseline, nil)
	exp := runArm(ix, ArmExpanded, SourceOrder)
	srcs := make([]string, len(SourceOrder))
	for i, s := range SourceOrder {
		srcs[i] = string(s)
	}
	return Result{
		K:           K,
		Arms:        []ArmReport{base, exp},
		Sources:     srcs,
		Correlation: levelRecallCorrelation(base),
		Spearman:    levelRecallSpearman(base),
		Drops:       findDrops(base),
	}
}

// levelRecallSpearman 用档位与召回率的秩算 Spearman：召回率并列取平均秩。
// 档位是有序离散值，秩相关比 Pearson 更贴合"单调下降"这个断言。
func levelRecallSpearman(rep ArmReport) float64 {
	if len(rep.Cases) < 2 {
		return 0
	}
	levels := make([]float64, len(rep.Cases))
	recalls := make([]float64, len(rep.Cases))
	for i, c := range rep.Cases {
		levels[i] = float64(c.Level)
		recalls[i] = c.Recall
	}
	return pearson(averageRanks(levels), averageRanks(recalls))
}

// averageRanks 返回升序秩，并列取平均秩。
func averageRanks(xs []float64) []float64 {
	idx := make([]int, len(xs))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return xs[idx[a]] < xs[idx[b]] })
	out := make([]float64, len(xs))
	for i := 0; i < len(idx); {
		j := i
		for j+1 < len(idx) && xs[idx[j+1]] == xs[idx[i]] {
			j++
		}
		rank := float64(i+j)/2 + 1
		for k := i; k <= j; k++ {
			out[idx[k]] = rank
		}
		i = j + 1
	}
	return out
}

func pearson(xs, ys []float64) float64 {
	n := float64(len(xs))
	if n < 2 {
		return 0
	}
	var mx, my float64
	for i := range xs {
		mx += xs[i]
		my += ys[i]
	}
	mx /= n
	my /= n
	var num, dx, dy float64
	for i := range xs {
		dxc := xs[i] - mx
		dyc := ys[i] - my
		num += dxc * dyc
		dx += dxc * dxc
		dy += dyc * dyc
	}
	if dx == 0 || dy == 0 {
		return 0
	}
	return num / math.Sqrt(dx*dy)
}

// levelRecallCorrelation 用逐问数据算 Pearson：x=改写档位，y=召回率。
// 负值表示档位越深召回越低。L0 按设计直接复用文档术语，非自然分布。
func levelRecallCorrelation(rep ArmReport) float64 {
	if len(rep.Cases) < 2 {
		return 0
	}
	var mx, my float64
	for _, c := range rep.Cases {
		mx += float64(c.Level)
		my += c.Recall
	}
	n := float64(len(rep.Cases))
	mx /= n
	my /= n
	var num, dx, dy float64
	for _, c := range rep.Cases {
		dxc := float64(c.Level) - mx
		dyc := c.Recall - my
		num += dxc * dyc
		dx += dxc * dxc
		dy += dyc * dyc
	}
	if dx == 0 || dy == 0 {
		return 0
	}
	return num / math.Sqrt(dx*dy)
}

// findDrops 找出相对同意图原问召回损失超过阈值的问法。
func findDrops(base ArmReport) []Drop {
	orig := map[string]float64{}
	for _, c := range base.Cases {
		if c.Level == int(LevelOriginal) {
			orig[c.Topic] = c.Recall
		}
	}
	levelAvg := map[int]float64{}
	for _, l := range base.Levels {
		levelAvg[l.Level] = l.Recall
	}
	var out []Drop
	for _, c := range base.Cases {
		if c.Level == int(LevelOriginal) {
			continue
		}
		loss := (orig[c.Topic] - c.Recall) * 100
		if loss <= DropThresholdPP {
			continue
		}
		out = append(out, Drop{
			Topic: c.Topic, Level: c.LevelName, LevelNum: c.Level,
			Query: c.Query, Method: c.Method,
			Recall: c.Recall, Original: orig[c.Topic],
			LossPP: loss, LevelDevPP: (c.Recall - levelAvg[c.Level]) * 100,
		})
	}
	return out
}

// SortedSourceNames 返回排序后的来源名，仅用于稳定输出。
func SortedSourceNames() []string {
	names := make([]string, 0, len(ExpansionSources))
	for n := range ExpansionSources {
		names = append(names, string(n))
	}
	sort.Strings(names)
	return names
}

// SourceEffect 是单个来源单独接入时，相对基线新增了什么。
// 只看来源自身，不与别的来源叠加，用来展示可选范围的每一档各自值多少。
type SourceEffect struct {
	Source    string `json:"source"`
	Added     int    `json:"added"`     // 相对基线新增进入前 K 的块次
	Relevant  int    `json:"relevant"`  // 其中属于人工标注的
	Unrelated int    `json:"unrelated"` // 其中不属于标注的
	Queries   int    `json:"queries"`   // 带来新增块的查询数
}

// RunSourceEffects 逐来源单独跑一遍，统计相对基线的前 K 变化。
func RunSourceEffects() []SourceEffect {
	ix := retrieve.NewIndex(Corpus)
	var out []SourceEffect
	for _, src := range SourceOrder {
		eff := SourceEffect{Source: string(src)}
		for _, topic := range Topics {
			rel := relevantSet(topic.Relevant)
			for _, v := range topic.Variants {
				bset := map[string]bool{}
				for _, h := range ix.ExpandedSearch(retrieve.Terms(v.Query), K) {
					bset[h.Chunk.ID] = true
				}
				added := 0
				for _, h := range ix.ExpandedSearch(Expand(v.Query, src), K) {
					if bset[h.Chunk.ID] {
						continue
					}
					added++
					eff.Added++
					if rel[h.Chunk.ID] {
						eff.Relevant++
					} else {
						eff.Unrelated++
					}
				}
				if added > 0 {
					eff.Queries++
				}
			}
		}
		out = append(out, eff)
	}
	return out
}

// ArmByName 取一条对照臂。
func ArmByName(res Result, arm string) ArmReport {
	for _, a := range res.Arms {
		if a.Arm == arm {
			return a
		}
	}
	return ArmReport{}
}

// HitIDs 取某个意图某档的命中。
func HitIDs(rep ArmReport, topic string, lvl Level) []string {
	for _, c := range rep.Cases {
		if c.Topic == topic && c.Level == int(lvl) {
			return c.Hits
		}
	}
	return nil
}
