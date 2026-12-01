// Package retrieve 建倒排索引、算 BM25-lite 分数并按融合权重重排。
package retrieve

import (
	"math"
	"sort"
	"strings"

	"goagent/internal/model"
)

// Index 是块级倒排索引。
type Index struct {
	chunks []model.Chunk
	df     map[string]int
	tf     []map[string]int
	length []int
	avgLen float64
}

// Terms 暴露分词结果，供评测与调试复用，保证查询与索引口径一致。
func Terms(s string) []string { return terms(s) }

func terms(s string) []string {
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
		case r == ' ' || r == '\n' || r == '\t' || r == '，' || r == '。' || r == '；' || r == ',' || r == '.' || r == '？' || r == '！' || r == '：':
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

// NewIndex 建索引。
func NewIndex(chunks []model.Chunk) *Index {
	ix := &Index{chunks: chunks, df: map[string]int{}}
	total := 0
	for _, c := range chunks {
		tf := map[string]int{}
		for _, t := range terms(c.Text) {
			tf[t]++
		}
		ix.tf = append(ix.tf, tf)
		n := 0
		for _, v := range tf {
			n += v
		}
		ix.length = append(ix.length, n)
		total += n
		for t := range tf {
			ix.df[t]++
		}
	}
	if len(chunks) > 0 {
		ix.avgLen = float64(total) / float64(len(chunks))
	}
	return ix
}

// idf 用经典 BM25 形式，df 越大权重越低。
func (ix *Index) idf(t string) float64 {
	n := float64(len(ix.chunks))
	df := float64(ix.df[t])
	if df == 0 {
		return 0
	}
	return math.Log(1 + (n-df+0.5)/(df+0.5))
}

// Search 返回前 k 条，按 BM25 排序。
func (ix *Index) Search(query string, k int) []model.Hit { return ix.ExpandedSearch(terms(query), k) }

// ExpandedSearch 用给定的检索词直接算 BM25，不做分词。
// 空词、无命中的词不计分；分数为 0 的块不进结果。
func (ix *Index) ExpandedSearch(terms []string, k int) []model.Hit {
	const k1, b = 1.2, 0.75
	scores := make([]float64, len(ix.chunks))
	for i, c := range ix.chunks {
		var s float64
		dl := float64(ix.length[i])
		for _, t := range terms {
			f := float64(ix.tf[i][t])
			if f == 0 {
				continue
			}
			den := f + k1*(1-b+b*dl/max(ix.avgLen, 1))
			s += ix.idf(t) * f * (k1 + 1) / den
		}
		_ = c
		scores[i] = s
	}
	idx := make([]int, len(scores))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return scores[idx[a]] > scores[idx[b]] })
	if k <= 0 || k > len(idx) {
		k = len(idx)
	}
	out := make([]model.Hit, 0, k)
	for _, i := range idx[:k] {
		if scores[i] <= 0 {
			continue
		}
		out = append(out, model.Hit{Chunk: ix.chunks[i], BM25: scores[i]})
	}
	return out
}

func max(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// Rerank 用 BM25 与长度惩罚的加权和重排。wBM25 取 0 时只按长度。
func Rerank(hits []model.Hit, wBM25 float64) []model.Hit {
	for i := range hits {
		penalty := 1.0 / (1.0 + float64(len([]rune(hits[i].Chunk.Text)))/200.0)
		hits[i].Rerank = wBM25*hits[i].BM25 + (1-wBM25)*penalty
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].Rerank > hits[b].Rerank })
	return hits
}
