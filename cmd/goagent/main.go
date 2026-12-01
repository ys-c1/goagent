package main

import (
	"fmt"
	"os"

	"goagent/api"
	"goagent/internal/cite"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: goagent demo|cite")
		os.Exit(2)
	}
	if os.Args[1] == "cite" {
		fmt.Print(cite.Report())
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
