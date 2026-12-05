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
	out, hits, dropped, stat, err := api.Ask(doc, "幂等键有什么用", tmpl, opt)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ask failed:", err)
		os.Exit(1)
	}
	fmt.Printf("hits=%d dropped=%d tokens=%d\n", len(hits), dropped, api.CountTokens(out))
	fmt.Printf("budget: candidates=%d avg=%.1f kByAvg=%d kByPrefix=%d coverage=%.2f\n",
		stat.Candidates, stat.AvgTokens, stat.KByAvg, stat.KByPrefix, stat.Coverage)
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

	// 块数曲线：展示 5/20/50 三点与最优点（参数仅作演示，需自行标定）。
	curve := api.KCurve{GainCap: 1, GainScale: 8, CrowdRate: 0.0002}
	fmt.Printf("curve: a(5)=%.3f a(20)=%.3f a(50)=%.3f optimalK=%d\n",
		api.AccuracyCurve(curve, 5), api.AccuracyCurve(curve, 20),
		api.AccuracyCurve(curve, 50), api.OptimalK(curve, 200))
	cite := api.CitationConcentration([]string{"kb#0", "kb#0", "kb#0", "kb#0"})
	fmt.Printf("cite: blocks=%d hhi=%.2f nEff=%.2f excess=%.2f\n",
		cite.Blocks, cite.HHI, cite.NEff, cite.Excess)
}
