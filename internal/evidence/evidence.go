// Package evidence 提供批量工具调用的实验夹具：模拟失败注入、
// 把两种结果形态喂给声明式汇报器、与调用日志逐条对账。
//
// 形态一（汇总）：只有聚合状态，逐项信息被丢弃。它又分两种真实实现：
//   - collapse：只要不是全失败就报 ok（失败被标成成功）
//   - partial ：有失败就报 partial，但不给条数与条目
//
// 形态二（逐项）：每一项带自己的状态与失败类别。
//
// 汇报器是确定性规则——它读什么字段就报什么结论，不依赖模型采样。
// 因此这里的误报是“结构导致的误报”，不是随机噪声。
//
// 随机数用内置 LCG 而非 math/rand，保证跨 Go 版本逐位可复现。
package evidence

import (
	"fmt"
	"strings"

	"goagent/internal/model"
)

// Status 是逐项或整体状态。
type Status string

const (
	StatusOK      Status = "ok"
	StatusFailed  Status = "failed"
	StatusSkipped Status = "skipped"
	StatusPartial Status = "partial" // 汇总形态的聚合状态
)

// 失败类别：决定补救动作。
const (
	KindTransient = "transient" // 429/503 一类，可重试
	KindPermanent = "permanent" // 4xx 参数/权限类，重试无用
	KindConfirm   = "confirm"   // 被人为跳过，需确认
)

// SummaryMode 是汇总形态的两种实现。
type SummaryMode string

const (
	SummaryCollapse SummaryMode = "collapse" // 非全失败即 ok
	SummaryPartial  SummaryMode = "partial"  // 有失败即 partial
)

// Item 是一条逐项结果。
type Item struct {
	ID     string
	Status Status
	Kind   string // 失败类别；成功时为空
	Err    string
	Out    string
}

// Envelope 是批量结果的两种形态。
type Envelope struct {
	Itemized bool   // false：只有汇总；true：带逐项
	Status   Status // 汇总形态下是全批聚合状态；逐项形态下是派生状态
	Count    int    // 调用条数
	Failed   int    // 失败条数；仅逐项形态填充
	Items    []Item // 仅逐项形态填充
	Size     int    // 结果体积，字节
}

// AgentView 是汇报器从结果中得出的结论。
type AgentView struct {
	SawFailure     bool     // 是否向用户报告了“有失败”
	SawWhichFailed bool     // 是否能指出具体哪几条失败
	ReportedFailed int      // 明确认定为失败的条数
	ReportedOK     int      // 被当作成功的条数
	Cited          []string // 汇报里点名成功的条目 ID
}

// Report 是声明式汇报器：只看 Envelope 暴露的字段。
// 这是模型行为的确定性替身。
func Report(e Envelope) AgentView {
	if e.Itemized {
		v := AgentView{SawWhichFailed: e.Failed > 0, SawFailure: e.Failed > 0}
		for _, it := range e.Items {
			switch it.Status {
			case StatusFailed:
				v.ReportedFailed++
			case StatusSkipped:
			default:
				v.ReportedOK++
				v.Cited = append(v.Cited, it.ID)
			}
		}
		return v
	}
	// 汇总形态：看不到哪条失败。逐项信息不可见时，汇报器无法把失败项
	// 排除出“成功清单”——它按整批完成来引用，这是误报的来源。
	switch e.Status {
	case StatusOK:
		return AgentView{ReportedOK: e.Count, Cited: ids(e.Count)}
	case StatusFailed:
		return AgentView{SawFailure: true, ReportedFailed: e.Count}
	default: // StatusPartial
		return AgentView{SawFailure: true, ReportedOK: e.Count, Cited: ids(e.Count)}
	}
}

func ids(n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, fmt.Sprintf("c%03d", i))
	}
	return out
}

// BuildSummary 生成只有汇总状态的形态。逐项信息被丢弃。
// 固定体积：与批大小无关。
func BuildSummary(items []Item, mode SummaryMode) Envelope {
	e := Envelope{Itemized: false, Count: len(items)}
	var failed, skipped int
	for _, it := range items {
		switch it.Status {
		case StatusFailed:
			failed++
		case StatusSkipped:
			skipped++
		}
	}
	switch {
	case failed == 0:
		e.Status = StatusOK
	case failed+skipped == len(items):
		e.Status = StatusFailed
	case mode == SummaryPartial:
		e.Status = StatusPartial
	default: // collapse
		e.Status = StatusOK
	}
	e.Size = 40 + len(e.Status)
	return e
}

// BuildItemized 生成带逐项状态的形态。体积随批大小线性增长。
func BuildItemized(items []Item) Envelope {
	e := Envelope{Itemized: true, Count: len(items), Items: append([]Item(nil), items...)}
	for _, it := range items {
		if it.Status == StatusFailed {
			e.Failed++
		}
	}
	if e.Failed > 0 {
		e.Status = StatusPartial
	} else {
		e.Status = StatusOK
	}
	e.Size = 40
	for _, it := range items {
		// 每项固定框架 20 字节 + ID + 输出/错误文本
		e.Size += 20 + len(it.ID) + len(it.Out) + len(it.Err)
	}
	return e
}

// Simulate 用确定性 LCG 注入失败，返回逐项结果。
// 同一 seed + batch + failRate 永远得到同一序列；batch 参与播种，
// 因此不同批量的抽样相互独立（否则它们共享随机前缀）。
func Simulate(seed uint64, batch int, failRate float64) []Item {
	state := seed*0x9E3779B97F4A7C15 ^ uint64(batch)*0xBF58476D1CE4E5B9
	next := func() uint64 {
		state = state*6364136223846793005 + 1442695040888963407
		return state >> 33
	}
	const scale = 1 << 24
	threshold := uint64(failRate * scale)
	base := fmt.Sprintf("payload-%d", seed)
	out := make([]Item, 0, batch)
	for i := 0; i < batch; i++ {
		id := fmt.Sprintf("c%03d", i)
		if next()%scale < threshold {
			code, kind := 429, KindTransient
			if next()%3 == 0 {
				code, kind = 500, KindPermanent
			}
			out = append(out, Item{
				ID:     id,
				Status: StatusFailed,
				Kind:   kind,
				Err:    fmt.Sprintf("HTTP %d: %s", code, strings.Repeat("x", 8)),
			})
			continue
		}
		out = append(out, Item{ID: id, Status: StatusOK, Out: base})
	}
	return out
}

// LogEntry 是调用日志的一行，独立记录真值。
type LogEntry struct {
	Index  int
	ID     string
	Tool   string
	Status Status
	Kind   string
	Err    string
}

// CallLog 由逐项结果生成，用于与汇报结论对账。
func CallLog(items []Item) []LogEntry {
	out := make([]LogEntry, 0, len(items))
	for i, it := range items {
		out = append(out, LogEntry{Index: i, ID: it.ID, Tool: "batch", Status: it.Status, Kind: it.Kind, Err: it.Err})
	}
	return out
}

// Swallowed 与调用日志逐条对账：统计日志里记为失败、却被汇报点名为成功的条目。
// 这是误报条数的定义式度量，不依赖任何恒等式。
func Swallowed(log []LogEntry, view AgentView) int {
	cited := make(map[string]bool, len(view.Cited))
	for _, id := range view.Cited {
		cited[id] = true
	}
	n := 0
	for _, e := range log {
		if e.Status == StatusFailed && cited[e.ID] {
			n++
		}
	}
	return n
}

// Misfire 是一次实验的观测。
type Misfire struct {
	Batch      int
	FailRate   float64
	Seed       uint64
	ActualFail int     // 真值：日志中的失败条数
	ActualOK   int     // 真值：日志中的成功条数
	Swallowed  int     // 误报条数：失败却被点名成功
	OverReport float64 // 占比偏差：报告成功占比 - 实际成功占比（百分比，等于 误报/批 的百分点）
	Rule       string  // 该形态实际能走到的补救规则
	Size       int     // 结果体积字节
	Shape      string
}

// Eval 对一批逐项结果同时跑汇总（collapse / partial）与逐项三种形态。
func Eval(seed uint64, batch int, failRate float64) (collapse, partial, itemized Misfire) {
	items := Simulate(seed, batch, failRate)
	log := CallLog(items)
	actualFail := 0
	for _, e := range log {
		if e.Status == StatusFailed {
			actualFail++
		}
	}
	actualOK := batch - actualFail

	obs := func(shape string, e Envelope) Misfire {
		v := Report(e)
		return Misfire{
			Batch: batch, FailRate: failRate, Seed: seed, Shape: shape,
			ActualFail: actualFail, ActualOK: actualOK,
			Swallowed:  Swallowed(log, v),
			OverReport: deviation(v.ReportedOK, actualOK, batch),
			Rule:       ruleName(e),
			Size:       e.Size,
		}
	}
	collapse = obs("summary-collapse", BuildSummary(items, SummaryCollapse))
	partial = obs("summary-partial", BuildSummary(items, SummaryPartial))
	itemized = obs("itemized", BuildItemized(items))
	return collapse, partial, itemized
}

// deviation 是占比偏差：报告成功占比减实际成功占比，单位为“批的占比”。
// 对汇总形态，“报告成功 = 批大小”且“实际成功 = 批大小 - 失败数”，
// 因此偏差恰等于 误报条数/批大小；四组可横向比较。
func deviation(reportedOK, actualOK, batch int) float64 {
	if batch == 0 {
		return 0
	}
	return float64(reportedOK-actualOK) / float64(batch)
}

// RatioStr 把占比偏差格式化为带符号百分比。
func RatioStr(f float64) string { return fmt.Sprintf("%+.0f%%", f*100) }

// ResultToItems 把编排返回的 []model.Result 转成逐项结果，
// 供生产路径复用同一套汇报器与规则集。
func ResultToItems(rs []model.Result) []Item {
	out := make([]Item, 0, len(rs))
	for i, r := range rs {
		it := Item{ID: fmt.Sprintf("c%03d", i), Out: r.Out}
		switch r.Status {
		case model.StatusFailed:
			it.Status = StatusFailed
			it.Kind = classifyKind(r.Err)
			it.Err = errText(r.Err)
		case model.StatusSkipped:
			it.Status = StatusSkipped
			it.Kind = KindConfirm
		default:
			it.Status = StatusOK
		}
		// 兼容旧构造：调用方未填 Status、只填了 Err。
		if it.Status == StatusOK && r.Err != nil {
			it.Status = StatusFailed
			it.Kind = classifyKind(r.Err)
			it.Err = r.Err.Error()
		}
		// 兼容旧构造：调用方用 Out=="skipped" 表示跳过。
		if it.Status == StatusOK && r.Out == "skipped" {
			it.Status = StatusSkipped
			it.Kind = KindConfirm
		}
		out = append(out, it)
	}
	return out
}

// classifyKind 按错误文本区分可重试与不可重试。
// 429/503 是限流或暂时不可用，可重试；其余 4xx/未知按永久错误处理。
func classifyKind(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	for _, code := range []string{"429", "503", "timeout", "deadline"} {
		if strings.Contains(msg, code) {
			return KindTransient
		}
	}
	return KindPermanent
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
