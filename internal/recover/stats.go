package recover

import (
	"math"
	"sort"
)

// Stats 是一组样本的汇总（均值/分位数/极值）。
type Stats struct {
	N    int     `json:"n"`
	Mean float64 `json:"mean"`
	P50  float64 `json:"p50"`
	P90  float64 `json:"p90"`
	P95  float64 `json:"p95"`
	P99  float64 `json:"p99"`
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
	Sum  float64 `json:"sum"`
}

// Summarize 计算样本汇总；空切片返回零值。
func Summarize(xs []float64) Stats {
	st := Stats{N: len(xs)}
	if len(xs) == 0 {
		return st
	}
	sorted := append([]float64(nil), xs...)
	sort.Float64s(sorted)
	for _, x := range xs {
		st.Sum += x
	}
	st.Mean = st.Sum / float64(len(xs))
	st.Min = sorted[0]
	st.Max = sorted[len(sorted)-1]
	st.P50 = quantileSorted(sorted, 0.50)
	st.P90 = quantileSorted(sorted, 0.90)
	st.P95 = quantileSorted(sorted, 0.95)
	st.P99 = quantileSorted(sorted, 0.99)
	return st
}

// SummarizeInt 是整型样本的便捷入口。
func SummarizeInt(xs []int) Stats {
	f := make([]float64, len(xs))
	for i, x := range xs {
		f[i] = float64(x)
	}
	return Summarize(f)
}

func quantileSorted(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	// 最近秩法（与实验台其它语言实现口径一致，可复现）。
	idx := int(math.Ceil(q*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

// Rate 把成功数/总数格式化为 [0,1] 比率。
func Rate(ok, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(ok) / float64(total)
}
