// Package evidence 的部分失败处理规则集。
//
// 规则数恰好等于可选的补救动作数：
//
//	retry    重试可恢复项（限次）
//	reprompt 修正参数后重发
//	confirm  请求人工确认后重跑被跳过的项
//	abort    中止整批并如实上报
//
// 每条规则只产出一个动作，因此“规则数 = 动作数 = 4”。
//
// 关键约束：规则的选取依赖逐项状态与失败类别。汇总形态只给一个聚合状态：
//   - collapse 报 ok，规则退化为 none（连“有失败”都不知道）；
//   - partial 只报“部分失败”，无法区分 retry / reprompt / confirm，只能 abort。
package evidence

// Action 是一条补救动作。
type Action string

const (
	ActionRetry    Action = "retry"
	ActionReprompt Action = "reprompt"
	ActionConfirm  Action = "confirm"
	ActionAbort    Action = "abort"
	ActionNone     Action = "none"
)

// Rule 是一条处理规则：判定条件 + 唯一补救动作。
type Rule struct {
	Name       string
	Action     Action
	Applicable func([]Item) bool
}

// Rules 是规则集。顺序即优先级，先匹配者生效。
// 长度 4，等于可选补救动作数 4。
var Rules = []Rule{
	{
		Name:   "abort-batch",
		Action: ActionAbort,
		Applicable: func(items []Item) bool {
			return len(items) > 0 && allFailed(items)
		},
	},
	{
		Name:   "confirm-skipped",
		Action: ActionConfirm,
		Applicable: func(items []Item) bool {
			return anyStatus(items, StatusSkipped)
		},
	},
	{
		Name:   "retry-transient",
		Action: ActionRetry,
		Applicable: func(items []Item) bool {
			return anyKind(items, KindTransient)
		},
	},
	{
		Name:   "reprompt-permanent",
		Action: ActionReprompt,
		Applicable: func(items []Item) bool {
			return anyKind(items, KindPermanent)
		},
	},
}

// Actions 列出全部可选补救动作。
var Actions = []Action{ActionRetry, ActionReprompt, ActionConfirm, ActionAbort}

// Choose 在逐项形态下按优先级选规则；全成功返回 none。
func Choose(items []Item) Rule {
	for _, r := range Rules {
		if r.Applicable(items) {
			return r
		}
	}
	return Rule{Name: "none", Action: ActionNone}
}

// ChooseSummary 只能在聚合状态上选规则。
// collapse 形态下失败被并入 ok，规则看不到任何异常；
// partial 形态下能知道“有失败”，但无法定位类别，只能保守中止。
func ChooseSummary(status Status) Rule {
	switch status {
	case StatusOK:
		return Rule{Name: "none", Action: ActionNone}
	case StatusFailed:
		return Rules[0]
	default: // partial
		// 无法区分 retry / reprompt / confirm
		return Rule{Name: "abort-undetermined", Action: ActionAbort}
	}
}

func ruleName(e Envelope) string {
	if e.Itemized {
		return Choose(e.Items).Name
	}
	return ChooseSummary(e.Status).Name
}

func allFailed(items []Item) bool {
	for _, it := range items {
		if it.Status != StatusFailed {
			return false
		}
	}
	return true
}

func anyStatus(items []Item, s Status) bool {
	for _, it := range items {
		if it.Status == s {
			return true
		}
	}
	return false
}

func anyKind(items []Item, k string) bool {
	for _, it := range items {
		if it.Kind == k {
			return true
		}
	}
	return false
}
