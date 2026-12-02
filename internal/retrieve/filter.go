package retrieve

import (
	"sort"

	"goagent/internal/model"
)

// KeepFunc 是块级过滤谓词：返回 false 的块在 BM25 打分之前被排除。
// 时间范围、ACL 等结构化条件都应通过该谓词下推到检索层，
// 而不是在 Search/Rerank/TopK 截断之后再过滤。
type KeepFunc func(model.Chunk) bool

// Terms 导出仓库的中文二元/英文词切分，供实验与诊断观察查询词项。
func Terms(s string) []string { return terms(s) }

// TermDF 返回词项在索引中的文档频率（含零值）。
func (ix *Index) TermDF(t string) int { return ix.df[t] }

// SearchFiltered 与 Search 使用完全相同的 BM25 公式与稳定排序，
// 区别仅在于 keep 谓词在打分前生效；keep == nil 时等价于 Search。
// idf/df/avgLen 仍取建索引时的全量统计（与 Search 一致），
// 因此下推只改变候选集合，不改变被保留块之间的排序语义。
func (ix *Index) SearchFiltered(query string, k int, keep KeepFunc) []model.Hit {
	return ix.search(query, k, keep)
}

// search 是 Search 与 SearchFiltered 的共享实现。
func (ix *Index) search(query string, k int, keep KeepFunc) []model.Hit {
	const k1, b = 1.2, 0.75
	q := terms(query)
	scores := make([]float64, len(ix.chunks))
	for i := range ix.chunks {
		// 谓词下推：不满足结构化条件的块不参与打分与排序竞争。
		if keep != nil && !keep(ix.chunks[i]) {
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
