// run.go 提供两种调度器：strict 按读写依赖分层，naive 无视依赖只按并行度抢跑。
package scheduler

import (
	"fmt"
	"sync"
	"time"
)

// Mode 是调度模式。
type Mode int

const (
	// Strict 依赖感知：写写、写后读严格串行，读读并行。
	Strict Mode = iota
	// Naive 无视依赖：只按调用顺序与并行度放行，用于复现“读到旧值”。
	Naive
)

func (m Mode) String() string {
	if m == Strict {
		return "strict"
	}
	return "naive"
}

// conflict 判断两个工具是否构成必须串行的冲突。
func conflict(a, b Tool) bool {
	if a.Access == Read && b.Access == Read {
		return false // 读读可并行
	}
	if a.Access == Write && b.Access == Write {
		return true // 写写必须串行（任意两个写工具，无键交集也算）
	}
	// 一写一读：读端 Reads 与写端 Writes 有键交集即写后读依赖
	rd, wr := a, b
	if wr.Access == Read {
		rd, wr = wr, a
	}
	for _, k := range rd.Reads {
		if hasKey(wr.Writes, k) {
			return true
		}
	}
	return false
}

// Run 按给定模式与并行度执行调用序列，返回完整报告。
func (r *Registry) Run(calls []Call, mode Mode, p int, store *Store) (*Report, error) {
	if p <= 0 {
		return nil, fmt.Errorf("%w: 并行度需为正，得到 %d", ErrBadOption, p)
	}
	if store == nil {
		store = NewStore()
	}
	tools := make([]Tool, len(calls))
	for i, c := range calls {
		t, ok := r.tools[c.Tool]
		if !ok {
			return nil, fmt.Errorf("%w: 未注册工具 %s", ErrBadOption, c.Tool)
		}
		tools[i] = t
	}

	// 串行基准版本：严格按调用序执行时，每次读发生时各键应有的版本。
	// 写工具按声明的 Writes 推进版本，与 Store.Write 的实际键一致。
	baseline := baselineVersions(tools)

	rep := &Report{Mode: mode.String(), Parallelism: p}
	done := make([]bool, len(calls))
	var resultsMu, staleMu sync.Mutex
	start := time.Now()
	width := 0

	// eligible 判断第 i 个调用此刻能否放行。
	eligible := func(i int) bool {
		for j := 0; j < i; j++ {
			if done[j] {
				continue
			}
			if mode == Strict && conflict(tools[j], tools[i]) {
				return false
			}
		}
		return true
	}

	for {
		var pending []int
		for i := range calls {
			if !done[i] {
				pending = append(pending, i)
			}
		}
		if len(pending) == 0 {
			break
		}
		var wave []int
		for _, i := range pending {
			if len(wave) >= p {
				break
			}
			if eligible(i) {
				wave = append(wave, i)
			}
		}
		if len(wave) == 0 {
			// naive 模式下首个未完成调用永远 eligible；strict 模式下也总能
			// 找到无依赖的调用，走到这里说明内部状态出错。
			return nil, fmt.Errorf("调度死锁：无可用波次")
		}
		if len(wave) > width {
			width = len(wave)
		}
		rep.Waves++

		var wg sync.WaitGroup
		for _, i := range wave {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				t := tools[i]
				// 放行瞬间快照各依赖键的版本，作为“是否读到旧值”的判据。
				snap := map[Key]int{}
				for _, k := range t.Reads {
					snap[k] = store.Version(k)
				}
				st := time.Since(start)
				out, err := t.Work(store, calls[i].Arg)
				fn := time.Since(start)
				resultsMu.Lock()
				rep.Results = append(rep.Results, Result{
					Tool: t.Name, Out: out, Err: err, Start: st, Finish: fn,
				})
				resultsMu.Unlock()
				// 与串行基准比对，记录读旧值事件。
				if t.Access == Read {
					for _, k := range t.Reads {
						want := baseline[i][k]
						got := snap[k]
						if got < want {
							staleMu.Lock()
							rep.Stale = append(rep.Stale, StaleEvent{
								Reader: t.Name, Key: k,
								Observed: got, Expected: want, Diff: want - got,
							})
							staleMu.Unlock()
						}
					}
				}
			}(i)
		}
		wg.Wait()
		for _, i := range wave {
			done[i] = true
		}
	}
	rep.Elapsed = time.Since(start)
	rep.PeakWidth = width
	sortResults(rep.Results)
	sortStale(rep.Stale)
	return rep, nil
}

// baselineVersions 计算严格串行执行下，第 i 次调用读各键时应看到的版本。
func baselineVersions(tools []Tool) []map[Key]int {
	ver := map[Key]int{}
	out := make([]map[Key]int, len(tools))
	for i, t := range tools {
		if t.Access == Read {
			m := map[Key]int{}
			for _, k := range t.Reads {
				m[k] = ver[k]
			}
			out[i] = m
			continue
		}
		out[i] = map[Key]int{}
		for _, k := range t.Writes {
			ver[k]++
		}
	}
	return out
}

func sortResults(rs []Result) {
	for i := 1; i < len(rs); i++ {
		for j := i; j > 0 && rs[j-1].Start > rs[j].Start; j-- {
			rs[j-1], rs[j] = rs[j], rs[j-1]
		}
	}
}

func sortStale(ss []StaleEvent) {
	for i := 1; i < len(ss); i++ {
		for j := i; j > 0 && (ss[j-1].Reader > ss[j].Reader ||
			(ss[j-1].Reader == ss[j].Reader && ss[j-1].Key > ss[j].Key)); j-- {
			ss[j-1], ss[j] = ss[j], ss[j-1]
		}
	}
}
