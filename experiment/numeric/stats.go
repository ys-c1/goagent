package numeric

import "sort"

// Spearman 返回两个等长序列的斯皮尔曼秩相关系数，并列名次取平均秩。
// 实验只有 3 个条件，系数用于标注趋势方向与强度，不做显著性推断。
func Spearman(x, y []float64) float64 {
	if len(x) != len(y) || len(x) < 2 {
		return 0
	}
	rx := ranks(x)
	ry := ranks(y)
	var sum float64
	for i := range rx {
		d := rx[i] - ry[i]
		sum += d * d
	}
	n := float64(len(x))
	return 1 - 6*sum/(n*(n*n-1))
}

// ranks 计算（含并列平均秩的）秩，秩从 1 开始。
func ranks(v []float64) []float64 {
	n := len(v)
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return v[idx[a]] < v[idx[b]] })
	out := make([]float64, n)
	for i := 0; i < n; {
		j := i + 1
		for j < n && v[idx[j]] == v[idx[i]] {
			j++
		}
		// [i,j) 并列，平均秩
		avg := (float64(i+1) + float64(j)) / 2
		for k := i; k < j; k++ {
			out[idx[k]] = avg
		}
		i = j
	}
	return out
}
