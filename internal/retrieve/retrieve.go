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
	n      int // 统计口径下的总块数（视图可只持有其中一部分块）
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
	ix := &Index{chunks: chunks, df: map[string]int{}, n: len(chunks)}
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

// NewIndexFromStats 给一组块建倒排，但打分统计量用外部提供的全库统计量。
func NewIndexFromStats(chunks []model.Chunk, stats CorpusStats) *Index {
	ix := &Index{chunks: chunks, df: stats.DF, n: stats.N, avgLen: stats.AvgLen}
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
	}
	return ix
}

// WithStats 复用倒排本体，只替换打分统计量。
func (ix *Index) WithStats(stats CorpusStats) *Index {
	return &Index{chunks: ix.chunks, tf: ix.tf, length: ix.length, df: stats.DF, n: stats.N, avgLen: stats.AvgLen}
}

// VocabSize 返回词表条目数。
func (ix *Index) VocabSize() int { return len(ix.df) }

// LenOf 返回第 i 块的词总数。
func (ix *Index) LenOf(i int) int { return ix.length[i] }

// TermsMap 返回第 i 块的词频表（只读）。
func (ix *Index) TermsMap(i int) map[string]int { return ix.tf[i] }

// CorpusStats 是全库 BM25 统计量，供分片检索在边界片/跨片合并时使用，
// 避免片内 df 放大 idf 或 avgLen 偏移。
type CorpusStats struct {
	N      int
	DF     map[string]int
	AvgLen float64
}

// Stats 导出全库统计量。
func (ix *Index) Stats() CorpusStats {
	cp := make(map[string]int, len(ix.df))
	for k, v := range ix.df {
		cp[k] = v
	}
	return CorpusStats{N: ix.n, DF: cp, AvgLen: ix.avgLen}
}

// SubIndex 返回只含 keep 为真的块的视图，但 df/avgLen/N 仍取全库统计
// （即用全库 idf 给子集打分）。供时间分片使用。
func (ix *Index) SubIndex(keep func(int, model.Chunk) bool) *Index {
	sub := &Index{df: ix.df, n: ix.n, avgLen: ix.avgLen}
	for i, c := range ix.chunks {
		if keep(i, c) {
			sub.chunks = append(sub.chunks, c)
			sub.tf = append(sub.tf, ix.tf[i])
			sub.length = append(sub.length, ix.length[i])
		}
	}
	return sub
}

// Terms 暴露分词结果，供外部核对索引体积/统计量的口径。
func Terms(s string) []string { return terms(s) }

// PostingsOf 返回视图内第 i 块的倒排项数（不同词数）。
func (ix *Index) PostingsOf(i int) int { return len(ix.tf[i]) }

// Docs 返回视图内块列表。
func (ix *Index) Docs() []model.Chunk { return ix.chunks }

// idf 用经典 BM25 形式，df 越大权重越低。n 取统计口径，视图下仍是全库块数。
func (ix *Index) idf(t string) float64 {
	n := float64(ix.n)
	df := float64(ix.df[t])
	if df == 0 {
		return 0
	}
	return math.Log(1 + (n-df+0.5)/(df+0.5))
}

// Search 返回前 k 条，按 BM25 排序。
func (ix *Index) Search(query string, k int) []model.Hit {
	return ix.SearchWhere(query, k, nil)
}

// SearchWhere 只对 keep 为真的块打分（keep 为 nil 表示全量），
// 统计量（df/avgLen）仍来自整个索引。用于时间分片的边界片。
func (ix *Index) SearchWhere(query string, k int, keep func(int, model.Chunk) bool) []model.Hit {
	const k1, b = 1.2, 0.75
	q := terms(query)
	scores := make([]float64, len(ix.chunks))
	for i, c := range ix.chunks {
		if keep != nil && !keep(i, c) {
			continue
		}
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

// Len 返回块数。
func (ix *Index) Len() int { return len(ix.chunks) }

// EncodedSize 按持久化布局估算索引体积（不含原始文本存储）：
// 头 24B；每块：ID+DocID 字节数、Start/End/长度各 8B、条数 8B，includePublished 时再计 Published 8B；
// 词表每词：词字节数+8B(df)；每个 (词,块) 倒排项 12B。
// 布局固定、不含指针，可跨版本做体积对比。
func (ix *Index) EncodedSize(includePublished bool) int {
	n := 24
	for i, c := range ix.chunks {
		n += len(c.ID) + len(c.DocID) + 8*4 // Start, End, length, tf 条数
		if includePublished {
			n += 8
		}
		n += 12 * len(ix.tf[i])
	}
	n += 16 * len(ix.df) // 词表头（词长度/偏移）+ df
	for t := range ix.df {
		n += len(t) + 8
	}
	return n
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
