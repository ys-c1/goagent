// Package report 把切分统计渲染成并排表、可用集合与短板清单。
package report

import (
	"fmt"
	"strings"
	"unicode"

	"goagent/internal/cacheplan"
)

// dispWidth 按终端显示宽度计长：东亚宽字符占两列。
func dispWidth(s string) int {
	w := 0
	for _, r := range s {
		if r > unicode.MaxASCII {
			w += 2
			continue
		}
		w++
	}
	return w
}

// pad 按显示宽度左对齐补空格。
func pad(s string, w int) string {
	if n := dispWidth(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

// row 输出一行三列并排。
func row(cells [3]string, widths [3]int) string {
	var b strings.Builder
	b.WriteString("| ")
	for i, c := range cells {
		b.WriteString(pad(c, widths[i]))
		if i < len(cells)-1 {
			b.WriteString(" | ")
		}
	}
	b.WriteString(" |\n")
	return b.String()
}

// Table 是三列并排的缓存收益表：块号、块文本、被引用次数。
func Table(chunks []cacheplan.Chunk) string {
	widths := [3]int{4, 24, 10}
	var b strings.Builder
	b.WriteString(row([3]string{"块号", "块文本", "被引用次数"}, widths))
	b.WriteString("| " + strings.Repeat("-", widths[0]) +
		" | " + strings.Repeat("-", widths[1]) +
		" | " + strings.Repeat("-", widths[2]) + " |\n")
	for _, c := range chunks {
		b.WriteString(row([3]string{fmt.Sprintf("%d", c.No), c.Text, fmt.Sprintf("%d", c.Citations)}, widths))
	}
	return b.String()
}

// Splits 是四组切分的并排统计，加上线上基线一行。
func Splits(online cacheplan.Result, rs []cacheplan.Result) string {
	heads := []string{"顺序", "前缀P", "前缀引用", "覆盖引用", "复用率", "召回率", "损失", "动态槽"}
	widths := []int{12, 6, 8, 8, 8, 8, 8, 6}
	var b strings.Builder
	writeRow(&b, heads, widths)
	seps := make([]string, len(widths))
	for i, w := range widths {
		seps[i] = strings.Repeat("-", w)
	}
	writeRow(&b, seps, widths)
	writeRow(&b, splitCells(online), widths)
	for _, r := range rs {
		writeRow(&b, splitCells(r), widths)
	}
	return b.String()
}

func writeRow(b *strings.Builder, cells []string, widths []int) {
	b.WriteString("| ")
	for i, c := range cells {
		b.WriteString(pad(c, widths[i]))
		if i < len(cells)-1 {
			b.WriteString(" | ")
		}
	}
	b.WriteString(" |\n")
}

func splitCells(r cacheplan.Result) []string {
	p := "—"
	if r.Prefix > 0 {
		p = fmt.Sprintf("%d", r.Prefix)
	}
	return []string{
		r.Order.Label(),
		p,
		fmt.Sprintf("%d", r.PrefixCitations),
		fmt.Sprintf("%d", r.Coverage),
		fmt.Sprintf("%.1f%%", r.Reuse*100),
		fmt.Sprintf("%.1f%%", r.Recall*100),
		fmt.Sprintf("%.1f%%", r.Loss*100),
		fmt.Sprintf("%d", r.Headroom),
	}
}

// Shortfalls 列出复用率不足 floor 的切分，写明切分、复用率与差值。
func Shortfalls(rs []cacheplan.Result, floor float64) string {
	var b strings.Builder
	fmt.Fprintf(&b, "复用率不足 %.0f%% 的切分：\n", floor*100)
	n := 0
	for _, r := range rs {
		if r.Reuse >= floor {
			continue
		}
		fmt.Fprintf(&b, "- %s P=%d：复用率 %.1f%%，差值 %+.1f 个百分点\n",
			r.Order.Label(), r.Prefix, r.Reuse*100, (r.Reuse-floor)*100)
		n++
	}
	if n == 0 {
		b.WriteString("- 无\n")
	}
	return b.String()
}

// Feasible 说明可用前缀集合及其上界：P∈[1, min(块数, K, 前缀上限)]。
func Feasible(totalChunks, capacity, prefixCap int, ps []int) string {
	hi := min(totalChunks, min(capacity, prefixCap))
	width := 0
	if hi >= 1 {
		width = hi
	}
	binder := "块数"
	switch hi {
	case capacity:
		binder = "容量 K"
	case prefixCap:
		binder = "前缀上限"
	}
	return fmt.Sprintf("可用前缀集合 P∈[1, %d]，共 %d 个；上界 = min(块数 %d, 容量 K %d, 前缀上限 %d) = %d，当前由%s压住。\n",
		hi, width, totalChunks, capacity, prefixCap, hi, binder)
}

// BoundRow 是某个配置下可用集合的上界。
type BoundRow struct {
	Chunks, K, Cap, Hi int
	Binder             string
}

// Bounds 枚举几组配置，展示上界随块数、容量、前缀上限收紧。
func Bounds(totalChunks int, configs [][2]int) []BoundRow {
	out := make([]BoundRow, 0, len(configs))
	for _, c := range configs {
		k, cap := c[0], c[1]
		hi := min(totalChunks, min(k, cap))
		binder := "块数"
		switch hi {
		case k:
			binder = "容量 K"
		case cap:
			binder = "前缀上限"
		}
		out = append(out, BoundRow{Chunks: totalChunks, K: k, Cap: cap, Hi: hi, Binder: binder})
	}
	return out
}

// BoundsTable 渲染上界枚举。
func BoundsTable(rows []BoundRow) string {
	heads := []string{"块数", "容量 K", "前缀上限", "上界", "压住项"}
	widths := []int{6, 8, 10, 6, 8}
	var b strings.Builder
	writeRow(&b, heads, widths)
	seps := make([]string, len(widths))
	for i, w := range widths {
		seps[i] = strings.Repeat("-", w)
	}
	writeRow(&b, seps, widths)
	for _, r := range rows {
		writeRow(&b, []string{
			fmt.Sprintf("%d", r.Chunks), fmt.Sprintf("%d", r.K),
			fmt.Sprintf("%d", r.Cap), fmt.Sprintf("%d", r.Hi), r.Binder,
		}, widths)
	}
	return b.String()
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
