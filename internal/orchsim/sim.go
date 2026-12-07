package orchsim

import (
	"fmt"

	"goagent/internal/tools"
)

// StepRecord 是一次执行的逐步记录。
type StepRecord struct {
	Pos     int // 在原 Batch.Calls 中的下标
	Tool    string
	Entity  string
	Mode    tools.Mode
	Stale   bool // 仅读步骤有意义：执行前同实体写已发生 → 读到旧值
	Blocked bool // 因前序失败被拦截、未执行
	Failed  bool // 本步执行返回错误
}

// BatchReport 是一次编排的核对结果。
type BatchReport struct {
	Name       string
	Steps      []StepRecord
	Reads      int
	StaleReads int
}

// Run 按给定调度策略“执行”一次编排并核对旧值。
// 不真正改存储：读是否旧值只取决于在它之前执行的同实体写是否已发生，
// 这正是“批次开始拍快照、写即时生效”语义下的可判定条件。
func Run(r *tools.Registry, b Batch, sched tools.Schedule) BatchReport {
	rep := BatchReport{Name: b.Name}
	written := map[string]bool{} // 本次编排内已经执行过写的实体
	for _, p := range r.Order(b.Calls, sched) {
		c := b.Calls[p]
		t, ok := r.Get(c.Tool)
		if !ok {
			continue
		}
		rec := StepRecord{Pos: p, Tool: c.Tool, Entity: t.Entity, Mode: t.Mode}
		switch t.Mode {
		case tools.ModeWrite:
			written[t.Entity] = true
		case tools.ModeRead:
			rep.Reads++
			rec.Stale = written[t.Entity]
			if rec.Stale {
				rep.StaleReads++
			}
		}
		rep.Steps = append(rep.Steps, rec)
	}
	return rep
}

// Summary 汇总多次编排的读数与旧值数。
type Summary struct {
	Batches    int
	Reads      int
	StaleReads int
	Reports    []BatchReport
}

// RunAll 对整个数据集跑一遍指定调度。
func RunAll(r *tools.Registry, batches []Batch, sched tools.Schedule) Summary {
	s := Summary{Batches: len(batches)}
	for _, b := range batches {
		rep := Run(r, b, sched)
		s.Reads += rep.Reads
		s.StaleReads += rep.StaleReads
		s.Reports = append(s.Reports, rep)
	}
	return s
}

// StaleRatio 返回旧值读占比。
func (s Summary) StaleRatio() float64 {
	if s.Reads == 0 {
		return 0
	}
	return float64(s.StaleReads) / float64(s.Reads)
}

// FailureReport 核对读失败后队列里的写步骤是否被拦下。
type FailureReport struct {
	BatchName      string
	FailedTool     string
	ExecutedWrites []string // 失败前已执行的写
	BlockedWrites  []string // 被拦截、未执行的写
	BlockedReads   []string
	Err            error
}

// failureRegistry 按清单建一个独立注册表，仅 failTool 的函数返回错误，
// 避免污染调用方共享的注册表。
func failureRegistry(failTool string) *tools.Registry {
	fr := tools.NewRegistry()
	specs := []struct {
		name, ent string
		mode      tools.Mode
	}{
		{GetAccount, EntAccount, tools.ModeRead}, {UpdateAccount, EntAccount, tools.ModeWrite},
		{ViewBilling, EntBilling, tools.ModeRead}, {SetBilling, EntBilling, tools.ModeWrite},
		{GetOrder, EntOrder, tools.ModeRead}, {CreateOrder, EntOrder, tools.ModeWrite},
		{LoadProfile, EntProfile, tools.ModeRead}, {SaveProfile, EntProfile, tools.ModeWrite},
		{QueryQuota, EntQuota, tools.ModeRead}, {PutQuota, EntQuota, tools.ModeWrite},
	}
	for _, s := range specs {
		s := s
		fn := func(string) (string, error) { return "ok", nil }
		if s.name == failTool {
			fn = func(string) (string, error) { return "", fmt.Errorf("注入失败") }
		}
		_ = fr.Register(tools.Tool{Name: s.name, Mode: s.mode, Entity: s.ent, Fn: fn})
	}
	return fr
}

// RunWithReadFailure 在指定批次让 failTool 读失败，复用 tools.Registry.Orchestrate
// 的中断语义，核对排在其后的写步骤全部 Blocked。
func RunWithReadFailure(b Batch, failTool string) FailureReport {
	fr := failureRegistry(failTool)
	out, err := fr.Orchestrate(b.Calls, len(b.Calls), tools.ScheduleByMode, nil)
	rep := FailureReport{BatchName: b.Name, FailedTool: failTool, Err: err}

	// 按属性排序后的执行顺序回放，分类已执行/被拦截的步骤。
	for _, p := range fr.Order(b.Calls, tools.ScheduleByMode) {
		c := b.Calls[p]
		t, _ := fr.Get(c.Tool)
		res := out[p]
		if res.Blocked {
			if t.Mode == tools.ModeWrite {
				rep.BlockedWrites = append(rep.BlockedWrites, c.Tool)
			} else {
				rep.BlockedReads = append(rep.BlockedReads, c.Tool)
			}
			continue
		}
		if t.Mode == tools.ModeWrite {
			rep.ExecutedWrites = append(rep.ExecutedWrites, c.Tool)
		}
	}
	return rep
}
