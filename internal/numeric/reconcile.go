package numeric

import (
	"math/big"
	"strconv"
	"strings"
)

// ReusedFields 返回在正文与表格里都出现了数值的字段。集合大小即自洽校验字段数：
// 只出现在单一位置的字段没有可比对的第二个值，不参与校验。
func ReusedFields(answers []Answer, candidates []Field) []Field {
	var out []Field
	for i := range candidates {
		ok := false
		for _, a := range answers {
			if hasSection(a, &candidates[i], Body) && hasSection(a, &candidates[i], Table) {
				ok = true
				break
			}
		}
		if ok {
			out = append(out, candidates[i])
		}
	}
	return out
}

func hasSection(a Answer, f *Field, sec Section) bool {
	// 从已切分的 Answer 直接查，避免为每个字段重切全文。
	if sec == Body {
		return len(pickBody(a.Body, f.Aliases)) > 0
	}
	if len(a.Table) < 2 {
		return false
	}
	col := -1
	for c, cell := range a.Table[0] {
		if matchHeader(cell, []Field{*f}) != nil {
			col = c
			break
		}
	}
	if col < 0 {
		return false
	}
	for r := 1; r < len(a.Table); r++ {
		if col < len(a.Table[r]) && numRe.MatchString(a.Table[r][col]) {
			return true
		}
	}
	return false
}

// Repair 是一次“检测 + 对齐 + 复检”的结果。正文被视为基准，
// 表格中与正文不一致的数值改写为正文取值。
type Repair struct {
	Before   Report
	After    Report
	Text     string
	Replaced int // 被改写的表格单元格数
}

// Reconcile 统一核对整份回答，并把表格数值对齐到正文。
func Reconcile(full string, fields []Field) Repair {
	before := Analyze(full, fields)
	if len(before.Conflicts) == 0 {
		return Repair{Before: before, After: before, Text: full}
	}
	base := make(map[string]*big.Rat, len(before.Conflicts))
	for _, c := range before.Conflicts {
		if len(c.Body) > 0 {
			base[c.Field] = c.Body[0].Value
		}
	}
	a := Split(full)
	if len(a.Table) < 2 {
		return Repair{Before: before, After: before, Text: full}
	}
	colField := map[int]string{}
	for col, cell := range a.Table[0] {
		if f := matchHeader(cell, fields); f != nil {
			if _, ok := base[f.Name]; ok {
				colField[col] = f.Name
			}
		}
	}
	if len(colField) == 0 {
		return Repair{Before: before, After: before, Text: full}
	}

	lines := strings.Split(full, "\n")
	inTable := false
	replaced := 0
	for i, ln := range lines {
		if tableRowRe.MatchString(ln) {
			if !inTable {
				inTable = true // 表头
				continue
			}
			if isSeparator(ln) {
				continue
			}
			cells := splitRow(ln)
			changed := false
			for col, name := range colField {
				if col >= len(cells) {
					continue
				}
				nc, n := replaceCell(cells[col], base[name])
				if n > 0 {
					cells[col] = nc
					replaced += n
					changed = true
				}
			}
			if changed {
				lines[i] = "| " + strings.Join(cells, " | ") + " |"
			}
			continue
		}
		inTable = false
	}
	text := strings.Join(lines, "\n")
	after := Analyze(text, fields)
	return Repair{Before: before, After: after, Text: text, Replaced: replaced}
}

// replaceCell 把单元格里与 base 不等的数值改写成 base，保留原书写风格。
func replaceCell(cell string, base *big.Rat) (string, int) {
	locs := numRe.FindAllStringIndex(cell, -1)
	if len(locs) == 0 {
		return cell, 0
	}
	var b strings.Builder
	last, n := 0, 0
	for _, loc := range locs {
		tok := cell[loc[0]:loc[1]]
		v, ok := Parse(tok)
		if !ok || v.Cmp(base) == 0 {
			continue
		}
		b.WriteString(cell[last:loc[0]])
		b.WriteString(renderLike(tok, base))
		last = loc[1]
		n++
	}
	b.WriteString(cell[last:])
	if n == 0 {
		return cell, 0
	}
	return b.String(), n
}

// renderLike 按原文的百分号、百分之、成或小数风格输出 base。
func renderLike(orig string, v *big.Rat) string {
	pct := new(big.Rat).Mul(v, big.NewRat(100, 1))
	switch {
	case strings.HasPrefix(orig, "百分之"):
		return "百分之" + formatRat(pct)
	case strings.HasSuffix(orig, "%"):
		return formatRat(pct) + "%"
	case strings.HasSuffix(orig, "成"):
		return formatRat(new(big.Rat).Mul(v, big.NewRat(10, 1))) + "成"
	default:
		return formatRat(v)
	}
}

func formatRat(v *big.Rat) string {
	f, _ := v.Float64()
	s := strconv.FormatFloat(f, 'f', 6, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
	}
	if s == "" || s == "-0" {
		s = "0"
	}
	return s
}
