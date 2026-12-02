package main

import (
	"fmt"
	"os"

	"goagent/api"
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

	// 批量工具：10 次调用、3 次失败。对比两种结果形态。
	demoBatch()
}

func demoBatch() {
	reg := api.NewRegistry()
	_ = reg.Register(api.Tool{Name: "echo", Fn: func(arg string) (string, error) {
		if arg == "bad" {
			return "", fmt.Errorf("429 rate limited")
		}
		return "echo:" + arg, nil
	}})
	calls := make([]api.Call, 10)
	for i := range calls {
		calls[i] = api.Call{Tool: "echo", Arg: "ok"}
	}
	calls[2].Arg, calls[5].Arg, calls[8].Arg = "bad", "bad", "bad"
	rs, err := reg.Orchestrate(calls, 20, nil)
	if err != nil {
		fmt.Println("orchestrate err=", err)
		return
	}
	b := api.Summarize(rs)
	fmt.Println("\n--- 汇总形态（丢逐项状态）---")
	fmt.Println(api.RenderSummary(b))
	fmt.Println("--- 逐项形态 ---")
	fmt.Println(api.RenderItemized(b))
}
