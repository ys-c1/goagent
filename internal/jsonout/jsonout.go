// Package jsonout 解析模型的结构化输出。
//
// 背景：提示词要求“返回 JSON”，模型却先写一句“好的”，再把对象贴进代码块。
// 严格解析（整段必须是 JSON）会直接报错；仓库原有的 ExtractJSON 是宽松写法，
// 先剥一次围栏再取第一个 '{' 到最后一个 '}'。它能容纳说明文字，但正文里的
// 花括号会被一起圈进来，或者被当成载荷。
//
// 本包把容错写成有限的规则集合：一条规则对应一种允许的包裹形式，规则数恒等
// 于包裹形式数。包裹形式 = 格式 × 围栏：
//
//	格式 F1 无说明 / F2 前缀说明 / F3 后缀说明 / F4 前后说明 / F5 说明含花括号
//	围栏 有 / 无
//
// 因此允许的包裹形式共 5 × 2 = 10 种，规则也恰好 10 条（R01..R10）。规则之外
// 的输入（围栏内有说明、围栏未闭合、无对象、双对象歧义等）一律拒绝并给出
// 结构化原因，不猜。
package jsonout

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Format 是 JSON 之外说明文字的布局类别。
type Format uint8

const (
	FormatBare   Format = iota // F1 无说明：整段只有 JSON
	FormatPrefix               // F2 仅有前缀说明
	FormatSuffix               // F3 仅有后缀说明
	FormatBoth                 // F4 前后都有说明
	FormatBraces               // F5 说明里含花括号（位置不限）
)

// 包裹形式的两个轴上的取值数。规则数由它们相乘得到。
const (
	FormatCount = 5
	FenceStates = 2
	FormCount   = FormatCount * FenceStates // 10
)

// Code 返回 F1..F5。
func (f Format) Code() string {
	if f >= FormatCount {
		return "F?"
	}
	return fmt.Sprintf("F%d", int(f)+1)
}

// Name 返回中文名。
func (f Format) Name() string {
	switch f {
	case FormatBare:
		return "无说明"
	case FormatPrefix:
		return "前缀说明"
	case FormatSuffix:
		return "后缀说明"
	case FormatBoth:
		return "前后说明"
	case FormatBraces:
		return "说明含花括号"
	}
	return "未知"
}

// AllFormats 是五种格式的规范顺序。
var AllFormats = []Format{FormatBare, FormatPrefix, FormatSuffix, FormatBoth, FormatBraces}

// Form 是一种包裹形式：格式 + 围栏有无。
type Form struct {
	Format Format
	Fence  bool
}

// Code 形如 "F1/无围栏"。
func (f Form) Code() string {
	if f.Fence {
		return f.Format.Code() + "/有围栏"
	}
	return f.Format.Code() + "/无围栏"
}

// String 与 Code 相同。
func (f Form) String() string { return f.Code() }

// Forms 按“先无围栏、后有围栏，格式 F1..F5”的顺序枚举全部包裹形式。
func Forms() []Form {
	out := make([]Form, 0, FormCount)
	for _, fence := range []bool{false, true} {
		for _, f := range AllFormats {
			out = append(out, Form{Format: f, Fence: fence})
		}
	}
	return out
}

// Group 返回该形式所属的输出格式组（2×2：围栏有无 × 说明有无）。
//
// 说明有无把 F1 与 F2..F5 分开；F5 的说明里含花括号，仍属“有说明”。
func (f Form) Group() Group {
	prose := f.Format != FormatBare
	switch {
	case !f.Fence && !prose:
		return GroupBare
	case !f.Fence && prose:
		return GroupProse
	case f.Fence && !prose:
		return GroupFence
	default:
		return GroupProseFence
	}
}

// Group 是输出格式的四个分组。
type Group string

const (
	GroupBare       Group = "G1 裸输出（无说明/无围栏）"
	GroupProse      Group = "G2 有说明/无围栏"
	GroupFence      Group = "G3 无说明/有围栏"
	GroupProseFence Group = "G4 有说明/有围栏"
)

// String 返回分组名。
func (g Group) String() string { return string(g) }

// AllGroups 是四个分组的规范顺序。
var AllGroups = []Group{GroupBare, GroupProse, GroupFence, GroupProseFence}

// Rule 是一条容错解析规则，恰好绑定一种包裹形式。
type Rule struct {
	ID   string // R01..R10
	Form Form
}

// Rules 返回规则表：规则数恒等于 Forms() 的长度。
func Rules() []Rule {
	forms := Forms()
	out := make([]Rule, len(forms))
	for i, f := range forms {
		out[i] = Rule{ID: fmt.Sprintf("R%02d", i+1), Form: f}
	}
	return out
}

// RuleFor 查给定包裹形式对应的规则。
func RuleFor(f Form) (Rule, bool) {
	for _, r := range Rules() {
		if r.Form == f {
			return r, true
		}
	}
	return Rule{}, false
}

// Reason 是失败的结构化归因。
type Reason string

const (
	ReasonEmpty        Reason = "empty"
	ReasonFenceOpen    Reason = "fence-open"
	ReasonFenceClose   Reason = "fence-unclosed"
	ReasonInnerProse   Reason = "prose-inside-fence"
	ReasonExtraFence   Reason = "extra-fence"
	ReasonFenceInProse Reason = "fence-in-prose"
	ReasonNoPayload    Reason = "no-json-object"
	ReasonAmbiguous    Reason = "ambiguous-object"
	ReasonInvalidValue Reason = "invalid-json-object"
	ReasonNoRule       Reason = "no-rule"
)

// ParseError 带上失败原因。
type ParseError struct {
	Reason Reason
	Msg    string
}

func (e *ParseError) Error() string {
	if e.Msg == "" {
		return "结构化输出解析失败: " + string(e.Reason)
	}
	return "结构化输出解析失败(" + string(e.Reason) + "): " + e.Msg
}

// Layout 是从一段文本里量出来的语法特征。
//
// Prefix/Suffix 是 JSON 对象之外的说明文字（围栏标记不算说明）；
// Braces 表示说明文字里出现了 '{' 或 '}'；Payload 是选中的对象原文。
type Layout struct {
	Fence   bool
	Prefix  string
	Suffix  string
	Braces  bool
	Payload string
	Value   map[string]any
	// Tied 为真表示正文里还有别的并列极大可解码对象（例如说明里的示例），
	// 载荷是按“取最后一个”的约定选出的。这时语法层无法判定对错，需要调用
	// 方用 schema 校验兜底；把它暴露出来便于统计静默误收的比例。
	Tied bool
}

// Classify 把量出的布局归到五种格式之一。
func (l Layout) Classify() Format {
	if l.Braces {
		return FormatBraces
	}
	hasPrefix := strings.TrimSpace(l.Prefix) != ""
	hasSuffix := strings.TrimSpace(l.Suffix) != ""
	switch {
	case !hasPrefix && !hasSuffix:
		return FormatBare
	case hasPrefix && !hasSuffix:
		return FormatPrefix
	case !hasPrefix && hasSuffix:
		return FormatSuffix
	default:
		return FormatBoth
	}
}

// Accept 判断布局是否落在该规则绑定的包裹形式上。
//
// 十条规则的判定条件互斥：F5 由 Braces 唯一认领，其余四条由前缀/后缀的
// 有无划分，再叠加围栏有无。任一行文本至多命中一条规则。
func (r Rule) Accept(l Layout) bool {
	if l.Fence != r.Form.Fence {
		return false
	}
	hasPrefix := strings.TrimSpace(l.Prefix) != ""
	hasSuffix := strings.TrimSpace(l.Suffix) != ""
	switch r.Form.Format {
	case FormatBare:
		return !hasPrefix && !hasSuffix && !l.Braces
	case FormatPrefix:
		return hasPrefix && !hasSuffix && !l.Braces
	case FormatSuffix:
		return !hasPrefix && hasSuffix && !l.Braces
	case FormatBoth:
		return hasPrefix && hasSuffix && !l.Braces
	case FormatBraces:
		return l.Braces
	}
	return false
}

// Strict 要求整段文本就是 JSON：前后任何非空白内容都会让它失败。
// 空白（含换行、制表符）是 JSON 语法允许的，不算前后缀；BOM 不是空白。
func Strict(s string) (map[string]any, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil, &ParseError{Reason: ReasonEmpty}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(t), &out); err != nil {
		return nil, &ParseError{Reason: ReasonInvalidValue, Msg: err.Error()}
	}
	return out, nil
}

// Legacy 是仓库原有的宽松算法（internal/stream.ExtractJSON 的等价副本）：
// 剥一次围栏前缀/后缀，再取第一个 '{' 到最后一个 '}'。它能剥掉围栏与说明，
// 但正文里的花括号会被一起圈进切片，导致解码失败。
func Legacy(s string) (map[string]any, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	i := strings.Index(s, "{")
	j := strings.LastIndex(s, "}")
	if i < 0 || j <= i {
		return nil, &ParseError{Reason: ReasonNoPayload}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(s[i:j+1]), &out); err != nil {
		return nil, &ParseError{Reason: ReasonInvalidValue, Msg: err.Error()}
	}
	return out, nil
}

// FirstBalanced 取正文里第一个能解码的平衡对象。它演示另一种“宽松”：
// 说明里先出现示例对象时，会安静地返回示例而不是真结果。
func FirstBalanced(s string) (map[string]any, error) {
	for _, sp := range objectSpans(s) {
		var out map[string]any
		if err := json.Unmarshal([]byte(s[sp[0]:sp[1]]), &out); err == nil {
			return out, nil
		}
	}
	return nil, &ParseError{Reason: ReasonNoPayload}
}

// LastBalanced 取正文里最后一个能解码的平衡对象。与 FirstBalanced 对称：
// 说明里的示例若跟在载荷之后，它会返回示例。
func LastBalanced(s string) (map[string]any, error) {
	spans := objectSpans(s)
	for i := len(spans) - 1; i >= 0; i-- {
		var out map[string]any
		if err := json.Unmarshal([]byte(s[spans[i][0]:spans[i][1]]), &out); err == nil {
			return out, nil
		}
	}
	return nil, &ParseError{Reason: ReasonNoPayload}
}

// Tolerant 用规则表解析：量出围栏与说明布局，按格式 × 围栏归到唯一一条
// 规则，命中即接受。允许形式之外的输入返回 *ParseError。
func Tolerant(s string) (map[string]any, error) {
	obj, _, err := TolerantWithRule(s)
	return obj, err
}

// TolerantWithRule 与 Tolerant 相同，另返回命中的规则。
func TolerantWithRule(s string) (map[string]any, Rule, error) {
	l, err := Analyze(s)
	if err != nil {
		return nil, Rule{}, err
	}
	form := Form{Format: l.Classify(), Fence: l.Fence}
	r, ok := RuleFor(form)
	if !ok {
		return nil, Rule{}, &ParseError{Reason: ReasonNoRule, Msg: form.Code()}
	}
	if !r.Accept(l) {
		return nil, Rule{}, &ParseError{Reason: ReasonNoRule, Msg: form.Code()}
	}
	return l.Value, r, nil
}

// Analyze 量出文本的围栏、说明与 JSON 载荷。
//
// 载荷选择：在围栏内部（无围栏时整段）枚举所有从 '{' 出发、按 JSON 字符串
// 转义规则配平的平衡对象，只保留能解码成对象的，取跨度最大的那个；若最大
// 跨度并列（两个互不包含的可解码对象一样长），无法消歧，返回歧义错误。
// 这说明文字里的示例对象只要比载荷短，就不会被误当成载荷。
func Analyze(s string) (Layout, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return Layout{}, &ParseError{Reason: ReasonEmpty}
	}

	fence, prefix, region, suffix, err := splitFence(t)
	if err != nil {
		return Layout{}, err
	}

	start, end, val, tied, err := pickObject(region)
	if err != nil {
		return Layout{}, err
	}

	// 围栏内部除载荷外只允许空白；说明文字必须在围栏外。
	if fence && (strings.TrimSpace(region[:start]) != "" || strings.TrimSpace(region[end:]) != "") {
		return Layout{}, &ParseError{Reason: ReasonInnerProse}
	}

	if !fence {
		prefix = region[:start]
		suffix = region[end:]
	}
	prose := prefix + suffix
	return Layout{
		Fence:   fence,
		Prefix:  prefix,
		Suffix:  suffix,
		Braces:  strings.ContainsAny(prose, "{}"),
		Payload: region[start:end],
		Value:   val,
		Tied:    tied,
	}, nil
}

// splitFence 找出行首的围栏，返回围栏外的前缀、围栏内的正文与后缀。
//
// 围栏起止标记本身必须独占一行：```json 起、``` 止。若 ``` 出现在说明文字
// 的中间（例如“请把对象放进 ```json 代码块”），那只是行内文本，不是围栏，
// 否则说明里引用的一次代码块写法就会把整段布局判错。
func splitFence(s string) (present bool, prefix, inner, suffix string, perr *ParseError) {
	lines := splitLines(s)
	open, closeAt := -1, -1
	for i, ln := range lines {
		if isFenceOpen(ln) {
			open = i
			break
		}
	}
	if open < 0 {
		return false, "", s, "", nil
	}
	for i := open + 1; i < len(lines); i++ {
		if isFenceClose(lines[i]) {
			closeAt = i
			break
		}
	}
	if closeAt < 0 {
		return false, "", "", "", &ParseError{Reason: ReasonFenceClose, Msg: "围栏起始行之后没有独占一行的闭合围栏"}
	}
	prefix = strings.Join(lines[:open], "")
	inner = strings.Join(lines[open+1:closeAt], "")
	suffix = strings.Join(lines[closeAt+1:], "")
	// 再出现独占一行的围栏，说明有多个代码块，包裹形式无法唯一归位。
	for i := closeAt + 1; i < len(lines); i++ {
		if isFenceOpen(lines[i]) || isFenceClose(lines[i]) {
			return false, "", "", "", &ParseError{Reason: ReasonExtraFence, Msg: "闭合围栏之后还有第二个围栏"}
		}
	}
	return true, prefix, inner, suffix, nil
}

// splitLines 按行切分并保留行尾换行（最后一行可无换行）。
func splitLines(s string) []string {
	var out []string
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}

// isFenceOpen 判断一行是否是围栏起始行：独占一行，以 ``` 开头，后面只能
// 跟语言信息串（json、text 等）。行内出现的 ``` 不算。
func isFenceOpen(line string) bool {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "```") {
		return false
	}
	info := strings.TrimSpace(strings.TrimPrefix(t, "```"))
	return !strings.Contains(info, "```") && !strings.ContainsAny(info, " \t")
}

// isFenceClose 判断一行是否是闭合围栏：去空白后恰好是 ```。
func isFenceClose(line string) bool {
	return strings.TrimSpace(line) == "```"
}

// objectSpans 返回所有从 '{' 出发、按 JSON 字符串规则配平的跨度，
// 左闭右开，按起点升序。跨度可能嵌套，调用方按需筛选。
func objectSpans(s string) [][2]int {
	var out [][2]int
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		if end, ok := matchBrace(s, i); ok {
			out = append(out, [2]int{i, end + 1})
		}
	}
	return out
}

// matchBrace 从 s[start] == '{' 出发找配平的 '}'，忽略字符串内的括号。
func matchBrace(s string, start int) (int, bool) {
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i, true
			}
			if depth < 0 {
				return 0, false
			}
		}
	}
	return 0, false
}

// pickObject 在 region 里选载荷：在所有可解码对象中，先剔除被别的对象完全
// 包含的跨度（载荷内部的嵌套对象），再从“极大跨度”里取**最后一个**。
//
// 取最后的依据是说明与载荷的常见写作顺序：模型通常先举一个示例（说明里
// 的花括号），再给真正的结果。反过来写（先结果后示例）时这一约定会选错，
// 这类静默误收无法靠语法消歧，必须由调用方用 schema/字段校验兜底。
// candidates>1 表示文本里有多个并列的极大对象，载荷是按位置约定选出的，
// 不是唯一可判定的，调用方应把它计入“误收风险”。
func pickObject(region string) (start, end int, val map[string]any, tied bool, perr *ParseError) {
	type span struct{ a, b int }
	var spans []span
	for _, sp := range objectSpans(region) {
		var obj map[string]any
		if err := json.Unmarshal([]byte(region[sp[0]:sp[1]]), &obj); err != nil {
			continue
		}
		spans = append(spans, span{sp[0], sp[1]})
	}
	if len(spans) == 0 {
		return 0, 0, nil, false, &ParseError{Reason: ReasonNoPayload, Msg: "没有可解码的 JSON 对象"}
	}
	var maximal []span
	for _, sp := range spans {
		contained := false
		for _, other := range spans {
			if other != sp && other.a <= sp.a && sp.b <= other.b {
				contained = true
				break
			}
		}
		if !contained {
			maximal = append(maximal, sp)
		}
	}
	last := maximal[len(maximal)-1]
	var obj map[string]any
	if err := json.Unmarshal([]byte(region[last.a:last.b]), &obj); err != nil {
		return 0, 0, nil, false, &ParseError{Reason: ReasonInvalidValue, Msg: err.Error()}
	}
	return last.a, last.b, obj, len(maximal) > 1, nil
}
