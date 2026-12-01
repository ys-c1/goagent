// Command numcndemo 演示「先数值归一、再抽取」对中文数量词混排的修复，
// 并打印八种指定示例（数量词取百与万）的旧抽取错误与占比偏差。
//
//	go run ./cmd/numcndemo
package main

import (
	"fmt"
	"os"

	"goagent/internal/numcn"
)

type example struct {
	id    string
	form  string
	rules string
	truth int64
}

// 八种示例：四组（纯中文/混排 × 百/万）各 2 条。
var examples = []example{
	{"E01", "三百", "R_百", 300},
	{"E02", "两百三", "R_百+尾位继承", 230},
	{"E09", "2百", "R_百", 200},
	{"E10", "2百3", "R_百+尾位继承", 230},
	{"E17", "三万", "R_万", 30000},
	{"E18", "三万五", "R_万+尾位继承", 35000},
	{"E25", "3万", "R_万", 30000},
	{"E26", "3万5", "R_万+尾位继承", 35000},
}

func main() {
	fmt.Println("== 事故复现：上下文「两千三」 ===")
	anchor := "两千三"
	naive, _ := numcn.ExtractNaive(anchor)
	fixed, _ := numcn.ExtractNormalized(anchor)
	fmt.Printf("旧抽取（只认数字字素、丢弃量级词）: %q -> %d（被读成「二三」）\n", anchor, naive)
	fmt.Printf("先归一后抽取                      : %q -> %d（人工真值）\n", anchor, fixed)
	fmt.Println()

	fmt.Println("== 混排机制：未归一时「只认阿拉伯数字」把单位与数值切开 ==")
	for _, s := range []string{"2百3", "3万5", "200万", "两千三"} {
		fmt.Printf("  原文 %-6s 阿数-only 抽取 = %v\n", s, numcn.ExtractArabicNumbers(s))
	}
	fmt.Println("  （量级词 百/万/千 不在数字模式内被丢弃：混排串被切成多个数字 run；")
	fmt.Println("    纯中文串抽不到阿数，中文字素被逐字拆开，下游读成「二三」）")
	fmt.Println()

	fmt.Println("== 真实句子归一（归一在前，抽取在后） ==")
	for _, s := range []string{
		"上下文：本次补贴预算为两千三元，分三百批发放。",
		"答案原文：核销数量为3万5，误差不超过2百。",
	} {
		fmt.Printf("  归一前: %s\n  归一后: %s\n\n", s, numcn.NormalizeText(s))
	}

	fmt.Println("== 八种示例：旧抽取错误、命中规则与占比偏差 ==")
	fmt.Printf("%-4s %-8s %-18s %8s %8s %9s %6s\n",
		"ID", "表述", "规则", "真值", "旧抽取", "占比偏差", "档差")
	for _, e := range examples {
		n, ok := numcn.ExtractNaive(e.form)
		if !ok {
			n = -1
		}
		rel, gap := numcn.Deviation(e.truth, n)
		fmt.Printf("%-4s %-8s %-18s %8d %8d %+8.2f%% %5d 档\n",
			e.id, e.form, e.rules, e.truth, n, 100*rel, gap)
	}
	fmt.Println()

	fmt.Println("== 顺序不可逆证明：不同真值在旧抽取下塌缩为同一个 23 ==")
	for _, c := range []struct {
		form  string
		truth int64
	}{
		{"二十三", 23}, {"二百三", 230}, {"两千三", 2300},
		{"两万三", 23000}, {"2百3", 230}, {"2千3", 2300}, {"2万3", 23000},
	} {
		n, _ := numcn.ExtractNaive(c.form)
		f, _ := numcn.ExtractNormalized(c.form)
		fmt.Printf("  %-6s 真值 %6d | 旧抽取 %6d（碰撞） | 先归一后抽取 %6d\n",
			c.form, c.truth, n, f)
	}
	fmt.Println()

	rules := numcn.Rules()
	fmt.Printf("== 归一规则集合：%d 条 = 中文数量词种类数（%s）==\n", len(rules), words())
	for _, r := range rules {
		fmt.Printf("  %s 数量词「%s」位权=%-9d 触发: %s\n", r.ID, r.Word, r.Scale, r.Trigger)
	}
	if len(rules) != len(numcn.QuantityWordTypes) {
		os.Exit(1)
	}
}

func words() string {
	out := ""
	for i, t := range numcn.QuantityWordTypes {
		if i > 0 {
			out += "、"
		}
		out += t.Word
	}
	return out
}
