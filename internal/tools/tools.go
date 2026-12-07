// Package tools 管工具注册与多步编排，可在指定步要求人工确认。
package tools

import (
	"fmt"
	"sort"
	"strings"

	"goagent/internal/model"
)

// Mode 声明工具的读写属性。
type Mode int

const (
	// ModeUnknown 是零值，注册时会被拒。
	ModeUnknown Mode = iota
	// ModeRead 只读，不改变实体状态。
	ModeRead
	// ModeWrite 写入，会改变实体状态。
	ModeWrite
)

func (m Mode) String() string {
	switch m {
	case ModeRead:
		return "read"
	case ModeWrite:
		return "write"
	default:
		return "unknown"
	}
}

// Tool 是一个可调用工具。Mode/Entity 是编排器排序与一致性校验的依据：
// 同一 Entity 的读工具与写工具必须在同一次编排里成对出现。
type Tool struct {
	Name    string
	Mode    Mode
	Entity  string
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

// Register 注册工具。读写属性与实体必须声明完整。
func (r *Registry) Register(t Tool) error {
	if t.Name == "" || t.Fn == nil {
		return fmt.Errorf("%w: 工具定义不完整", model.ErrBadOption)
	}
	if t.Mode != ModeRead && t.Mode != ModeWrite {
		return fmt.Errorf("%w: 工具 %s 未声明读写属性", model.ErrBadOption, t.Name)
	}
	if t.Entity == "" {
		return fmt.Errorf("%w: 工具 %s 未声明实体", model.ErrBadOption, t.Name)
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

// Get 返回已注册工具。
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Schedule 决定一次编排内调用的执行顺序。
type Schedule int

const (
	// ScheduleLexicographic 复现缺陷行为：工具清单没有读写属性时，
	// 编排器按工具名字典序执行，写工具可能排到同实体读工具之前。
	ScheduleLexicographic Schedule = iota
	// ScheduleByMode 按读写属性排序：读在前、写在后，
	// 同属性内部保持稳定序（注册顺序），同实体读写仍在同一次编排内。
	ScheduleByMode
)

// Order 返回按指定策略排好序的调用下标。未注册工具不参与排序，保持原位。
func (r *Registry) Order(calls []model.Call, sched Schedule) []int {
	idx := make([]int, len(calls))
	for i := range idx {
		idx[i] = i
	}
	switch sched {
	case ScheduleLexicographic:
		sort.SliceStable(idx, func(a, b int) bool {
			return calls[idx[a]].Tool < calls[idx[b]].Tool
		})
	case ScheduleByMode:
		// 稳定分区：read 全在前、write 全在后，各自内部保持原顺序。
		sort.SliceStable(idx, func(a, b int) bool {
			ta, oka := r.tools[calls[idx[a]].Tool]
			tb, okb := r.tools[calls[idx[b]].Tool]
			if !oka || !okb {
				return false
			}
			return ta.Mode == ModeRead && tb.Mode == ModeWrite
		})
	}
	return idx
}

// OrderedCalls 是 Order 的便捷形式，直接返回排序后的调用。
func (r *Registry) OrderedCalls(calls []model.Call, sched Schedule) []model.Call {
	idx := r.Order(calls, sched)
	out := make([]model.Call, len(calls))
	for i, p := range idx {
		out[i] = calls[p]
	}
	return out
}

// ValidatePairs 校验读写配对与跨轮次一致性。
//
// 规则：
//   - 每个写工具所在的实体，在同一次编排（同一批 calls）内必须有配对的读工具，
//     否则写入没有可核对的读取基线，直接拒绝。只读取、不写入的实体允许单读。
//   - 一个实体的写只允许落在一次编排里：若同一实体在多批都出现写，
//     说明一次“读后写”的一致性单元被拆到跨轮次，直接拒绝。
//     同一实体在多批只读（不写）不违反一致性，允许。
func (r *Registry) ValidatePairs(batches ...[]model.Call) error {
	writeBatch := map[string]int{}
	for batchNo, calls := range batches {
		hasRead := map[string]bool{}
		hasWrite := map[string]bool{}
		for _, c := range calls {
			t, ok := r.tools[c.Tool]
			if !ok {
				return fmt.Errorf("%w: 未注册工具 %s", model.ErrBadOption, c.Tool)
			}
			if t.Mode == ModeRead {
				hasRead[t.Entity] = true
			} else {
				hasWrite[t.Entity] = true
			}
		}
		for ent := range hasWrite {
			if prior, dup := writeBatch[ent]; dup {
				return fmt.Errorf("%w: 实体 %s 的写被拆到多次编排（批次 %d 与 %d），必须同批成对",
					model.ErrBadOption, ent, prior, batchNo)
			}
			writeBatch[ent] = batchNo
			// 强制“写必有配对读”；纯读实体不需要写。
			if !hasRead[ent] {
				return fmt.Errorf("%w: 实体 %s 在批次 %d 缺少成对的读工具", model.ErrBadOption, ent, batchNo)
			}
		}
	}
	return nil
}

// Orchestrate 按指定调度策略执行调用；步数超过 maxSteps 立即报错；
// 需要确认的工具在 confirm 返回 false 时记为 skipped 而不执行。
//
// 任何工具返回错误都会中断后续步骤：排在后面的调用（含队列里的写步骤）
// 一律标记 Blocked 而不执行，并返回聚合后的错误。读工具失败因此能拦下
// 尚未执行的写，避免基于失败读取产生脏写。
func (r *Registry) Orchestrate(calls []model.Call, maxSteps int, sched Schedule, confirm func(name string) bool) ([]model.Result, error) {
	if len(calls) > maxSteps {
		return nil, fmt.Errorf("%w: %d > %d", model.ErrMaxSteps, len(calls), maxSteps)
	}
	order := r.Order(calls, sched)
	// 结果按调用原始位置回填，调用方拿到的下标与 calls 对齐。
	out := make([]model.Result, len(calls))
	var firstErr error
	aborted := false
	for _, p := range order {
		c := calls[p]
		if aborted {
			out[p] = model.Result{Tool: c.Tool, Out: "blocked", Err: model.ErrBlocked, Blocked: true}
			continue
		}
		t, ok := r.tools[c.Tool]
		if !ok {
			// 未注册属于清单缺陷，同样中断并拦下后续步骤。
			firstErr = fmt.Errorf("未注册工具 %s", c.Tool)
			aborted = true
			out[p] = model.Result{Tool: c.Tool, Err: firstErr, Blocked: true}
			continue
		}
		if t.Confirm && confirm != nil && !confirm(t.Name) {
			out[p] = model.Result{Tool: c.Tool, Out: "skipped"}
			continue
		}
		res, err := t.Fn(c.Arg)
		out[p] = model.Result{Tool: c.Tool, Out: strings.TrimSpace(res), Err: err}
		if err != nil {
			aborted = true
			if t.Mode == ModeRead {
				firstErr = fmt.Errorf("%w: 工具 %s: %v", model.ErrReadFailed, c.Tool, err)
			} else {
				firstErr = fmt.Errorf("工具 %s 执行失败: %w", c.Tool, err)
			}
		}
	}
	return out, firstErr
}
