package fieldorder

import (
	"encoding/json"
	"fmt"
	"strings"
)

// 本文件实现工单要求的“解析器取两种”：
//
//   - ParserPositional：按位置取字段。线格式是裸值序列（JSON 字符串数组），
//     第 i 个槽无条件绑定到 schema 规范顺序的第 i 个字段。槽里没有名字，
//     一旦发射顺序与假定顺序不一致就会静默错配。
//   - ParserNamed：按名字取字段。线格式是带名对象（JSON object），
//     每个槽自带字段名，解析器按键绑定，与槽的排列顺序无关。
//
// 仓库现有的 internal/stream.ExtractJSON（json.Unmarshal 到 map[string]any）
// 与 api.ParseJSON 属于第二类；fieldorder 用同一套 encoding/json 语义对拍。

// ParsePositional 是按位置解析器的核心：values 是按发射顺序排列的裸值，
// keys 是解析器假定的字段顺序（位置映射表）。
//
// 缺槽补空串而不是报错——这正是位置解析器危险的地方：顺序变动时它不会
// 失败出声，只会把值安静地放进错误的字段。
func ParsePositional(values []string, keys []string) map[string]string {
	out := make(map[string]string, len(keys))
	for i, k := range keys {
		if i < len(values) {
			out[k] = values[i]
		} else {
			out[k] = ""
		}
	}
	return out
}

// ParsePositionalJSON 解析 JSON 字符串数组形式的位置线格式。
func ParsePositionalJSON(data []byte, keys []string) (map[string]string, error) {
	var values []string
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, fmt.Errorf("位置解析：数组解码失败: %w", err)
	}
	return ParsePositional(values, keys), nil
}

// NamedEntry 是一个带名槽。
type NamedEntry struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ParseNamed 是按名字解析器的核心：以 Name 为键绑定，顺序无关。
// 返回解析结果、schema 中缺失（线里没带）的字段、线里出现但 schema 未声明
// 的未知名字（未知项不进入结果，只统计，便于契约校验）。
func ParseNamed(entries []NamedEntry, keys []string) (got map[string]string, missing []string, unknown []string) {
	got = make(map[string]string, len(keys))
	known := make(map[string]bool, len(keys))
	for _, k := range keys {
		known[k] = true
	}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		got[e.Name] = e.Value // 同名以最后一个为准，与 JSON 对象语义一致
		seen[e.Name] = true
		if !known[e.Name] {
			unknown = append(unknown, e.Name)
		}
	}
	for _, k := range keys {
		if !seen[k] {
			missing = append(missing, k)
		}
	}
	return got, missing, unknown
}

// ParseNamedJSON 解析 JSON 对象形式的带名线格式。
// 字符串值原样保留；非字符串值按 JSON 文本序列化（与实验里字段值均为
// 字符串化标量/数组的约定一致）。
func ParseNamedJSON(data []byte) (map[string]string, error) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("名字解析：对象解码失败: %w", err)
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		switch t := v.(type) {
		case string:
			out[k] = t
		case nil:
			out[k] = ""
		default:
			b, err := json.Marshal(t)
			if err != nil {
				return nil, err
			}
			out[k] = string(b)
		}
	}
	return out, nil
}

// EncodePositionalOrdered 把按发射顺序排列的值编码成 JSON 数组（位置线格式）。
// 数组保留顺序，且元素全部是 JSON 字符串。
func EncodePositionalOrdered(values []string) []byte {
	b, err := json.Marshal(values)
	if err != nil {
		panic(err) // 字符串切片不可能编码失败
	}
	return b
}

// EncodeNamedOrdered 把带名槽按给定顺序编码成 JSON 对象。
//
// 标准 json.Marshal(map) 会按键排序，无法在文本上复现“结论写在前面”；
// 这里手工按 entries 顺序拼接，键值都走 json.Marshal 转义，保证合法。
// JSON 对象的语义本就与顺序无关——这份有序文本只是事故回放的直观证据。
func EncodeNamedOrdered(entries []NamedEntry) []byte {
	var b strings.Builder
	b.WriteByte('{')
	for i, e := range entries {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(e.Name)
		vb, _ := json.Marshal(e.Value)
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
	}
	b.WriteByte('}')
	return []byte(b.String())
}

// FieldVerdict 是单个字段的对照判定。
type FieldVerdict struct {
	Key      string `json:"key"`      // schema 字段名（解析器输出的键）
	Expected string `json:"expected"` // 该字段真值
	Got      string `json:"got"`      // 解析器实际放进该键的值
	OK       bool   `json:"ok"`
}

// Grade 把解析结果对照组的真值评分：Correct 为取对的字段数，
// Mismatch 为取错的字段数，RecordWrong 表示整条记录至少一个字段错。
func Grade(got map[string]string, fs []Field) GradeResult {
	g := GradeResult{PerField: make([]FieldVerdict, 0, len(fs))}
	for _, f := range fs {
		v := FieldVerdict{Key: f.Key, Expected: f.Value, Got: got[f.Key]}
		v.OK = v.Got == f.Value
		if v.OK {
			g.Correct++
		} else {
			g.Mismatch++
			g.RecordWrong = true
		}
		g.PerField = append(g.PerField, v)
	}
	return g
}

// GradeResult 是评分结果。
type GradeResult struct {
	Correct     int            `json:"correct"`
	Mismatch    int            `json:"mismatch"`
	RecordWrong bool           `json:"record_wrong"`
	PerField    []FieldVerdict `json:"per_field"`
}

// AssignmentRow 是事故回放里“槽位 -> 解析器绑定键 -> 实际发射字段”的一行，
// 用于在报告里展示位置解析器如何把结论值塞进 citations 等错误字段。
type AssignmentRow struct {
	Slot          int    `json:"slot"`           // 线格式槽位（1 基）
	ParserKey     string `json:"parser_key"`     // 位置解析器在该槽绑定的 schema 键
	EmittedKey    string `json:"emitted_key"`    // 该槽实际携带的字段（由排列决定）
	ExpectedValue string `json:"expected_value"` // ParserKey 的真值
	GotValue      string `json:"got_value"`      // 解析器放进 ParserKey 的值（= EmittedKey 的值）
	OK            bool   `json:"ok"`
}

// PositionalAssignments 依据排列 p 与解析结果构造逐槽对照行。
func PositionalAssignments(g Group, p Perm, got map[string]string) []AssignmentRow {
	rows := make([]AssignmentRow, 0, g.N)
	for i, f := range g.Fields {
		emitted := g.Fields[p[i]]
		rows = append(rows, AssignmentRow{
			Slot:          i + 1,
			ParserKey:     f.Key,
			EmittedKey:    emitted.Key,
			ExpectedValue: f.Value,
			GotValue:      got[f.Key],
			OK:            p[i] == i,
		})
	}
	return rows
}

// WireForPerm 生成某条排列下两种线格式的原始字节与带名槽序列。
//
// 位置线：槽 k 的值 = Fields[p[k]].Value（裸值，无名字）。
// 名字线：槽 k = {Name: Fields[p[k]].Key, Value: Fields[p[k]].Value}
// （名字随值一起走，所以无论怎么排都能被名字解析器正确归位）。
func WireForPerm(g Group, p Perm) (posData []byte, namedData []byte, entries []NamedEntry) {
	values := make([]string, g.N)
	entries = make([]NamedEntry, g.N)
	for k := 0; k < g.N; k++ {
		f := g.Fields[p[k]]
		values[k] = f.Value
		entries[k] = NamedEntry{Name: f.Key, Value: f.Value}
	}
	posData = EncodePositionalOrdered(values)
	namedData = EncodeNamedOrdered(entries)
	return posData, namedData, entries
}

// ParseAndGradePositional 对一条排列走完整的“序列化 -> 位置解析 -> 评分”链路。
func ParseAndGradePositional(g Group, p Perm) (GradeResult, []AssignmentRow, []byte, error) {
	posData, _, _ := WireForPerm(g, p)
	got, err := ParsePositionalJSON(posData, g.Keys())
	if err != nil {
		return GradeResult{}, nil, posData, err
	}
	return Grade(got, g.Fields), PositionalAssignments(g, p, got), posData, nil
}

// ParseAndGradeNamed 对一条排列走完整的“序列化 -> 名字解析 -> 评分”链路。
func ParseAndGradeNamed(g Group, p Perm) (GradeResult, []byte, error) {
	_, namedData, _ := WireForPerm(g, p)
	got, err := ParseNamedJSON(namedData)
	if err != nil {
		return GradeResult{}, namedData, err
	}
	return Grade(got, g.Fields), namedData, nil
}
