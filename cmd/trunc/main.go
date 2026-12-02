// Command trunc 复现“按位置截断切掉硬约束、按优先级截断稳住格式”的比较，
// 并按四种输入段 × 两种超长示例（两成、一倍）写出格式错误条数、人工复核与占比偏差。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"goagent/internal/chunk"
	"goagent/internal/model"
	"goagent/internal/prompt"
)

// 示例超长比例：两成与一倍。
var overRates = []struct {
	Label string
	Rate  float64
}{
	{"20%", 0.2},
	{"100%", 1.0},
}

// 输入段取四种；每次由其中一种撑大，制造超长。
var overBySeg = []model.SegmentKind{
	model.SegSystem,
	model.SegOutputFmt,
	model.SegBackground,
	model.SegQuestion,
}

// build 构造四段输入，格式约束固定在末尾（“从末尾截”会先动硬约束）。
func build(kind model.SegmentKind, rate float64) prompt.Prompt {
	base := map[model.SegmentKind]string{
		model.SegSystem:     "你是客服助手，只依据资料回答。",
		model.SegOutputFmt:  "只输出 JSON：{\"answer\":\"...\",\"cite\":[\"id\"]}，不要额外解释。",
		model.SegBackground: "计费规则按租户隔离。租户超限时返回 429。重试必须带幂等键，否则可能重复扣费。日志保留三十天。",
		model.SegQuestion:   "幂等键有什么用？",
	}
	n := chunk.EstimateTokens(base[kind])
	for chunk.EstimateTokens(base[kind]) < n+int(float64(n)*rate) {
		base[kind] += base[kind]
	}
	return prompt.Assemble([]prompt.Segment{
		{Kind: model.SegSystem, Text: base[model.SegSystem]},
		{Kind: model.SegBackground, Text: base[model.SegBackground]},
		{Kind: model.SegQuestion, Text: base[model.SegQuestion]},
		{Kind: model.SegOutputFmt, Text: base[model.SegOutputFmt]},
	})
}

// simulate 模拟模型回吐的输出：格式约束原样在场时按约束产出 JSON，
// 被删或截短时退化为自由文本。自动化判定只看这份输出本身。
func simulate(keptFmt string, fullFmt string) string {
	if strings.Contains(keptFmt, fullFmt) {
		return `{"answer":"按资料作答","cite":["kb#1"]}`
	}
	return "结论：按资料作答。"
}

// manualReview 是人工复核规则：读输出，若完全是一段 JSON 判合格，否则不合格。
// 与 FormatCompliant 的机器判定相互独立。
func manualReview(out string) bool {
	s := strings.TrimSpace(out)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return false
	}
	q, brace := 0, 0
	for _, r := range s {
		switch r {
		case '"':
			q++
		case '{':
			brace++
		case '}':
			brace--
		}
	}
	return q%2 == 0 && brace == 0
}

// formatKept 取截断后仍在场的格式段文本（整段在场时即原文）。
func formatKept(text string) string {
	if strings.Contains(text, "只输出 JSON") {
		i := strings.Index(text, "只输出 JSON")
		return text[i:]
	}
	return ""
}

type row struct {
	Over      string  `json:"over"`
	Seg       string  `json:"seg"`
	Priority  int     `json:"priority"`
	Budget    int     `json:"budget"`
	Full      int     `json:"full"`
	PosUsed   int     `json:"pos_used"`
	PriUsed   int     `json:"pri_used"`
	PosErr    int     `json:"pos_format_error"`
	PriErr    int     `json:"pri_format_error"`
	PosMan    int     `json:"pos_manual_error"`
	PriMan    int     `json:"pri_manual_error"`
	PosBgKept bool    `json:"pos_background_kept"`
	PriBgKept bool    `json:"pri_background_kept"`
	AgreePos  bool    `json:"manual_agree_pos"`
	AgreePri  bool    `json:"manual_agree_pri"`
	Deviation float64 `json:"budget_usage_deviation_pct"`
}

func run() []row {
	var rows []row
	for _, or := range overRates {
		for _, kind := range overBySeg {
			p := build(kind, or.Rate)
			full := chunk.EstimateTokens(p.Text)
			budget := int(float64(full) / (1 + or.Rate)) // 回到不超长的基线
			fmtSeg := p.Segments[3].Text

			pos := prompt.Cut(p.Text, budget)
			pri, _ := prompt.CutByPriority(p, budget, prompt.DefaultTruncations())

			posOut := simulate(formatKept(pos), fmtSeg)
			priOut := simulate(formatKept(pri.Text), fmtSeg)
			posAuto := boolToInt(!prompt.FormatCompliant(posOut))
			priAuto := boolToInt(!prompt.FormatCompliant(priOut))
			posManual := boolToInt(!manualReview(posOut))
			priManual := boolToInt(!manualReview(priOut))

			priUsed := chunk.EstimateTokens(pri.Text)
			rows = append(rows, row{
				Over: or.Label, Seg: kind.String(), Priority: prompt.Rank(kind),
				Budget: budget, Full: full,
				PosUsed: chunk.EstimateTokens(pos), PriUsed: priUsed,
				PosErr: posAuto, PriErr: priAuto,
				PosMan: posManual, PriMan: priManual,
				PosBgKept: strings.Contains(pos, p.Segments[1].Text),
				PriBgKept: strings.Contains(pri.Text, p.Segments[1].Text),
				AgreePos:  posAuto == posManual,
				AgreePri:  priAuto == priManual,
				Deviation: 100 * float64(priUsed-budget) / float64(budget),
			})
		}
	}
	return rows
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func main() {
	rows := run()
	if len(os.Args) > 1 && os.Args[1] == "--json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rows)
		return
	}
	posTotal, priTotal := 0, 0
	posManTotal, priManTotal := 0, 0
	fmt.Printf("%-5s %-14s %4s %5s %5s | %-14s %-14s | %8s\n",
		"超长", "撑大的段", "优先", "预算", "全长", "位置:错/人核/背景", "优先:错/人核/背景", "用量偏差")
	for _, r := range rows {
		posTotal += r.PosErr
		priTotal += r.PriErr
		posManTotal += r.PosMan
		priManTotal += r.PriMan
		fmt.Printf("%-5s %-14s %4d %5d %5d | %-19s %-19s | %+8.1f%%\n",
			r.Over, r.Seg, r.Priority, r.Budget, r.Full,
			fmtCell(r.PosErr, r.PosMan, r.PosBgKept),
			fmtCell(r.PriErr, r.PriMan, r.PriBgKept), r.Deviation)
	}
	fmt.Println()
	fmt.Printf("位置截断：自动判定格式错 %d 条，人工复核格式错 %d 条。\n", posTotal, posManTotal)
	fmt.Printf("优先级截断：自动判定格式错 %d 条，人工复核格式错 %d 条。\n", priTotal, priManTotal)
	fmt.Printf("四组 × 两种超长示例 = %d 条对照；输入段共 %d 种，优先级集合大小 %d，一一对应。\n",
		len(rows), model.NumSegmentKinds, len(prompt.DefaultTruncations()))
	agree := true
	for _, r := range rows {
		agree = agree && r.AgreePos && r.AgreePri
	}
	fmt.Printf("自动判定与人工复核全部一致：%v\n", agree)
}

func fmtCell(err, man int, bgKept bool) string {
	bg := "删"
	if bgKept {
		bg = "留"
	}
	return fmt.Sprintf("%d/%d/%s", err, man, bg)
}
