// fusion.go 提供双路召回的量纲对齐与归一化加权融合。
//
// 背景：BM25 分数是词频/IDF 的无界累加（实测候选池内极差可达数十），
// 向量余弦相似度有界于 [0,1]（实际常集中在 0.2-0.8）。若把两路原始分
// 直接按权重相加，有效系数 w_k*R_k 与 w_v*R_v 相差一到两个数量级，
// 名义权重会被量纲更大的一路架空，融合排序退化成单路。
//
// 正确顺序：先在同一查询的候选集合内对每一路做 min-max 归一到 [0,1]，
// 再按 alpha 加权 S = alpha*norm(BM25) + (1-alpha)*norm(余弦)。
// 归一化是单调仿射变换，不改变各路内部排序；归一后 alpha 才等于
// 两路在融合分中的名义占比。alpha 的可行域与不敏感平台见
// artifacts/fusion-weight-study/REPORT.md 的实验推导。
package retrieve

import (
	"fmt"
	"math"
	"sort"

	"goagent/internal/model"
)

// NormalizeMinMax 把一路分数在同一候选集合内最小-最大归一到 [0,1]。
// 若分数全相等（极差为 0，例如某查询无任何词项命中 BM25），
// 返回全 0：表示该路在本查询无区分度，而不是伪造一个常值权重。
func NormalizeMinMax(scores []float64) []float64 {
	out := make([]float64, len(scores))
	if len(scores) == 0 {
		return out
	}
	lo, hi := scores[0], scores[0]
	for _, s := range scores[1:] {
		if s < lo {
			lo = s
		}
		if s > hi {
			hi = s
		}
	}
	rng := hi - lo
	for i, s := range scores {
		if rng == 0 || math.IsNaN(rng) {
			out[i] = 0
			continue
		}
		out[i] = (s - lo) / rng
	}
	return out
}

// FuseNormalized 先分别 min-max 归一 kw（关键词/BM25）与 vec（向量/余弦），
// 再按 alpha 加权。alpha 是关键词路权重（题面“词:向量”中的词占比，
// 如 2:8 对应 alpha=0.2，5:5 对应 alpha=0.5），取值 [0,1]。
func FuseNormalized(kw, vec []float64, alpha float64) ([]float64, error) {
	if len(kw) != len(vec) {
		return nil, fmt.Errorf("fusion: 两路候选数不一致 kw=%d vec=%d", len(kw), len(vec))
	}
	if math.IsNaN(alpha) || alpha < 0 || alpha > 1 {
		return nil, fmt.Errorf("fusion: alpha=%v 需在 [0,1]", alpha)
	}
	kn := NormalizeMinMax(kw)
	vn := NormalizeMinMax(vec)
	out := make([]float64, len(kw))
	for i := range kw {
		out[i] = alpha*kn[i] + (1-alpha)*vn[i]
	}
	return out, nil
}

// RerankHybrid 把 Hit.BM25 与 Hit.Vector 两路原始分归一化加权后写入
// Hit.Rerank，并按融合分稳定降序排序（ ties 保持入参顺序，与 Rerank 一致）。
// 调用方需先把向量余弦写入 Hit.Vector；alpha 为关键词路权重。
func RerankHybrid(hits []model.Hit, alpha float64) ([]model.Hit, error) {
	kw := make([]float64, len(hits))
	vec := make([]float64, len(hits))
	for i, h := range hits {
		kw[i] = h.BM25
		vec[i] = h.Vector
	}
	fused, err := FuseNormalized(kw, vec, alpha)
	if err != nil {
		return nil, err
	}
	for i := range hits {
		hits[i].Rerank = fused[i]
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].Rerank > hits[b].Rerank })
	return hits, nil
}
