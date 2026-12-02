package numeric

import (
	"fmt"
	"regexp"
)

// 本文件是 D 组（非结构化语料 + 数值过滤）的核心：
// 从自由文本里抽数字并关联到字段。它没有结构可依赖，只能靠字段关键词就近匹配，
// 因此干扰句、缺字段、单位歧义、跨字段数字都会造成错抽/漏抽——实验要量化的就是这部分损失。

// ExtractedRecord 是一条段落的抽取结果。
type ExtractedRecord struct {
	ID      string
	Values  map[string]float64
	Missing []string // 段落中没抽到的字段
	Errors  []ExtractError
}

// ExtractError 记录一次抽取问题，用于失败模式归类。
type ExtractError struct {
	Field  string
	Kind   string // misassign 错关联 / distractor 命中干扰 / missing 缺字段 / parse 解析失败
	Detail string
}

// 数字表达式：阿拉伯整数/小数，或中文数词（含“点”小数，含 两）。
var numExpr = `(?:\d+(?:\.\d+)?|[零一二两三四五六七八九十百千万点]+)`

// fieldPatterns 给出每个字段的关键词与单位提示，按字段在句中出现的位置就近关联。
var fieldPatterns = map[string]*regexp.Regexp{
	"price":  regexp.MustCompile(`(?:售价|单价|价格|标价|定价|结算|售价为|单价为)[^0-9零一二两三四五六七八九十百千万点]{0,8}(` + numExpr + `)\s*元`),
	"stock":  regexp.MustCompile(`(?:库存|备货|余货|仓库余货|目前缺货)[^0-9零一二两三四五六七八九十百千万点]{0,8}(` + numExpr + `)\s*件`),
	"weight": regexp.MustCompile(`(?:重量|净重|整机约|约|单瓶约|单袋重量|杯身重量|整条重量|垫体本身重量)[^0-9零一二两三四五六七八九十百千万点]{0,8}(` + numExpr + `)\s*克`),
	"rating": regexp.MustCompile(`(?:评分|综合评分|本机评分)[^0-9零一二两三四五六七八九十百千万点]{0,8}(` + numExpr + `)\s*分`),
	"sales":  regexp.MustCompile(`(?:月销量|月销|销量|实际月销量)[^0-9零一二两三四五六七八九十百千万点]{0,8}(` + numExpr + `)\s*件`),
}

// 否定/上限模式：命中时说明该数字不是商品真实值，应丢弃。
var boundPatterns = map[string]*regexp.Regexp{
	"price": regexp.MustCompile(`(?:不超过|不低于|没有低于|满|出头)[^。；]*?(` + numExpr + `)`),
}

// Extract 从一条商品段落抽取五个字段。
func Extract(p Product) ExtractedRecord {
	rec := ExtractedRecord{ID: p.ID, Values: map[string]float64{}}
	for _, f := range Fields() {
		key := f.Key
		re := fieldPatterns[key]
		locs := re.FindAllStringSubmatchIndex(p.Para, -1)
		if len(locs) == 0 {
			rec.Missing = append(rec.Missing, key)
			rec.Errors = append(rec.Errors, ExtractError{Field: key, Kind: "missing", Detail: "段落未匹配到字段-数字模式"})
			continue
		}
		// 取第一个匹配；检查是否落在否定/上限/干扰表述里。
		m := locs[0]
		numText := p.Para[m[2]:m[3]]
		matchText := p.Para[m[0]:m[1]]
		if bre, ok := boundPatterns[key]; ok && bre.MatchString(matchText) {
			rec.Errors = append(rec.Errors, ExtractError{Field: key, Kind: "distractor", Detail: "命中上限/否定表述: " + matchText})
			// 退化策略：尝试下一个匹配，没有则记缺字段。
			if len(locs) > 1 {
				m = locs[1]
				numText = p.Para[m[2]:m[3]]
			} else {
				rec.Missing = append(rec.Missing, key)
				continue
			}
		}
		v, err := ParseNumber(numText)
		if err != nil {
			rec.Errors = append(rec.Errors, ExtractError{Field: key, Kind: "parse", Detail: err.Error()})
			rec.Missing = append(rec.Missing, key)
			continue
		}
		// 与结构化真值比对：不一致即错关联（干扰数字被当成字段值）。
		// 重量在段落里按整数克渲染，比对时按同一粒度取整，避免浮点假阳性。
		truth := p.Num(key)
		if key == "weight" {
			truth = float64(int(truth))
			v = float64(int(v))
		}
		if v != truth {
			rec.Errors = append(rec.Errors, ExtractError{
				Field: key, Kind: "misassign",
				Detail: fmt.Sprintf("抽得 %v，真值 %v（片段: %s）", v, p.Num(key), matchText),
			})
		}
		rec.Values[key] = v
	}
	return rec
}

// EvalExtracted 在抽取记录上判定谓词；缺字段的子句按“不满足”处理（保守拒绝）。
func EvalExtracted(rec ExtractedRecord, pred Predicate) (bool, []string) {
	var failedClauses []string
	val := func(c Clause) (bool, bool) {
		v, ok := rec.Values[c.Field]
		if !ok {
			return false, false
		}
		return c.eval(v), true
	}
	if len(pred.Clauses) == 4 && pred.IsOr {
		s1, ok1 := val(pred.Clauses[0])
		s2, ok2 := val(pred.Clauses[1])
		s3, ok3 := val(pred.Clauses[2])
		s4, ok4 := val(pred.Clauses[3])
		if !ok1 || !ok2 {
			failedClauses = append(failedClauses, "left-missing")
		}
		if !ok3 || !ok4 {
			failedClauses = append(failedClauses, "right-missing")
		}
		return (s1 && s2) || (s3 && s4), failedClauses
	}
	results := make([]bool, len(pred.Clauses))
	for i, c := range pred.Clauses {
		r, ok := val(c)
		if !ok {
			failedClauses = append(failedClauses, c.Field+"-missing")
		}
		results[i] = r
	}
	if pred.IsOr {
		any := false
		for _, r := range results {
			any = any || r
		}
		return any, failedClauses
	}
	all := true
	for _, r := range results {
		all = all && r
	}
	return all, failedClauses
}

// describeErrors 把抽取错误聚合成可读摘要。
func describeErrors(recs []ExtractedRecord) map[string]int {
	out := map[string]int{}
	for _, r := range recs {
		for _, e := range r.Errors {
			out[e.Field+":"+e.Kind]++
		}
	}
	return out
}
