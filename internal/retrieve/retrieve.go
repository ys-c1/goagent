// Package retrieve 建倒排索引、算 BM25-lite 分数并按融合权重重排。
package retrieve

import (
	"math"
	"sort"
	"strings"

	"goagent/internal/model"
)

// BM25 参数（与经典 BM25 一致）。
const (
	k1 = 1.2
	b  = 0.75
)

// Index 是块级倒排索引。
type Index struct {
	chunks []model.Chunk
	df     map[string]int
	tf     []map[string]int
	length []int
	avgLen float64
}

// Terms 是查询/文档共用的分词器：小写化后，
// CJK 连续串按二元组切分（单字串保留单字），拉丁字母串按整词切分。
func Terms(s string) []string {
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
		for _, t := range Terms(c.Text) {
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

// TermScore 是单个查询词项对某个块的 BM25 贡献分解。
type TermScore struct {
	Term  string  `json:"term"`
	TF    int     `json:"tf"`
	IDF   float64 `json:"idf"`
	Score float64 `json:"score"`
}

// ScoredChunk 是一个块的总分与逐词贡献（Score == 各 Terms.Score 之和）。
type ScoredChunk struct {
	Chunk model.Chunk `json:"chunk"`
	Score float64     `json:"score"`
	Terms []TermScore `json:"terms"`
}

// Score 用与 Search 完全相同的 BM25-lite 公式计算给定词项对所有块的分数，
// 并保留逐词贡献，供打分归因与消融实验使用。查询词项允许重复（与原 Search 一致）。
func (ix *Index) Score(qterms []string) []ScoredChunk {
	out := make([]ScoredChunk, len(ix.chunks))
	for i, c := range ix.chunks {
		sc := ScoredChunk{Chunk: c}
		dl := float64(ix.length[i])
		for _, t := range qterms {
			f := float64(ix.tf[i][t])
			if f == 0 {
				continue
			}
			idf := ix.idf(t)
			den := f + k1*(1-b+b*dl/max(ix.avgLen, 1))
			contrib := idf * f * (k1 + 1) / den
			sc.Score += contrib
			sc.Terms = append(sc.Terms, TermScore{Term: t, TF: int(f), IDF: idf, Score: contrib})
		}
		out[i] = sc
	}
	return out
}

// TopK 按分数稳定降序返回前 k 个正分块；排序与截断语义与 Search 一致。
func TopK(sc []ScoredChunk, k int) []model.Hit {
	idx := make([]int, len(sc))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return sc[idx[a]].Score > sc[idx[b]].Score })
	if k <= 0 || k > len(idx) {
		k = len(idx)
	}
	out := make([]model.Hit, 0, k)
	for _, i := range idx[:k] {
		if sc[i].Score <= 0 {
			continue
		}
		out = append(out, model.Hit{Chunk: sc[i].Chunk, BM25: sc[i].Score})
	}
	return out
}

// Search 返回前 k 条，按 BM25 排序。
func (ix *Index) Search(query string, k int) []model.Hit {
	return TopK(ix.Score(Terms(query)), k)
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
