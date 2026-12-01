// Package cacheplan 量化“钉死前缀顺序”的缓存收益与召回代价。
//
// 口径：一次请求取容量 K 个块组成提示词。动态方案按分数重排，前缀每次不同，
// 前缀缓存无法命中；稳定方案把块的顺序钉死，取前 P 块作为可复用前缀，
// 其余 K-P 个槽位留给动态新块。
//
// 复用率用引用次数估计：R(P) = 前缀内块的引用次数 / 全部引用次数。
// 召回用同一窗口的引用次数做覆盖代理：线上基线取分数前 K（这里以引用次数
// 代理稳态分数），稳定方案的覆盖 = 前缀块 ∪ 按分数补足的前 K-P 块。
// L(P) = 1 - 覆盖 / 基线覆盖。新块挤占、分数漂移等无法从聚合引用次数中恢复，
// 故该损失是偏乐观的下界。
package cacheplan

import (
	"errors"
	"fmt"
	"sort"
)

// ErrBadSplit 表示块数据或切分参数非法。
var ErrBadSplit = errors.New("切分非法")

// Chunk 是一块可被引用的内容。
type Chunk struct {
	No        int    // 块号
	Text      string // 块文本
	Citations int    // 观测窗口内被引用次数
}

// Order 是稳定序的取法。
type Order string

const (
	OrderDoc  Order = "doc"  // 块号升序，天然稳定
	OrderHeat Order = "heat" // 引用次数降序，需冻结成快照才稳定
	OrderDyn  Order = "dyn"  // 线上动态序，仅用于基线展示
)

// Label 返回展示名。
func (o Order) Label() string {
	switch o {
	case OrderDoc:
		return "文档序"
	case OrderHeat:
		return "热度序快照"
	case OrderDyn:
		return "线上动态序"
	default:
		return string(o)
	}
}

// Result 是一组切分的统计结果。
type Result struct {
	Order           Order
	Prefix          int     // 前缀块数 P
	PrefixCitations int     // 前缀内引用次数
	Coverage        int     // 提示词覆盖的引用次数
	Reuse           float64 // 前缀复用率
	Recall          float64 // 引用覆盖召回率
	Loss            float64 // 相对线上基线的召回损失
	Headroom        int     // 留给动态新块的槽位 K-P
}

// Model 是一次分析所需的全部输入。
type Model struct {
	chunks    []Chunk
	capacity  int
	prefixCap int
	effK      int // 有效容量 min(K, 块数)
	total     int // 总引用次数
	baseline  int // 线上动态前 K 覆盖的引用次数
}

// New 校验输入并计算线上基线。
// capacity 是提示词可容纳的块数 K，prefixCap 是前缀长度上限。
func New(chunks []Chunk, capacity, prefixCap int) (*Model, error) {
	if len(chunks) == 0 {
		return nil, fmt.Errorf("%w: 没有块", ErrBadSplit)
	}
	if capacity <= 0 || prefixCap <= 0 {
		return nil, fmt.Errorf("%w: capacity=%d prefixCap=%d", ErrBadSplit, capacity, prefixCap)
	}
	seen := map[int]bool{}
	total := 0
	for _, c := range chunks {
		if c.No <= 0 || seen[c.No] {
			return nil, fmt.Errorf("%w: 块号 %d 非法或重复", ErrBadSplit, c.No)
		}
		if c.Citations < 0 {
			return nil, fmt.Errorf("%w: 块 %d 引用次数为负", ErrBadSplit, c.No)
		}
		seen[c.No] = true
		total += c.Citations
	}
	if total == 0 {
		return nil, fmt.Errorf("%w: 引用次数全为 0，无法估复用率", ErrBadSplit)
	}
	m := &Model{
		chunks:    append([]Chunk(nil), chunks...),
		capacity:  capacity,
		prefixCap: prefixCap,
		effK:      min(capacity, len(chunks)),
		total:     total,
	}
	heat := m.ordered(OrderHeat)
	m.baseline = citations(heat[:m.effK])
	return m, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func citations(cs []Chunk) int {
	n := 0
	for _, c := range cs {
		n += c.Citations
	}
	return n
}

// ordered 返回钉死顺序下的块排列。热度序并列时按块号稳定排序。
func (m *Model) ordered(o Order) []Chunk {
	out := append([]Chunk(nil), m.chunks...)
	switch o {
	case OrderHeat:
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Citations != out[j].Citations {
				return out[i].Citations > out[j].Citations
			}
			return out[i].No < out[j].No
		})
	default:
		sort.Slice(out, func(i, j int) bool { return out[i].No < out[j].No })
	}
	return out
}

// FeasiblePrefixes 圈定可用前缀切分：P 从 1 到 min(块数, 容量, 前缀上限)。
func (m *Model) FeasiblePrefixes() []int {
	hi := min(m.effK, m.prefixCap)
	out := make([]int, hi)
	for i := range out {
		out[i] = i + 1
	}
	return out
}

// Valid 判断 (顺序, P) 是否落在可用集合内。
func (m *Model) Valid(o Order, p int) error {
	if o != OrderDoc && o != OrderHeat {
		return fmt.Errorf("%w: 未知稳定序 %q", ErrBadSplit, o)
	}
	if p < 1 || p > m.prefixCap || p > m.effK {
		return fmt.Errorf("%w: P=%d 不在可用集合内", ErrBadSplit, p)
	}
	return nil
}

// Analyze 统计一种稳定序在 P 块前缀下的复用与召回。
func (m *Model) Analyze(o Order, p int) (Result, error) {
	if err := m.Valid(o, p); err != nil {
		return Result{}, err
	}
	ordered := m.ordered(o)
	prefix := ordered[:p]
	prefCit := citations(prefix)
	pinned := map[int]bool{}
	for _, c := range prefix {
		pinned[c.No] = true
	}
	slots := m.effK - p
	fill := 0
	for _, c := range m.ordered(OrderHeat) {
		if slots == 0 {
			break
		}
		if pinned[c.No] {
			continue
		}
		fill += c.Citations
		slots--
	}
	cov := prefCit + fill
	r := Result{
		Order:           o,
		Prefix:          p,
		PrefixCitations: prefCit,
		Coverage:        cov,
		Reuse:           float64(prefCit) / float64(m.total),
		Recall:          float64(cov) / float64(m.total),
		Loss:            1 - float64(cov)/float64(m.baseline),
		Headroom:        m.effK - p,
	}
	if r.Loss < 0 {
		r.Loss = 0
	}
	return r, nil
}

// Online 返回动态排序的线上基线：前缀复用为 0，无召回损失。
func (m *Model) Online() Result {
	return Result{
		Order:    OrderDyn,
		Prefix:   0,
		Coverage: m.baseline,
		Recall:   float64(m.baseline) / float64(m.total),
		Loss:     0,
		Headroom: m.effK,
	}
}

// Frontier 返回该稳定序下所有可用 P 的结果。
func (m *Model) Frontier(o Order) ([]Result, error) {
	out := make([]Result, 0, m.effK)
	for _, p := range m.FeasiblePrefixes() {
		r, err := m.Analyze(o, p)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// ReverseSolve 反解折中点：在复用率不低于 minReuse、召回损失不高于 maxLoss、
// 动态余量不少于 minHeadroom 的约束下，取复用率最大的可行 P。
// 无解时 ok=false，用于说明该稳定序下折中点不存在。
// 复用率随 P 单调增而召回损失未必单调，故整个可用集合都参与比较。
func (m *Model) ReverseSolve(o Order, minReuse, maxLoss float64, minHeadroom int) (Result, bool, error) {
	if minHeadroom < 0 {
		return Result{}, false, fmt.Errorf("%w: minHeadroom=%d", ErrBadSplit, minHeadroom)
	}
	best := Result{}
	ok := false
	for _, p := range m.FeasiblePrefixes() {
		r, err := m.Analyze(o, p)
		if err != nil {
			return Result{}, false, err
		}
		if r.Headroom < minHeadroom || r.Reuse < minReuse || r.Loss > maxLoss {
			continue
		}
		if !ok || r.Reuse > best.Reuse {
			best, ok = r, true
		}
	}
	return best, ok, nil
}

// Thresholds 是判定“复用不足”与“召回可接受”的默认线。
const (
	ReuseFloor = 0.40
	MaxLoss    = 0.10
)
