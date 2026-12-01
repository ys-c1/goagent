package main

import (
	"fmt"
	"os"

	"goagent/api"
	"goagent/internal/cacheplan"
	"goagent/internal/report"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: goagent demo|cache")
		os.Exit(2)
	}
	if os.Args[1] == "cache" {
		cacheReport()
		return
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
}

// cacheReport 打印缓存收益表、可用前缀集合、四组切分统计与短板清单。
func cacheReport() {
	chunks := []cacheplan.Chunk{
		{No: 1, Text: "计费入口", Citations: 2},
		{No: 2, Text: "租户隔离", Citations: 1},
		{No: 3, Text: "超限 429", Citations: 3},
		{No: 4, Text: "重试策略", Citations: 4},
		{No: 5, Text: "幂等键", Citations: 8},
		{No: 6, Text: "重复扣费", Citations: 5},
		{No: 7, Text: "日志保留", Citations: 2},
		{No: 8, Text: "审计导出", Citations: 1},
		{No: 9, Text: "配额调整", Citations: 3},
		{No: 10, Text: "限流窗口", Citations: 2},
		{No: 11, Text: "灰度开关", Citations: 1},
		{No: 12, Text: "回滚步骤", Citations: 3},
	}
	const capacity, prefixCap = 6, 5
	m, err := cacheplan.New(chunks, capacity, prefixCap)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cache analysis failed:", err)
		os.Exit(1)
	}
	fmt.Println(report.Table(chunks))
	fmt.Println(report.Feasible(len(chunks), capacity, prefixCap, m.FeasiblePrefixes()))
	fmt.Println(report.BoundsTable(report.Bounds(len(chunks), [][2]int{
		{capacity, prefixCap}, {capacity, 20}, {12, 20}, {2, 20},
	})))

	rs := make([]cacheplan.Result, 0, 4)
	for _, o := range []cacheplan.Order{cacheplan.OrderDoc, cacheplan.OrderHeat} {
		for _, p := range []int{3, 5} {
			r, err := m.Analyze(o, p)
			if err != nil {
				fmt.Fprintln(os.Stderr, "analyze failed:", err)
				os.Exit(1)
			}
			rs = append(rs, r)
		}
	}
	fmt.Print(report.Splits(m.Online(), rs))
	fmt.Print(report.Shortfalls(rs, cacheplan.ReuseFloor))

	for _, o := range []cacheplan.Order{cacheplan.OrderDoc, cacheplan.OrderHeat} {
		for _, hr := range []int{0, 2} {
			r, ok, err := m.ReverseSolve(o, cacheplan.ReuseFloor, cacheplan.MaxLoss, hr)
			if err != nil {
				fmt.Fprintln(os.Stderr, "reverse solve failed:", err)
				os.Exit(1)
			}
			if !ok {
				fmt.Printf("折中点（%s，动态槽≥%d）：无解（复用 ≥%.0f%% 且损失 ≤%.0f%%）\n",
					o.Label(), hr, cacheplan.ReuseFloor*100, cacheplan.MaxLoss*100)
				continue
			}
			fmt.Printf("折中点（%s，动态槽≥%d）：P=%d，复用 %.1f%%，损失 %.1f%%，动态槽 %d\n",
				o.Label(), hr, r.Prefix, r.Reuse*100, r.Loss*100, r.Headroom)
		}
	}
}
