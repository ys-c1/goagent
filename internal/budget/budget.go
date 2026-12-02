// Package budget 量化工具描述静态开销、文档预算与选对率之间的取舍。
//
// 三个量：
//
//	S(n,r)   = n·L·(1-r)                        // 每轮固定携带的工具描述 token
//	doc(n,r) = 1 - F/C - S(n,r)/C               // 文档可占的上下文比例
//	p(n,r)   = 1 / (1 + (n-1)·e^(-L(1-r)/λ))    // 从 n 个工具里选对的概率
//
// n 是工具数，L 是每条描述原长，r 是精简比，C 是上下文预算，F 是系统提示、
// 问题与回答余量等固定开销。S 只由 n、r 决定，问题只影响动态文档量，因此
// 静态开销与问题复杂度无关，且随工具数线性增长。
//
// 选对率模型把「辨识度」写成正确工具相对每个竞争者的对数优势：
//
//	margin(n,r) = L(1-r)/λ - ln(n-1)
//	p           = logistic(margin)
//
// 每 token 贡献 1/λ nats 的辨识度；竞争者每多一个（n-1 变大），所需描述就按
// ln 增长。要求 p ≥ p_min 等价于 margin ≥ ln(p_min/(1-p_min))，反解即得
// 精简比上限。
package budget

import "math"

const (
	// 默认上下文 4800 token：12 个工具、每个 200 字描述正好占掉一半。
	DefaultCtxTokens = 4800.0
	// 固定开销 960 token，占 20%。
	DefaultFixedTokens = 960.0
	// 单个工具描述原长；中文一字一 token，故 200 字即 200 token。
	DefaultDescTokens = 200.0
	// 文档占比目标。
	DefaultTargetDocShare = 0.40
	// 选对率下限。
	DefaultMinAccuracy = 0.90
)

// Model 是预算模型的一组参数。零值不可用，请用 Default。
type Model struct {
	CtxTokens      float64 // C
	FixedTokens    float64 // F
	DescTokens     float64 // L
	TargetDocShare float64 // t
	MinAccuracy    float64 // p_min
	Lambda         float64 // λ：每 token 的辨识度尺度
}

// Default 返回按题设标定的模型。
//
// λ 取 150/ln(99)：12 个工具、90% 选对率时，最短描述恰为 150 token，
// 对应 r_max = 0.25。这样 12 工具的可精简区间正好卡在预算要求附近。
func Default() Model {
	return Model{
		CtxTokens:      DefaultCtxTokens,
		FixedTokens:    DefaultFixedTokens,
		DescTokens:     DefaultDescTokens,
		TargetDocShare: DefaultTargetDocShare,
		MinAccuracy:    DefaultMinAccuracy,
		Lambda:         150 / math.Log(99),
	}
}

// FixedShare 是固定开销占上下文的比例。
func (m Model) FixedShare() float64 { return m.FixedTokens / m.CtxTokens }

// StaticTokens 是每轮都要携带的工具描述 token 总数。
// 它只由工具数 n 和精简比 r 决定，与问题内容无关。
func (m Model) StaticTokens(n int, r float64) float64 {
	if n <= 0 {
		return 0
	}
	return float64(n) * m.DescTokens * (1 - r)
}

// StaticShare 是工具描述占上下文的比例。
func (m Model) StaticShare(n int, r float64) float64 {
	return m.StaticTokens(n, r) / m.CtxTokens
}

// DocShare 是留给文档的上下文比例。
func (m Model) DocShare(n int, r float64) float64 {
	return 1 - m.FixedShare() - m.StaticShare(n, r)
}

// DocDeviationPP 是文档占比相对目标值的偏差，单位为百分点。
func (m Model) DocDeviationPP(n int, r float64) float64 {
	return (m.DocShare(n, r) - m.TargetDocShare) * 100
}

// DescTokensAt 是精简后单条描述的长度。
func (m Model) DescTokensAt(r float64) float64 { return m.DescTokens * (1 - r) }

// Split 把一轮上下文拆成静态工具块与动态部分（问题、检索文档等）。
// 动态部分可以随问题复杂度变化，静态部分不变。
func (m Model) Split(n int, r, dynamicTokens float64) (static, dynamic float64) {
	return m.StaticTokens(n, r), dynamicTokens
}

// Margin 是辨识度：正确工具相对每个竞争者的对数优势（nats）。
// n≤1 时没有竞争者，视为无穷大。
func (m Model) Margin(n int, r float64) float64 {
	if n <= 1 {
		return math.Inf(1)
	}
	return m.DescTokens*(1-r)/m.Lambda - math.Log(float64(n-1))
}

// Accuracy 是从 n 个工具里选对的概率。
func (m Model) Accuracy(n int, r float64) float64 {
	if n <= 1 {
		return 1
	}
	ell := m.DescTokens * (1 - r)
	return 1 / (1 + float64(n-1)*math.Exp(-ell/m.Lambda))
}

// MinDescTokens 是达到选对率下限所需的最短单条描述。
func (m Model) MinDescTokens(n int) float64 {
	if n <= 1 {
		return 0
	}
	p := m.MinAccuracy
	return m.Lambda * (math.Log(p/(1-p)) + math.Log(float64(n-1)))
}

// RMax 是辨识度约束允许的最大精简比（描述再短就选不对了）。
// 工具越多，这个上限越低；n≤1 时无约束。
func (m Model) RMax(n int) float64 {
	if n <= 1 {
		return 1
	}
	return 1 - m.MinDescTokens(n)/m.DescTokens
}

// RMin 是为达到文档占比目标所需的最小精简比。
// 工具少于约 10 个时，r=0 已达标，返回 0。
func (m Model) RMin(n int) float64 {
	if n <= 0 {
		return 1
	}
	need := m.CtxTokens * (1 - m.FixedShare() - m.TargetDocShare)
	return math.Max(0, 1-need/(float64(n)*m.DescTokens))
}

// Range 返回同时满足预算与辨识度的精简比区间 [lo, hi]。
// ok 为 false 表示两个约束打架，无可行解。
func (m Model) Range(n int) (lo, hi float64, ok bool) {
	lo = m.RMin(n)
	hi = math.Min(1, m.RMax(n))
	return lo, hi, lo <= hi
}

// Pick 返回可行区间内选对率最高的精简比（即下界）；
// 无可行解时 ok 为 false。
func (m Model) Pick(n int) (r float64, ok bool) {
	lo, _, ok := m.Range(n)
	return lo, ok
}

// MeetsDocShare 判断文档占比是否达标。
func (m Model) MeetsDocShare(n int, r float64) bool {
	return m.DocShare(n, r) >= m.TargetDocShare-1e-9
}

// MeetsAccuracy 判断选对率是否达标。
func (m Model) MeetsAccuracy(n int, r float64) bool {
	return m.Accuracy(n, r) >= m.MinAccuracy-1e-9
}

// Pass 判断预算与辨识度是否同时达标。
func (m Model) Pass(n int, r float64) bool {
	return m.MeetsDocShare(n, r) && m.MeetsAccuracy(n, r)
}
