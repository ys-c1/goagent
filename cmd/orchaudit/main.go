// Package main 的 orchaudit 子命令：在固定多实体数据集上核对
// 字典序 vs 按读写属性两种编排，并演示读失败对写步骤的拦截。
package main

import (
	"errors"
	"fmt"
	"os"

	"goagent/internal/model"
	"goagent/internal/orchsim"
	"goagent/internal/tools"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "orchaudit" {
		fmt.Fprintln(os.Stderr, "usage: goagent orchaudit")
		os.Exit(2)
	}
	r := orchsim.NewRegistry()
	data := orchsim.Dataset()

	fmt.Println("================ 字典序编排（缺陷复现） ================")
	lex := orchsim.RunAll(r, data, tools.ScheduleLexicographic)
	printSummary(lex)

	fmt.Println("\n================ 按读写属性重排（读在前写在后） ================")
	byMode := orchsim.RunAll(r, data, tools.ScheduleByMode)
	printSummary(byMode)

	fmt.Println("\n================ 必须前置的读工具集合 ================")
	reads := mandatoryReadSet(r, data)
	for _, name := range reads {
		tl, _ := r.Get(name)
		fmt.Printf("  %-14s entity=%s\n", name, tl.Entity)
	}

	fmt.Println("\n================ 读失败中断：B1 让 view_billing 失败 ================")
	rep := orchsim.RunWithReadFailure(data[0], orchsim.ViewBilling)
	fmt.Printf("返回错误: %v\n", rep.Err)
	fmt.Printf("错误命中 ErrReadFailed: %v\n", errors.Is(rep.Err, model.ErrReadFailed))
	fmt.Printf("失败前已执行写: %v\n", rep.ExecutedWrites)
	fmt.Printf("被拦截的写步骤: %v\n", rep.BlockedWrites)
	fmt.Printf("被拦截的读步骤: %v\n", rep.BlockedReads)
}

func printSummary(s orchsim.Summary) {
	fmt.Printf("编排数=%d 读总数=%d 旧值条数=%d 旧值占比=%.1f%%\n",
		s.Batches, s.Reads, s.StaleReads, s.StaleRatio()*100)
	for _, rep := range s.Reports {
		fmt.Printf("  %-4s reads=%-2d stale=%d\n", rep.Name, rep.Reads, rep.StaleReads)
	}
}

// mandatoryReadSet 排出必须前置的读工具：凡与写工具同批成对出现的读工具。
func mandatoryReadSet(r *tools.Registry, batches []orchsim.Batch) []string {
	ent := map[string]bool{}
	for _, b := range batches {
		hasRead, hasWrite := map[string]bool{}, map[string]bool{}
		for _, c := range b.Calls {
			tl, _ := r.Get(c.Tool)
			if tl.Mode == tools.ModeRead {
				hasRead[tl.Entity] = true
			} else {
				hasWrite[tl.Entity] = true
			}
		}
		for e := range hasWrite {
			if hasRead[e] {
				ent[e] = true
			}
		}
	}
	var out []string
	for _, name := range r.Names() {
		tl, _ := r.Get(name)
		if tl.Mode == tools.ModeRead && ent[tl.Entity] {
			out = append(out, name)
		}
	}
	return out
}
