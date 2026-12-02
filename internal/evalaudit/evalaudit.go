// Package evalaudit 量化评测集错标对指标的影响，并给出复核与过滤方案。
//
// 模型假设：二分类评测（如答案对/错），干净标签下模型准确率为 A0；
// 每个样本以概率 p 被错标（二分类下错标即标签取反）。
// 错标与模型预测独立。此时
//
//	A' = (1-p)A0 + p(1-A0) = A0 + p(1-2A0)
//	偏移 Δ = A0 - A' = (2A0-1)p
//
// 偏移与错标率 p 成正比；在期望意义上与样本量 n 无关。
// 小样本的放大发生在观测层：固定绝对错标条数 k 时，折算错标率 k/n ∝ 1/n；
// 指标本身的抽样标准差 ∝ 1/√n。
package evalaudit

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
)

// Config 是一组审计参数。
type Config struct {
	N              int     // 样本量
	P              float64 // 错标率
	A0             float64 // 干净标签下的准确率
	CostPerItemMin float64 // 单条复核成本（分钟）
	Trials         int     // 蒙特卡洛次数
	Seed           int64
}

// DefaultConfig 给出示例参数：干净准确率 0.80，单条复核 30 秒。
func DefaultConfig(n int, p float64) Config {
	return Config{
		N:              n,
		P:              p,
		A0:             0.80,
		CostPerItemMin: 0.5,
		Trials:         2000,
		Seed:           int64(n*1000) + int64(math.Round(p*1000)),
	}
}

// Signal 是一条可交叉验证的噪声信号，对应一条过滤条件。
// TPR/FPR 是示例先验：真实数据上应在双标子集或既有裁决记录上估计。
type Signal struct {
	ID         string
	Name       string
	CrossCheck string
	TPR        float64 // 错标样本命中该信号的概率
	FPR        float64 // 干净样本误报该信号的概率
}

// Signals 是本例中可交叉验证的信号集合。
// 每个信号都有两套独立计算方式，只有两套一致才置位；
// 条件数等于信号数，不为任何不可交叉验证的信号额外加条件。
var Signals = []Signal{
	{
		ID:         "C1",
		Name:       "重复项标签冲突",
		CrossCheck: "精确哈希匹配 + 近重复 Jaccard≥0.9 两法一致",
		TPR:        0.45,
		FPR:        0.004,
	},
	{
		ID:         "C2",
		Name:       "双标分歧",
		CrossCheck: "原始分歧 + 复核裁决/κ 两法一致",
		TPR:        0.40,
		FPR:        0.003,
	},
	{
		ID:         "C3",
		Name:       "高置信模型-标签矛盾",
		CrossCheck: "两个模型种子/版本均高置信且预测与标签相反（两法一致）",
		TPR:        0.35,
		FPR:        0.006,
	},
	{
		ID:         "C4",
		Name:       "引用支撑矛盾",
		CrossCheck: "BM25 与重排检索均找不到支撑片段（两法一致）",
		TPR:        0.30,
		FPR:        0.005,
	},
}

// UnionRecall 返回“任一条件命中”的召回率。
func UnionRecall() float64 {
	free := 1.0
	for _, s := range Signals {
		free *= 1 - s.TPR
	}
	return 1 - free
}

// UnionFPR 返回“任一条件命中”的误报率（假设各信号独立）。
func UnionFPR() float64 {
	free := 1.0
	for _, s := range Signals {
		free *= 1 - s.FPR
	}
	return 1 - free
}

// AnalyticResult 是闭式解。
type AnalyticResult struct {
	N                 int
	P                 float64
	CleanAcc          float64
	MeasuredAcc       float64
	BiasDropPP        float64 // 期望偏移（百分点，正数表示指标被拉低）
	SDDropPP          float64 // 单次评测偏移的标准差（百分点）
	ExpectedMislabels float64
	// ThresholdP 是期望偏移超过 2 个百分点所需的最小错标率。
	ThresholdP float64
}

// Analytic 计算闭式解。
func Analytic(c Config) AnalyticResult {
	measured := c.A0 + c.P*(1-2*c.A0)
	thr := 0.0
	if c.A0 > 0.5 {
		thr = 2.0 / ((2*c.A0 - 1) * 100)
	}
	return AnalyticResult{
		N:                 c.N,
		P:                 c.P,
		CleanAcc:          c.A0,
		MeasuredAcc:       measured,
		BiasDropPP:        (c.A0 - measured) * 100,
		SDDropPP:          math.Sqrt(measured*(1-measured)/float64(c.N)) * 100,
		ExpectedMislabels: float64(c.N) * c.P,
		ThresholdP:        thr,
	}
}

// FixedCountBiasPP 是“固定 k 条错标”折算出的期望偏移。
// 小样本放大由此体现：同一个 k，n=200 与 n=5000 的错标率差 25 倍。
func FixedCountBiasPP(a0 float64, k, n int) float64 {
	if n <= 0 {
		return 0
	}
	p := float64(k) / float64(n)
	return (2*a0 - 1) * p * 100
}

// SampleForAtLeastOne 返回以 conf 置信度至少检出 1 条错标所需的抽样条数。
func SampleForAtLeastOne(p, conf float64) int {
	if p <= 0 || p >= 1 || conf <= 0 || conf >= 1 {
		return 0
	}
	return int(math.Ceil(math.Log(1-conf) / math.Log(1-p)))
}

// SampleForMargin 返回以 z 倍标准差把错标率估计到 ±margin 所需的抽样条数。
func SampleForMargin(p, margin, z float64) int {
	if p <= 0 || p >= 1 || margin <= 0 || z <= 0 {
		return 0
	}
	return int(math.Ceil(z * z * p * (1 - p) / (margin * margin)))
}

// ReviewRecord 是一次复核记录（均为多次模拟的均值）。
type ReviewRecord struct {
	Name      string
	Reviewed  float64 // 复核条数
	Found     float64 // 检出错标条数
	CostMin   float64 // 复核成本（分钟）
	Residual  float64 // 复核后仍残留的错标条数
	Precision float64
	Recall    float64
	FPRate    float64 // 干净样本中被误报并送审的比例
}

// GroupResult 是一组（n,p）的完整审计结果。
type GroupResult struct {
	Config          Config
	Analytic        AnalyticResult
	MeanDropPP      float64
	SDDropPP        float64
	Lo95PP          float64 // 单次评测偏移的 2.5% 分位
	Hi95PP          float64 // 单次评测偏移的 97.5% 分位
	POver2PP        float64 // 单次评测偏移超过 2 个百分点的概率
	MeanMislabels   float64
	SampleReq       int // 至少检出 1 条所需的抽样条数
	SampleMarginReq int // 错标率估计到 ±1pp 所需的抽样条数
	Full            ReviewRecord
	Sample          ReviewRecord
	AnyFilter       ReviewRecord
	StrictFilter    ReviewRecord
}

// Simulate 跑蒙特卡洛，并同时生成全量复核、抽样复核与条件过滤的记录。
func Simulate(c Config) GroupResult {
	if c.Trials <= 0 {
		c.Trials = 2000
	}
	rng := rand.New(rand.NewSource(c.Seed))
	ar := Analytic(c)

	sampleM := SampleForAtLeastOne(c.P, 0.95)
	if sampleM > c.N {
		sampleM = c.N
	}
	marginM := SampleForMargin(c.P, 0.01, 1.96)

	drops := make([]float64, 0, c.Trials)
	var dropSum, dropSq, kSum float64
	var over2 int
	var fullFound, sampleFound float64
	var anyFlagged, anyCaught, strictFlagged, strictCaught float64

	for t := 0; t < c.Trials; t++ {
		k, hit := 0, 0
		flagAnyN, caughtAnyN := 0, 0
		flagStrictN, caughtStrictN := 0, 0
		for i := 0; i < c.N; i++ {
			predOK := rng.Float64() < c.A0
			flip := rng.Float64() < c.P
			if flip {
				k++
			}
			// 二分类下错标等于取反：预测正确与错标同时发生时，计为错误。
			if predOK != flip {
				hit++
			}

			flags := 0
			for _, s := range Signals {
				pr := s.FPR
				if flip {
					pr = s.TPR
				}
				if rng.Float64() < pr {
					flags++
				}
			}
			if flags > 0 {
				flagAnyN++
				if flip {
					caughtAnyN++
				}
			}
			if flags >= 2 {
				flagStrictN++
				if flip {
					caughtStrictN++
				}
			}
		}

		acc := float64(hit) / float64(c.N)
		d := (c.A0 - acc) * 100
		drops = append(drops, d)
		dropSum += d
		dropSq += d * d
		kSum += float64(k)
		if d > 2 {
			over2++
		}

		// 全量复核：假设复核能找出全部错标。
		fullFound += float64(k)
		// 抽样复核：从 n 条中无放回抽 m 条。
		sampleFound += float64(hypergeometric(rng, c.N, k, sampleM))

		anyFlagged += float64(flagAnyN)
		anyCaught += float64(caughtAnyN)
		strictFlagged += float64(flagStrictN)
		strictCaught += float64(caughtStrictN)
	}

	trials := float64(c.Trials)
	meanDrop := dropSum / trials
	sd := 0.0
	if c.Trials > 1 {
		meanSq := dropSq / trials
		v := meanSq - meanDrop*meanDrop
		if v > 0 {
			sd = math.Sqrt(v * trials / (trials - 1))
		}
	}
	sort.Float64s(drops)
	lo := quantile(drops, 0.025)
	hi := quantile(drops, 0.975)
	meanK := kSum / trials

	full := ReviewRecord{
		Name:      "全量复核",
		Reviewed:  float64(c.N),
		Found:     fullFound / trials,
		CostMin:   float64(c.N) * c.CostPerItemMin,
		Residual:  meanK - fullFound/trials,
		Precision: 1,
		Recall:    1,
	}
	sample := ReviewRecord{
		Name:      "抽样复核",
		Reviewed:  float64(sampleM),
		Found:     sampleFound / trials,
		CostMin:   float64(sampleM) * c.CostPerItemMin,
		Residual:  meanK - sampleFound/trials,
		Precision: ratioOrZero(sampleFound/trials, float64(sampleM)),
		Recall:    ratioOrZero(sampleFound/trials, meanK),
	}
	anyF := ReviewRecord{
		Name:      "任一条件命中→复核",
		Reviewed:  anyFlagged / trials,
		Found:     anyCaught / trials,
		CostMin:   anyFlagged / trials * c.CostPerItemMin,
		Residual:  meanK - anyCaught/trials,
		Precision: ratioOrZero(anyCaught, anyFlagged),
		Recall:    ratioOrZero(anyCaught, kSum),
		FPRate:    ratioOrZero(anyFlagged-anyCaught, trials*float64(c.N)-kSum),
	}
	strictF := ReviewRecord{
		Name:      "≥2 条件命中→复核",
		Reviewed:  strictFlagged / trials,
		Found:     strictCaught / trials,
		CostMin:   strictFlagged / trials * c.CostPerItemMin,
		Residual:  meanK - strictCaught/trials,
		Precision: ratioOrZero(strictCaught, strictFlagged),
		Recall:    ratioOrZero(strictCaught, kSum),
		FPRate:    ratioOrZero(strictFlagged-strictCaught, trials*float64(c.N)-kSum),
	}

	return GroupResult{
		Config:          c,
		Analytic:        ar,
		MeanDropPP:      meanDrop,
		SDDropPP:        sd,
		Lo95PP:          lo,
		Hi95PP:          hi,
		POver2PP:        float64(over2) / trials,
		MeanMislabels:   meanK,
		SampleReq:       SampleForAtLeastOne(c.P, 0.95),
		SampleMarginReq: marginM,
		Full:            full,
		Sample:          sample,
		AnyFilter:       anyF,
		StrictFilter:    strictF,
	}
}

// ResidualRate 返回复核后的错标率（百分点）。
func (r ReviewRecord) ResidualRate(n int) float64 {
	if n <= 0 {
		return 0
	}
	return r.Residual / float64(n) * 100
}

func hypergeometric(rng *rand.Rand, n, k, m int) int {
	if m > n {
		m = n
	}
	remainN, remainK := n, k
	found := 0
	for i := 0; i < m; i++ {
		if remainK > 0 && rng.Float64() < float64(remainK)/float64(remainN) {
			found++
			remainK--
		}
		remainN--
	}
	return found
}

func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	pos := q * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	return sorted[lo] + (sorted[hi]-sorted[lo])*(pos-float64(lo))
}

func ratioOrZero(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// ConditionCount 返回条件数；它必须等于可交叉验证的信号数。
func ConditionCount() int { return len(Signals) }

// ValidateConditions 检查每个条件都绑定了一条带交叉验证说明的信号。
func ValidateConditions() error {
	if len(Signals) == 0 {
		return fmt.Errorf("没有可用条件")
	}
	seen := map[string]bool{}
	for _, s := range Signals {
		if s.ID == "" || s.Name == "" {
			return fmt.Errorf("条件缺少标识")
		}
		if s.CrossCheck == "" {
			return fmt.Errorf("条件 %s 没有交叉验证方式", s.ID)
		}
		if seen[s.ID] {
			return fmt.Errorf("条件 %s 重复", s.ID)
		}
		seen[s.ID] = true
		if s.TPR < 0 || s.TPR > 1 || s.FPR < 0 || s.FPR > 1 {
			return fmt.Errorf("条件 %s 的 TPR/FPR 越界", s.ID)
		}
	}
	return nil
}

func (r ReviewRecord) String() string {
	return fmt.Sprintf("%s: 复核 %.1f 条，检出 %.1f 条，成本 %.1f 分钟，残差 %.1f 条",
		r.Name, r.Reviewed, r.Found, r.CostMin, r.Residual)
}
