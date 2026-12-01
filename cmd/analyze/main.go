// analyze 导出读写标注、必须串行工具对集合与并行度上界，供报告引用。
// 用法：go run ./cmd/analyze > artifacts/analysis.json
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"goagent/internal/scheduler"
)

type toolAnno struct {
	Name   string          `json:"name"`
	Access string          `json:"access"`
	Reads  []scheduler.Key `json:"reads,omitempty"`
	Writes []scheduler.Key `json:"writes,omitempty"`
}

type pairJSON struct {
	A    string        `json:"a"`
	B    string        `json:"b"`
	Kind string        `json:"kind"`
	Key  scheduler.Key `json:"key,omitempty"`
}

type output struct {
	Tools                 []toolAnno `json:"tools"`
	WriteTools            int        `json:"write_tools"`
	ReadTools             int        `json:"read_tools"`
	SerialPairs           []pairJSON `json:"serial_pairs"`
	WarPairs              int        `json:"war_pairs"`
	WwPairs               int        `json:"ww_pairs"`
	ParallelismUpperBound int        `json:"parallelism_upper_bound"`
	WarFormula            string     `json:"war_formula"`
}

func main() {
	r := scheduler.NewExampleRegistry()
	o := output{
		WriteTools:            r.WriteCount(),
		ReadTools:             r.ReaderCount(),
		ParallelismUpperBound: r.ReaderCount(),
		WarFormula:            "war_pairs = Σ_w (#读工具依赖 w)；本示例 = 2(set_quota→get_quota,audit_both) + 2(pay_order→get_order,audit_both) = 4",
	}
	for _, name := range r.Names() {
		t, _ := r.Get(name)
		access := "read"
		if t.Access == scheduler.Write {
			access = "write"
		}
		o.Tools = append(o.Tools, toolAnno{
			Name: name, Access: access, Reads: t.Reads, Writes: t.Writes,
		})
	}
	for _, p := range r.SerialPairs() {
		o.SerialPairs = append(o.SerialPairs, pairJSON{A: p.A, B: p.B, Kind: p.Kind, Key: p.Key})
		if p.Kind == "war" {
			o.WarPairs++
		} else {
			o.WwPairs++
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(o); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
