// Package tools 管工具注册与多步编排，可在指定步要求人工确认。
package tools

import (
	"fmt"
	"sort"
	"strings"

	"goagent/internal/chunk"
	"goagent/internal/excerpt"
	"goagent/internal/model"
)

// Tool 是一个可调用工具。
// Fn 返回原始内容（可能很长）；Sum 非空时，编排会把原始返回经摘要层装箱，
// 进入上下文的是带分段编号的摘要，而不是整页原文。
// Bounded 声明该工具的返回体天然有界（如查表返回一行），不会随外部数据增长；
// 未声明为有界且未装摘要器的工具，会被列入"需要摘要"清单。
type Tool struct {
	Name    string
	Confirm bool
	Bounded bool
	Fn      func(arg string) (string, error)
	Sum     Summarizer
}

// Summarizer 把一次原始工具返回裁剪成带定位信息的摘要体。
// 它在预算内决定留多少、留哪些段，返回体因此不随原始页大小炸掉上下文。
type Summarizer func(tool, arg, raw string) (model.Exsource, error)

// Registry 存工具。
type Registry struct {
	tools map[string]Tool
	order []string
}

// NewRegistry 建注册表。
func NewRegistry() *Registry { return &Registry{tools: map[string]Tool{}} }

// Register 注册工具。
func (r *Registry) Register(t Tool) error {
	if t.Name == "" || t.Fn == nil {
		return fmt.Errorf("%w: 工具定义不完整", model.ErrBadOption)
	}
	if _, ok := r.tools[t.Name]; ok {
		return fmt.Errorf("%w: 工具重复 %s", model.ErrBadOption, t.Name)
	}
	r.tools[t.Name] = t
	r.order = append(r.order, t.Name)
	return nil
}

// Names 按注册顺序返回工具名。
func (r *Registry) Names() []string { return append([]string(nil), r.order...) }

// Summarize 给已注册工具装上摘要层。可在任何时刻补装，不影响已有调用。
func (r *Registry) Summarize(tool string, fn Summarizer) error {
	if fn == nil {
		return fmt.Errorf("%w: %s 摘要器为空", model.ErrBadOption, tool)
	}
	cur, ok := r.tools[tool]
	if !ok {
		return fmt.Errorf("%w: 未注册工具 %s", model.ErrBadOption, tool)
	}
	cur.Sum = fn
	r.tools[tool] = cur
	return nil
}

// SplitBySummary 把已注册工具分成两类：
//   - needs：返回体无界（未声明 Bounded）且未装摘要器，长返回会挤爆上下文，必须补摘要；
//   - has：已装摘要器，返回体受预算约束且可回查。
//
// 声明为 Bounded 且未装摘要器的工具不进任何一类（返回体天然放得下）。
func (r *Registry) SplitBySummary() (needs, has []string) {
	for _, name := range r.order {
		t := r.tools[name]
		switch {
		case t.Sum != nil:
			has = append(has, name)
		case !t.Bounded:
			needs = append(needs, name)
		}
	}
	return needs, has
}

// NeedsSummary 只返回未配摘要器的工具名，即"需要摘要的工具"清单。
func (r *Registry) NeedsSummary() []string {
	needs, _ := r.SplitBySummary()
	return needs
}

// Orchestrate 顺序执行调用；步数超过 maxSteps 立即报错；
// 需要确认的工具在 confirm 返回 false 时记为 skipped 而不执行。
func (r *Registry) Orchestrate(calls []model.Call, maxSteps int, confirm func(name string) bool) ([]model.Result, error) {
	oc, err := r.OrchestrateBudget(calls, maxSteps, 0, confirm)
	if err != nil {
		return nil, err
	}
	return oc.Results, nil
}

// Outcome 汇总一次编排里每个工具结果的预算占用与定位信息。
type Outcome struct {
	Results      []model.Result
	Exsources    map[string]model.Exsource // 键为工具名，供引用核对回查
	Summarized   int
	Unsummarized []string // 全文返回、未过摘要层的工具
	Tokens       int      // 进入上下文的结果 token 合计
	FullTokens   int      // 不过摘要层时原始返回体的 token 合计
}

// SqueezeRatio 是摘要层省下的比例：1 - 保留/原始。
func (oc Outcome) SqueezeRatio() float64 {
	if oc.FullTokens <= 0 {
		return 0
	}
	return 1 - float64(oc.Tokens)/float64(oc.FullTokens)
}

// OverflowRatio 是"不裁剪"时超出可用预算的比例：原始/预算 - 1。
// 为负表示不裁剪也放得下，为正即上下文被挤爆的程度。
func (oc Outcome) OverflowRatio(budget int) float64 {
	if budget <= 0 || oc.FullTokens == 0 {
		return 0
	}
	return float64(oc.FullTokens)/float64(budget) - 1
}

// OrchestrateBudget 在 Orchestrate 基础上对每个工具结果做预算核算：
//   - 已配摘要器的工具走摘要层，摘要体必须落在 budget 内；
//   - 未配摘要器的工具若返回体超出 budget，直接失败，绝不把整页原文带进上下文。
//
// 每个摘要体按工具名记入 Exsources，供回答末尾的引用核对回查。
func (r *Registry) OrchestrateBudget(calls []model.Call, maxSteps, budget int, confirm func(name string) bool) (Outcome, error) {
	oc := Outcome{Exsources: map[string]model.Exsource{}}
	if len(calls) > maxSteps {
		return oc, fmt.Errorf("%w: %d > %d", model.ErrMaxSteps, len(calls), maxSteps)
	}
	for _, c := range calls {
		t, ok := r.tools[c.Tool]
		if !ok {
			oc.Results = append(oc.Results, model.Result{Tool: c.Tool, Err: fmt.Errorf("未注册工具 %s", c.Tool)})
			continue
		}
		if t.Confirm && confirm != nil && !confirm(t.Name) {
			oc.Results = append(oc.Results, model.Result{Tool: c.Tool, Out: "skipped"})
			continue
		}
		raw, err := t.Fn(c.Arg)
		if err != nil {
			oc.Results = append(oc.Results, model.Result{Tool: c.Tool, Err: err})
			continue
		}
		oc.FullTokens += chunk.EstimateTokens(raw)
		if t.Sum == nil {
			if !t.Bounded {
				oc.Unsummarized = append(oc.Unsummarized, t.Name)
			}
			out := strings.TrimSpace(raw)
			if budget > 0 && chunk.EstimateTokens(out) > budget {
				return oc, fmt.Errorf("%w: 工具 %s 未配摘要器，返回 %d token > 预算 %d",
					model.ErrTooLarge, t.Name, chunk.EstimateTokens(out), budget)
			}
			oc.Results = append(oc.Results, model.Result{Tool: c.Tool, Out: out})
			oc.Tokens += chunk.EstimateTokens(out)
			continue
		}
		e, err := t.Sum(t.Name, c.Arg, raw)
		if err != nil {
			return oc, fmt.Errorf("%w: 工具 %s 摘要失败：%v", model.ErrTooLarge, t.Name, err)
		}
		if e.DocID == "" {
			e.DocID = t.Name
		}
		rendered := strings.TrimSpace(excerpt.Render(e))
		if budget > 0 && chunk.EstimateTokens(rendered) > budget {
			return oc, fmt.Errorf("%w: 工具 %s 摘要体 %d token > 预算 %d",
				model.ErrTooLarge, t.Name, chunk.EstimateTokens(rendered), budget)
		}
		oc.Exsources[t.Name] = e
		oc.Summarized++
		oc.Results = append(oc.Results, model.Result{Tool: c.Tool, Out: rendered})
		oc.Tokens += chunk.EstimateTokens(rendered)
	}
	return oc, nil
}

// AuditTotals 汇总一次编排全部摘要体的引用核对结果。
func (oc Outcome) AuditTotals(answers map[string]string) (total, traceable int, missing []string) {
	seen := map[string]bool{}
	for _, v := range oc.Audit(answers) {
		total += v.Total
		traceable += v.Traceable
		for _, m := range v.Missing {
			if !seen[m] {
				seen[m] = true
				missing = append(missing, m)
			}
		}
	}
	sort.Strings(missing)
	return total, traceable, missing
}

// Audit 对一次编排的摘要体做引用核对，键为工具名、值为该工具的回答文本。
// 逐条统计 [doc@第N段] 引用能否逐字回查到原始返回体。
func (oc Outcome) Audit(answers map[string]string) map[string]excerpt.Verdict {
	out := make(map[string]excerpt.Verdict, len(oc.Exsources))
	names := make([]string, 0, len(oc.Exsources))
	for name := range oc.Exsources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out[name] = excerpt.Audit(oc.Exsources[name].Source, oc.Exsources[name], answers[name])
	}
	return out
}
