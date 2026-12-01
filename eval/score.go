package eval

import (
	"sort"
	"strings"
	"unicode"
)

// tokenize 做与检索器一致风格的分词：连续中文按二元组切（单字保留），
// 连续拉丁/数字串作为一个词并小写。用于答案与封存参考答案的 F1。
func tokenize(s string) []string {
	s = strings.ToLower(s)
	var out []string
	var cjk []rune
	var word []rune
	flushCJK := func() {
		if len(cjk) == 1 {
			out = append(out, string(cjk))
		} else {
			for i := 0; i+1 < len(cjk); i++ {
				out = append(out, string(cjk[i:i+2]))
			}
		}
		cjk = cjk[:0]
	}
	flushWord := func() {
		if len(word) >= 2 {
			out = append(out, string(word))
		}
		word = word[:0]
	}
	for _, r := range s {
		switch {
		case unicode.IsSpace(r) || strings.ContainsRune("，。；、,.;？！：:（）()【】「」\"'“”‘’\n\t", r):
			flushCJK()
			flushWord()
		case r > 127:
			flushWord()
			cjk = append(cjk, r)
		default:
			flushCJK()
			word = append(word, r)
		}
	}
	flushCJK()
	flushWord()
	return out
}

// tokenF1 计算两个文本的词/二元组多重集 F1，取值 [0,1]。
func tokenF1(pred, gold string) float64 {
	p := tokenize(pred)
	g := tokenize(gold)
	if len(p) == 0 || len(g) == 0 {
		return 0
	}
	pc := map[string]int{}
	gc := map[string]int{}
	for _, t := range p {
		pc[t]++
	}
	for _, t := range g {
		gc[t]++
	}
	common := 0
	for t, c := range gc {
		if pc[t] < c {
			common += pc[t]
		} else {
			common += c
		}
	}
	if common == 0 {
		return 0
	}
	prec := float64(common) / float64(len(p))
	rec := float64(common) / float64(len(g))
	return 2 * prec * rec / (prec + rec)
}

// ScoredSample 是一条样本的系统答案及其对封存参考答案的评分。
type ScoredSample struct {
	Sample      Sample
	AnswerText  string
	Resolved    map[string]string
	EvidenceIDs []string
	SlotChecks  map[string]bool
	Exact       bool
	SlotRecall  float64
	F1          float64
}

// ScoreAnswer 以封存参考答案（而非系统或裁判模型）为唯一标尺打分。
func ScoreAnswer(s Sample, answerText string, resolved map[string]string, evidenceIDs []string) ScoredSample {
	sc := ScoredSample{
		Sample:      s,
		AnswerText:  answerText,
		Resolved:    resolved,
		EvidenceIDs: evidenceIDs,
		SlotChecks:  map[string]bool{},
	}
	hitSlots := 0
	for _, sl := range s.Slots {
		got := resolved[sl.Name]
		ok := got != "" && got == sl.Value && strings.Contains(answerText, sl.Value)
		sc.SlotChecks[sl.Name] = ok
		if ok {
			hitSlots++
		}
	}
	if len(s.Slots) > 0 {
		sc.SlotRecall = float64(hitSlots) / float64(len(s.Slots))
	}
	sc.Exact = hitSlots == len(s.Slots) && len(s.Slots) > 0 && !strings.Contains(answerText, "【未获取】")
	sc.F1 = tokenF1(answerText, s.Reference)
	return sc
}

// aggregateByScenario 按场景分桶聚合；reviewBySample 可选注入人工复核面板结果。
func aggregateByScenario(scored []ScoredSample, review map[string]ReviewRecord) []ScenarioMetric {
	buckets := map[string]*ScenarioMetric{}
	for _, sc := range scored {
		m, ok := buckets[sc.Sample.Scenario]
		if !ok {
			m = &ScenarioMetric{Scenario: sc.Sample.Scenario, ScenarioName: sc.Sample.ScenarioName}
			buckets[sc.Sample.Scenario] = m
		}
		m.N++
		if sc.Exact {
			m.ExactAcc++
		}
		m.SlotRecall += sc.SlotRecall
		m.TokenF1 += sc.F1
		if rv, ok := review[sc.Sample.ID]; ok {
			m.ReviewN++
			if rv.ReviewVerdict {
				m.ReviewAcc++
			}
		}
	}
	out := make([]ScenarioMetric, 0, len(buckets))
	for _, m := range buckets {
		if m.N > 0 {
			m.ExactAcc /= float64(m.N)
			m.SlotRecall /= float64(m.N)
			m.TokenF1 /= float64(m.N)
		}
		if m.ReviewN > 0 {
			m.ReviewAcc /= float64(m.ReviewN)
		}
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool {
		return scenarioOrder(out[i].Scenario) < scenarioOrder(out[j].Scenario)
	})
	return out
}

func scenarioOrder(id string) int {
	for i, s := range Scenarios {
		if s.ID == id {
			return i
		}
	}
	return 99
}

// macro 是场景等权宏平均（每个场景桶一票，避免大桶主导）。
func macro(ms []ScenarioMetric, field func(ScenarioMetric) float64) float64 {
	if len(ms) == 0 {
		return 0
	}
	sum := 0.0
	for _, m := range ms {
		sum += field(m)
	}
	return sum / float64(len(ms))
}
