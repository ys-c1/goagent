// Command dedupdemo 复现结算单“同一段话在检索结果里出现三遍、答案跟着重复”的
// 投诉场景，并用 internal/dedup 的字符重叠率阈值聚类展示 τ=0.6/0.7/0.9 的不同后果。
//
//	go run ./cmd/dedupdemo
package main

import (
	"fmt"
	"os"
	"strings"

	"goagent/api"
	"goagent/internal/dedup"
	"goagent/internal/model"
)

// 120 字示例块，与 analysis/run_experiment.py 的 EXAMPLE 逐字一致
// （cmd/dedupdemo/main_test.go 会校验重叠率与 Python 结果一致）。
const (
	exampleB0 = "客户：您二〇二六年十一月结算单（JS2026110086）已生成，" +
		"结算周期为十一月一日至三十日，本期应付人民币壹万贰仟叁佰肆拾伍元陆角柒分" +
		"（¥12345.67），请于十二月十五日前付至平台账户；" +
		"有异议请于收单后五个工作日内联系结算专员核实。"

	exampleB2 = "客户您好：您2026年11月结算单（JS2026110086）已出具，" +
		"结算周期自11月1日至30日，本期应付款壹万贰仟叁佰肆拾伍元陆角柒分" +
		"（¥12345.67），请在12月15日前付入平台账户；" +
		"有异议请于收单后五个工作日内联系结算专员核对。"

	exampleB3 = "尊敬的客户：您二〇二六年十月结算单（JS2026100052）已生成，" +
		"结算周期为十月一日至十月三十一日，本期应付人民币玖仟捌佰贰拾元叁角整" +
		"（¥9820.30），请于十一月十五日之前付至平台账户；" +
		"有异议请于收单后五个工作日内联系结算专员核实。"
)

type demoBlock struct {
	ID   string
	Kind string
	Text string
}

func exampleBlocks() []demoBlock {
	return []demoBlock{
		{"R1-原段", "十一月结算条款（检索命中第 1 份）", exampleB0},
		{"R2-拷贝", "同一段落的第 2 份拷贝", exampleB0},
		{"R3-拷贝", "同一段落的第 3 份拷贝（投诉：三遍）", exampleB0},
		{"R4-改写", "同一内容的轻度改写重复", exampleB2},
		{"R5-互补", "同模板十月账期、不同金额（互补内容）", exampleB3},
	}
}

func toHits(bs []demoBlock) []model.Hit {
	hits := make([]model.Hit, len(bs))
	for i, b := range bs {
		hits[i] = model.Hit{Chunk: model.Chunk{ID: b.ID, Text: b.Text}}
	}
	return hits
}

func printOverlapEvidence(bs []demoBlock) {
	fmt.Println("── 120 字示例块字符重叠率（二元组多重集 Dice）──")
	fmt.Printf("块长（字符数）：R1=%d R4=%d R5=%d\n",
		len([]rune(bs[0].Text)), len([]rune(bs[3].Text)), len([]rune(bs[4].Text)))
	pairs := []struct {
		a, b  int
		label string
	}{
		{0, 1, "R1/R2 逐字拷贝"},
		{0, 3, "R1/R4 改写重复"},
		{0, 4, "R1/R5 同模板互补"},
		{3, 4, "R4/R5 改写 vs 互补"},
	}
	for _, p := range pairs {
		fmt.Printf("  ov(%s) = %.4f\n", p.label, dedup.Overlap(bs[p.a].Text, bs[p.b].Text))
	}
	fmt.Println()
}

func runThreshold(bs []demoBlock, tau float64) {
	hits := toHits(bs)
	kept, removed, clusters := dedup.DedupHits(hits, tau)
	label := "关闭"
	if tau > 0 {
		label = fmt.Sprintf("τ=%.2f", tau)
	}
	fmt.Printf("── 去重结果 %s（ov≥τ 判为一体，每簇保留排序最靠前代表）──\n", label)
	if tau == 0 {
		fmt.Printf("  不去重：保留 %d 条，移除 0 条\n", len(kept))
		for _, h := range kept {
			fmt.Printf("    keep  %s\n", h.Chunk.ID)
		}
		return
	}
	for _, c := range clusters {
		ids := make([]string, 0, len(c.Members))
		for _, m := range c.Members {
			ids = append(ids, bs[m].ID)
		}
		rep := bs[c.Representative].ID
		fmt.Printf("  簇 %s → 代表 %s\n", strings.Join(ids, " ≈ "), rep)
	}
	fmt.Printf("  最终进入上下文 %d 条：", len(kept))
	for _, h := range kept {
		fmt.Printf(" %s", h.Chunk.ID)
	}
	if len(removed) > 0 {
		fmt.Printf("；合并移除 %d 条：", len(removed))
		for _, h := range removed {
			fmt.Printf(" %s", h.Chunk.ID)
		}
	}
	fmt.Println()
}

func runPipeline() {
	fmt.Println("── 端到端 api.Ask：同一结算段在文档中出现三遍 ──")
	p := "本月结算单已生成，应付金额壹万贰仟元整，请于本月十五日前完成付款。"
	doc := api.Doc{ID: "settle", Text: p + p + p}
	tmpl := "参考资料：\n{{context}}\n问题：{{question}}"
	for _, tau := range []float64{0, 0.6, 0.9} {
		opt := api.DefaultOptions()
		opt.ChunkSize = len([]rune(p))
		opt.Overlap = 0
		opt.TopK = 3
		opt.Budget = 2000
		opt.DedupThreshold = tau
		_, hits, _, err := api.Ask(doc, "结算单应付金额", tmpl, opt)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Ask failed:", err)
			os.Exit(1)
		}
		tag := "去重关闭"
		if tau > 0 {
			tag = fmt.Sprintf("τ=%.1f", tau)
		}
		ids := make([]string, 0, len(hits))
		for _, h := range hits {
			ids = append(ids, h.Chunk.ID)
		}
		fmt.Printf("  %s：返回 %d 条命中 %v\n", tag, len(hits), ids)
	}
	fmt.Println()
}

func main() {
	bs := exampleBlocks()
	fmt.Println("结算单近重复去重演示（internal/dedup：字符二元组 Dice + 阈值并查集聚类）")
	fmt.Println(strings.Repeat("=", 72))
	printOverlapEvidence(bs)
	for _, tau := range []float64{0, 0.6, 0.7, 0.9} {
		runThreshold(bs, tau)
	}
	runPipeline()
	fmt.Println("结论：逐字三连在任何 τ≤1 下都会合并；τ=0.9 会漏掉 ov≈0.68 的改写重复；")
	fmt.Println("      τ=0.6 会把 ov≈0.70 的同模板互补块一并吞入；0.7 档出现“互补并入、改写漏掉”的反转。")
}
