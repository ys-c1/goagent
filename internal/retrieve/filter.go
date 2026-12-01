package retrieve

import (
	"sort"

	"goagent/internal/model"
)

// KeepFunc 判定一个块对当前调用方是否可见。
// 典型谓词：租户等值（tenant_id）、ACL 组相交（acl_groups）、密级上限等。
type KeepFunc func(model.Chunk) bool

// SearchFiltered 与 Search 使用完全相同的 BM25-lite 打分与排序，
// 但过滤谓词在打分之前生效：只有 keep 为 true 的块参与计分与排名，
// 无权块既不进入候选窗口，也不会占据 TopK 位置。
//
// 这是“过滤下推到索引检索层”的落点：调用方把权限条件直接传给索引，
// 而不是先取回 TopK 再在应用层过滤。idf/df/avgLen 仍基于建索引时的
// 全量 chunks（全局统计口径）；若要按租户独立统计，应配合分片索引使用。
//
// keep 为 nil 时等价于 Search（保留所有正分块）。
func (ix *Index) SearchFiltered(query string, k int, keep KeepFunc) []model.Hit {
	q := terms(query)
	type cand struct {
		idx int
		sc  float64
	}
	cands := make([]cand, 0, len(ix.chunks))
	for i, c := range ix.chunks {
		if keep != nil && !keep(c) {
			continue
		}
		s := ix.bm25Score(i, q)
		if s <= 0 {
			continue
		}
		cands = append(cands, cand{idx: i, sc: s})
	}
	sort.SliceStable(cands, func(a, b int) bool { return cands[a].sc > cands[b].sc })
	if k <= 0 || k > len(cands) {
		k = len(cands)
	}
	out := make([]model.Hit, 0, k)
	for _, cd := range cands[:k] {
		out = append(out, model.Hit{Chunk: ix.chunks[cd.idx], BM25: cd.sc})
	}
	return out
}
