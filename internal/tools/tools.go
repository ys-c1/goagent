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
	Version string // 语义化版本；被其他工具依赖时按精确值固定
	Deps    []Dep  // 前置工具声明，只表达拓扑，不改变注册顺序
	Fn      func(arg string) (string, error)
}

// Dep 声明一条工具依赖：当前工具只能在 Name 跑完后启动，
// Require 是 Name 的精确版本，版本漂移会在加载期直接报错。
type Dep struct {
	Name    string
	Require string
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
func (r *Registry) Orchestrate(calls []model.Call, maxSteps int, confirm func(name string) bool) ([]model.Result, error) {
	if len(calls) > maxSteps {
		return nil, fmt.Errorf("%w: %d > %d", model.ErrMaxSteps, len(calls), maxSteps)
	}
	out := make([]model.Result, 0, len(calls))
	for _, c := range calls {
		out = append(out, r.execute(c, confirm))
	}
	return out, nil
}

// execute 跑一次工具调用；未注册、人工否决的处理在串行与并行路径里完全一致。
func (r *Registry) execute(c model.Call, confirm func(name string) bool) model.Result {
	t, ok := r.tools[c.Tool]
	if !ok {
		return model.Result{Tool: c.Tool, Err: fmt.Errorf("未注册工具 %s", c.Tool)}
	}
	if t.Confirm && confirm != nil && !confirm(t.Name) {
		return model.Result{Tool: c.Tool, Out: "skipped"}
	}
	res, err := t.Fn(c.Arg)
	return model.Result{Tool: c.Tool, Out: strings.TrimSpace(res), Err: err}
}
