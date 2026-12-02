// Package contract 演示工具返回字段改名（金额→amount）后的两种解析行为：
// 宽松解析把缺失字段补成零值、错误被静默隐藏；强制契约校验在解析期直接报错。
package contract

import (
	"fmt"
	"sort"
	"strings"
)

// Field 描述一个参与结算计算的字段在两个工具版本里的键名。
type Field struct {
	Name    string // 字段中文名
	OldKey  string // 老工具版本 v1 吐出的键
	NewKey  string // 新工具版本 v2 吐出的键，也是强制契约要求的键
	Renamed bool   // 两版键名是否不同
}

// ComputedFields 是全部参与计算的字段，共 6 个。
var ComputedFields = []Field{
	{Name: "金额", OldKey: "金额", NewKey: "amount", Renamed: true},
	{Name: "税额", OldKey: "税额", NewKey: "tax_amount", Renamed: true},
	{Name: "折扣", OldKey: "折扣", NewKey: "discount_amount", Renamed: true},
	{Name: "运费", OldKey: "freight", NewKey: "freight", Renamed: false},
	{Name: "数量", OldKey: "quantity", NewKey: "quantity", Renamed: false},
	{Name: "单价", OldKey: "unit_price", NewKey: "unit_price", Renamed: false},
}

// NonComputedKey 存在于两版载荷但不参与计算，因此不进契约必填集合。
const NonComputedKey = "trace_id"

const (
	ToolV1      = "v1"      // 老工具版本：老键名
	ToolV2      = "v2"      // 新工具版本：新键名
	ModeLenient = "lenient" // 宽松解析：缺字段当零值
	ModeStrict  = "strict"  // 强制契约校验：解析期报错
)

// RenameRatio 改名字段占比 = 改名字段数 / 参与计算字段数 = 3/6。
func RenameRatio() float64 {
	renamed := 0
	for _, f := range ComputedFields {
		if f.Renamed {
			renamed++
		}
	}
	return float64(renamed) / float64(len(ComputedFields))
}

// RequiredSet 返回强制契约必须覆盖的字段集合，
// 集合大小等于参与计算的字段数（6），不含 trace_id 这类非计算字段。
func RequiredSet() []string {
	set := make([]string, 0, len(ComputedFields))
	for _, f := range ComputedFields {
		set = append(set, f.NewKey)
	}
	sort.Strings(set)
	return set
}

// Record 是一次结算调用的真值，以契约键名（NewKey）存放。
type Record struct {
	CallID  string
	TraceID string
	Values  map[string]float64
}

// Emit 模拟指定工具版本实际吐出的原始载荷。
func (r Record) Emit(version string) map[string]any {
	raw := map[string]any{NonComputedKey: r.TraceID}
	for _, f := range ComputedFields {
		key := f.NewKey
		if version == ToolV1 {
			key = f.OldKey
		}
		raw[key] = r.Values[f.NewKey]
	}
	return raw
}

// Parsed 是解析结果；Missing 记录契约要求但载荷里缺失的字段。
type Parsed struct {
	Values  map[string]float64
	Missing []string
}

// ParseLenient 模拟现状：按契约键名取值，缺字段补零且不报错，
// 于是字段缺失被当成合法空值，下游拿到的是静默错误的零。
func ParseLenient(raw map[string]any) Parsed {
	out := make(map[string]float64, len(ComputedFields))
	var missing []string
	for _, f := range ComputedFields {
		v, ok := raw[f.NewKey]
		if !ok || v == nil {
			out[f.NewKey] = 0 // 空值当零，无错误返回
			missing = append(missing, f.NewKey)
			continue
		}
		out[f.NewKey] = toFloat(v)
	}
	return Parsed{Values: out, Missing: missing}
}

// ParseStrict 做强制契约校验：任一必填字段缺失或类型非数值，
// 都在解析期报错，不做零值填充、不进入任何计算。
func ParseStrict(raw map[string]any) (Parsed, error) {
	var missing []string
	for _, f := range ComputedFields {
		v, ok := raw[f.NewKey]
		if !ok || v == nil {
			missing = append(missing, f.NewKey)
			continue
		}
		if _, ok := v.(float64); !ok {
			return Parsed{}, fmt.Errorf("契约校验失败: 字段 %s 类型非数值，实为 %T", f.NewKey, v)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return Parsed{}, fmt.Errorf("契约校验失败: 缺失必填字段 %s", strings.Join(missing, ", "))
	}
	return Parsed{Values: ParseLenient(raw).Values, Missing: nil}, nil
}

// Settlement 是结算结果，六个计算字段全部参与：
// 结算总额用到 quantity/unit_price/discount_amount/tax_amount/freight，
// 对账差用到 amount 与 quantity*unit_price。
type Settlement struct {
	Total         float64
	ReconcileDiff float64 // 真值数据下应为 0
}

// Settle 按解析出的值计算；宽松模式下零值会直接污染结果。
func Settle(v map[string]float64) Settlement {
	return Settlement{
		Total:         v["quantity"]*v["unit_price"] - v["discount_amount"] + v["tax_amount"] + v["freight"],
		ReconcileDiff: v["amount"] - v["quantity"]*v["unit_price"],
	}
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	default:
		return 0
	}
}
