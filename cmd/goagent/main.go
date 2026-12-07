package main

import (
	"fmt"
	"os"

	"goagent/api"
	"goagent/internal/fetch"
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

	runFetchDemo()
}

// runFetchDemo 演示抓取工具：整页 HTML 原样返回会挤爆上下文，
// 装上摘要层后返回体受预算约束，且每个摘要段都能凭编号回查。
func runFetchDemo() {
	opt := api.DefaultOptions()
	opt.ToolBudget = 260
	opt.SegRunes = 150
	opt.LongRunes = 1200
	opt.LongSegs = 2

	page := fetch.Page("计费规则", 400)
	reg := api.NewRegistry()
	_ = reg.Register(api.Tool{Name: "fetch", Fn: func(string) (string, error) { return page, nil }})
	fmt.Println("\n需要摘要的工具：", reg.NeedsSummary())
	_ = reg.Summarize("fetch", api.FetchSummarizer(opt))

	oc, err := reg.OrchestrateBudget([]model.Call{{Tool: "fetch", Arg: "kb/pricing"}}, 3, opt.ToolBudget, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "orchestrate failed:", err)
		os.Exit(1)
	}
	fmt.Printf("整页 %d token -> 摘要 %d token，省下 %.1f%%，不裁剪将占预算 %.1f 倍\n",
		oc.FullTokens, oc.Tokens, oc.SqueezeRatio()*100, oc.OverflowRatio(opt.ToolBudget)+1)
	e := oc.Exsources["fetch"]
	fmt.Printf("源文 %d 字，保留 %d 字，省略 %.1f%%，保留 %d 段（长文阈值 %d 段）\n",
		e.SourceRunes, e.ExcerptRunes, e.OmitRatio*100, e.Kept, opt.LongSegs)
	fmt.Println(oc.Results[0].Out)

	answer := fmt.Sprintf("%s %s %s",
		api.SummaryCites(e.DocID, 1), api.SummaryCites(e.DocID, e.Kept), api.SummaryCites(e.DocID, e.Kept+2))
	total, traceable, missing := api.CheckAllCites(oc, map[string]string{"fetch": answer})
	ratio := 0.0
	if total > 0 {
		ratio = float64(traceable) / float64(total)
	}
	fmt.Printf("引用核对：%d 条，可追溯 %d 条，比例 %.2f，丢失 %v\n", total, traceable, ratio, missing)
}
