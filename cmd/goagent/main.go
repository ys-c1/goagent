package main

import (
	"fmt"
	"os"

	"goagent/api"
	"goagent/internal/toolcode"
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

	// 工具返回码语义分类演示：202 是异步受理（非零但不是失败），
	// 不能用 code==0 的二分判定；完整证据链见 artifacts/tool-returncode-202-report.md。
	cat := toolcode.DefaultCatalog()
	fmt.Println("tool-code semantics (per-tool catalog):")
	for _, tc := range []struct {
		tool string
		code int
	}{
		{"export_report", 0},
		{"export_report", 202},
		{"batch_index", 202},
		{"kb_search", 429},
		{"doc_read", 403},
		{"create_ticket", 400},
		{"payment_charge", 503},
	} {
		spec, class, action := cat.Classify(tc.tool, tc.code)
		fmt.Printf("  %-15s code=%-3d -> %-10s %-9s retry=%-5v %s\n",
			tc.tool, tc.code, class, action, spec.Retryable, spec.Meaning)
	}
}
