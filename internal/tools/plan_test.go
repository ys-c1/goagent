package tools

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"goagent/internal/model"
)

// 构造题目场景：A/B/C 互不依赖，D 依赖 A，E 依赖 D（链 A->D->E）。
// 偏序宽度（最大独立集）=3：{B,C,D} 两两不可比。
func scenarioRegistry(t *testing.T) *Registry {
	t.Helper()
	r := NewRegistry()
	mustRegister(t, r, Tool{Name: "A", Version: "1.0.0", Fn: noopFn})
	mustRegister(t, r, Tool{Name: "B", Version: "1.0.0", Fn: noopFn})
	mustRegister(t, r, Tool{Name: "C", Version: "1.0.0", Fn: noopFn})
	mustRegister(t, r, Tool{Name: "D", Version: "2.1.0", Deps: []Dep{{Name: "A", Require: "1.0.0"}}, Fn: noopFn})
	mustRegister(t, r, Tool{Name: "E", Version: "0.9.3", Deps: []Dep{{Name: "D", Require: "2.1.0"}}, Fn: noopFn})
	return r
}

func noopFn(string) (string, error) { return "ok", nil }

func mustRegister(t *testing.T, r *Registry, tool Tool) {
	t.Helper()
	if err := r.Register(tool); err != nil {
		t.Fatalf("注册 %s 失败：%v", tool.Name, err)
	}
}

func scenarioCalls() []model.Call {
	return []model.Call{
		{Tool: "A"}, {Tool: "B"}, {Tool: "C"}, {Tool: "D"}, {Tool: "E"},
	}
}

func TestParallelismRangeAndWidth(t *testing.T) {
	r := scenarioRegistry(t)
	p, err := r.BuildPlan(scenarioCalls())
	if err != nil {
		t.Fatal(err)
	}
	if p.Cyclic() {
		t.Fatal("该拓扑无环")
	}
	lo, hi := p.ParallelismRange()
	if lo != 1 || hi != 3 {
		t.Fatalf("并行度取值范围应为 [1,3]，实为 [%d,%d]", lo, hi)
	}
	if p.Width() != 3 {
		t.Fatalf("并行度上界应为最大独立集大小 3，实为 %d", p.Width())
	}
	// 分层：第 0 层 A/B/C，第 1 层 D，第 2 层 E。
	lv := p.Levels()
	if len(lv) != 3 || len(lv[0]) != 3 || lv[1][0] != "D" || lv[2][0] != "E" {
		t.Fatalf("分层错误：%v", lv)
	}
}

func TestWidthIsMaxIndependentSet(t *testing.T) {
	cases := []struct {
		name string
		deps map[string][]Dep // name -> deps
		want int
	}{
		{"全独立", nil, 5},
		{"全链", map[string][]Dep{
			"B": {{Name: "A", Require: "1.0.0"}},
			"C": {{Name: "B", Require: "1.0.0"}},
			"D": {{Name: "C", Require: "1.0.0"}},
			"E": {{Name: "D", Require: "1.0.0"}},
		}, 1},
		{"钻石", map[string][]Dep{
			"B": {{Name: "A", Require: "1.0.0"}},
			"C": {{Name: "A", Require: "1.0.0"}},
			"D": {{Name: "B", Require: "1.0.0"}, {Name: "C", Require: "1.0.0"}},
		}, 2},
		{"题设拓扑", map[string][]Dep{
			"D": {{Name: "A", Require: "1.0.0"}},
			"E": {{Name: "D", Require: "1.0.0"}},
		}, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRegistry()
			names := []string{"A", "B", "C", "D"}
			if tc.name == "全独立" || tc.name == "全链" || tc.name == "题设拓扑" {
				names = []string{"A", "B", "C", "D", "E"}
			}
			for _, n := range names {
				mustRegister(t, r, Tool{Name: n, Version: "1.0.0", Deps: tc.deps[n], Fn: noopFn})
			}
			var calls []model.Call
			for _, n := range names {
				calls = append(calls, model.Call{Tool: n})
			}
			p, err := r.BuildPlan(calls)
			if err != nil {
				t.Fatal(err)
			}
			if p.Width() != tc.want {
				t.Fatalf("%s：宽度应为 %d，实为 %d", tc.name, tc.want, p.Width())
			}
		})
	}
}

func TestEmptyPlanRange(t *testing.T) {
	r := NewRegistry()
	p, err := r.BuildPlan(nil)
	if err != nil {
		t.Fatal(err)
	}
	lo, hi := p.ParallelismRange()
	if lo != 0 || hi != 0 || p.Width() != 0 {
		t.Fatalf("空计划范围应为 [0,0]，实为 [%d,%d]", lo, hi)
	}
}

func TestCycleDetectedAndSerialFallback(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, Tool{Name: "A", Version: "1.0.0", Deps: []Dep{{Name: "C", Require: "1.0.0"}}, Fn: noopFn})
	mustRegister(t, r, Tool{Name: "B", Version: "1.0.0", Deps: []Dep{{Name: "A", Require: "1.0.0"}}, Fn: noopFn})
	mustRegister(t, r, Tool{Name: "C", Version: "1.0.0", Deps: []Dep{{Name: "B", Require: "1.0.0"}}, Fn: noopFn})
	calls := []model.Call{{Tool: "A"}, {Tool: "B"}, {Tool: "C"}}

	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	p, err := r.BuildPlan(calls)
	if err != nil {
		t.Fatalf("有环应告警而非直接报错：%v", err)
	}
	if !p.Cyclic() {
		t.Fatal("应识别出依赖环")
	}
	if len(p.Cycle()) != 3 {
		t.Fatalf("环上应有 3 个节点，实为 %v", p.Cycle())
	}
	if len(p.Warnings()) == 0 || !strings.Contains(p.Warnings()[0], "退回串行") {
		t.Fatalf("应有退回串行的加载期告警：%v", p.Warnings())
	}
	var rec map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &rec); err != nil || rec["msg"] != "工具依赖环，退回串行执行" {
		t.Fatalf("slog 应在加载期告警，实为 %q", logBuf.String())
	}

	out, stats, err := r.RunDAG(p, 10, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !stats.Serial || stats.PeakParallel != 1 {
		t.Fatalf("有环必须退回串行，stats=%+v", stats)
	}
	if len(out) != 3 {
		t.Fatalf("三个工具都应有结果：%+v", out)
	}
}

func TestVersionPinRejectsDrift(t *testing.T) {
	r := scenarioRegistry(t)
	// 把 A 升级到 1.1.0：D 声明固定的是 1.0.0，加载期必须拒绝。
	r.tools["A"] = Tool{Name: "A", Version: "1.1.0", Fn: noopFn}
	_, err := r.BuildPlan(scenarioCalls())
	if !errors.Is(err, model.ErrBadOption) || !strings.Contains(err.Error(), "1.1.0") {
		t.Fatalf("版本漂移应在加载期报 ErrBadOption，实为 %v", err)
	}
}

func TestMissingPinRejected(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, Tool{Name: "A", Version: "1.0.0", Fn: noopFn})
	mustRegister(t, r, Tool{Name: "B", Version: "1.0.0", Deps: []Dep{{Name: "A"}}, Fn: noopFn})
	_, err := r.BuildPlan([]model.Call{{Tool: "A"}, {Tool: "B"}})
	if !errors.Is(err, model.ErrBadOption) || !strings.Contains(err.Error(), "版本固定") {
		t.Fatalf("未固定版本的依赖应被拒绝：%v", err)
	}
}

func TestUnknownAndAbsentDeps(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, Tool{Name: "A", Version: "1.0.0", Deps: []Dep{{Name: "X", Require: "1.0.0"}}, Fn: noopFn})
	if _, err := r.BuildPlan([]model.Call{{Tool: "A"}}); !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("依赖未注册应报错：%v", err)
	}

	r2 := NewRegistry()
	mustRegister(t, r2, Tool{Name: "A", Version: "1.0.0", Fn: noopFn})
	mustRegister(t, r2, Tool{Name: "B", Version: "1.0.0", Deps: []Dep{{Name: "A", Require: "1.0.0"}}, Fn: noopFn})
	if _, err := r2.BuildPlan([]model.Call{{Tool: "B"}}); !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("前置不在调用清单中应报错：%v", err)
	}
	if _, err := r2.BuildPlan([]model.Call{{Tool: "B"}, {Tool: "ghost"}}); !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("未注册调用应报错：%v", err)
	}
}

func TestFingerprintLocksTopology(t *testing.T) {
	r := scenarioRegistry(t)
	p1, err := r.BuildPlan(scenarioCalls())
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := r.BuildPlan(scenarioCalls())
	if p1.Fingerprint() == "" || p1.Fingerprint() != p2.Fingerprint() {
		t.Fatal("同一拓扑重复构建指纹应稳定")
	}
	// 改拓扑（加一条 B->C 边，版本都固定得住）：指纹必须变。
	r2 := NewRegistry()
	mustRegister(t, r2, Tool{Name: "A", Version: "1.0.0", Fn: noopFn})
	mustRegister(t, r2, Tool{Name: "B", Version: "1.0.0", Fn: noopFn})
	mustRegister(t, r2, Tool{Name: "C", Version: "1.0.0", Deps: []Dep{{Name: "B", Require: "1.0.0"}}, Fn: noopFn})
	p3, err := r2.BuildPlan([]model.Call{{Tool: "A"}, {Tool: "B"}, {Tool: "C"}})
	if err != nil {
		t.Fatal(err)
	}
	p4, _ := r2.BuildPlan([]model.Call{{Tool: "A"}, {Tool: "B"}, {Tool: "C"}})
	if p3.Fingerprint() != p4.Fingerprint() {
		t.Fatal("同 registry 同清单指纹应一致")
	}
	// 版本升级且依赖声明同步改写后能加载，但指纹变化：拓扑的版本坐标被固定。
	r2.tools["C"] = Tool{Name: "C", Version: "1.0.1", Deps: []Dep{{Name: "B", Require: "1.0.0"}}, Fn: noopFn}
	p5, err := r2.BuildPlan([]model.Call{{Tool: "A"}, {Tool: "B"}, {Tool: "C"}})
	if err != nil {
		t.Fatal(err)
	}
	if p5.Fingerprint() == p3.Fingerprint() {
		t.Fatal("工具版本变化必须反映在指纹中")
	}
}

// 核对两端耗时与并发：五工具各 2.4s，串行 12s；宽度 3 的 DAG 并行 7.2s。
func TestSimSerialVsDAGReconciliation(t *testing.T) {
	r := scenarioRegistry(t)
	p, err := r.BuildPlan(scenarioCalls())
	if err != nil {
		t.Fatal(err)
	}
	tasks := []SimTask{
		{Name: "A", Dur: 2400 * time.Millisecond},
		{Name: "B", Dur: 2400 * time.Millisecond},
		{Name: "C", Dur: 2400 * time.Millisecond},
		{Name: "D", Dur: 2400 * time.Millisecond},
		{Name: "E", Dur: 2400 * time.Millisecond},
	}
	serial := SimSerial(tasks, 0)
	parallel := SimDAG(p, tasks, 0, 0)

	if serial.Makespan != 12*time.Second {
		t.Fatalf("串行应 12s，实为 %v", serial.Makespan)
	}
	if parallel.Makespan != 7200*time.Millisecond {
		t.Fatalf("并行应 7.2s（三层 2.4s），实为 %v", parallel.Makespan)
	}
	if serial.PeakParallel != 1 || parallel.PeakParallel != 3 {
		t.Fatalf("峰值并发应为 1 与 3，实为 %d/%d", serial.PeakParallel, parallel.PeakParallel)
	}
	// 并发调用数差值：3 - 1 = 2；总调用数两版都是 5，并行不丢调用。
	if parallel.PeakParallel-serial.PeakParallel != 2 {
		t.Fatal("峰值并发差值应为 2")
	}
	if serial.Calls != 5 || parallel.Calls != 5 {
		t.Fatalf("两版总调用数都应为 5，实为 %d/%d", serial.Calls, parallel.Calls)
	}
	// 可行性下界：任何宽度 3 的调度，makespan >= 总工作量/宽度 = 12s/3 = 4s。
	lowerBound := serial.Makespan / time.Duration(p.Width())
	if parallel.Makespan < lowerBound {
		t.Fatalf("并行耗时 %v 突破可行性下界 %v", parallel.Makespan, lowerBound)
	}
	// 题面 3.6 倍速对应 3.33s，低于下界 4s，数学上不可达。
	claimed := 12 * time.Second / 36 * 10
	if claimed < lowerBound {
		t.Logf("核对结论：3.6 倍速 implies %v < 下界 %v（宽度 3 不可达，需宽度≥4）", claimed, lowerBound)
	}
}

func TestSimHonorsMaxParallel(t *testing.T) {
	r := NewRegistry()
	for _, n := range []string{"A", "B", "C", "D", "E"} {
		mustRegister(t, r, Tool{Name: n, Version: "1.0.0", Fn: noopFn})
	}
	var calls []model.Call
	for _, n := range []string{"A", "B", "C", "D", "E"} {
		calls = append(calls, model.Call{Tool: n})
	}
	p, err := r.BuildPlan(calls)
	if err != nil {
		t.Fatal(err)
	}
	tasks := []SimTask{
		{"A", time.Second}, {"B", time.Second}, {"C", time.Second},
		{"D", time.Second}, {"E", time.Second},
	}
	full := SimDAG(p, tasks, 0, 0)
	if full.PeakParallel != 5 || full.Makespan != time.Second {
		t.Fatalf("全独立宽度 5：peak=%d makespan=%v", full.PeakParallel, full.Makespan)
	}
	capped := SimDAG(p, tasks, 2, 0)
	if capped.PeakParallel != 2 || capped.Makespan != 3*time.Second {
		t.Fatalf("限并发 2：peak=%d makespan=%v", capped.PeakParallel, capped.Makespan)
	}
}

func TestSimOverheadsCounted(t *testing.T) {
	r := scenarioRegistry(t)
	p, err := r.BuildPlan(scenarioCalls())
	if err != nil {
		t.Fatal(err)
	}
	tasks := []SimTask{
		{Name: "A", Dur: time.Second}, {Name: "B", Dur: time.Second},
		{Name: "C", Dur: time.Second}, {Name: "D", Dur: time.Second},
		{Name: "E", Dur: time.Second},
	}
	// 串行逐调用开销：5 次各 100ms，工作 5s + 0.5s。
	serial := SimSerial(tasks, 100*time.Millisecond)
	if serial.Makespan != 5500*time.Millisecond {
		t.Fatalf("串行含开销应 5.5s，实为 %v", serial.Makespan)
	}
	// 三层波次：首波从 t=0 启动不收开销，后续两波各 200ms：工作 3s + 0.4s。
	parallel := SimDAG(p, tasks, 0, 200*time.Millisecond)
	if parallel.Makespan != 3400*time.Millisecond {
		t.Fatalf("并行两波次开销应使总耗时 3.4s，实为 %v", parallel.Makespan)
	}
	if parallel.PeakParallel != 3 {
		t.Fatalf("峰值仍应为 3，实为 %d", parallel.PeakParallel)
	}
}

// 真实 goroutine 路径：确认按依赖启动、峰值受宽度约束、结果按调用顺序归位。
func TestRunDAGRealExecution(t *testing.T) {
	r := NewRegistry()
	var peak atomic.Int32
	var cur atomic.Int32
	mkTool := func(name string, deps []Dep, sleep time.Duration) Tool {
		return Tool{
			Name: name, Version: "1.0.0", Deps: deps,
			Fn: func(string) (string, error) {
				n := cur.Add(1)
				for {
					old := peak.Load()
					if n <= old || peak.CompareAndSwap(old, n) {
						break
					}
				}
				time.Sleep(sleep)
				cur.Add(-1)
				return name + "-done", nil
			},
		}
	}
	mustRegister(t, r, mkTool("A", nil, 8*time.Millisecond))
	mustRegister(t, r, mkTool("B", nil, 8*time.Millisecond))
	mustRegister(t, r, mkTool("C", nil, 8*time.Millisecond))
	mustRegister(t, r, mkTool("D", []Dep{{Name: "A", Require: "1.0.0"}}, 8*time.Millisecond))
	mustRegister(t, r, mkTool("E", []Dep{{Name: "D", Require: "1.0.0"}}, 8*time.Millisecond))

	p, err := r.BuildPlan(scenarioCalls())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, stats, err := r.RunDAG(p, 10, 0, nil)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Serial {
		t.Fatal("无环不应走串行回退")
	}
	if stats.PeakParallel > 3 || stats.PeakParallel < 2 {
		t.Fatalf("峰值并发应在 2..3，实为 %d", stats.PeakParallel)
	}
	if peak.Load() > 3 {
		t.Fatalf("实际观测峰值 %d 超过宽度 3", peak.Load())
	}
	if len(out) != 5 {
		t.Fatalf("应返回 5 条结果，实为 %d", len(out))
	}
	for i, c := range scenarioCalls() {
		if out[i].Tool != c.Tool || out[i].Out != c.Tool+"-done" || out[i].Err != nil {
			t.Fatalf("结果顺序/内容错误 at %d：%+v", i, out[i])
		}
	}
	if elapsed >= 40*time.Millisecond {
		t.Fatalf("并行应明显快于五工具串行(40ms)，实为 %v", elapsed)
	}
	if stats.Calls != 5 || stats.Skipped != 0 {
		t.Fatalf("应发起 5 次调用无跳过：%+v", stats)
	}
}

func TestRunDAGFailurePropagates(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, Tool{Name: "A", Version: "1.0.0", Fn: func(string) (string, error) {
		return "", errors.New("boom")
	}})
	mustRegister(t, r, Tool{Name: "B", Version: "1.0.0", Fn: noopFn})
	mustRegister(t, r, Tool{Name: "C", Version: "1.0.0", Fn: noopFn})
	mustRegister(t, r, Tool{Name: "D", Version: "1.0.0", Deps: []Dep{{Name: "A", Require: "1.0.0"}}, Fn: noopFn})
	mustRegister(t, r, Tool{Name: "E", Version: "1.0.0", Deps: []Dep{{Name: "D", Require: "1.0.0"}}, Fn: noopFn})

	p, err := r.BuildPlan(scenarioCalls())
	if err != nil {
		t.Fatal(err)
	}
	out, stats, err := r.RunDAG(p, 10, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	idx := map[string]model.Result{}
	for _, res := range out {
		idx[res.Tool] = res
	}
	if idx["A"].Err == nil || idx["A"].Err.Error() != "boom" {
		t.Fatal("A 应保留真实错误")
	}
	if idx["D"].Out != "skipped" || idx["D"].Err == nil {
		t.Fatalf("D 应因上游失败跳过：%+v", idx["D"])
	}
	if idx["E"].Out != "skipped" {
		t.Fatalf("E 应沿链跳过：%+v", idx["E"])
	}
	if idx["B"].Err != nil || idx["C"].Err != nil {
		t.Fatal("无依赖的 B/C 不应受影响")
	}
	if stats.Calls != 3 || stats.Skipped != 2 {
		t.Fatalf("应只发起 3 次调用、跳过 2 个：%+v", stats)
	}
}

func TestRunDAGConfirmDenySkipsDescendants(t *testing.T) {
	r := NewRegistry()
	confirmAll := func(name string, deps []Dep) Tool {
		return Tool{Name: name, Confirm: true, Version: "1.0.0", Deps: deps, Fn: noopFn}
	}
	mustRegister(t, r, confirmAll("A", nil))
	mustRegister(t, r, confirmAll("B", nil))
	mustRegister(t, r, confirmAll("C", nil))
	mustRegister(t, r, confirmAll("D", []Dep{{Name: "A", Require: "1.0.0"}}))
	mustRegister(t, r, confirmAll("E", []Dep{{Name: "D", Require: "1.0.0"}}))
	p, err := r.BuildPlan(scenarioCalls())
	if err != nil {
		t.Fatal(err)
	}
	deny := func(name string) bool { return name == "A" } // 只批准 A，其余否决
	out, stats, err := r.RunDAG(p, 10, 0, deny)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Calls != 1 || stats.Skipped != 4 {
		t.Fatalf("只应执行 A，跳过 4 个：%+v", stats)
	}
	if out[0].Tool != "A" || out[0].Out != "ok" {
		t.Fatalf("A 应正常执行：%+v", out[0])
	}
	// E 是 D 的后继，D 被否决不执行，E 必须连带跳过。
	byName := map[string]model.Result{}
	for _, res := range out {
		byName[res.Tool] = res
	}
	if byName["E"].Out != "skipped" || byName["E"].Err == nil {
		t.Fatalf("E 应因 D 被否决而跳过：%+v", byName["E"])
	}
}

func TestRunDAGMaxStepsAndClamp(t *testing.T) {
	r := scenarioRegistry(t)
	p, err := r.BuildPlan(scenarioCalls())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.RunDAG(p, 4, 0, nil); !errors.Is(err, model.ErrMaxSteps) {
		t.Fatalf("超步数应报 ErrMaxSteps：%v", err)
	}
	// maxParallel 超过宽度时夹到宽度 3；给 99 也不应超过 3。
	_, stats, err := r.RunDAG(p, 10, 99, nil)
	if err != nil {
		t.Fatal(err)
	}
	if stats.PeakParallel > 3 {
		t.Fatalf("并发应被夹到宽度 3 以内，peak=%d", stats.PeakParallel)
	}
}

// 注册顺序不应影响拓扑：逆序注册得到相同分层与结果。
func TestRegistrationOrderIndependence(t *testing.T) {
	build := func() *Registry {
		r := NewRegistry()
		mustRegister(t, r, Tool{Name: "E", Version: "0.9.3", Deps: []Dep{{Name: "D", Require: "2.1.0"}}, Fn: noopFn})
		mustRegister(t, r, Tool{Name: "D", Version: "2.1.0", Deps: []Dep{{Name: "A", Require: "1.0.0"}}, Fn: noopFn})
		mustRegister(t, r, Tool{Name: "C", Version: "1.0.0", Fn: noopFn})
		mustRegister(t, r, Tool{Name: "B", Version: "1.0.0", Fn: noopFn})
		mustRegister(t, r, Tool{Name: "A", Version: "1.0.0", Fn: noopFn})
		return r
	}
	p, err := build().BuildPlan(scenarioCalls())
	if err != nil {
		t.Fatal(err)
	}
	if p.Width() != 3 || len(p.Levels()) != 3 {
		t.Fatalf("逆序注册也应得到宽度 3、三层，实为 %d/%v", p.Width(), p.Levels())
	}
}
