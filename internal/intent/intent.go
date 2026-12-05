// Package intent 定义问题类型（意图）、可区分字段集合与分类器。
//
// 核心约定：意图识别的字段集合大小 == 可区分的问题类型数。
// 这里有 4 类问题，因此字段集合恰好是 4 个布尔位（one-hot）。
package intent

import (
	"fmt"
	"math/rand"
	"strings"
)

// Intent 是问题的意图类型。
type Intent int

const (
	Def  Intent = iota // 是什么/定义与背景
	Proc               // 怎么做/操作步骤
	Ts                 // 为什么出错/排障
	Ref                // 取值/参数与默认值参考
)

// Names 是意图的中文名，下标与 Intent 常量一致。
var Names = []string{"定义", "步骤", "排障", "参数"}

func (i Intent) String() string {
	if int(i) < 0 || int(i) >= len(Names) {
		return fmt.Sprintf("Intent(%d)", i)
	}
	return Names[i]
}

// Count 是可区分的问题类型数。
const Count = 4

// Fields 是意图识别的字段集合：每个可区分类型一个独立布尔位。
// 集合大小恒等于 Count——这正是"字段集合等于可区分问题类型数"的落地形式。
type Fields struct {
	IsDefinition   bool // 定义/背景
	IsProcedure    bool // 操作步骤
	IsTroubleshoot bool // 排障
	IsReference    bool // 参数参考
}

// Encode 把意图编码为 one-hot 字段集合。
func Encode(i Intent) Fields {
	var f Fields
	switch i {
	case Def:
		f.IsDefinition = true
	case Proc:
		f.IsProcedure = true
	case Ts:
		f.IsTroubleshoot = true
	case Ref:
		f.IsReference = true
	}
	return f
}

// Active 返回被置位的字段名，正常分类时恰好一个；返回空表示无法识别。
func (f Fields) Active() string {
	switch {
	case f.IsDefinition:
		return "is_definition"
	case f.IsProcedure:
		return "is_procedure"
	case f.IsTroubleshoot:
		return "is_troubleshoot"
	case f.IsReference:
		return "is_reference"
	default:
		return ""
	}
}

// Decode 把字段集合还原为意图；零值返回错误。
func (f Fields) Decode() (Intent, error) {
	switch f.Active() {
	case "is_definition":
		return Def, nil
	case "is_procedure":
		return Proc, nil
	case "is_troubleshoot":
		return Ts, nil
	case "is_reference":
		return Ref, nil
	default:
		return -1, fmt.Errorf("意图字段集合为空，无法判定类型")
	}
}

// Classifier 把问题文本分类为一个意图。
type Classifier interface {
	Classify(question string) Intent
	Name() string
}

// Oracle 是"上帝视角"分类器，直接返回题面自带的金标准意图。
// 用于隔离检索效果，回答"分类完全正确时意图过滤的上限"。
type Oracle struct{ Gold Intent }

func (Oracle) Name() string             { return "oracle" }
func (o Oracle) Classify(string) Intent { return o.Gold }

// 规则分类器依赖的类型触发词；这些词在语料里是类型标记，在问题里是意图信号。
var markers = map[Intent][]string{
	Def:  {"是什么", "什么是", "定义", "指什么", "含义", "背景", "概念"},
	Proc: {"怎么", "如何", "步骤", "配置", "操作", "流程", "教程", "做法"},
	Ts:   {"为什么", "报错", "失败", "不生效", "异常", "排查", "出错", "无法"},
	Ref:  {"默认值", "取值", "范围", "上限", "参数", "多少", "填什么", "枚举"},
}

// Rule 是无模型的关键词规则分类器，代表一个真实但不完美的分类器。
type Rule struct{}

func (Rule) Name() string { return "rule" }
func (Rule) Classify(q string) Intent {
	q = strings.ToLower(q)
	best, bestN := Def, -1
	for i := Intent(0); i < Count; i++ {
		n := 0
		for _, kw := range markers[i] {
			if strings.Contains(q, kw) {
				n++
			}
		}
		if n > bestN {
			best, bestN = i, n
		}
	}
	return best
}

// Noisy 是可控错误率的分类器，用于刻画"先分类、分类错就全错"的级联。
// 以 1-errRate 概率返回金标准，否则按 confusion 给的权重抽取其它意图。
// confusion 给"真实意图 -> 各候选意图权重"；候选里金标准自身的权重被忽略。
type Noisy struct {
	Gold      Intent
	ErrRate   float64
	Confusion map[Intent][]float64
	Rand      *rand.Rand
}

func (Noisy) Name() string { return "noisy" }

func (c Noisy) Classify(string) Intent {
	if c.Rand.Float64() >= c.ErrRate {
		return c.Gold
	}
	weights := c.Confusion[c.Gold]
	total := 0.0
	for i, w := range weights {
		if Intent(i) == c.Gold {
			continue
		}
		total += w
	}
	if total <= 0 { // 没有偏好矩阵时均匀分到其它三类
		return Intent(c.Rand.Intn(Count))
	}
	r := c.Rand.Float64() * total
	for i, w := range weights {
		if Intent(i) == c.Gold {
			continue
		}
		r -= w
		if r <= 0 {
			return Intent(i)
		}
	}
	return c.Gold
}
