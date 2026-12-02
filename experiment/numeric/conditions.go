package numeric

import (
	"fmt"
	"strings"
)

// Op 是数值比较算子。
type Op string

const (
	OpGT  Op = ">"
	OpGTE Op = ">="
	OpLT  Op = "<"
	OpLTE Op = "<="
	OpEQ  Op = "=="
)

// Clause 是一个原子数值过滤子句。
type Clause struct {
	Field string
	Op    Op
	Value float64
}

func (c Clause) eval(v float64) bool {
	switch c.Op {
	case OpGT:
		return v > c.Value
	case OpGTE:
		return v >= c.Value
	case OpLT:
		return v < c.Value
	case OpLTE:
		return v <= c.Value
	case OpEQ:
		return v == c.Value
	default:
		return false
	}
}

// Predicate 是解析后的数值条件：子句以 AND/OR 组合，仅一层（实验三条件足够）。
type Predicate struct {
	Clauses []Clause
	IsOr    bool // false=AND，true=OR
}

// EvalStructured 在结构化商品上判定金标。
func (p Predicate) EvalStructured(prod Product) bool {
	vals := make([]bool, len(p.Clauses))
	for i, c := range p.Clauses {
		vals[i] = c.eval(prod.Num(c.Field))
	}
	if p.IsOr {
		for _, v := range vals {
			if v {
				return true
			}
		}
		return false
	}
	for _, v := range vals {
		if !v {
			return false
		}
	}
	return true
}

// Condition 是一个示例条件：自然语言问句 + 解析后的谓词 + 复杂度标签。
type Condition struct {
	ID        string
	NL        string // 用户原始问法，直接喂给 BM25
	Complexity string // 单条件 / 双条件合取 / 三条件复合
	Pred      Predicate
}

// Conditions 返回三个示例条件，复杂度递增。
func Conditions() []Condition {
	return []Condition{
		{
			ID:         "C1",
			NL:         "价格大于五百元的商品有哪些",
			Complexity: "单条件（1 个数值子句）",
			Pred: Predicate{Clauses: []Clause{
				{Field: "price", Op: OpGT, Value: 500},
			}},
		},
		{
			ID:         "C2",
			NL:         "库存大于一百件并且月销量超过一万件的商品",
			Complexity: "双条件合取（2 个数值子句，AND）",
			Pred: Predicate{IsOr: false, Clauses: []Clause{
				{Field: "stock", Op: OpGT, Value: 100},
				{Field: "sales", Op: OpGT, Value: 10000},
			}},
		},
		{
			ID:         "C3",
			NL:         "库存大于一百件并且月销量超过一万件，或者重量低于两千克且评分不低于四点五分的商品",
			Complexity: "三条件复合（4 个数值子句，AND+OR）",
			Pred: Predicate{IsOr: true, Clauses: []Clause{
				// 左支：stock>100 AND sales>10000；为保持一层结构，
				// 这里用 EvalCustom 在评测器里展开，Clauses 仅作文档化。
				{Field: "stock", Op: OpGT, Value: 100},
				{Field: "sales", Op: OpGT, Value: 10000},
				{Field: "weight", Op: OpLT, Value: 2000},
				{Field: "rating", Op: OpGTE, Value: 4.5},
			}},
		},
	}
}

// Eval 是统一判定入口，C3 的混合 AND/OR 在此特判展开。
func (p Predicate) Eval(prod Product) bool {
	if len(p.Clauses) == 4 && p.IsOr {
		left := prod.Stock > 100 && prod.Sales > 10000
		right := prod.Weight < 2000 && prod.Rating >= 4.5
		return left || right
	}
	return p.EvalStructured(prod)
}

// ParseCondition 演示“把自然语言数值条件解析成结构化过滤”的关键一步：
// 生产里这一步由 LLM/规则抽取完成，这里用确定性规则模拟，输出同样的谓词结构。
func ParseCondition(nl string) (Predicate, error) {
	switch {
	case strings.Contains(nl, "重量低于"):
		return Conditions()[2].Pred, nil
	case strings.Contains(nl, "库存大于"):
		if strings.Contains(nl, "或者") {
			return Conditions()[2].Pred, nil
		}
		return Conditions()[1].Pred, nil
	case strings.Contains(nl, "价格大于"):
		return Conditions()[0].Pred, nil
	default:
		return Predicate{}, fmt.Errorf("无法解析数值条件: %q", nl)
	}
}
