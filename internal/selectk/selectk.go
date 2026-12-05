// Package selectk 把“检索块数（top-k）取多少”拆成三个可分别验算的量。
//
// 块数不是越大越好，是因为两个方向相反的作用叠加：
//   - 召回收益随块数增加但边际递减（饱和项）；
//   - 块间互相干扰按块数成对增长（C(k,2) 对，二次项）。
//
// 把拥挤度归一化成 [0,1) 的衰减因子后：
//
//	Accuracy(k) = GainCap·(1−e^(−k/κ))·e^(−λ·k(k−1)/2)
//
// 它的对数在 λ>0 时是凹的（饱和项取对数后凹，二次项取负后仍凹），
// 因此存在且只存在一个最优点：k→0 时收益也→0，k→∞ 时二次项压过饱和项。
// 这就是“5→20 涨、20→50 掉”能同时成立所需的中间规则。
//
// 注意：曲线是待标定的模型假设，不是本仓库实验测出来的结论；
// 本仓库能直接验算的只有 Budget() 给出的预算块数上界。
package selectk

import (
	"math"

	"goagent/internal/chunk"
	"goagent/internal/model"
)

// Stat 是一次预算实测。
//
// 三种数口径不同，块长不均时不应混用：
//   - KByAvg 是“预算除以平均块长”的估算；
//   - KByTrim 复刻 prompt.Trim 规则（放不下的跳过，继续试后面的）；
//   - KByPrefix 只数名次靠前的连续块，遇到第一个放不下即停，
//     这是“引用集中在前 k 块”时实际能用的块数。
type Stat struct {
	Candidates  int
	TotalTokens int
	AvgTokens   float64
	Budget      int
	KByAvg      int     // ⌊Budget/AvgTokens⌋
	KByTrim     int     // 与 prompt.Trim 的保留数一致
	KByPrefix   int     // 连续前缀
	Coverage    float64 // KByPrefix / Candidates
}

// Budget 用与 prompt.Trim 相同的 token 估计量量一遍预算。
// chunks 必须按名次（优先级）顺序传入。
func Budget(chunks []model.Chunk, budget int) Stat {
	s := Stat{Candidates: len(chunks), Budget: budget}
	if len(chunks) == 0 || budget <= 0 {
		return s
	}
	used := 0
	open := true
	for _, c := range chunks {
		n := chunk.EstimateTokens(c.Text)
		s.TotalTokens += n
		if used+n <= budget {
			// Trim 对放不下的块是跳过而非中断，这里也照做。
			used += n
			s.KByTrim++
			if open {
				s.KByPrefix++
			}
		} else {
			open = false
		}
	}
	n := float64(len(chunks))
	s.AvgTokens = float64(s.TotalTokens) / n
	if s.AvgTokens == 0 {
		s.KByAvg = len(chunks)
	} else {
		k := int(math.Floor(float64(budget) / s.AvgTokens))
		if k > len(chunks) {
			k = len(chunks)
		}
		s.KByAvg = k
	}
	s.Coverage = float64(s.KByPrefix) / n
	return s
}

// Curve 是“饱和收益 × 拥挤衰减”的块数-准确率曲线。
// GainCap 是收益上界，GainScale（κ）越大到达上界越慢，
// CrowdRate（λ）是两两干扰强度，取 0 时退化为只涨不跌。
type Curve struct {
	GainCap   float64
	GainScale float64
	CrowdRate float64
}

// Valid 报告参数是否可算。
func (c Curve) Valid() bool {
	return c.GainCap > 0 && c.GainScale > 0 && c.CrowdRate >= 0
}

// AccuracyAt 返回块数为 k 时的模型准确率。
func (c Curve) AccuracyAt(k int) float64 {
	if k <= 0 || !c.Valid() {
		return 0
	}
	kf := float64(k)
	gain := c.GainCap * (1 - math.Exp(-kf/c.GainScale))
	crowd := math.Exp(-c.CrowdRate * kf * (kf - 1) / 2)
	return gain * crowd
}

// OptimalK 在 [1, maxK] 内取曲线最大值；并列时取更小的块数。
// maxK 通常来自可行的预算上界，因此返回值是“可行区间内的最优点”。
func (c Curve) OptimalK(maxK int) int {
	if maxK <= 0 || !c.Valid() {
		return 0
	}
	bestK, bestA := 1, c.AccuracyAt(1)
	for k := 2; k <= maxK; k++ {
		if a := c.AccuracyAt(k); a > bestA {
			bestK, bestA = k, a
		}
	}
	return bestK
}

// Cite 是引用集中度。HHI（Σp²）会随块数机械下降，完全均匀时为 1/k，
// 所以跨不同 k 比较时不能直接看 HHI；看 Excess（相对均匀分布的超出量，
// 0 表示完全均匀）或 NEff（有效引用块数，均匀时等于块数）。
type Cite struct {
	Blocks int
	HHI    float64
	NEff   float64
	Excess float64
}

// Concentration 统计引用块 id 的频次并返回集中度。
func Concentration(ids []string) Cite {
	counts := make(map[string]int, len(ids))
	n := 0
	for _, id := range ids {
		if id == "" {
			continue
		}
		counts[id]++
		n++
	}
	if n == 0 {
		return Cite{}
	}
	var hhi float64
	for _, v := range counts {
		p := float64(v) / float64(n)
		hhi += p * p
	}
	k := len(counts)
	c := Cite{Blocks: k, HHI: hhi, NEff: 1 / hhi}
	if k > 1 {
		c.Excess = (float64(k)*hhi - 1) / float64(k-1)
	}
	return c
}

// Limits 是 (块数 k, 单块 token 数 L) 可行区域的硬约束。
//
// 预算给 L 上界：k·L ≤ B，即 L ≤ B/k；最小语义单元给 L 下界：L ≥ Lmin。
// 于是 k ≤ ⌊B/Lmin⌋，同时 k 不能超过文档最多能切出的块数。
// 文档长度只通过“最多切出多少块”约束 k；固定预算下真正随文档变长而收窄的，
// 是覆盖率 k·L/T（见 CoverageAt），不是 k 的矩形上界。
type Limits struct {
	Budget        int
	MinUnitTokens int // Lmin
	DocTokens     int // T
}

// KBounds 返回 k 的可行区间；不可行时返回 (0, 0)。
func (l Limits) KBounds() (kmin, kmax int) {
	if l.Budget <= 0 || l.MinUnitTokens <= 0 {
		return 0, 0
	}
	hi := l.Budget / l.MinUnitTokens
	if l.DocTokens > 0 {
		if n := l.DocTokens / l.MinUnitTokens; n < hi {
			hi = n
		}
	}
	if hi < 1 {
		return 0, 0
	}
	return 1, hi
}

// LBounds 返回给定 k 时 L 的可行区间；为空时返回 (0, 0)。
func (l Limits) LBounds(k int) (lmin, lmax float64) {
	if k <= 0 || l.MinUnitTokens <= 0 || l.Budget <= 0 {
		return 0, 0
	}
	hi := float64(l.Budget) / float64(k)
	if hi < float64(l.MinUnitTokens) {
		return 0, 0
	}
	return float64(l.MinUnitTokens), hi
}

// CoverageAt 返回 k 块、单块 L token 时覆盖的文档比例 k·L/T。
func (l Limits) CoverageAt(k int, avgTokens float64) float64 {
	if k <= 0 || avgTokens <= 0 || l.DocTokens <= 0 {
		return 0
	}
	return float64(k) * avgTokens / float64(l.DocTokens)
}
