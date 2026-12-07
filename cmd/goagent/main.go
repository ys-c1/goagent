package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"goagent/api"
	"goagent/internal/model"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: goagent demo")
		os.Exit(2)
	}
	doc := api.Doc{ID: "kb", Text: "计费规则按租户隔离。租户超限时返回 429。重试必须带幂等键，否则可能重复扣费。日志保留三十天。"}
	tmpl := "参考资料：\n{{context}}\n问题：{{question}}\n请给出结论并标注引用。"
	opt := api.DefaultOptions()
	opt.ChunkSize = 40
	opt.Overlap = 8
	opt.Budget = 200
	out, hits, dropped, err := api.Ask(doc, "幂等键有什么用", tmpl, opt)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ask failed:", err)
		os.Exit(1)
	}
	fmt.Printf("hits=%d dropped=%d tokens=%d\n", len(hits), dropped, api.CountTokens(out))
	for _, h := range hits {
		fmt.Printf("  %s bm25=%.2f rerank=%.2f\n", h.Chunk.ID, h.BM25, h.Rerank)
	}
	fmt.Println(out)

	joined := api.ParseStream([]string{
		`data: {"choices":[{"delta":{"content":"结论"}}]}`,
		`data: {"choices":[{"delta":{"content":"：带幂等键"}}]}`,
		`data: [DONE]`,
	})
	fmt.Println("stream=", joined)

	obj, err := api.ParseJSON("```json\n{\"answer\":\"ok\",\"cite\":[\"kb#1\"]}\n```")
	fmt.Println("json=", obj, "err=", err)

	runDAGDemo()
}

// runDAGDemo 演示依赖声明、并行度上界、两端耗时核对、环回退与版本固定。
func runDAGDemo() {
	// 题设场景：A/B/C 互不依赖，D 依赖 A，E 依赖 D。
	reg := newDemoRegistry()
	calls := []api.Call{
		{Tool: "A"}, {Tool: "B"}, {Tool: "C"}, {Tool: "D"}, {Tool: "E"},
	}
	plan, err := api.BuildPlan(reg, calls)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan failed:", err)
		os.Exit(1)
	}
	lo, hi := plan.ParallelismRange()
	fmt.Printf("\n[dag] 并行度取值范围 [%d,%d]，上界=最大独立集=%d，分层=%v，指纹=%s\n",
		lo, hi, plan.Width(), plan.Levels(), short(plan.Fingerprint()))

	// 虚拟时钟核对：五工具各 2.4s，串行 12s vs 并行 7.2s。
	tasks := []api.SimTask{
		{Name: "A", Dur: 2400 * time.Millisecond},
		{Name: "B", Dur: 2400 * time.Millisecond},
		{Name: "C", Dur: 2400 * time.Millisecond},
		{Name: "D", Dur: 2400 * time.Millisecond},
		{Name: "E", Dur: 2400 * time.Millisecond},
	}
	serial := api.SimSerial(tasks, 0)
	parallel := api.SimDAG(plan, tasks, 0, 0)
	fmt.Printf("[dag] 串行 makespan=%v peak=%d calls=%d\n", serial.Makespan, serial.PeakParallel, serial.Calls)
	fmt.Printf("[dag] 并行 makespan=%v peak=%d calls=%d（峰值并发差=%d）\n",
		parallel.Makespan, parallel.PeakParallel, parallel.Calls, parallel.PeakParallel-serial.PeakParallel)
	fmt.Printf("[dag] 实际加速比=%.2f；可行性下界 makespan>=总工作量/宽度=%v（3.6倍速需宽度≥4）\n",
		float64(serial.Makespan)/float64(parallel.Makespan),
		serial.Makespan/time.Duration(plan.Width()))

	// 真实 goroutine 跑一遍短耗时工具。
	results, stats, err := api.RunPlan(reg, plan, 0, nil, api.DefaultOptions())
	if err != nil {
		fmt.Fprintln(os.Stderr, "run failed:", err)
		os.Exit(1)
	}
	fmt.Printf("[dag] 实跑 peak=%d calls=%d skipped=%d serial=%v 结果顺序=%v\n",
		stats.PeakParallel, stats.Calls, stats.Skipped, stats.Serial, toolNames(results))

	// 依赖环：加载期告警，执行退回串行。
	cyclic := newCyclicRegistry()
	cp, err := api.BuildPlan(cyclic, []api.Call{{Tool: "A"}, {Tool: "B"}, {Tool: "C"}})
	if err != nil {
		fmt.Fprintln(os.Stderr, "cycle plan failed:", err)
		os.Exit(1)
	}
	fmt.Printf("[dag] 环检测 cyclic=%v cycle=%v warnings=%v\n", cp.Cyclic(), cp.Cycle(), cp.Warnings())
	_, cstats, _ := api.RunPlan(cyclic, cp, 0, nil, api.DefaultOptions())
	fmt.Printf("[dag] 有环执行回退 serial=%v peak=%d\n", cstats.Serial, cstats.PeakParallel)

	// 版本漂移：A 升级到 1.1.0，但 D 固定的是 1.0.0，加载期拒绝。
	if _, err := api.BuildPlan(newDriftedRegistry(), calls); errors.Is(err, model.ErrBadOption) {
		fmt.Printf("[dag] 版本漂移被加载期拦截：%v\n", err)
	} else {
		fmt.Fprintln(os.Stderr, "版本漂移应被拦截")
		os.Exit(1)
	}
}

func newDriftedRegistry() *api.Registry {
	r := api.NewRegistry()
	must(r.Register(api.Tool{Name: "A", Version: "1.1.0", Fn: demoFn("A")})) // 已升级
	must(r.Register(api.Tool{Name: "B", Version: "1.0.0", Fn: demoFn("B")}))
	must(r.Register(api.Tool{Name: "C", Version: "1.0.0", Fn: demoFn("C")}))
	must(r.Register(api.Tool{Name: "D", Version: "2.1.0", Deps: []api.Dep{{Name: "A", Require: "1.0.0"}}, Fn: demoFn("D")}))
	must(r.Register(api.Tool{Name: "E", Version: "0.9.3", Deps: []api.Dep{{Name: "D", Require: "2.1.0"}}, Fn: demoFn("E")}))
	return r
}

func newDemoRegistry() *api.Registry {
	r := api.NewRegistry()
	must(r.Register(api.Tool{Name: "A", Version: "1.0.0", Fn: demoFn("A")}))
	must(r.Register(api.Tool{Name: "B", Version: "1.0.0", Fn: demoFn("B")}))
	must(r.Register(api.Tool{Name: "C", Version: "1.0.0", Fn: demoFn("C")}))
	must(r.Register(api.Tool{Name: "D", Version: "2.1.0", Deps: []api.Dep{{Name: "A", Require: "1.0.0"}}, Fn: demoFn("D")}))
	must(r.Register(api.Tool{Name: "E", Version: "0.9.3", Deps: []api.Dep{{Name: "D", Require: "2.1.0"}}, Fn: demoFn("E")}))
	return r
}

func newCyclicRegistry() *api.Registry {
	r := api.NewRegistry()
	must(r.Register(api.Tool{Name: "A", Version: "1.0.0", Deps: []api.Dep{{Name: "C", Require: "1.0.0"}}, Fn: demoFn("A")}))
	must(r.Register(api.Tool{Name: "B", Version: "1.0.0", Deps: []api.Dep{{Name: "A", Require: "1.0.0"}}, Fn: demoFn("B")}))
	must(r.Register(api.Tool{Name: "C", Version: "1.0.0", Deps: []api.Dep{{Name: "B", Require: "1.0.0"}}, Fn: demoFn("C")}))
	return r
}

func demoFn(name string) func(string) (string, error) {
	return func(string) (string, error) {
		time.Sleep(2 * time.Millisecond)
		return name + "-done", nil
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func toolNames(rs []api.Result) []string {
	names := make([]string, 0, len(rs))
	for _, r := range rs {
		names = append(names, r.Tool)
	}
	return names
}

func short(s string) string {
	if len(s) <= 12 {
		return s
	}
	return s[:12] + "…"
}
