// bench 对 strict/naive 两种调度器 × 四档并行度做重复压测，输出 JSON 记录。
// 用法：go run ./cmd/bench > artifacts/bench.json
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"goagent/internal/scheduler"
)

// Reps 是每组配置的重复次数。
const Reps = 20

type runRecord struct {
	Mode        string                 `json:"mode"`
	Parallelism int                    `json:"parallelism"`
	Iter        int                    `json:"iter"`
	ElapsedMS   float64                `json:"elapsed_ms"`
	Waves       int                    `json:"waves"`
	PeakWidth   int                    `json:"peak_width"`
	StaleCount  int                    `json:"stale_count"`
	Stale       []scheduler.StaleEvent `json:"stale,omitempty"`
	Results     []scheduler.Result     `json:"results,omitempty"`
}

type summary struct {
	Mode        string  `json:"mode"`
	Parallelism int     `json:"parallelism"`
	Reps        int     `json:"reps"`
	MinMS       float64 `json:"min_ms"`
	MeanMS      float64 `json:"mean_ms"`
	MaxMS       float64 `json:"max_ms"`
	Waves       int     `json:"waves"`
	PeakWidth   int     `json:"peak_width"`
	StaleCount  int     `json:"stale_count_per_run"`
	Correct     bool    `json:"correct"`
}

type output struct {
	GeneratedAt string      `json:"generated_at"`
	Reps        int         `json:"reps"`
	Records     []runRecord `json:"records"`
	Summary     []summary   `json:"summary"`
}

func main() {
	r := scheduler.NewExampleRegistry()
	calls := scheduler.ExampleCalls()
	out := output{GeneratedAt: time.Now().Format(time.RFC3339), Reps: Reps}

	for _, mode := range []scheduler.Mode{scheduler.Strict, scheduler.Naive} {
		for _, p := range []int{1, 2, 3, 4} {
			var sum float64
			min, max := 1e9, 0.0
			var waves, width, stale int
			for i := 0; i < Reps; i++ {
				rep, err := r.Run(calls, mode, p, scheduler.NewExampleStore())
				if err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				ms := float64(rep.Elapsed.Microseconds()) / 1000.0
				sum += ms
				if ms < min {
					min = ms
				}
				if ms > max {
					max = ms
				}
				waves, width, stale = rep.Waves, rep.PeakWidth, len(rep.Stale)
				rec := runRecord{
					Mode: rep.Mode, Parallelism: p, Iter: i + 1,
					ElapsedMS: ms, Waves: rep.Waves, PeakWidth: rep.PeakWidth,
					StaleCount: len(rep.Stale), Stale: rep.Stale,
				}
				// 每组只在首次重复里保留明细，控制文件体积。
				if i == 0 {
					rec.Results = rep.Results
				}
				out.Records = append(out.Records, rec)
			}
			out.Summary = append(out.Summary, summary{
				Mode: mode.String(), Parallelism: p, Reps: Reps,
				MinMS: min, MeanMS: sum / Reps, MaxMS: max,
				Waves: waves, PeakWidth: width, StaleCount: stale,
				Correct: stale == 0,
			})
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
