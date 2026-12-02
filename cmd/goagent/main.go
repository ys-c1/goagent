package main

import (
	"fmt"
	"os"

	"goagent/api"
	"goagent/internal/budget"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: goagent demo | goagent budget")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "demo":
		demo()
	case "budget":
		budgetTable()
	default:
		fmt.Fprintln(os.Stderr, "unknown subcommand:", os.Args[1])
		os.Exit(2)
	}
}

func demo() {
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

// budgetTable 打印四组工具数在 r=0 与可行 r 下的选对率与文档占比对照，
// 并列出无可行解时的偏差。
func budgetTable() {
	m := budget.Default()
	fmt.Printf("C=%.0f F=%.0f L=%.0f 目标文档占比=%.0f%% 选对率下限=%.0f%%\n",
		m.CtxTokens, m.FixedTokens, m.DescTokens, m.TargetDocShare*100, m.MinAccuracy*100)
	fmt.Println()
	fmt.Println("| n  | r     | 单条描述 | 静态占比 | 文档占比 | 文档占比偏差 | 选对率 | 判定 |")
	fmt.Println("|----|-------|---------|---------|---------|-------------|-------|------|")
	for _, n := range []int{4, 8, 12, 16} {
		show(m, n, 0)
		if r, ok := m.Pick(n); ok && r > 1e-9 {
			show(m, n, r)
		} else if lo, hi, ok := m.Range(n); !ok {
			_ = hi
			show(m, n, lo)
		}
	}
	// 参数灵敏：把目标文档占比放宽到 30%，12 工具是否可行。
	relaxed := m
	relaxed.TargetDocShare = 0.30
	fmt.Println()
	fmt.Printf("目标文档占比放宽到 30%% 时：")
	if r, ok := relaxed.Pick(12); ok {
		fmt.Printf("n=12 可行，r∈[%.2f, %.2f]，取 r=%.2f\n", relaxed.RMin(12), relaxed.RMax(12), r)
	} else {
		fmt.Println("n=12 仍无可行解")
	}
	if _, ok := relaxed.Pick(16); ok {
		fmt.Printf("  但 n=16 仍可行：r∈[%.2f, %.2f]\n", relaxed.RMin(16), relaxed.RMax(16))
	} else {
		fmt.Println("  n=16 无可行解")
	}
}

func show(m budget.Model, n int, r float64) {
	dev := m.DocDeviationPP(n, r)
	verdict := "达标"
	if !m.Pass(n, r) {
		var bad []string
		if !m.MeetsDocShare(n, r) {
			bad = append(bad, "文档不足")
		}
		if !m.MeetsAccuracy(n, r) {
			bad = append(bad, "辨识度不足")
		}
		verdict = "不达标（" + joinComma(bad) + "）"
	}
	fmt.Printf("| %2d | %5.2f | %7.0f | %6.1f%% | %6.1f%% | %+8.1f pp | %5.2f | %s |\n",
		n, r, m.DescTokensAt(r), m.StaticShare(n, r)*100, m.DocShare(n, r)*100, dev, m.Accuracy(n, r), verdict)
}

func joinComma(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += "、"
		}
		out += s
	}
	return out
}
