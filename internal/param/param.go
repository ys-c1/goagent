// Package param 实现工具参数的逐字段容错解析。
//
// 审稿意见指出：模型把数量写成字符串（如 {"top_k":"3"}）时，
// 按强类型直接反序列化会让整次工具调用失败。本包把容错粒度下放到
// 每一个字段：每个 Field 独立选择 ModeStrict（只接受 JSON 原生类型，
// 不符即拒）或 ModeLenient（对字符串数字等常见异形做受控归一化，
// 并把有损转换标记出来）。策略层只决定每个字段用哪种模式，
// 解析层不做策略猜测。
package param

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Mode 是单个字段的容错模式。
type Mode int

const (
	// ModeStrict 严格：只接受与 Kind 一致的 JSON 原生类型，
	// 类型/枚举/范围不符一律拒绝（宁可调用失败，也不静默改写）。
	ModeStrict Mode = iota
	// ModeLenient 宽松：在严格类型之外，接受字符串形态的数字、
	// 布尔词、枚举别名等并做受控归一化；无法安全归一化时仍拒绝。
	ModeLenient
)

// String 返回模式名（日志/报告用）。
func (m Mode) String() string {
	if m == ModeLenient {
		return "lenient"
	}
	return "strict"
}

// Kind 是字段的业务类型。
type Kind int

const (
	KindString Kind = iota
	KindInt
	KindFloat
	KindBool
	KindEnum
)

// String 返回类型名。
func (k Kind) String() string {
	switch k {
	case KindString:
		return "string"
	case KindInt:
		return "int"
	case KindFloat:
		return "float"
	case KindBool:
		return "bool"
	case KindEnum:
		return "enum"
	default:
		return "unknown"
	}
}

// Field 是一个字段的声明：类型、该字段独立的容错模式、
// 枚举集合/别名与数值范围。
type Field struct {
	Name    string
	Kind    Kind
	Mode    Mode
	Enum    []string          // KindEnum 的合法规范值（严格模式精确匹配）
	Aliases map[string]string // 归一化别名 -> 规范枚举值（仅宽松模式使用）
	Min     *float64          // 可选下界（两种模式都强制）
	Max     *float64          // 可选上界（两种模式都强制）
	// Risk 是该字段宽松模式下“错值率”的风险估计 e_i（占比），
	// 由校准日志统计后填入；仅用于策略排序与报告，不参与解析。
	Risk float64
}

// Outcome 是单个字段一次解析的结果，同时用于日志与逐条核对。
type Outcome struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Mode         string `json:"mode"`
	Raw          string `json:"raw_token"` // 原始 JSON token 文本（含引号）
	Native       string `json:"native_type"`
	Accepted     bool   `json:"accepted"`
	Value        any    `json:"value,omitempty"`
	Coerced      bool   `json:"coerced"` // 是否经过类型/形态转换
	Lossy        bool   `json:"lossy"`   // 转换是否有损（截断/前缀提取等）
	Path         string `json:"path"`    // 归一化路径
	Reason       string `json:"reason,omitempty"`
	RangeChecked bool   `json:"range_checked,omitempty"`
}

// Report 是一次调用所有字段的解析报告。
type Report struct {
	Tool     string         `json:"tool"`
	Outcomes []Outcome      `json:"outcomes"`
	Values   map[string]any `json:"values"`
}

// OK 表示所有字段在各自模式下都被接受。
func (r *Report) OK() bool {
	if r == nil {
		return false
	}
	for i := range r.Outcomes {
		if !r.Outcomes[i].Accepted {
			return false
		}
	}
	return true
}

// Rejected 返回被拒字段名。
func (r *Report) Rejected() []string {
	var out []string
	for i := range r.Outcomes {
		if !r.Outcomes[i].Accepted {
			out = append(out, r.Outcomes[i].Name)
		}
	}
	return out
}

// RejectSummary 汇总逐字段拒绝原因，供工具层返回可读错误。
func (r *Report) RejectSummary() string {
	var b strings.Builder
	for i := range r.Outcomes {
		o := &r.Outcomes[i]
		if o.Accepted {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		fmt.Fprintf(&b, "%s[%s]: %s", o.Name, o.Mode, o.Reason)
	}
	return b.String()
}

// Schema 是一个工具的字段集合（顺序即声明/日志顺序）。
type Schema struct {
	Tool   string
	Fields []Field
}

// Field 按名取字段。
func (s *Schema) Field(name string) (Field, bool) {
	for _, f := range s.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return Field{}, false
}

// Parse 按各字段声明的 Mode 解析整段工具参数 JSON。
// 顶层不是 JSON 对象时返回错误；字段级失败体现在 Report 中而非返回 error，
// 以便调用方拿到逐字段原因。
func (s *Schema) Parse(rawJSON string) (*Report, error) {
	return s.ParseWithModes(rawJSON, nil)
}

// ParseWithModes 与 Parse 相同，但用 override 临时覆盖字段模式
// （用于策略反事实评估；nil 表示沿用 Field.Mode）。
func (s *Schema) ParseWithModes(rawJSON string, override map[string]Mode) (*Report, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(rawJSON), &obj); err != nil {
		return nil, fmt.Errorf("参数不是合法 JSON 对象: %w", err)
	}
	rep := &Report{Tool: s.Tool, Values: map[string]any{}}
	for _, f := range s.Fields {
		mode := f.Mode
		if m, ok := override[f.Name]; ok {
			mode = m
		}
		ff := f
		ff.Mode = mode
		tok, present := obj[f.Name]
		if !present {
			rep.Outcomes = append(rep.Outcomes, Outcome{
				Name: f.Name, Kind: f.Kind.String(), Mode: mode.String(),
				Native: "missing", Accepted: false,
				Reason: "缺少必填字段",
			})
			continue
		}
		o := ParseField(ff, string(tok))
		rep.Outcomes = append(rep.Outcomes, o)
		if o.Accepted {
			rep.Values[f.Name] = o.Value
		}
	}
	return rep, nil
}

// ParseField 按字段模式解析单个原始 JSON token。
// rawToken 是该字段值的原始 JSON 文本，例如 `"3"`、`3`、`true`。
// 该函数无副作用，供 Campaign 对同一 token 同时跑严格/宽松两种反事实。
func ParseField(f Field, rawToken string) Outcome {
	tok := strings.TrimSpace(rawToken)
	o := Outcome{
		Name:   f.Name,
		Kind:   f.Kind.String(),
		Mode:   f.Mode.String(),
		Raw:    tok,
		Native: nativeType(tok),
	}
	if tok == "" {
		o.Reason = "空 token"
		return o
	}
	var (
		val any
		err error
	)
	switch f.Kind {
	case KindString:
		val, err = parseString(f, tok, &o)
	case KindInt:
		val, err = parseInt(f, tok, &o)
	case KindFloat:
		val, err = parseFloat(f, tok, &o)
	case KindBool:
		val, err = parseBool(f, tok, &o)
	case KindEnum:
		val, err = parseEnum(f, tok, &o)
	default:
		err = fmt.Errorf("未知字段类型 %d", f.Kind)
	}
	if err != nil {
		o.Accepted = false
		o.Reason = err.Error()
		return o
	}
	if !checkRange(f, val) {
		o.Accepted = false
		o.Reason = rangeReason(f, val)
		return o
	}
	o.Accepted = true
	o.Value = val
	if f.Min != nil || f.Max != nil {
		o.RangeChecked = true
	}
	return o
}

func nativeType(tok string) string {
	switch {
	case tok == "null":
		return "null"
	case strings.HasPrefix(tok, `"`):
		return "string"
	case tok == "true" || tok == "false":
		return "bool"
	case strings.HasPrefix(tok, "{"):
		return "object"
	case strings.HasPrefix(tok, "["):
		return "array"
	case tok != "" && (tok[0] == '-' || (tok[0] >= '0' && tok[0] <= '9')):
		return "number"
	default:
		return "unknown"
	}
}

func jsonString(tok string) (string, error) {
	var s string
	if err := json.Unmarshal([]byte(tok), &s); err != nil {
		return "", fmt.Errorf("字符串 token 非法: %w", err)
	}
	return s, nil
}

// normalizeDigits 做容错归一化：全角数字/空格转半角，去掉千分位逗号与空白。
func normalizeDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 0xFF10 && r <= 0xFF19: // 全角 ０-９
			b.WriteRune('0' + (r - 0xFF10))
		case r == 0x3000 || r == ' ': // 表意文字空格 / ASCII 空格
			continue
		case r == ',': // 千分位
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

var (
	leadingNumber = regexp.MustCompile(`^[+-]?\d+`)
	leadingFloat  = regexp.MustCompile(`^[+-]?(\d+\.\d*|\.\d+|\d+)`)
)

func parseString(f Field, tok string, o *Outcome) (any, error) {
	if o.Native == "string" {
		s, err := jsonString(tok)
		if err != nil {
			return nil, err
		}
		o.Path = "native-string"
		return s, nil
	}
	if f.Mode == ModeStrict {
		return nil, fmt.Errorf("类型不符: 期望 string，实得 %s", o.Native)
	}
	// 宽松：把标量原生值转成字符串。
	switch o.Native {
	case "bool":
		o.Coerced = true
		o.Path = "bool->string"
		return tok, nil
	case "number":
		o.Coerced = true
		o.Path = "number->string"
		return tok, nil
	default:
		return nil, fmt.Errorf("宽松模式也无法把 %s 归一为 string", o.Native)
	}
}

func parseInt(f Field, tok string, o *Outcome) (any, error) {
	if o.Native == "number" {
		// 严格模式复刻 encoding/json 往 int 解码：只接受整数字面量。
		if f.Mode == ModeStrict {
			if i, err := strconv.ParseInt(tok, 10, 64); err == nil {
				o.Path = "native-int"
				return int(i), nil
			}
			return nil, fmt.Errorf("类型不符: 期望 int 整数字面量，实得 number %s", tok)
		}
		// 宽松：整数直接取；整值浮点可无损收编；非整值截断并标记有损。
		fl, err := strconv.ParseFloat(tok, 64)
		if err != nil {
			return nil, fmt.Errorf("数字无法解析为 int: %w", err)
		}
		if fl == math.Trunc(fl) && math.Abs(fl) < 1e15 {
			o.Coerced = true
			o.Path = "number-integral->int"
			return int(fl), nil
		}
		o.Coerced = true
		o.Lossy = true
		o.Path = "number-float->int(截断)"
		return int(math.Trunc(fl)), nil
	}
	if o.Native != "string" {
		if f.Mode == ModeStrict {
			return nil, fmt.Errorf("类型不符: 期望 number(int)，实得 %s", o.Native)
		}
		return nil, fmt.Errorf("无法把 %s 归一为 int", o.Native)
	}
	if f.Mode == ModeStrict {
		s, _ := jsonString(tok)
		return nil, fmt.Errorf("类型不符: 期望 number(int)，实得 string %q", s)
	}
	// 宽松字符串数字流水线。
	raw, err := jsonString(tok)
	if err != nil {
		return nil, err
	}
	t := normalizeDigits(strings.TrimSpace(raw))
	if i, err := strconv.ParseInt(t, 10, 64); err == nil {
		o.Coerced = true
		o.Path = "string->int(精确)"
		return int(i), nil
	}
	if fl, err := strconv.ParseFloat(t, 64); err == nil {
		o.Coerced = true
		o.Lossy = true
		o.Path = "string-float->int(截断)"
		return int(math.Trunc(fl)), nil
	}
	if m := leadingNumber.FindString(t); m != "" {
		if i, err := strconv.ParseInt(m, 10, 64); err == nil {
			o.Coerced = true
			o.Lossy = true
			o.Path = "前缀数字提取(有损)"
			return int(i), nil
		}
	}
	return nil, fmt.Errorf("字符串无法安全归一为 int: %q", raw)
}

func parseFloat(f Field, tok string, o *Outcome) (any, error) {
	if o.Native == "number" {
		fl, err := strconv.ParseFloat(tok, 64)
		if err != nil {
			return nil, fmt.Errorf("数字无法解析为 float: %w", err)
		}
		o.Path = "native-float"
		return fl, nil
	}
	if o.Native != "string" {
		if f.Mode == ModeStrict {
			return nil, fmt.Errorf("类型不符: 期望 number(float)，实得 %s", o.Native)
		}
		return nil, fmt.Errorf("无法把 %s 归一为 float", o.Native)
	}
	if f.Mode == ModeStrict {
		s, _ := jsonString(tok)
		return nil, fmt.Errorf("类型不符: 期望 number(float)，实得 string %q", s)
	}
	raw, err := jsonString(tok)
	if err != nil {
		return nil, err
	}
	t := normalizeDigits(strings.TrimSpace(raw))
	if fl, err := strconv.ParseFloat(t, 64); err == nil {
		o.Coerced = true
		o.Path = "string->float(精确)"
		return fl, nil
	}
	if m := leadingFloat.FindString(t); m != "" {
		if fl, err := strconv.ParseFloat(m, 64); err == nil {
			o.Coerced = true
			o.Lossy = true
			o.Path = "前缀小数提取(有损)"
			return fl, nil
		}
	}
	return nil, fmt.Errorf("字符串无法安全归一为 float: %q", raw)
}

var boolWords = map[string]bool{
	"true": true, "1": true, "yes": true, "y": true, "on": true,
	"是": true, "真": true, "开": true, "启用": true,
	"false": false, "0": false, "no": false, "n": false, "off": false,
	"否": false, "假": false, "关": false, "停用": false,
}

func parseBool(f Field, tok string, o *Outcome) (any, error) {
	if o.Native == "bool" {
		o.Path = "native-bool"
		return tok == "true", nil
	}
	if o.Native == "number" && f.Mode == ModeLenient {
		fl, err := strconv.ParseFloat(tok, 64)
		if err != nil {
			return nil, err
		}
		o.Coerced = true
		o.Path = "number->bool(非零即真)"
		return fl != 0, nil
	}
	if o.Native != "string" {
		if f.Mode == ModeStrict {
			return nil, fmt.Errorf("类型不符: 期望 bool，实得 %s", o.Native)
		}
		return nil, fmt.Errorf("无法把 %s 归一为 bool", o.Native)
	}
	if f.Mode == ModeStrict {
		s, _ := jsonString(tok)
		return nil, fmt.Errorf("类型不符: 期望 bool，实得 string %q", s)
	}
	raw, err := jsonString(tok)
	if err != nil {
		return nil, err
	}
	key := strings.ToLower(strings.TrimSpace(normalizeDigits(raw)))
	if b, ok := boolWords[key]; ok {
		o.Coerced = true
		o.Path = "string-word->bool"
		return b, nil
	}
	if b, err := strconv.ParseBool(key); err == nil {
		o.Coerced = true
		o.Path = "string-parsebool->bool"
		return b, nil
	}
	return nil, fmt.Errorf("字符串无法归一为 bool: %q", raw)
}

func parseEnum(f Field, tok string, o *Outcome) (any, error) {
	if o.Native != "string" {
		if f.Mode == ModeStrict {
			return nil, fmt.Errorf("类型不符: 期望 enum(string)，实得 %s", o.Native)
		}
		return nil, fmt.Errorf("无法把 %s 归一为 enum", o.Native)
	}
	s, err := jsonString(tok)
	if err != nil {
		return nil, err
	}
	// 严格：原生字符串且与合法值逐字相等（不做大小写/空白折叠）。
	if f.Mode == ModeStrict {
		for _, e := range f.Enum {
			if s == e {
				o.Path = "native-enum-exact"
				return e, nil
			}
		}
		return nil, fmt.Errorf("枚举值 %q 不在允许集合 %v", s, f.Enum)
	}
	// 宽松：原样命中 -> 大小写/空白折叠 -> 别名表。
	for _, e := range f.Enum {
		if s == e {
			o.Path = "enum-exact"
			return e, nil
		}
	}
	key := strings.ToLower(strings.TrimSpace(s))
	for _, e := range f.Enum {
		if key == strings.ToLower(strings.TrimSpace(e)) {
			o.Coerced = true
			o.Path = "enum-casefold"
			return e, nil
		}
	}
	if canon, ok := f.Aliases[key]; ok {
		o.Coerced = true
		o.Path = "enum-alias"
		return canon, nil
	}
	// 别名表的键也可能带全角/空格归一化形式。
	key2 := strings.ToLower(strings.TrimSpace(normalizeDigits(s)))
	if canon, ok := f.Aliases[key2]; ok {
		o.Coerced = true
		o.Path = "enum-alias-normalized"
		return canon, nil
	}
	return nil, fmt.Errorf("枚举值 %q 无法归一到 %v", s, f.Enum)
}

func checkRange(f Field, v any) bool {
	if f.Min == nil && f.Max == nil {
		return true
	}
	var x float64
	switch n := v.(type) {
	case int:
		x = float64(n)
	case int64:
		x = float64(n)
	case float64:
		x = n
	default:
		return true // 非数值类型不受数值范围约束
	}
	if f.Min != nil && x < *f.Min {
		return false
	}
	if f.Max != nil && x > *f.Max {
		return false
	}
	return true
}

func rangeReason(f Field, v any) string {
	return fmt.Sprintf("值 %v 超出范围 [%v, %v]", v, ptrVal(f.Min), ptrVal(f.Max))
}

func ptrVal(p *float64) any {
	if p == nil {
		return "-∞"
	}
	return *p
}
