package audit

import (
	"fmt"
	"strings"
)

// RenderMarkdown 把实验报告渲染成可直接落盘的 Markdown 表格。
func RenderMarkdown(r *Report) string {
	var b strings.Builder
	b.WriteString("# 四组裁剪方案引用悬空对照（自动生成）\n\n")
	fmt.Fprintf(&b, "样例：%d 块上下文，每块 EstimateTokens=%d，预算 B=%d → 压到 %d 块。\n",
		r.BlockCount, r.TotalTokens/r.BlockCount, r.Budget, r.BudgetBlocks)
	fmt.Fprintf(&b, "答案引用标记 %d 个，覆盖被引块 %d 个（引用粒度：块=%d 单元 / 标记=%d 单元）。\n\n",
		r.TotalMarkers, r.DistinctCited, r.DistinctCited, r.TotalMarkers)

	b.WriteString("## 夹具块\n\n")
	b.WriteString("| 块号 | 块ID | 优先级 | token | 被引次数 | 文本 |\n|---|---|---|---|---|---|\n")
	for _, bl := range r.Blocks {
		fmt.Fprintf(&b, "| B%d | `%s` | %d | %d | %d | %s |\n", bl.No, bl.ID, bl.Priority, bl.Tokens, bl.Cited, bl.Text)
	}

	b.WriteString("\n## 模拟答案（完整八块上下文上生成）\n\n> ")
	b.WriteString(strings.ReplaceAll(r.Answer, "\n", "\n> "))
	b.WriteString("\n\n引用顺序：")
	seq := make([]string, 0, len(r.Refs))
	for _, rf := range r.Refs {
		seq = append(seq, rf.Raw)
	}
	b.WriteString(strings.Join(seq, " → "))
	b.WriteString("\n\n## 四组方案结果\n\n")
	noByID := make(map[string]int, len(r.Blocks))
	for _, bl := range r.Blocks {
		noByID[bl.ID] = bl.No
	}
	b.WriteString("| 方案 | 裁剪规则 | 保留块号 | 丢弃块号 | 悬空标记 | 悬空块 | 悬空占比 | 名义丢块占比 | 占比偏差(pp) | 相对偏差 | 零悬空 |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, s := range r.Schemes {
		keptNos := make([]int, 0, len(s.KeptIDs))
		for _, id := range s.KeptIDs {
			keptNos = append(keptNos, noByID[id])
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | **%d** | %s | %.2f%% | %.2f%% | %+ .2f | %+ .1f%% | %v |\n",
			s.Key,
			escapePipe(s.Name),
			joinInts(keptNos),
			joinInts(s.DroppedNos),
			s.DanglingMarkers,
			joinInts(s.DanglingBlockNos),
			s.DanglingRatio*100,
			s.NominalDropRatio*100,
			s.DeviationPP,
			s.DeviationRelPct,
			s.ZeroDangling,
		)
	}
	// 下表给出 ID 级保留/丢弃与逐条悬空明细。
	b.WriteString("\n## 保留/丢弃 ID 明细与悬空标记\n\n")
	for _, s := range r.Schemes {
		fmt.Fprintf(&b, "### %s %s\n\n", s.Key, s.Name)
		b.WriteString("- 规则：" + s.Rule + "\n")
		fmt.Fprintf(&b, "- 保留：%s\n", strings.Join(s.KeptIDs, ", "))
		fmt.Fprintf(&b, "- 丢弃：%s（块号 %s）\n", strings.Join(s.DroppedIDs, ", "), joinInts(s.DroppedNos))
		if s.RuleCount > 0 {
			fmt.Fprintf(&b, "- 引用钉住规则：%d 条（规则数 == 引用粒度单元数）\n", s.RuleCount)
		}
		if len(s.Dangling) == 0 {
			b.WriteString("- 悬空引用：无\n\n")
		} else {
			b.WriteString("- 悬空引用明细：\n\n")
			b.WriteString("  | 标记序号 | 标记 | 目标块 | 所在短句 |\n  |---|---|---|---|\n")
			for _, d := range s.Dangling {
				fmt.Fprintf(&b, "  | #%d | `%s` | `%s` | %s |\n", d.Order+1, d.Raw, d.BlockID, escapePipe(d.Clause))
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("## 引用粒度 → 规则数\n\n")
	b.WriteString("| 粒度 | 引用单元数 | 钉住规则数 | 保留块 | 丢弃块 |\n|---|---|---|---|---|\n")
	for _, g := range r.Granularity {
		fmt.Fprintf(&b, "| %s | %d | %d | %s | %s |\n",
			g.Granularity, g.Units, g.RuleCount, strings.Join(g.KeptIDs, ", "), strings.Join(g.DroppedIDs, ", "))
	}

	p := r.OverflowProbe
	b.WriteString("\n## 预算闸门探针（" + p.Name + "）\n\n")
	fmt.Fprintf(&b, "- 规则集 R3 闸门触发：%v\n", p.GuardTriggered)
	if p.GuardMessage != "" {
		fmt.Fprintf(&b, "- 规则集报错：`%s`\n", p.GuardMessage)
	}
	fmt.Fprintf(&b, "- 同场景按引用计数软裁剪的悬空标记数：%d\n", p.RefCountDanglingMark)
	fmt.Fprintf(&b, "- 结论：%s\n", p.Note)
	return b.String()
}

func joinInts(xs []int) string {
	if len(xs) == 0 {
		return "—"
	}
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprintf("B%d", x)
	}
	return strings.Join(parts, ", ")
}

func escapePipe(s string) string {
	return strings.ReplaceAll(s, "|", "\\|")
}
