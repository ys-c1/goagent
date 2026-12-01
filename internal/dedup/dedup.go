// Package dedup 用字符二元组多重集 Dice 重叠率判定近重复，并按阈值图聚类去重。
//
// 形式化：对两块文本 A、B，先做归一化（小写拉丁字母、剔除空白与标点，
// 仅保留文字/数字等表意字符），得到字符序列 N(A)、N(B)；
// 取相邻字符二元组的多重集 B(A)、B(B)，定义字符重叠率
//
//	ov(A,B) = 2 * Σ_g min(cnt_A(g), cnt_B(g)) / (|B(A)| + |B(B)|)
//
// ov∈[0,1]：逐字相同为 1，无公共二元组为 0。给定阈值 τ，ov(A,B)≥τ
// 即认为两块“实为一体”，在阈值图上连边并用并查集求连通分量，
// 每个近重复簇只保留相关性排序最靠前的一块作为代表。
package dedup

import (
	"sort"
	"strings"
	"unicode"

	"goagent/internal/model"
)

// Normalize 把原文归一为参与重叠率计算的字符序列：
// 拉丁字母小写化，剔除空白、标点与符号；中文汉字、数字、字母保留。
func Normalize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// bigramCounts 返回归一化序列中相邻字符二元组的出现次数（多重集）。
func bigramCounts(norm string) map[string]int {
	r := []rune(norm)
	m := make(map[string]int, max1(len(r)-1))
	for i := 0; i+1 < len(r); i++ {
		m[string(r[i:i+2])]++
	}
	return m
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

func multisetSize(m map[string]int) int {
	n := 0
	for _, c := range m {
		n += c
	}
	return n
}

// Overlap 返回两块文本的字符重叠率（二元组多重集 Dice 系数），取值 [0,1]。
// 两块都归一化为空时视为完全相同（1）；仅一块为空时为 0。
func Overlap(a, b string) float64 {
	ga := bigramCounts(Normalize(a))
	gb := bigramCounts(Normalize(b))
	sa, sb := multisetSize(ga), multisetSize(gb)
	if sa == 0 || sb == 0 {
		if sa == 0 && sb == 0 {
			return 1
		}
		return 0
	}
	// 遍历较小的多重集。
	if len(ga) > len(gb) {
		ga, gb = gb, ga
		sa, sb = sb, sa
	}
	inter := 0
	for g, ca := range ga {
		if cb := gb[g]; cb > 0 {
			if ca < cb {
				inter += ca
			} else {
				inter += cb
			}
		}
	}
	return 2 * float64(inter) / float64(sa+sb)
}

// PairScore 是一对块的重叠率记录。
type PairScore struct {
	I     int     `json:"i"`
	J     int     `json:"j"`
	Score float64 `json:"score"`
}

// Pairwise 返回所有 i<j 块对的重叠率（按下标顺序）。
func Pairwise(texts []string) []PairScore {
	out := make([]PairScore, 0, len(texts)*(len(texts)-1)/2)
	for i := 0; i < len(texts); i++ {
		for j := i + 1; j < len(texts); j++ {
			out = append(out, PairScore{I: i, J: j, Score: Overlap(texts[i], texts[j])})
		}
	}
	return out
}

// Cluster 是一个近重复簇：Members 为输入切片下标（升序），
// Representative 为保留块的下标（相关性排序下最靠前，即最小下标）。
type Cluster struct {
	Members        []int `json:"members"`
	Representative int   `json:"representative"`
}

// UnionFind 是阈值图连通分量用的并查集。
type UnionFind struct {
	parent []int
	size   []int
}

// NewUnionFind 创建 n 个元素的并查集。
func NewUnionFind(n int) *UnionFind {
	u := &UnionFind{parent: make([]int, n), size: make([]int, n)}
	for i := range u.parent {
		u.parent[i] = i
		u.size[i] = 1
	}
	return u
}

// Find 带路径压缩的根查找。
func (u *UnionFind) Find(x int) int {
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]]
		x = u.parent[x]
	}
	return x
}

// Union 合并两个元素所属集合。
func (u *UnionFind) Union(a, b int) {
	ra, rb := u.Find(a), u.Find(b)
	if ra == rb {
		return
	}
	if u.size[ra] < u.size[rb] {
		ra, rb = rb, ra
	}
	u.parent[rb] = ra
	u.size[ra] += u.size[rb]
}

// Groups 按 threshold 对 texts 做阈值图聚类：ov(i,j)≥threshold 连边。
// 返回每个簇的成员下标（升序），簇按最小下标升序排列；
// threshold≤0 时关闭去重，每块单独成簇。
func Groups(texts []string, threshold float64) [][]int {
	n := len(texts)
	if n == 0 {
		return nil
	}
	uf := NewUnionFind(n)
	if threshold > 0 {
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				if Overlap(texts[i], texts[j]) >= threshold {
					uf.Union(i, j)
				}
			}
		}
	}
	rootToMembers := map[int][]int{}
	for i := 0; i < n; i++ {
		r := uf.Find(i)
		rootToMembers[r] = append(rootToMembers[r], i)
	}
	groups := make([][]int, 0, len(rootToMembers))
	for _, m := range rootToMembers {
		sort.Ints(m)
		groups = append(groups, m)
	}
	sort.Slice(groups, func(a, b int) bool { return groups[a][0] < groups[b][0] })
	return groups
}

// DedupHits 对按相关性降序排列的 hits 做近重复去重：
// 每个阈值簇保留下标最小（排序最靠前）的代表，其余计入 removed；
// 返回的 kept 保持原顺序。clusters 只包含大小≥2 的真实近重复簇。
func DedupHits(hits []model.Hit, threshold float64) (kept []model.Hit, removed []model.Hit, clusters []Cluster) {
	texts := make([]string, len(hits))
	for i, h := range hits {
		texts[i] = h.Chunk.Text
	}
	groups := Groups(texts, threshold)
	representative := make(map[int]bool, len(hits))
	for _, g := range groups {
		rep := g[0] // hits 已按相关性排序，最小下标即最优代表
		representative[rep] = true
		if len(g) >= 2 {
			clusters = append(clusters, Cluster{Members: append([]int(nil), g...), Representative: rep})
		}
	}
	for i, h := range hits {
		if representative[i] {
			kept = append(kept, h)
		} else {
			removed = append(removed, h)
		}
	}
	return kept, removed, clusters
}
