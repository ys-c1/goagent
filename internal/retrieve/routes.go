// 三路召回：BM25（词法）、关键词覆盖率（精确）、idf 加权词项向量余弦（模糊）。
// 每路独立返回前 k 条与各自的原始分；原始分只在本路、本查询内有意义，
// 跨路比较必须先经 fusion.go 的查询内归一化。
package retrieve

import (
	"math"
	"sort"

	"goagent/internal/model"
)

// MultiRetriever 在同一套索引上跑三路召回。
type MultiRetriever struct {
	ix *Index
}

// NewMulti 基于已有块索引建多路召回器。
func NewMulti(chunks []model.Chunk) *MultiRetriever {
	return &MultiRetriever{ix: NewIndex(chunks)}
}

// KeywordSearch 精确路：查询词项在块中的覆盖率。
// 覆盖 = 命中的不同查询词项 idf 之和 / 查询全部词项 idf 之和，
// 用 idf 加权让罕见词匹配比常见词更值钱；全词命中得 1，零命中得 0。
func (m *MultiRetriever) KeywordSearch(query string, k int) []model.Hit {
	q := terms(query)
	if len(q) == 0 {
		return nil
	}
	idfSum := 0.0
	for _, t := range q {
		idfSum += m.ix.idf(t)
	}
	if idfSum <= 0 {
		idfSum = float64(len(unique(q)))
	}
	type scored struct {
		idx int
		s   float64
	}
	all := make([]scored, 0, len(m.ix.chunks))
	for i := range m.ix.chunks {
		hit := 0.0
		for _, t := range unique(q) {
			if m.ix.tf[i][t] > 0 {
				if w := m.ix.idf(t); w > 0 {
					hit += w
				} else {
					hit += 1 // 语料里处处出现的词，idf 退化时仍给单位权重
				}
			}
		}
		s := hit / idfSum
		if s > 0 {
			all = append(all, scored{i, s})
		}
	}
	sort.SliceStable(all, func(a, b int) bool {
		if all[a].s != all[b].s {
			return all[a].s > all[b].s
		}
		return all[a].idx < all[b].idx
	})
	if k <= 0 || k > len(all) {
		k = len(all)
	}
	out := make([]model.Hit, 0, k)
	for _, sc := range all[:k] {
		out = append(out, model.Hit{Chunk: m.ix.chunks[sc.idx], Keyword: sc.s})
	}
	return out
}

// TermVecSearch 模糊路：查询向量与块向量的余弦。
// 向量维度是词项，权重用 idf（查询侧再乘 1，文档侧用词频饱和函数 1+ln(tf)），
// 不要求查询词全部出现即可得分，弥补 BM25 的硬匹配与词频饱和。
func (m *MultiRetriever) TermVecSearch(query string, k int) []model.Hit {
	q := unique(terms(query))
	if len(q) == 0 {
		return nil
	}
	qw := map[string]float64{}
	for _, t := range q {
		qw[t] = m.ix.idf(t) + 1e-9 // 避免全语料词权重为 0 导致查询向量退化
	}
	qNorm := vecNorm(qw)
	type scored struct {
		idx int
		s   float64
	}
	all := make([]scored, 0, len(m.ix.chunks))
	for i := range m.ix.chunks {
		dw := map[string]float64{}
		for t, f := range m.ix.tf[i] {
			dw[t] = (m.ix.idf(t) + 1e-9) * (1 + math.Log(float64(f)))
		}
		var dot float64
		for t, wq := range qw {
			if wd, ok := dw[t]; ok {
				dot += wq * wd
			}
		}
		dNorm := vecNorm(dw)
		if dNorm == 0 || qNorm == 0 || dot == 0 {
			continue
		}
		all = append(all, scored{i, dot / (qNorm * dNorm)})
	}
	sort.SliceStable(all, func(a, b int) bool {
		if all[a].s != all[b].s {
			return all[a].s > all[b].s
		}
		return all[a].idx < all[b].idx
	})
	if k <= 0 || k > len(all) {
		k = len(all)
	}
	out := make([]model.Hit, 0, k)
	for _, sc := range all[:k] {
		out = append(out, model.Hit{Chunk: m.ix.chunks[sc.idx], Cosine: sc.s})
	}
	return out
}

// BM25Search 词法路，委托现有倒排索引。
func (m *MultiRetriever) BM25Search(query string, k int) []model.Hit {
	return m.ix.Search(query, k)
}

// Recall 三路各取 topN，按 RouteOrder 装入 map。
func (m *MultiRetriever) Recall(query string, topN int) map[RouteName][]model.Hit {
	return map[RouteName][]model.Hit{
		RouteBM25:    m.BM25Search(query, topN),
		RouteKeyword: m.KeywordSearch(query, topN),
		RouteTermVec: m.TermVecSearch(query, topN),
	}
}

func unique(ts []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func vecNorm(v map[string]float64) float64 {
	var s float64
	for _, w := range v {
		s += w * w
	}
	return math.Sqrt(s)
}
