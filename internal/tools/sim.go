// 事件驱动模拟器：不真正起 goroutine、不 sleep，用虚拟时钟精确推算
// makespan、峰值并发与调用数，供耗时核对与单元测试断言。
package tools

import (
	"sort"
	"time"
)

// SimTask 是一个工具的模拟画像。
type SimTask struct {
	Name string
	Dur  time.Duration // 工具自身耗时
}

// SimStats 是一次模拟的观测结果。
type SimStats struct {
	Makespan     time.Duration
	PeakParallel int
	Calls        int
	Timeline     map[string][2]time.Duration // 工具 -> [开始, 结束) 虚拟时刻
}

// SimSerial 模拟原 Orchestrate：按给定顺序串行。
// perCallOverhead 是每次调用的编排开销（串行路径的锁/排队/分发）。
func SimSerial(tasks []SimTask, perCallOverhead time.Duration) SimStats {
	now := time.Duration(0)
	tl := map[string][2]time.Duration{}
	for _, t := range tasks {
		start := now
		now += perCallOverhead + t.Dur
		tl[t.Name] = [2]time.Duration{start, now}
	}
	return SimStats{
		Makespan:     now,
		PeakParallel: boolToInt(len(tasks) > 0),
		Calls:        len(tasks),
		Timeline:     tl,
	}
}

// SimDAG 模拟按依赖并行的执行：前驱全部完成才就绪，maxParallel 限并发。
// perWaveOverhead 在每个后续派发波次收取一次（首个波次从 t=0 启动，不收），
// 因此 k 个波次只计 k-1 次，体现并行路径没有逐调用的串行开销。
// maxParallel<=0 时取计划的并行度上界。
func SimDAG(plan *Plan, tasks []SimTask, maxParallel int, perWaveOverhead time.Duration) SimStats {
	dur := map[string]time.Duration{}
	for _, t := range tasks {
		dur[t.Name] = t.Dur
	}
	n := len(plan.calls)
	if n == 0 {
		return SimStats{Timeline: map[string][2]time.Duration{}}
	}
	_, hi := plan.ParallelismRange()
	capP := maxParallel
	if capP <= 0 || capP > hi {
		capP = hi
	}

	pred := plan.pred
	remaining := map[string]int{} // 未完成前驱数
	for _, c := range plan.calls {
		remaining[c.Tool] = len(pred[c.Tool])
	}
	timeline := map[string][2]time.Duration{}
	ready := map[string]bool{}
	done := map[string]bool{}
	now := time.Duration(0)
	peak := 0
	running := map[string]time.Duration{} // 工具 -> 完成时刻

	enqueueReady := func() {
		for _, c := range plan.calls {
			name := c.Tool
			if !done[name] && !ready[name] && remaining[name] == 0 {
				if _, isRunning := running[name]; !isRunning {
					ready[name] = true
				}
			}
		}
	}
	enqueueReady()

	for len(done) < n {
		if len(running) >= capP || len(ready) == 0 {
			// 等最早的在跑工具完成，推进虚拟时钟。
			next := earliestFinish(running)
			now = next
		} else {
			// 派发一个就绪工具；同一时刻的一批只收一次波次开销。
			batchStart := now
			for len(running) < capP {
				name := pickReady(ready, running)
				if name == "" {
					break
				}
				if now == batchStart && len(running) == 0 && len(timeline) > 0 {
					now += perWaveOverhead
				}
				delete(ready, name)
				running[name] = now + dur[name]
				timeline[name] = [2]time.Duration{now, now + dur[name]}
				if len(running) > peak {
					peak = len(running)
				}
			}
			continue
		}
		// 收割所有在 now 完成的工具。
		finished := finishDue(running, now)
		for _, name := range finished {
			delete(running, name)
			done[name] = true
			for _, c := range plan.calls {
				if hasEdge(pred[c.Tool], name) {
					remaining[c.Tool]--
				}
			}
		}
		enqueueReady()
	}
	return SimStats{
		Makespan:     now,
		PeakParallel: peak,
		Calls:        n,
		Timeline:     timeline,
	}
}

func earliestFinish(running map[string]time.Duration) time.Duration {
	var best time.Duration
	first := true
	for _, t := range running {
		if first || t < best {
			best = t
			first = false
		}
	}
	return best
}

// pickReady 按名字字典序挑一个就绪且未在跑的工具，保证模拟可复现。
func pickReady(ready map[string]bool, running map[string]time.Duration) string {
	names := make([]string, 0, len(ready))
	for name := range ready {
		if _, ok := running[name]; !ok {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return names[0]
}

func finishDue(running map[string]time.Duration, now time.Duration) []string {
	var out []string
	for name, t := range running {
		if t <= now {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
