// Package sanitize 在提示词组装前清掉工具返回富文本里的网页标记。
//
// 识别域（可识别的标记类型，恰好五类）：
//
//	M1 paired-tag  普通开始/结束标签：<p>、</p>、<span class="x">…
//	M2 void-tag    空元素或自闭合标签：<br>、<br/>、<img src="…"/>…
//	M3 entity      HTML 实体：&nbsp;、&amp;、&#160;、&#xA0;
//	M4 comment     注释/声明：<!-- … -->、<!DOCTYPE …>、<![CDATA[ … ]]>
//	M5 raw-block   脚本/样式块：<script>…</script>、<style>…</style>
//
// 规则集合 Rules 与 MarkerTypes 一一对应，规则数 == 可识别标记类型数 == 5。
// 规则开启全集（默认 Clean）时，Clean 的输出满足不变量：Scan(out) 为空。
// 对“看似标签的正常内容”（泛型参数、比较式、被转义文档示例）会有误删，
// 误差集合与数量由 artifacts/sanitize 的 FP 语料实测。
package sanitize

import (
	"fmt"
	"strings"
)

// MarkerType 是一类可识别的网页标记。
type MarkerType string

// 五类标记。
const (
	MarkerPair    MarkerType = "paired-tag"
	MarkerVoid    MarkerType = "void-tag"
	MarkerEntity  MarkerType = "entity"
	MarkerComment MarkerType = "comment"
	MarkerBlock   MarkerType = "raw-block"
)

// MarkerTypes 是全部可识别标记类型，顺序稳定。
var MarkerTypes = []MarkerType{MarkerPair, MarkerVoid, MarkerEntity, MarkerComment, MarkerBlock}

// Rule 是一条清洗规则，只处理一种标记类型。
type Rule struct {
	ID   string
	Type MarkerType
	Desc string
}

// Rules 是清洗规则集合：每条规则对应且只对应一种标记类型。
var Rules = []Rule{
	{ID: "R1", Type: MarkerPair, Desc: "删除普通开始/结束标签"},
	{ID: "R2", Type: MarkerVoid, Desc: "删除空元素与自闭合标签"},
	{ID: "R3", Type: MarkerEntity, Desc: "删除 HTML 实体引用"},
	{ID: "R4", Type: MarkerComment, Desc: "删除注释、DOCTYPE 与 CDATA 段"},
	{ID: "R5", Type: MarkerBlock, Desc: "整段删除 script/style 块"},
}

// RuleFor 返回处理某标记类型的规则。
func RuleFor(t MarkerType) (Rule, bool) {
	for _, r := range Rules {
		if r.Type == t {
			return r, true
		}
	}
	return Rule{}, false
}

// Marker 是扫描到的一处标记。
type Marker struct {
	Type       MarkerType
	Start, End int // 字节偏移，左闭右开
	Text       string
}

// voidNames 是 HTML 空元素名。
var voidNames = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

// rawNames 是内容和标签一起整段删除的元素。
var rawNames = map[string]bool{"script": true, "style": true}

// Scan 从左到右扫描标记，返回全部命中（按 Start 升序、互不重叠）。
//
// 识别域由包注释的五类语法定义；不满足语法的文本（例如 "< b"、
// 没有闭合 ">" 的 "<"，或非空名的 "&;"）不算标记，原样保留。
func Scan(s string) []Marker {
	var out []Marker
	for i := 0; i < len(s); {
		switch s[i] {
		case '<':
			if m, ok := scanAngle(s, i); ok {
				out = append(out, m)
				i = m.End
				continue
			}
		case '&':
			if m, ok := scanEntity(s, i); ok {
				out = append(out, m)
				i = m.End
				continue
			}
		}
		i++
	}
	return out
}

// scanAngle 尝试在 i 处（s[i]=='<'）识别 M1/M2/M4/M5。
func scanAngle(s string, i int) (Marker, bool) {
	rest := s[i:]
	// M4a: HTML 注释。
	if strings.HasPrefix(rest, "<!--") {
		if j := strings.Index(rest[4:], "-->"); j >= 0 {
			end := i + 4 + j + 3
			return Marker{MarkerComment, i, end, s[i:end]}, true
		}
		return Marker{}, false
	}
	// M4b: DOCTYPE 声明。
	if hasPrefixFold(rest, "<!doctype") {
		if j := strings.IndexByte(rest, '>'); j >= 0 {
			end := i + j + 1
			return Marker{MarkerComment, i, end, s[i:end]}, true
		}
		return Marker{}, false
	}
	// M4c: CDATA 段。
	if strings.HasPrefix(rest, "<![CDATA[") {
		if j := strings.Index(rest[9:], "]]>"); j >= 0 {
			end := i + 9 + j + 3
			return Marker{MarkerComment, i, end, s[i:end]}, true
		}
		return Marker{}, false
	}
	// 标签语法：< 后可选 '/'，再是字母开头的元素名。
	p := i + 1
	closing := false
	if p < len(s) && s[p] == '/' {
		closing = true
		p++
	}
	nameStart := p
	for p < len(s) && isNameByte(s[p]) {
		p++
	}
	if p == nameStart || !isLetter(s[nameStart]) {
		return Marker{}, false
	}
	name := strings.ToLower(s[nameStart:p])
	// 找到标签结束的 '>'，跳过引号内的内容。
	q := p
	selfClose := false
	for q < len(s) {
		switch s[q] {
		case '"', '\'':
			quote := s[q]
			q++
			for q < len(s) && s[q] != quote {
				q++
			}
			if q >= len(s) {
				return Marker{}, false
			}
			q++
			continue
		case '>':
			if q > 0 && s[q-1] == '/' {
				selfClose = true
			}
			q++
			// M5: script/style 开标签连同块内容一起删。
			if !closing && rawNames[name] {
				closeTok := "</" + name
				if k := indexFold(s[q:], closeTok); k >= 0 {
					p2 := q + k
					if e := strings.IndexByte(s[p2:], '>'); e >= 0 {
						end := p2 + e + 1
						return Marker{MarkerBlock, i, end, s[i:end]}, true
					}
				}
			}
			// 结束标签归入 paired-tag，与开始标签同一条规则（R1）删除；
			// 空元素与自闭合标签归入 void-tag（R2）。
			m := Marker{MarkerPair, i, q, s[i:q]}
			if !closing && (selfClose || voidNames[name]) {
				m.Type = MarkerVoid
			}
			return m, true
		default:
			q++
		}
	}
	return Marker{}, false
}

// scanEntity 尝试在 i 处（s[i]=='&'）识别 M3。
// 允许数字实体（&#123; / &#xA0;）与长度 ≥2 的命名实体（&nbsp;），
// 因此纯文本里的 "R&D;"、"AT&T;" 不会被误判。
func scanEntity(s string, i int) (Marker, bool) {
	p := i + 1
	if p < len(s) && s[p] == '#' {
		p++
		hex := false
		if p < len(s) && (s[p] == 'x' || s[p] == 'X') {
			hex = true
			p++
		}
		ds := p
		for p < len(s) && isDigit(s[p], hex) {
			p++
		}
		if p == ds || p >= len(s) || s[p] != ';' {
			return Marker{}, false
		}
		end := p + 1
		return Marker{MarkerEntity, i, end, s[i:end]}, true
	}
	if !isLetter(byteAt(s, p)) {
		return Marker{}, false
	}
	ns := p
	for p < len(s) && isLetter(byteAt(s, p)) {
		p++
	}
	if p-ns < 2 || p >= len(s) || s[p] != ';' {
		return Marker{}, false
	}
	end := p + 1
	return Marker{MarkerEntity, i, end, s[i:end]}, true
}

// Clean 用全部规则清洗，返回干净文本与逐规则计数。
func Clean(s string) (string, Report) { return CleanWith(s, nil) }

// CleanWith 只启用给定规则（nil 表示全部）；关闭的规则命中原样保留。
//
// 删除可能让两侧残留文本拼成新的标记（例如删掉 "<foo>" 后 "&am" 与 "p;"
// 拼成 "&amp;"），因此反复扫描到不动点才返回。每次有删除时文本至少缩短
// 1 字节，循环必然终止；全量规则下返回值满足 Scan(out) == nil。
func CleanWith(s string, enabled []Rule) (string, Report) {
	on := map[MarkerType]bool{}
	if enabled == nil {
		for _, t := range MarkerTypes {
			on[t] = true
		}
	} else {
		for _, r := range enabled {
			on[r.Type] = true
		}
	}
	cur := s
	rep := Report{ByType: map[MarkerType]int{}, ByRule: map[string]int{}}
	for {
		next, r := cleanOnce(cur, on)
		rep.Removed += r.Removed
		for k, v := range r.ByType {
			rep.ByType[k] += v
		}
		for k, v := range r.ByRule {
			rep.ByRule[k] += v
		}
		if r.Removed == 0 {
			return cur, rep
		}
		cur = next
	}
}

// cleanOnce 做一遍从左到右的删除。
func cleanOnce(s string, on map[MarkerType]bool) (string, Report) {
	ms := Scan(s)
	rep := Report{ByType: map[MarkerType]int{}, ByRule: map[string]int{}}
	if len(ms) == 0 {
		return s, rep
	}
	var b strings.Builder
	b.Grow(len(s))
	prev := 0
	for _, m := range ms {
		b.WriteString(s[prev:m.Start])
		if on[m.Type] {
			rep.Removed++
			rep.ByType[m.Type]++
			if r, ok := RuleFor(m.Type); ok {
				rep.ByRule[r.ID]++
			}
		} else {
			b.WriteString(m.Text)
		}
		prev = m.End
	}
	b.WriteString(s[prev:])
	return b.String(), rep
}

// Report 是一次清洗的计数。
type Report struct {
	Removed int
	ByType  map[MarkerType]int
	ByRule  map[string]int
}

// String 输出便于日志的一行摘要。
func (r Report) String() string {
	parts := make([]string, 0, len(Rules))
	for _, rule := range Rules {
		parts = append(parts, fmt.Sprintf("%s=%d", rule.ID, r.ByRule[rule.ID]))
	}
	return fmt.Sprintf("removed=%d %s", r.Removed, strings.Join(parts, " "))
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func indexFold(s, sub string) int {
	return strings.Index(strings.ToLower(s), strings.ToLower(sub))
}

func byteAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

func isNameByte(b byte) bool {
	return isLetter(b) || (b >= '0' && b <= '9') || b == '-' || b == ':' || b == '_'
}

func isLetter(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }

func isDigit(b byte, hex bool) bool {
	if b >= '0' && b <= '9' {
		return true
	}
	return hex && ((b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F'))
}
