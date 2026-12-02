package grounding

import (
	"math"
	"regexp"
	"sort"
)

func regexpMust(pattern string) *regexp.Regexp { return regexp.MustCompile(pattern) }

// allDigits 返回字符串中所有 ASCII 数字字符（按出现顺序）。
func allDigits(s string) []byte {
	var out []byte
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			out = append(out, s[i])
		}
	}
	return out
}

// rankAverages 返回每个值的平均秩（1 起，并列取平均），用于 Spearman。
func rankAverages(x []float64) []float64 {
	n := len(x)
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return x[order[a]] < x[order[b]] })
	ranks := make([]float64, n)
	for lo := 0; lo < n; {
		hi := lo + 1
		for hi < n && x[order[hi]] == x[order[lo]] {
			hi++
		}
		avg := (float64(lo+1) + float64(hi)) / 2
		for k := lo; k < hi; k++ {
			ranks[order[k]] = avg
		}
		lo = hi
	}
	return ranks
}

// Pearson 相关系数；常量序列返回 0（无法定义协方差/方差比）。
func Pearson(x, y []float64) float64 {
	n := len(x)
	if n != len(y) || n == 0 {
		return 0
	}
	var mx, my float64
	for i := 0; i < n; i++ {
		mx += x[i]
		my += y[i]
	}
	mx /= float64(n)
	my /= float64(n)
	var sxx, syy, sxy float64
	for i := 0; i < n; i++ {
		dx := x[i] - mx
		dy := y[i] - my
		sxx += dx * dx
		syy += dy * dy
		sxy += dx * dy
	}
	if sxx == 0 || syy == 0 {
		return 0
	}
	return sxy / math.Sqrt(sxx*syy)
}

// Spearman 秩相关系数（带并列平均秩）。
func Spearman(x, y []float64) float64 {
	if len(x) < 2 || len(x) != len(y) {
		return 0
	}
	return Pearson(rankAverages(x), rankAverages(y))
}

// MonotoneIncreasing 报告序列是否非递减。
func MonotoneIncreasing(x []float64) bool {
	for i := 1; i < len(x); i++ {
		if x[i] < x[i-1] {
			return false
		}
	}
	return true
}

// MonotoneDecreasing 报告序列是否非递增。
func MonotoneDecreasing(x []float64) bool {
	for i := 1; i < len(x); i++ {
		if x[i] > x[i-1] {
			return false
		}
	}
	return true
}
