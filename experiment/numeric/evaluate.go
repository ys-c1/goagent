package numeric

import (
	"fmt"
	"sort"
	"strings"
)

// 本文件把四组命中与人工金标比对：错召条数、漏召条数、精确率/召回率、
// 命中占比偏差，并对错召逐条归因（命中了哪个子句的文字、为什么不满足数值谓词）。

// GoldSet 是一个条件的人工金标（由结构化真值经谓词机械生成，再人工抽检，见 annotation）。
type GoldSet struct {
	ConditionID string
	IDs         map[string]bool
}

// BuildGold 用结构化真值构建金标。
func BuildGold(products []Product, cond Condition) GoldSet {
	g := GoldSet{ConditionID: cond.ID, IDs: map[string]bool{}}
	for _, p := range products {
		if cond.Pred.Eval(p) {
			g.IDs[p.ID] = true
		}
	}
	return g
}

// Metrics 是一组条件的评测结果。
type Metrics struct {
	Group       GroupID
	ConditionID string
	Retrieved   int
	Gold        int
	TP          int
	FP          int
	FN          int
	Precision   float64
	Recall      float64
	// ShareRetrieved / ShareGold：命中文档占语料比例 vs 金标占语料比例，百分点偏差。
	ShareRetrieved float64
	ShareGold      float64
	ShareBiasPP    float64 // 百分点（percentage points）
	FPItems        []FPItem
	FNItems        []string
}

// FPItem 是一条错召及其归因。
type FPItem struct {
	ID     string
	Reason string
	// 命中的文字证据：BM25 组给出 query 中出现在段落/字段文本里的 token。
	LexicalHits []string
	// 该商品在条件各子句上的真实取值，解释为什么不满足。
	ClauseValues []string
	// D 组专用：抽取器实际抽到的值（错误来源），键为字段名。
	Extracted map[string]float64
}

func toSet(ids []string) map[string]bool {
	m := map[string]bool{}
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// Evaluate 评测一组命中。prodByID 用于归因取真值，lexicalCorpus 取 A=Para / B=structuredText。
// records 仅 D 组使用，给出抽取值作为错召证据。
func Evaluate(g GroupID, cond Condition, retrieved []string, gold GoldSet,
	products []Product, lexicalCorpus map[string]string,
	records map[string]ExtractedRecord) Metrics {

	prodByID := map[string]Product{}
	for _, p := range products {
		prodByID[p.ID] = p
	}
	retSet := toSet(retrieved)
	m := Metrics{Group: g, ConditionID: cond.ID, Retrieved: len(retSet), Gold: len(gold.IDs)}
	n := len(products)

	for id := range retSet {
		if gold.IDs[id] {
			m.TP++
		} else {
			m.FP++
			item := explainFP(g, id, cond, prodByID[id], lexicalCorpus[id], records[id])
			if g == GroupD {
				item.Extracted = records[id].Values
			}
			m.FPItems = append(m.FPItems, item)
		}
	}
	for id := range gold.IDs {
		if !retSet[id] {
			m.FN++
			m.FNItems = append(m.FNItems, id)
		}
	}
	sort.Slice(m.FPItems, func(i, j int) bool { return m.FPItems[i].ID < m.FPItems[j].ID })
	sort.Strings(m.FNItems)

	if m.Retrieved > 0 {
		m.Precision = float64(m.TP) / float64(m.Retrieved)
	}
	if m.Gold > 0 {
		m.Recall = float64(m.TP) / float64(m.Gold)
	}
	m.ShareRetrieved = float64(m.Retrieved) / float64(n)
	m.ShareGold = float64(m.Gold) / float64(n)
	m.ShareBiasPP = (m.ShareRetrieved - m.ShareGold) * 100
	return m
}

// explainFP 解释一条错召为什么发生。
func explainFP(g GroupID, id string, cond Condition, p Product, corpusText string,
	rec ExtractedRecord) FPItem {
	item := FPItem{ID: id}
	for _, c := range cond.Pred.Clauses {
		label := fieldLabel(c.Field)
		item.ClauseValues = append(item.ClauseValues,
			fmt.Sprintf("%s %s %v（实际 %v）", label, c.Op, c.Value, p.Num(c.Field)))
	}
	switch g {
	case GroupA, GroupB:
		item.Reason = "文字命中但数值谓词不成立：BM25 只匹配 token，不执行比较"
		item.LexicalHits = overlappingTokens(cond.NL, corpusText)
	case GroupD:
		// 归因到实际抽错的字段：抽取值与真值不一致的子句字段。
		var wrong []string
		for _, c := range cond.Pred.Clauses {
			got, ok := rec.Values[c.Field]
			if !ok {
				wrong = append(wrong, fieldLabel(c.Field)+"缺失")
				continue
			}
			truth := p.Num(c.Field)
			if c.Field == "weight" {
				got, truth = float64(int(got)), float64(int(truth))
			}
			if got != truth {
				wrong = append(wrong,
					fmt.Sprintf("%s抽得%g/真值%g", fieldLabel(c.Field), got, truth))
			}
		}
		item.Reason = "非结构化抽取偏差：" + strings.Join(wrong, "；")
	}
	return item
}

func fieldLabel(key string) string {
	for _, f := range Fields() {
		if f.Key == key {
			return f.Label
		}
	}
	return key
}

// overlappingTokens 返回 query 与文档中共同出现的切词 token（文字证据）。
func overlappingTokens(query, doc string) []string {
	qSet := map[string]bool{}
	for _, t := range tokenize(query) {
		qSet[t] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, t := range tokenize(doc) {
		if qSet[t] && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

// tokenize 与生产 retrieve.terms 保持一致的最小复刻（生产函数未导出）。
func tokenize(s string) []string {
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
	sep := func(r rune) bool {
		switch r {
		case ' ', '\n', '\t', '，', '。', '；', ',', '.', '？', '！', '：':
			return true
		}
		return false
	}
	for _, r := range s {
		switch {
		case sep(r):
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

// BreakdownFP 汇总一个条件下的错召字段分布与偏差方向。
type FPConditionBreakdown struct {
	ConditionID string
	ByField     map[string]int
	ByReason    map[string]int
}

// BreakdownFP 汇总一个条件下的错召字段分布。
func BreakdownFP(condID string, items []FPItem) FPConditionBreakdown {
	b := FPConditionBreakdown{ConditionID: condID, ByField: map[string]int{}, ByReason: map[string]int{}}
	for _, it := range items {
		// 取第一个不成立子句的字段作为主归因。
		if len(it.ClauseValues) > 0 {
			b.ByField[firstField(it.ClauseValues[0])]++
		}
		b.ByReason[shortReason(it.Reason)]++
	}
	return b
}

// firstField 从“价格 > 500（实际 329）”里取出字段名。
func firstField(clause string) string {
	for _, f := range Fields() {
		if strings.HasPrefix(clause, f.Label) {
			return f.Label
		}
	}
	return clause
}

// shortReason 把长原因压成表格友好的短标签。
func shortReason(r string) string {
	switch {
	case strings.Contains(r, "BM25"):
		return "文字匹配不执行比较"
	case strings.Contains(r, "抽取"):
		return "非结构化抽取偏差"
	default:
		return r
	}
}

