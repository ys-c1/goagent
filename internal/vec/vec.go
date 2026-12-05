// Package vec 提供轻量 TF-IDF 稀疏向量与余弦相似度，
// 用于在不引入外部嵌入服务的前提下刻画"块向量是否接近"。
// 切词复用 retrieve.Terms，和线上 BM25 保持同一套 token 口径。
package vec

import (
	"math"
	"sort"

	"goagent/internal/retrieve"
)

// Sparse 是一个 TF-IDF 稀疏向量：termID -> 权重。
type Sparse map[int]float64

// Model 是基于训练语料拟合的 TF-IDF 模型（idf 表 + 词表）。
type Model struct {
	termID map[string]int
	idf    []float64
	n      int
}

// Fit 用一组文档拟合 idf。
func Fit(docs []string) *Model {
	termID := map[string]int{}
	df := []int{}
	for _, d := range docs {
		seen := map[int]bool{}
		for _, t := range retrieve.Terms(d) {
			id, ok := termID[t]
			if !ok {
				id = len(termID)
				termID[t] = id
				df = append(df, 0)
			}
			if !seen[id] {
				seen[id] = true
				df[id]++
			}
		}
	}
	n := len(docs)
	idf := make([]float64, len(df))
	for i, f := range df {
		// 与 BM25 同款平滑 idf。
		idf[i] = math.Log(1 + (float64(n)-float64(f)+0.5)/(float64(f)+0.5))
	}
	return &Model{termID: termID, idf: idf, n: n}
}

// Vec 把一段文本编码为 L2 归一化的 TF-IDF 稀疏向量。
func (m *Model) Vec(text string) Sparse {
	tf := map[int]float64{}
	for _, t := range retrieve.Terms(text) {
		if id, ok := m.termID[t]; ok {
			tf[id]++
		}
	}
	v := Sparse{}
	var norm float64
	for id, f := range tf {
		w := (1 + math.Log(f)) * m.idf[id]
		v[id] = w
		norm += w * w
	}
	if norm > 0 {
		norm = math.Sqrt(norm)
		for id := range v {
			v[id] /= norm
		}
	}
	return v
}

// Cosine 计算两个 L2 归一化稀疏向量的余弦（即点积）。
func Cosine(a, b Sparse) float64 {
	if len(a) > len(b) {
		a, b = b, a
	}
	var s float64
	for id, wa := range a {
		if wb, ok := b[id]; ok {
			s += wa * wb
		}
	}
	return s
}

// Pair 是一对块的相似度结果。
type Pair struct {
	A, B string
	Sim  float64
}

// CrossTypeSimilarity 计算同主题下"不同类型块两两"的平均余弦，
// 作为该语料的经验同质度；返回均值与全部 pair。
func CrossTypeSimilarity(m *Model, texts map[string]string, groups map[string][]string) (float64, []Pair) {
	vectors := map[string]Sparse{}
	for key, text := range texts {
		vectors[key] = m.Vec(text)
	}
	var sum float64
	var pairs []Pair
	for _, keys := range groups {
		for i := 0; i < len(keys); i++ {
			for j := i + 1; j < len(keys); j++ {
				sim := Cosine(vectors[keys[i]], vectors[keys[j]])
				sum += sim
				pairs = append(pairs, Pair{A: keys[i], B: keys[j], Sim: sim})
			}
		}
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].Sim > pairs[j].Sim })
	if len(pairs) == 0 {
		return 0, pairs
	}
	return sum / float64(len(pairs)), pairs
}
