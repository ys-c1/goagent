// Package tools 管工具注册与多步编排，可在指定步要求人工确认。
package tools

import (
	"fmt"
	"strings"

	"goagent/internal/model"
)

// Tool 是一个可调用工具。
type Tool struct {
	Name    string
	Confirm bool
	Fn      func(arg string) (string, error)
}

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

// Orchestrate 顺序执行调用；步数超过 maxSteps 立即报错；
// 需要确认的工具在 confirm 返回 false 时记为 skipped 而不执行。
//
// 返回的每条 Result 都带逐项 Status，调用方可据此区分成功、失败与跳过。
func (r *Registry) Orchestrate(calls []model.Call, maxSteps int, confirm func(name string) bool) ([]model.Result, error) {
	if len(calls) > maxSteps {
		return nil, fmt.Errorf("%w: %d > %d", model.ErrMaxSteps, len(calls), maxSteps)
	}
	out := make([]model.Result, 0, len(calls))
	for _, c := range calls {
		t, ok := r.tools[c.Tool]
		if !ok {
			out = append(out, model.Result{
				Tool:   c.Tool,
				Status: model.StatusFailed,
				Err:    fmt.Errorf("未注册工具 %s", c.Tool),
			})
			continue
		}
		if t.Confirm && confirm != nil && !confirm(t.Name) {
			out = append(out, model.Result{Tool: c.Tool, Status: model.StatusSkipped, Out: "skipped"})
			continue
		}
		res, err := t.Fn(c.Arg)
		st := model.StatusOK
		if err != nil {
			st = model.StatusFailed
		}
		out = append(out, model.Result{Tool: c.Tool, Status: st, Out: strings.TrimSpace(res), Err: err})
	}
	return out, nil
}

// Summarize 把逐项结果包装成批量结果：
// 汇总状态由逐项状态派生，失败条数可核。
func Summarize(rs []model.Result) model.Batch {
	b := model.Batch{Status: model.StatusOK, Items: rs}
	for _, r := range rs {
		if r.Status == model.StatusFailed {
			b.Failed++
		}
	}
	switch {
	case b.Failed == 0:
		b.Status = model.StatusOK
	case b.Failed == len(rs):
		b.Status = model.StatusFailed
	default:
		b.Status = model.StatusPartial
	}
	return b
}

// RenderSummary 是旧式薄汇总：只有聚合状态，丢掉逐项状态与条数。
// 保留它仅为对照——正文用它证明“无逐项状态时失败会被吞”。
func RenderSummary(b model.Batch) string {
	return fmt.Sprintf(`{"status":%q,"count":%d}`, b.Status, len(b.Items))
}

// RenderItemized 把批量结果序列化为带逐项状态的 JSON 行，
// 体积随批大小线性增长，但模型能逐条区分结果。
func RenderItemized(b model.Batch) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, `{"status":%q,"count":%d,"failed":%d,"items":[`, b.Status, len(b.Items), b.Failed)
	for i, r := range b.Items {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `{"i":%d,"tool":%q,"status":%q,"out":%q,"err":%q}`,
			i, r.Tool, r.Status, r.Out, errText(r.Err))
	}
	sb.WriteString("]}")
	return sb.String()
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
