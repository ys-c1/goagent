// Package numeric 抽取回答正文与表格里的数值，并按字段做自洽校验。
//
// 数值统一解析为十进制分值（1 表示 100%），用 *big.Rat 精确比较：
// 0.18、18%、百分之十八 相等；两成(2/10) 与 百分之十八(18/100) 不等。
package numeric

import (
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Section 是数值出现的位置。
type Section string

const (
	Body  Section = "正文"
	Table Section = "表格"
)

// Occ 是一次数值出现。
type Occ struct {
	Field string
	Sec   Section
	Row   int // 表格行号；正文为 -1
	Col   int // 表格列号；正文为 -1
	Text  string
	Value *big.Rat
}

// Field 是一个参与跨段校验的字段及其别名。
type Field struct {
	Name    string
	Aliases []string
}

// DefaultFields 是跨段落复用的数值字段集合。
// 集合大小 = 必须在正文与表格里同时出现的字段数。
func DefaultFields() []Field {
	return []Field{
		{Name: "增长", Aliases: []string{"增长率", "增长", "增速", "同比"}},
		{Name: "份额", Aliases: []string{"市占率", "份额", "占比", "渗透率"}},
		{Name: "留存", Aliases: []string{"留存率", "留存", "续费率", "复购率"}},
		{Name: "超时", Aliases: []string{"超时率", "超时", "延迟", "耗时"}},
	}
}

// Conflict 是一个字段的分叉记录。
type Conflict struct {
	Field    string
	Body     []Occ
	Table    []Occ
	Count    int     // 该字段的数值出现总个数
	DeltaPct float64 // 相对正文基准的最大偏离（百分比）
	DeltaPts float64 // 与正文基准之差（百分点，=分值差*100）
}

// Report 是一次校验的汇总。
type Report struct {
	Fields    int
	Occs      int
	Conflicts []Conflict
}

// ConflictRate 是有分叉字段占字段集合的比例。
func (r Report) ConflictRate() float64 {
	if r.Fields == 0 {
		return 0
	}
	return float64(len(r.Conflicts)) / float64(r.Fields)
}

// String 输出便于人工核对的一行。
func (c Conflict) String() string {
	return fmt.Sprintf("字段=%s 个数=%d 正文=[%s] 表格=[%s] 偏差=%.1f%% (%.2f 个百分点)",
		c.Field, c.Count, joinText(c.Body), joinText(c.Table), c.DeltaPct, c.DeltaPts)
}

func joinText(os []Occ) string {
	parts := make([]string, 0, len(os))
	for _, o := range os {
		t := o.Text
		if o.Row >= 0 {
			t = fmt.Sprintf("第%d行:%s", o.Row, t)
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, ",")
}

// ---- 数值解析 ----

var numRe = regexp.MustCompile(
	`百分之[-+]?[0-9]+(?:\.[0-9]+)?|` + // 百分之18
		`百分之[零一二三四五六七八九十百千万两]+|` + // 百分之十八
		`[零一二三四五六七八九十百千万两]+成|` + // 两成
		`[零一二三四五六七八九十百千万两]+分之[零一二三四五六七八九十百千万两]+|` + // 十分之三
		`[-+]?[0-9]+(?:\.[0-9]+)?(?:[eE][-+]?[0-9]+)?%|` + // 18%
		`[-+]?[0-9]+(?:\.[0-9]+)?(?:[eE][-+]?[0-9]+)?|` + // 0.18
		`[零一二三四五六七八九十百千万两]+`) // 十八

// Parse 把数值原文解析成分值：18% / 0.18 / 百分之十八 → 18/100，两成 → 2/10。
func Parse(s string) (*big.Rat, bool) {
	t := strings.TrimSpace(s)
	t = strings.ReplaceAll(t, ",", "")
	if t == "" {
		return nil, false
	}
	if rest, ok := strings.CutPrefix(t, "百分之"); ok {
		if p, ok := parseDecimal(rest); ok {
			return new(big.Rat).Quo(p, big.NewRat(100, 1)), true
		}
		if p, ok := parseChinese(rest); ok {
			return new(big.Rat).Quo(p, big.NewRat(100, 1)), true
		}
		return nil, false
	}
	if strings.HasSuffix(t, "%") {
		if p, ok := parseDecimal(strings.TrimSuffix(t, "%")); ok {
			return new(big.Rat).Quo(p, big.NewRat(100, 1)), true
		}
		return nil, false
	}
	if strings.HasSuffix(t, "成") {
		if p, ok := parseChinese(strings.TrimSuffix(t, "成")); ok {
			return new(big.Rat).Quo(p, big.NewRat(10, 1)), true
		}
		return nil, false
	}
	// 十分之三 = 3/10；十二分之五 = 5/12
	if i := strings.Index(t, "分之"); i >= 0 {
		den, okD := parseChinese(t[:i])
		num, okN := parseChinese(t[i+len("分之"):])
		if okD && okN && den.Sign() != 0 {
			return new(big.Rat).Quo(num, den), true
		}
		return nil, false
	}
	if p, ok := parseDecimal(t); ok {
		return p, true
	}
	if p, ok := parseChinese(t); ok {
		return p, true
	}
	return nil, false
}

func parseDecimal(s string) (*big.Rat, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}

func parseChinese(s string) (*big.Rat, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	digits := map[rune]int{'零': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
		'五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	units := map[rune]int{'十': 10, '百': 100, '千': 1000}
	total, section, cur := 0, 0, 0
	seen := false
	for _, r := range s {
		if d, ok := digits[r]; ok {
			cur = d
			seen = true
			continue
		}
		if r == '万' {
			if !seen {
				section, cur = 1, 0
			}
			section += cur
			section *= 10000
			section += total
			total, section, cur = section, 0, 0
			seen = true
			continue
		}
		if u, ok := units[r]; ok {
			if !seen {
				cur = 1
			}
			if cur == 0 {
				return nil, false
			}
			section += cur * u
			cur = 0
			seen = true
			continue
		}
		return nil, false
	}
	section += cur
	if !seen || (section == 0 && total == 0) {
		return nil, false
	}
	return new(big.Rat).SetInt64(int64(total + section)), true
}

// ---- 回答切分 ----

// Answer 是拆分后的回答。
type Answer struct {
	Body  string
	Table [][]string // 第一行为表头
}

var tableRowRe = regexp.MustCompile(`^\s*\|.*\|.*$`)

// Split 把 Markdown 表格从正文里剥离。表格行必须首尾都有 |。
func Split(full string) Answer {
	lines := strings.Split(full, "\n")
	var body []string
	var rows [][]string
	inTable := false
	for i := 0; i < len(lines); i++ {
		ln := lines[i]
		if tableRowRe.MatchString(ln) {
			if !inTable {
				inTable = true
				rows = append(rows, splitRow(ln))
				if i+1 < len(lines) && isSeparator(lines[i+1]) {
					i++
				}
				continue
			}
			rows = append(rows, splitRow(ln))
			continue
		}
		if inTable && strings.TrimSpace(ln) == "" {
			continue
		}
		inTable = false
		body = append(body, ln)
	}
	return Answer{Body: strings.Join(body, "\n"), Table: rows}
}

func splitRow(ln string) []string {
	ln = strings.TrimSpace(ln)
	ln = strings.TrimPrefix(ln, "|")
	ln = strings.TrimSuffix(ln, "|")
	parts := strings.Split(ln, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func isSeparator(ln string) bool {
	if !tableRowRe.MatchString(ln) {
		return false
	}
	inner := strings.Trim(strings.TrimSpace(ln), "|")
	if !strings.Contains(inner, "-") {
		return false
	}
	for _, r := range inner {
		if r != '-' && r != ':' && r != ' ' && r != '\t' {
			return false
		}
	}
	return true
}

// ---- 抽取 ----

// Extract 抽取正文与表格里的全部数值出现。
// 正文：字段别名后最近的数值（限同一句）；表格：表头匹配字段，逐行取该列数值。
func Extract(a Answer, fields []Field) []Occ {
	var out []Occ
	for _, f := range fields {
		for _, raw := range pickBody(a.Body, f.Aliases) {
			if v, ok := Parse(raw); ok {
				out = append(out, Occ{Field: f.Name, Sec: Body, Row: -1, Col: -1, Text: raw, Value: v})
			}
		}
	}
	if len(a.Table) > 1 {
		header := a.Table[0]
		for col, cell := range header {
			f := matchHeader(cell, fields)
			if f == nil {
				continue
			}
			for r := 1; r < len(a.Table); r++ {
				if col >= len(a.Table[r]) {
					continue
				}
				for _, raw := range numRe.FindAllString(a.Table[r][col], -1) {
					if v, ok := Parse(raw); ok {
						out = append(out, Occ{Field: f.Name, Sec: Table, Row: r, Col: col, Text: raw, Value: v})
					}
				}
			}
		}
	}
	return out
}

// buildAliasRe 把字段别名合成一个正则；长别名优先，避免 "增长率" 的命中被 "增长" 拆走。
func buildAliasRe(aliases []string) *regexp.Regexp {
	cp := append([]string(nil), aliases...)
	sort.Slice(cp, func(i, j int) bool { return len(cp[i]) > len(cp[j]) })
	esc := make([]string, 0, len(cp))
	for _, a := range cp {
		esc = append(esc, regexp.QuoteMeta(a))
	}
	return regexp.MustCompile("(?:" + strings.Join(esc, "|") + ")")
}

var sentenceEnd = "。！？!?\n"

// pickBody 在正文中为每个别名命中取其后最近的数值；同句内没有则向前回退取最近的。
// 每个命中最多产出一个数值，避免同一处被多个别名重复计数。
func pickBody(body string, aliases []string) []string {
	re := buildAliasRe(aliases)
	var out []string
	for _, loc := range re.FindAllStringIndex(body, -1) {
		// 向后：到句末或 40 个字符内
		after := body[loc[1]:]
		if i := strings.IndexAny(after, sentenceEnd); i >= 0 {
			after = after[:i]
		}
		if n := utf8.RuneCountInString(after); n > 40 {
			after = string([]rune(after)[:40])
		}
		if m := numRe.FindString(after); m != "" {
			out = append(out, m)
			continue
		}
		// 向前：同一句内最后一个数值
		before := body[:loc[0]]
		if i := strings.LastIndexAny(before, sentenceEnd); i >= 0 {
			before = before[i+1:]
		}
		if rs := []rune(before); len(rs) > 40 {
			before = string(rs[len(rs)-40:])
		}
		if ms := numRe.FindAllString(before, -1); len(ms) > 0 {
			out = append(out, ms[len(ms)-1])
		}
	}
	return out
}

func matchHeader(cell string, fields []Field) *Field {
	cell = strings.TrimSpace(cell)
	for i := range fields {
		for _, a := range fields[i].Aliases {
			if cell == a || strings.Contains(cell, a) || strings.Contains(a, cell) {
				return &fields[i]
			}
		}
	}
	return nil
}

// ---- 校验 ----

// Check 比较同一字段的多次出现。只有当字段在正文与表格都有数值时才比较，
// 且在比较时正文或表格内部的互相矛盾也计入分叉。
func Check(occs []Occ, fields []Field) Report {
	rep := Report{Fields: len(fields), Occs: len(occs)}
	for _, f := range fields {
		var all, b, t []Occ
		for _, o := range occs {
			if o.Field != f.Name {
				continue
			}
			all = append(all, o)
			if o.Sec == Body {
				b = append(b, o)
			} else {
				t = append(t, o)
			}
		}
		if len(all) < 2 || len(b) == 0 || len(t) == 0 {
			continue
		}
		base := b[0].Value
		var maxPct, maxPts float64
		conflict := false
		for _, o := range all[1:] {
			if o.Value.Cmp(base) == 0 {
				continue
			}
			conflict = true
			pct, pts := deviation(base, o.Value)
			if pct > maxPct {
				maxPct = pct
			}
			if pts > maxPts {
				maxPts = pts
			}
		}
		if conflict {
			rep.Conflicts = append(rep.Conflicts, Conflict{
				Field: f.Name, Body: b, Table: t, Count: len(all),
				DeltaPct: maxPct, DeltaPts: maxPts,
			})
		}
	}
	sort.Slice(rep.Conflicts, func(i, j int) bool { return rep.Conflicts[i].Field < rep.Conflicts[j].Field })
	return rep
}

// deviation 返回相对正文基准的百分比与分值差（百分点）。
func deviation(base, v *big.Rat) (pct, pts float64) {
	diff := new(big.Rat).Sub(v, base)
	abs := new(big.Rat).Abs(diff)
	if base.Sign() != 0 {
		q := new(big.Rat).Quo(abs, new(big.Rat).Abs(base))
		pct, _ = q.Float64()
		pct *= 100
	}
	pts, _ = diff.Float64()
	if pts < 0 {
		pts = -pts
	}
	pts *= 100
	return pct, pts
}

// Analyze 是 Split + Extract + Check 的便利入口。
func Analyze(full string, fields []Field) Report {
	return Check(Extract(Split(full), fields), fields)
}

// Hits 报告某字段在指定段落里是否出现了至少一个可解析数值。
func Hits(full string, f Field, sec Section) bool {
	a := Split(full)
	if sec == Body {
		return len(pickBody(a.Body, f.Aliases)) > 0
	}
	if len(a.Table) < 2 {
		return false
	}
	col := -1
	for c, cell := range a.Table[0] {
		if matchHeader(cell, []Field{f}) != nil {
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
