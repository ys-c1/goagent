// 多路召回融合：三路各取前十，查询内归一化后再加权。
//
// 设计要点：
//   - 不同召回路的原始分数量纲不同（BM25 无上界、覆盖率在 [0,1]、余弦在 [-1,1]），
//     跨路、跨查询直接相加或比较没有意义；
//   - 归一化只在「同一查询、同一路」的候选分布内做（min-max），
//     把该路当批结果压到 [0,1]，最强候选恒为 1；
//   - 归一之后才允许按路权重加权求和，名次由分数决定，与路的拼接顺序无关。
package retrieve

import (
	"fmt"
	"math"
	"sort"

	"goagent/internal/model"
)

// RouteName 是召回路标识。
type RouteName string

const (
	RouteBM25    RouteName = "bm25"    // 词法主路：倒排 BM25-lite
	RouteKeyword RouteName = "keyword" // 精确路：查询关键词覆盖率
	RouteTermVec RouteName = "termvec" // 模糊路：idf 加权词项向量余弦
)

// RouteOrder 是默认的路顺序（也用于拼接版基线）。
// 顺序只影响并列时的稳定排序与拼接基线，不允许决定归一融合的名次。
var RouteOrder = []RouteName{RouteBM25, RouteKeyword, RouteTermVec}

// RouteScore 是一个候选在某一路上的原始打分与查询内归一化分。
type RouteScore struct {
	Route   RouteName
	ChunkID string
	Raw     float64 // 该路原始分，留痕用，不参与跨路比较
	Norm    float64 // 查询内 min-max 归一化分，[0,1]
	Rank    int     // 该路内部名次（从 1 开始）
}

// FusedHit 是融合后的一条候选，保留每路中间分便于复盘。
type FusedHit struct {
	Chunk   model.Chunk
	Fused   float64 // 归一化后的加权和
	ByRoute map[RouteName]RouteScore
}

// RouteWeights 是各路权重，取值非负，和不必为 1（内部归一）。
type RouteWeights map[RouteName]float64

// DefaultWeights：词法主路权重最高，精确路次之，模糊路兜底。
func DefaultWeights() RouteWeights {
	return RouteWeights{
		RouteBM25:    0.5,
		RouteKeyword: 0.3,
		RouteTermVec: 0.2,
	}
}

func (w RouteWeights) normalized() (map[RouteName]float64, error) {
	out := map[RouteName]float64{}
	var sum float64
	for _, r := range RouteOrder {
		v, ok := w[r]
		if !ok {
			return nil, fmt.Errorf("%w: 缺权重 %s", model.ErrBadOption, r)
		}
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("%w: 权重非法 %s=%v", model.ErrBadOption, r, v)
		}
		out[r] = v
		sum += v
	}
	if sum <= 0 {
		return nil, fmt.Errorf("%w: 权重之和必须为正", model.ErrBadOption)
	}
	for r := range out {
		out[r] /= sum
	}
	return out, nil
}

// normalize 对「同一查询、同一路」的候选做 min-max 归一化，原地写回 Norm。
// 原始分全部相等（含全 0）时退化为全 0：该路在本查询没有区分度，
// 不凭空制造名次，交给其他路决定。
func normalize(scores []RouteScore) {
	if len(scores) == 0 {
		return
	}
	lo, hi := scores[0].Raw, scores[0].Raw
	for _, s := range scores {
		if s.Raw < lo {
			lo = s.Raw
		}
		if s.Raw > hi {
			hi = s.Raw
		}
	}
	spread := hi - lo
	for i := range scores {
		if spread <= 0 {
			scores[i].Norm = 0
			continue
		}
		scores[i].Norm = (scores[i].Raw - lo) / spread
	}
}

// routeCandidates 把三路结果整理成 路 -> 该路候选（含名次），每路至多 topN。
// 注意：归一化与加权都只按显式传入的路集合计算，不读全局 RouteOrder，
// 因此融合结果对路序排列严格不变；RouteOrder 只服务拼接基线与展示。
func routeCandidates(routes map[RouteName][]model.Hit, topN int, routeSet []RouteName) map[RouteName][]RouteScore {
	out := make(map[RouteName][]RouteScore, len(routeSet))
	for _, r := range routeSet {
		hits := routes[r]
		if topN > 0 && len(hits) > topN {
			hits = hits[:topN]
		}
		rs := make([]RouteScore, 0, len(hits))
		for i, h := range hits {
			rs = append(rs, RouteScore{
				Route:   r,
				ChunkID: h.Chunk.ID,
				Raw:     routeRaw(r, h),
				Rank:    i + 1,
			})
		}
		normalize(rs) // 查询内归一化，跨路可比的前提
		out[r] = rs
	}
	return out
}

func routeRaw(r RouteName, h model.Hit) float64 {
	switch r {
	case RouteBM25:
		return h.BM25
	case RouteKeyword:
		return h.Keyword
	case RouteTermVec:
		return h.Cosine
	default:
		return 0
	}
}

// collectChunks 汇总候选块，去重以首次出现的块对象为准。
// 遍历顺序按路名排序固定，保证 map 迭代不引入不确定性。
func collectChunks(routes map[RouteName][]model.Hit, routeSet []RouteName) map[string]model.Chunk {
	out := map[string]model.Chunk{}
	for _, r := range routeSet {
		for _, h := range routes[r] {
			if _, ok := out[h.Chunk.ID]; !ok {
				out[h.Chunk.ID] = h.Chunk
			}
		}
	}
	return out
}

// sortedRouteNames 返回 routes 中出现的路名，按字典序排列，
// 给融合计算一个与全局 RouteOrder 无关的固定遍历顺序。
func sortedRouteNames(routes map[RouteName][]model.Hit) []RouteName {
	names := make([]RouteName, 0, len(routes))
	for r := range routes {
		names = append(names, r)
	}
	sort.Slice(names, func(i, j int) bool { return names[i] < names[j] })
	return names
}

// Fuse 归一化后加权融合。返回按融合分降序的候选，保留每路原始分与归一化分。
// topN 限制每路参与融合的候选数（题目要求每路前十）。
//
// 融合计算不依赖 RouteOrder：参与路从 routes 的键按名字排序得到固定集合，
// 因而调整展示/拼接用的路序不会改变任何融合分与名次。
func Fuse(routes map[RouteName][]model.Hit, weights RouteWeights, topN int) ([]FusedHit, map[RouteName][]RouteScore, error) {
	w, err := weights.normalized()
	if err != nil {
		return nil, nil, err
	}
	routeSet := sortedRouteNames(routes)
	perRoute := routeCandidates(routes, topN, routeSet)
	chunks := collectChunks(routes, routeSet)

	fused := make([]FusedHit, 0, len(chunks))
	for id, c := range chunks {
		fh := FusedHit{Chunk: c, ByRoute: map[RouteName]RouteScore{}}
		var score float64
		for _, r := range routeSet {
			rs, ok := findRouteScore(perRoute[r], id)
			if !ok {
				// 该路未召回：归一化分按 0 处理（本路候选分布里的最弱档），
				// 原始分缺省，留痕时显式标注。
				rs = RouteScore{Route: r, ChunkID: id, Raw: math.NaN(), Norm: 0, Rank: 0}
			}
			fh.ByRoute[r] = rs
			score += w[r] * rs.Norm
		}
		fh.Fused = score
		fused = append(fused, fh)
	}

	// 名次只由融合分决定；并列时用块 ID 做与路序无关的确定性 tie-break，
	// 保证任何路序排列下融合序列都可复现，顺序不参与名次。
	sort.SliceStable(fused, func(i, j int) bool {
		if fused[i].Fused != fused[j].Fused {
			return fused[i].Fused > fused[j].Fused
		}
		return fused[i].Chunk.ID < fused[j].Chunk.ID
	})
	return fused, perRoute, nil
}

func findRouteScore(scores []RouteScore, chunkID string) (RouteScore, bool) {
	for _, s := range scores {
		if s.ChunkID == chunkID {
			return s, true
		}
	}
	return RouteScore{}, false
}

// ConcatBaseline 还原「直接按路顺序拼接」的旧逻辑：
// 按 RouteOrder 逐路拼接，同块只保留首次出现，不做任何分数归一。
// 第三路独有的好结果必然排在前两路全部候选之后，结构性进不了前列。
func ConcatBaseline(routes map[RouteName][]model.Hit, topN int) []FusedHit {
	seen := map[string]bool{}
	out := []FusedHit{}
	for _, r := range RouteOrder {
		hits := routes[r]
		if topN > 0 && len(hits) > topN {
			hits = hits[:topN]
		}
		for _, h := range hits {
			if seen[h.Chunk.ID] {
				continue
			}
			seen[h.Chunk.ID] = true
			fh := FusedHit{Chunk: h.Chunk, ByRoute: map[RouteName]RouteScore{}}
			for _, rr := range RouteOrder {
				fh.ByRoute[rr] = RouteScore{Route: rr, ChunkID: h.Chunk.ID, Raw: math.NaN(), Norm: 0}
			}
			fh.ByRoute[r] = RouteScore{
				Route:   r,
				ChunkID: h.Chunk.ID,
				Raw:     routeRaw(r, h),
				Norm:    0, // 拼接版不归一，Norm 保持 0 仅作占位
				Rank:    rankInRoute(routes[r], h.Chunk.ID),
			}
			out = append(out, fh)
		}
	}
	return out
}

func rankInRoute(hits []model.Hit, chunkID string) int {
	for i, h := range hits {
		if h.Chunk.ID == chunkID {
			return i + 1
		}
	}
	return 0
}
