// 按依赖并行的编排路径：无环 DAG 用 goroutine 执行，有环退回 Orchestrate。
package tools

import (
	"fmt"
	"sync"
	"time"

	"goagent/internal/model"
)

// RunStats 是一次执行的并发观测数据。
type RunStats struct {
	PeakParallel int           // 同时在跑的工具数峰值
	Makespan     time.Duration // 墙钟总耗时
	Calls        int           // 实际发起的工具调用数（不含 skipped/因上游失败未启动）
	Skipped      int           // 人工否决或上游失败而未执行的数量
	Serial       bool          // 是否走了串行回退
}

// doneEvent 是 worker 回报给中央调度器的完成事件。
type doneEvent struct {
	name string
	res  model.Result
}

// RunDAG 按计划执行调用。maxParallel 为 0 时取计划并行度上界，
// 取值会被夹到 [1, Width]。检测到依赖环时退回注册顺序串行并保留加载期告警。
func (r *Registry) RunDAG(plan *Plan, maxSteps int, maxParallel int, confirm func(name string) bool) ([]model.Result, RunStats, error) {
	if len(plan.calls) > maxSteps {
		return nil, RunStats{}, fmt.Errorf("%w: %d > %d", model.ErrMaxSteps, len(plan.calls), maxSteps)
	}
	// 有环：退回与 Orchestrate 完全一致的串行语义。
	if plan.cyclic {
		start := time.Now()
		out, err := r.Orchestrate(plan.calls, maxSteps, confirm)
		stats := RunStats{Makespan: time.Since(start), Serial: true, PeakParallel: 1}
		for _, res := range out {
			if res.Out == "skipped" {
				stats.Skipped++
			} else {
				stats.Calls++
			}
		}
		return out, stats, err
	}
	return r.runParallel(plan, maxParallel, confirm)
}

// runParallel 采用单调度器 goroutine + 每工具一个 worker goroutine：
//   - 所有拓扑状态（remaining/dead/states/results）只在调度器内读写，
//     不存在共享 map，因而无需锁；
//   - worker 只执行 r.execute，通过 done 通道回报；
//   - 派发只看依赖计数，不看注册顺序。
func (r *Registry) runParallel(plan *Plan, maxParallel int, confirm func(name string) bool) ([]model.Result, RunStats, error) {
	n := len(plan.calls)
	_, hi := plan.ParallelismRange()
	capP := maxParallel
	if capP <= 0 || capP > hi {
		capP = hi
	}
	if capP < 1 {
		capP = 1
	}

	idx := map[string]int{}
	for i, c := range plan.calls {
		idx[c.Tool] = i
	}
	succ := map[string][]string{}
	remaining := map[string]int{}
	for _, c := range plan.calls {
		name := c.Tool
		remaining[name] = len(plan.pred[name])
		for _, p := range plan.pred[name] {
			succ[p] = append(succ[p], name)
		}
	}

	var (
		results = make([]model.Result, n)
		dead    = map[string]bool{}
		skipped = map[string]bool{}
		settled = map[string]bool{} // 已产出最终结果（成功/失败/跳过）
	)

	// 每个待决节点至多回报一次，缓冲给到 n 保证 worker 永不因发送阻塞。
	done := make(chan doneEvent, n)
	sem := make(chan struct{}, capP)
	var wg sync.WaitGroup

	launch := func(name string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{} // 限并发；拿不到就在此排队，不占调度器
			res := r.execute(plan.calls[idx[name]], confirm)
			<-sem
			done <- doneEvent{name: name, res: res}
		}()
	}

	start := time.Now()
	inflight := 0
	peak := 0
	calls := 0
	skipCnt := 0

	// markDead 把 root 的可达后继标记跳过并沿边结算引用计数（仅调度器调用）。
	markDead := func(root string) {
		queue := []string{root}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, m := range succ[cur] {
				if dead[m] {
					continue
				}
				dead[m] = true
				skipped[m] = true
				results[idx[m]] = model.Result{Tool: m, Out: "skipped", Err: fmt.Errorf("上游失败，依赖未满足")}
				skipCnt++
				remaining[m]-- // 边 cur->m 因 cur 失败而以“跳过”方式结算
				queue = append(queue, m)
			}
		}
	}

	// 收集零入度的初始就绪节点。
	var ready []string
	for _, c := range plan.calls {
		if remaining[c.Tool] == 0 {
			ready = append(ready, c.Tool)
		}
	}

	dispatch := func(nodes []string) {
		for _, name := range nodes {
			launch(name)
			inflight++
			calls++
			if inflight > peak {
				peak = inflight
			}
		}
	}
	dispatch(ready)

	for len(settled) < n {
		ev := <-done
		results[idx[ev.name]] = ev.res
		settled[ev.name] = true
		inflight--

		failed := ev.res.Err != nil || ev.res.Out == "skipped"
		if ev.res.Out == "skipped" {
			skipCnt++
			calls-- // 人工否决没有真正发起外部调用
		}
		if failed {
			dead[ev.name] = true
			markDead(ev.name)
		}

		// 结算完成边，收集新就绪节点。
		var nextReady []string
		for _, m := range succ[ev.name] {
			if skipped[m] {
				continue // markDead 已结算该边并产出跳过结果
			}
			remaining[m]--
			if remaining[m] == 0 && !settled[m] {
				nextReady = append(nextReady, m)
			}
		}
		// 跳过链上可能已有节点在本轮被标记，登记为已决。
		for name := range skipped {
			if !settled[name] {
				settled[name] = true
			}
		}
		dispatch(nextReady)
	}
	wg.Wait()

	return results, RunStats{
		PeakParallel: peak,
		Makespan:     time.Since(start),
		Calls:        calls,
		Skipped:      skipCnt,
	}, nil
}
