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
func (ix *Index) Search(query string, k int) []model.Hit {
	idx, scores := ix.rankScores(query)
	out := make([]model.Hit, 0, k)
	for _, i := range idx[:min(k, len(idx))] {
		if scores[i] <= 0 {
			continue
		}
		out = append(out, model.Hit{Chunk: ix.chunks[i], BM25: scores[i]})
		if len(out) == k {
			break
		}
	}
	return out
}

// RankAll 返回全部块按 BM25 降序（含 0 分块），用于秩分布检验。
func (ix *Index) RankAll(query string) []model.Hit {
	idx, scores := ix.rankScores(query)
	out := make([]model.Hit, 0, len(idx))
	for _, i := range idx {
		out = append(out, model.Hit{Chunk: ix.chunks[i], BM25: scores[i]})
	}
	return out
}

// rankScores 计算每个块的 BM25 分并返回按分数降序的块下标。
func (ix *Index) rankScores(query string) ([]int, []float64) {
	const k1, b = 1.2, 0.75
	q := terms(query)
	scores := make([]float64, len(ix.chunks))
	for i := range ix.chunks {
		var s float64
		dl := float64(ix.length[i])
		for _, t := range q {
			f := float64(ix.tf[i][t])
			if f == 0 {
				continue
			}
			den := f + k1*(1-b+b*dl/max(ix.avgLen, 1))
			s += ix.idf(t) * f * (k1 + 1) / den
		}
		scores[i] = s
	}
	idx := make([]int, len(scores))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return scores[idx[a]] > scores[idx[b]] })
	return idx, scores
}

func max(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// Terms 导出分词结果，供评测与兜底模块复用同一份词项切分。
func Terms(s string) []string { return terms(s) }

// Len 返回索引块数。
func (ix *Index) Len() int { return len(ix.chunks) }

// TermDF 返回词项的文档（块）频率。
func (ix *Index) TermDF(t string) int { return ix.df[t] }

// TermIDF 返回词项的 IDF；未登录词为 0。
func (ix *Index) TermIDF(t string) float64 { return ix.idf(t) }

// TermExplain 描述查询中一个词项的索引统计。
type TermExplain struct {
	Term string  `json:"term"`
	DF   int     `json:"df"`
	IDF  float64 `json:"idf"`
}

// TermContrib 描述某个词项在单个块上的 BM25 贡献。
type TermContrib struct {
	Term         string  `json:"term"`
	TF           int     `json:"tf"`
	IDF          float64 `json:"idf"`
	Contribution float64 `json:"contribution"`
}

// HitExplain 是一条命中及其逐词项打分解释。
type HitExplain struct {
	ChunkID string        `json:"chunk_id"`
	DocID   string        `json:"doc_id"`
	Text    string        `json:"text"`
	BM25    float64       `json:"bm25"`
	Terms   []TermContrib `json:"terms"`
}

// Explain 复算查询打分并返回前 k 条命中的逐词项贡献，用于展示“噪声分从哪来”。
func (ix *Index) Explain(query string, k int) struct {
	Terms []TermExplain `json:"terms"`
	Hits  []HitExplain  `json:"hits"`
} {
	q := terms(query)
	termStats := make([]TermExplain, 0, len(q))
	seen := map[string]bool{}
	for _, t := range q {
		if seen[t] {
			continue
		}
		seen[t] = true
		termStats = append(termStats, TermExplain{Term: t, DF: ix.df[t], IDF: ix.idf(t)})
	}
	type scored struct {
		i     int
		score float64
		cont  []TermContrib
	}
	const k1, b = 1.2, 0.75
	var rows []scored
	for i := range ix.chunks {
		var s float64
		var cont []TermContrib
		dl := float64(ix.length[i])
		for _, t := range q {
			f := float64(ix.tf[i][t])
			if f == 0 {
				continue
			}
			idf := ix.idf(t)
			den := f + k1*(1-b+b*dl/max(ix.avgLen, 1))
			c := idf * f * (k1 + 1) / den
			s += c
			cont = append(cont, TermContrib{Term: t, TF: ix.tf[i][t], IDF: idf, Contribution: c})
		}
		if s > 0 {
			rows = append(rows, scored{i: i, score: s, cont: cont})
		}
	}
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].score > rows[b].score })
	if k > len(rows) || k <= 0 {
		k = len(rows)
	}
	hits := make([]HitExplain, 0, k)
	for _, r := range rows[:k] {
		c := ix.chunks[r.i]
		hits = append(hits, HitExplain{
			ChunkID: c.ID, DocID: c.DocID, Text: c.Text, BM25: r.score, Terms: r.cont,
		})
	}
	return struct {
		Terms []TermExplain `json:"terms"`
		Hits  []HitExplain  `json:"hits"`
	}{Terms: termStats, Hits: hits}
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
