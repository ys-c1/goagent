// Package retrieve 的留痕扩展：记录可回放的关键打分项。
//
// 设计约束：
//   - 只记查询与得分，不记用户身份；QueryID 由调用方生成（序号或随机ID）。
//   - 打分项落到“每词项贡献”粒度，只存汇总 BM25 无法解释召回原因。
//   - 凭 QueryTrace 可离线 Replay 出相同分数，供抽样复核。
package retrieve

import (
	"math"
	"sort"

	"goagent/internal/model"
)

// TermScore 是一个查询词在单个块上的打分明细。
type TermScore struct {
	Term    string  `json:"term"`    // 归一化后的词项
	TF      float64 `json:"tf"`      // 块内词频 f
	IDF     float64 `json:"idf"`     // 逆文档频率
	DL      int     `json:"dl"`      // 块长（词项数）
	Norm    float64 `json:"norm"`    // 长度归一因子 k1*(1-b+b*dl/avgLen)
	Contrib float64 `json:"contrib"` // 该词对 BM25 的贡献 idf*f*(k1+1)/(f+Norm)
}

// HitTrace 是一条候选块的完整打分留痕。
type HitTrace struct {
	ChunkID string      `json:"chunk_id"`
	DocID   string      `json:"doc_id"`
	BM25    float64     `json:"bm25"`    // 各词贡献之和（汇总值，便于速览）
	Penalty float64     `json:"penalty"` // 长度惩罚 1/(1+runes/200)
	Rerank  float64     `json:"rerank"`  // 重排分
	Rank    int         `json:"rank"`    // 重排后名次，0 起
	Kept    bool        `json:"kept"`    // 是否进入最终 TopK
	Terms   []TermScore `json:"terms"`   // 逐词明细，回放依据
}

// QueryTrace 是一次检索的完整留痕，按 QueryID 索引、可回放。
type QueryTrace struct {
	QueryID string     `json:"query_id"` // 查询号，不含用户身份
	Query   string     `json:"query"`
	QTerms  []string   `json:"qterms"` // 归一化后的查询词序列
	K1      float64    `json:"k1"`
	B       float64    `json:"b"`
	AvgLen  float64    `json:"avg_len"`
	WBM25   float64    `json:"w_bm25"`
	TopK    int        `json:"top_k"`
	Hits    []HitTrace `json:"hits"`
}

// Terms 暴露查询归一化结果，供留痕记录。
func (ix *Index) Terms(query string) []string { return terms(query) }

// AvgLen 返回全库平均块长，是 BM25 长度归一的输入之一。
func (ix *Index) AvgLen() float64 { return ix.avgLen }

// SearchTraced 与 Search 同算法、同结果；先按原路径打分，
// 仅对进入前 k 的块补算逐词明细，避免为全量候选分配明细切片。
func (ix *Index) SearchTraced(query string, k int) ([]model.Hit, []HitTrace) {
	const k1, b = 1.2, 0.75
	q := terms(query)
	avg := max(ix.avgLen, 1)
	scores := make([]float64, len(ix.chunks))
	for i := range ix.chunks {
		var s float64
		dl := float64(ix.length[i])
		for _, t := range q {
			f := float64(ix.tf[i][t])
			if f == 0 {
				continue
			}
			den := f + k1*(1-b+b*dl/avg)
			s += ix.idf(t) * f * (k1 + 1) / den
		}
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
	hits := make([]model.Hit, 0, k)
	traces := make([]HitTrace, 0, k)
	for _, i := range idx[:k] {
		if scores[i] <= 0 {
			continue
		}
		hits = append(hits, model.Hit{Chunk: ix.chunks[i], BM25: scores[i]})
		traces = append(traces, HitTrace{
			ChunkID: ix.chunks[i].ID,
			DocID:   ix.chunks[i].DocID,
			BM25:    scores[i],
			Terms:   ix.termDetails(q, i, k1, b, avg),
		})
	}
	return hits, traces
}

// termDetails 重算单块的逐词明细，供留痕与回放。
func (ix *Index) termDetails(q []string, i int, k1, b, avg float64) []TermScore {
	dl := float64(ix.length[i])
	norm := k1 * (1 - b + b*dl/avg)
	var out []TermScore
	for _, t := range q {
		f := float64(ix.tf[i][t])
		if f == 0 {
			continue
		}
		idf := ix.idf(t)
		out = append(out, TermScore{
			Term: t, TF: f, IDF: idf, DL: ix.length[i], Norm: norm,
			Contrib: idf * f * (k1 + 1) / (f + norm),
		})
	}
	return out
}

// RerankTraced 与 Rerank 同算法，把惩罚项与重排分写回留痕，并标记 TopK 取舍。
func RerankTraced(hits []model.Hit, traces []HitTrace, wBM25 float64, topK int) ([]model.Hit, []HitTrace) {
	for i := range hits {
		penalty := 1.0 / (1.0 + float64(len([]rune(hits[i].Chunk.Text)))/200.0)
		hits[i].Rerank = wBM25*hits[i].BM25 + (1-wBM25)*penalty
		traces[i].Penalty = penalty
		traces[i].Rerank = hits[i].Rerank
	}
	// hits 与 traces 按同一置换重排，保持一一对应。
	perm := make([]int, len(hits))
	for i := range perm {
		perm[i] = i
	}
	sort.SliceStable(perm, func(a, b int) bool { return hits[perm[a]].Rerank > hits[perm[b]].Rerank })
	sh, st := make([]model.Hit, len(hits)), make([]HitTrace, len(traces))
	for i, p := range perm {
		sh[i], st[i] = hits[p], traces[p]
	}
	copy(hits, sh)
	copy(traces, st)
	for i := range traces {
		traces[i].Rank = i
		traces[i].Kept = i < topK
	}
	return hits, traces
}

// Replay 仅凭留痕重算每条 BM25 与 Rerank，返回是否与记录一致。
// 抽样复核时按 QueryID 取出 QueryTrace 调用即可，无需访问索引。
func Replay(tr QueryTrace) bool {
	const tol = 1e-9
	for _, h := range tr.Hits {
		var bm25 float64
		for _, ts := range h.Terms {
			den := ts.TF + ts.Norm
			if den == 0 {
				return false
			}
			bm25 += ts.IDF * ts.TF * (tr.K1 + 1) / den
		}
		if math.Abs(bm25-h.BM25) > tol {
			return false
		}
		rerank := tr.WBM25*h.BM25 + (1-tr.WBM25)*h.Penalty
		if math.Abs(rerank-h.Rerank) > tol {
			return false
		}
	}
	return true
}
