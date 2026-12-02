// Command evidence 复现批量工具结果的误报实验。
//
// 四组 = 示例批量 {10, 100} × 形态 {汇总, 逐项}，失败率固定 0.2。
// 每组跑 8 个确定性种子，并用调用日志逐条对账：
// 日志记为失败、却被点名成功的条目数即误报条数。
//
//	go run ./cmd/evidence
//	go run ./cmd/evidence -out artifacts/evidence
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"text/tabwriter"

	"goagent/internal/evidence"
)

const failRate = 0.2

var batches = []int{10, 100}

const seeds = 8

func main() {
	out := flag.String("out", "", "把 CSV 写到该目录")
	flag.Parse()

	var rows []evidence.Misfire
	for _, b := range batches {
		for seed := uint64(1); seed <= seeds; seed++ {
			c, p, it := evidence.Eval(seed, b, failRate)
			rows = append(rows, c, p, it)
		}
	}

	fmt.Printf("失败率 %.0f%%，各组 %d 个确定性种子；批量 %v\n\n", failRate*100, seeds, batches)
	headline(rows)
	details(rows)
	sizes(rows)
	rules()
	ruleAvailability()
	incident()

	if *out != "" {
		write(*out, rows)
	}
}

// headline 是四组主表：每个批量看“只有汇总”与“逐项”。
func headline(rows []evidence.Misfire) {
	fmt.Println("表 1  四组误报")
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "批量\t形态\t均失败\t均误报\t误报/失败\t均占比偏差\t体积/次")
	for _, b := range batches {
		for _, shape := range []string{"summary-collapse", "itemized"} {
			m := aggregate(rows, b, shape)
			fmt.Fprintf(tw, "%d\t%s\t%.2f\t%.2f\t%.2f\t%s\t%.0f\n",
				b, label(shape), m.fail, m.swall, share(m.swall, m.fail),
				evidence.RatioStr(m.over), m.size)
		}
	}
	tw.Flush()
	fmt.Println()
}

// details 逐行对账：每一条误报写出批量、规则与占比偏差。
func details(rows []evidence.Misfire) {
	fmt.Println("表 2  误报逐行对账（日志失败 > 点名成功 的行）")
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 3, ' ', 0)
	fmt.Fprintln(tw, "批量\t种子\t形态\t日志失败\t误报\t占比偏差\t规则")
	n := 0
	for _, r := range rows {
		if r.Swallowed == 0 {
			continue
		}
		n++
		fmt.Fprintf(tw, "%d\t%d\t%s\t%d\t%d\t%s\t%s\n",
			r.Batch, r.Seed, label(r.Shape), r.ActualFail, r.Swallowed,
			evidence.RatioStr(r.OverReport), r.Rule)
	}
	tw.Flush()
	fmt.Printf("共 %d 行误报，其中逐项形态 %d 行\n\n", n, countShape(rows, "itemized"))
}

// sizes 是对照：逐项随批大小线性增长，汇总恒定。
func sizes(rows []evidence.Misfire) {
	fmt.Println("表 3  结果体积：汇总恒定，逐项线性")
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "批量\t汇总字节\t逐项字节\t逐项/汇总")
	for _, b := range batches {
		item := aggregate(rows, b, "itemized")
		sum := aggregate(rows, b, "summary-partial")
		fmt.Fprintf(tw, "%d\t%.0f\t%.0f\t%.1fx\n", b, sum.size, item.size, item.size/sum.size)
	}
	tw.Flush()
	fmt.Println()
}

func rules() {
	fmt.Printf("表 4  部分失败规则集（规则数=%d，可选补救动作数=%d）\n", len(evidence.Rules), len(evidence.Actions))
	for _, r := range evidence.Rules {
		fmt.Printf("  %-20s -> %s\n", r.Name, r.Action)
	}
	fmt.Println()
}

func ruleAvailability() {
	fmt.Println("表 5  逐项可定位规则；汇总只能保守中止")
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "批量\t种子\t失败\t逐项规则\t汇总(partial)\t汇总(collapse)")
	for _, b := range batches {
		for seed := uint64(1); seed <= 3; seed++ {
			c, p, it := evidence.Eval(seed, b, failRate)
			fmt.Fprintf(tw, "%d\t%d\t%d\t%s\t%s\t%s\n",
				b, seed, it.ActualFail, it.Rule, p.Rule, c.Rule)
		}
	}
	tw.Flush()
	fmt.Println()
}

// incident 用真实编排跑一次 10 调用 3 失败，展示两种形态的输出差异。
func incident() {
	fmt.Println("事故复现：10 次调用、3 次失败")
	items := make([]evidence.Item, 10)
	for i := range items {
		items[i] = evidence.Item{ID: fmt.Sprintf("c%03d", i), Status: evidence.StatusOK, Out: "ok"}
	}
	for _, i := range []int{2, 5, 8} {
		items[i] = evidence.Item{ID: fmt.Sprintf("c%03d", i), Status: evidence.StatusFailed,
			Kind: evidence.KindTransient, Err: "HTTP 429"}
	}
	c := evidence.BuildSummary(items, evidence.SummaryCollapse)
	p := evidence.BuildSummary(items, evidence.SummaryPartial)
	it := evidence.BuildItemized(items)
	cv, pv, iv := evidence.Report(c), evidence.Report(p), evidence.Report(it)
	log := evidence.CallLog(items)
	fmt.Printf("  日志(真值): 失败 %d 条\n", 3)
	fmt.Printf("  汇总(collapse): status=%s → 汇报成功 %d 条，误报 %d 条\n",
		c.Status, cv.ReportedOK, evidence.Swallowed(log, cv))
	fmt.Printf("  汇总(partial) : status=%s → 报告“部分失败”，但误报 %d 条\n",
		p.Status, evidence.Swallowed(log, pv))
	fmt.Printf("  逐项          : status=%s failed=%d → 汇报成功 %d 条，误报 %d 条，规则=%s\n",
		it.Status, it.Failed, iv.ReportedOK, evidence.Swallowed(log, iv), evidence.Choose(items).Name)
}

func label(shape string) string {
	switch shape {
	case "summary-collapse":
		return "汇总(collapse)"
	case "summary-partial":
		return "汇总(partial)"
	default:
		return "逐项"
	}
}

type agg struct {
	fail, swall, size float64
	over              float64
}

func aggregate(rows []evidence.Misfire, batch int, shape string) agg {
	var a agg
	n := 0
	for _, r := range rows {
		if r.Batch != batch || r.Shape != shape {
			continue
		}
		n++
		a.fail += float64(r.ActualFail)
		a.swall += float64(r.Swallowed)
		a.size += float64(r.Size)
		a.over += r.OverReport
	}
	if n > 0 {
		a.fail /= float64(n)
		a.swall /= float64(n)
		a.size /= float64(n)
		a.over /= float64(n)
	}
	return a
}

func countShape(rows []evidence.Misfire, shape string) int {
	n := 0
	for _, r := range rows {
		if r.Shape == shape && r.Swallowed > 0 {
			n++
		}
	}
	return n
}

func share(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

func write(dir string, rows []evidence.Misfire) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "misfire.csv")
	f, err := os.Create(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	w.Write([]string{"batch", "seed", "shape", "actual_fail", "swallowed", "swallowed_share", "over_report", "rule", "size_bytes"})
	for _, r := range rows {
		w.Write([]string{
			strconv.Itoa(r.Batch), strconv.FormatUint(r.Seed, 10), r.Shape,
			strconv.Itoa(r.ActualFail), strconv.Itoa(r.Swallowed),
			fmt.Sprintf("%.4f", float64(r.Swallowed)/float64(r.Batch)),
			evidence.RatioStr(r.OverReport), r.Rule, strconv.Itoa(r.Size),
		})
	}
	w.Flush()
	fmt.Println("写出:", path)
}
