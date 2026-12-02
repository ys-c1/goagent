// Package retrieve 的 diversity.go 在 BM25 召回之上提供多样性重排与近重复去重。
//
// 设计与 artifacts/diversity/experiment.py 的受控实验同一口径：
//   - 相关性 rel = BM25 / max(BM25)（最大值归一化）；
//   - 相似度 = 中文二元分词上的 TF-IDF 余弦（子线性 tf，平滑 idf）；
//   - 贪心选择 score(d|S) = rel(d) - alpha * max_{s in S} cos(d,s)。
//
// 实验结论（见 artifacts/diversity/report.md）：alpha=0.2 覆盖不足，
// alpha=0.4 在转载率 0–0.7 区间均满足「覆盖≥5/6 且 RR≥0.90」，
// alpha=0.8 过罚；转载率 ≥0.8 时系数区间闭合，应先做近重复去重。
package retrieve

import (
	"math"

	"goagent/internal/model"
)

// tfidfCosineMatrix 计算 hits 文本两两之间的 TF-IDF 余弦相似度。
// 与实验脚本 cosine_matrix 同口径：tf 取 1+ln(f)，
// idf 取 ln((n+1)/(df+1))+1，行向量 L2 归一化后点积。
func tfidfCosineMatrix(hits []model.Hit) [][]float64 {
	n := len(hits)
	if n == 0 {
		return nil
	}
	toks := make([][]string, n)
	vocab := make(map[string]int)
	for i, h := range hits {
		toks[i] = terms(h.Chunk.Text)
		for _, t := range toks[i] {
			if _, ok := vocab[t]; !ok {
				vocab[t] = len(vocab)
			}
		}
	}
	v := len(vocab)
	rows := make([][]float64, n)
	df := make([]float64, v)
	for i, ts := range toks {
		tf := make(map[string]int)
		for _, t := range ts {
			tf[t]++
		}
		row := make([]float64, v)
		for t, f := range tf {
			j := vocab[t]
			row[j] = 1 + math.Log(float64(f))
			df[j]++
		}
		rows[i] = row
	}
	for j := 0; j < v; j++ {
		idf := math.Log(float64(n+1)/float64(int(df[j])+1)) + 1
		for i := 0; i < n; i++ {
			rows[i][j] *= idf
		}
	}
	// L2 归一化
	norms := make([]float64, n)
	for i := 0; i < n; i++ {
		sum := 0.0
		for j := 0; j < v; j++ {
			sum += rows[i][j] * rows[i][j]
		}
		norms[i] = math.Sqrt(sum)
		if norms[i] > 0 {
			for j := 0; j < v; j++ {
				rows[i][j] /= norms[i]
			}
		}
	}
	sim := make([][]float64, n)
	for i := 0; i < n; i++ {
		sim[i] = make([]float64, n)
		sim[i][i] = 1
	}
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			dot := 0.0
			for k := 0; k < v; k++ {
				dot += rows[i][k] * rows[j][k]
			}
			sim[i][j] = dot
			sim[j][i] = dot
		}
	}
	return sim
}

// Diversify 对召回 hits 做贪心多样性重排，返回按选择顺序排列的前 k 条新切片。
//
//	score(d|S) = rel(d) - alpha * max_{s in S} cos(d,s)
//	rel(d)     = BM25(d) / max(BM25)
//
// alpha=0 时退化为纯 BM25 排序（hits 通常已是 Search 的降序输出；
// 分数平局时保留输入中更靠前的文档）。alpha 越大，与已选结果越近的
// 文档被罚得越重。k<=0 或 k>=len(hits) 时返回全部。不修改输入切片。
//
// 典型用法（配合 DeduplicateNearDuplicates）：
//
//	deduped := DeduplicateNearDuplicates(hits, 0.85)
//	top := Diversify(deduped, 0.4, 10)
func Diversify(hits []model.Hit, alpha float64, k int) []model.Hit {
	n := len(hits)
	if n == 0 {
		return nil
	}
	if k <= 0 || k > n {
		k = n
	}
	maxBM25 := 0.0
	for _, h := range hits {
		if h.BM25 > maxBM25 {
			maxBM25 = h.BM25
		}
	}
	rel := make([]float64, n)
	for i, h := range hits {
		if maxBM25 > 0 {
			rel[i] = h.BM25 / maxBM25
		} else {
			rel[i] = 1
		}
	}
	sim := tfidfCosineMatrix(hits)
	chosen := make([]bool, n)
	penalty := make([]float64, n)
	out := make([]model.Hit, 0, k)
	for step := 0; step < k; step++ {
		best := -1
		bestScore := math.Inf(-1)
		for i := 0; i < n; i++ {
			if chosen[i] {
				continue
			}
			s := rel[i] - alpha*penalty[i]
			if s > bestScore { // 严格大于：平局保留最小下标（输入顺序）
				bestScore = s
				best = i
			}
		}
		chosen[best] = true
		out = append(out, hits[best])
		for i := 0; i < n; i++ {
			if !chosen[i] && sim[i][best] > penalty[i] {
				penalty[i] = sim[i][best]
			}
		}
	}
	return out
}

// DeduplicateNearDuplicates 按输入顺序贪心剔除近重复：
// 候选与任一已保留文档的 TF-IDF 余弦 >= threshold 即丢弃。
// 输入应按相关性降序（Search 的输出即是），保证每条转载谱系保留
// BM25 最高的代表稿。实验中转载↔原创余弦均值约 0.94，
// 跨视角原创间 ≤0.15，故 0.85 是合理的默认阈值。
func DeduplicateNearDuplicates(hits []model.Hit, threshold float64) []model.Hit {
	n := len(hits)
	if n == 0 {
		return nil
	}
	sim := tfidfCosineMatrix(hits)
	keptIdx := make([]int, 0, n)
	out := make([]model.Hit, 0, n)
	for i := 0; i < n; i++ {
		dup := false
		for _, j := range keptIdx {
			if sim[i][j] >= threshold {
				dup = true
				break
			}
		}
		if !dup {
			keptIdx = append(keptIdx, i)
			out = append(out, hits[i])
		}
	}
	return out
}
