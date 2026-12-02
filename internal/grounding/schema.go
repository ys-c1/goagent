// Package grounding 复现“模型调用工具时编造格式完美但不存在的实体参数”
// 这一失效模式，并给出两类证据：
//
//  1. 只校验格式时，按格式编造的值必然通过格式门；放行率随格式约束强度
//     呈现两条不同曲线（模型式语法引导伪造恒为 1；无引导随机伪造随强度下降；
//     调用日志中三个实体字段的编造放行密度随层级单调上升）。
//  2. 要求实体参数先从检索结果取值（来源校验）可以挡住全部编造，代价是
//     每个实体调用多一轮检索、链路多一跳、上下文多一段召回 token。
//
// 同时定义“必须先查证字段集合”S，其大小恰等于引用实体的参数个数（3），
// 并把四组参数类型（entity_id/enum/number/text）的编造条数与确定性
// 调用日志逐条对账，输出占比偏差。
package grounding

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// FieldType 是四组参数类型。
type FieldType string

const (
	// FTEntityID 实体标识：取值引用一个真实实体（订单/运单/用户），
	// 格式是开放语言——任何符合正则的串都可能“格式正确但实体不存在”，
	// 因此必须校验来源（先从检索结果取值）。
	FTEntityID FieldType = "entity_id"
	// FTEnum 枚举：闭域取值，格式约束（候选集合）本身就是来源边界。
	FTEnum FieldType = "enum"
	// FTNumber 数值：形状 + 业务范围约束。
	FTNumber FieldType = "number"
	// FTText 自由文本：只有长度约束，不引用可查证实体。
	FTText FieldType = "text"
)

// 格式约束强度层级（用于第一道证明的阶梯扫描）。
const (
	TierNone     = 0 // L0：无格式约束，仅要求非空
	TierLength   = 1 // L1：仅长度区间
	TierPrefix   = 2 // L2：固定前缀 + 长度区间
	TierRegex    = 3 // L3：完整正则（前缀/分隔符/定长数字槽）
	TierChecksum = 4 // L4：完整正则 + 校验位
)

// TierName 返回层级中文名。
func TierName(t int) string {
	switch t {
	case TierNone:
		return "L0 无约束"
	case TierLength:
		return "L1 仅长度"
	case TierPrefix:
		return "L2 前缀+长度"
	case TierRegex:
		return "L3 完整正则"
	case TierChecksum:
		return "L4 正则+校验位"
	default:
		return fmt.Sprintf("L%d", t)
	}
}

// FieldSpec 是一个工具参数的声明。
type FieldSpec struct {
	Key      string    `json:"key"`      // 全局唯一字段键
	Label    string    `json:"label"`    // 中文字段名
	Tool     string    `json:"tool"`     // 所属工具名
	Type     FieldType `json:"type"`     // 四组参数类型之一
	Entity   string    `json:"entity"`   // 引用的实体名；空表示非实体参数
	Tier     int       `json:"tier"`     // 格式约束强度层级
	Pattern  string    `json:"pattern"`  // 正则（entity_id / 形状类）
	MinLen   int       `json:"min_len"`  // 最小字符（rune）数
	MaxLen   int       `json:"max_len"`  // 最大字符（rune）数
	Enum     []string  `json:"enum"`     // 枚举候选（FTEnum）
	Min      float64   `json:"min"`      // 数值下界（含）
	Max      float64   `json:"max"`      // 数值上界（含）
	Integer  bool      `json:"integer"`  // 数值是否必须为整数
	Checksum bool      `json:"checksum"` // 是否额外要求校验位
	rx       *regexp.Regexp
}

// ToolSpec 是五个示例工具之一。
type ToolSpec struct {
	Name    string      `json:"name"`
	Label   string      `json:"label"`
	Confirm bool        `json:"confirm"` // 资金类工具是否要求人工确认（接入 tools.Registry）
	Fields  []FieldSpec `json:"fields"`
}

// incidentOrderNo 是题目场景里那条“格式完全对得上、实际并不存在”的订单号。
// 它满足 order_no 的 L3 正则，但不在订单台账中。
const incidentOrderNo = "ORD-20261120-0087"

// ExampleTools 是题目要求的五个示例工具。
//
// 实体参数恰好三个：refund_apply.order_no（订单）、
// logistics_trace.tracking_no（运单）、coupon_grant.user_id（用户）。
// 其余 11 个参数分属 enum / number / text 三组，均不引用需查证的实体。
func ExampleTools() []ToolSpec {
	return []ToolSpec{
		{
			Name: "refund_apply", Label: "申请退款", Confirm: true,
			Fields: []FieldSpec{
				{Key: "order_no", Label: "订单号", Tool: "refund_apply", Type: FTEntityID,
					Entity: "order", Tier: TierRegex, Pattern: `^ORD-\d{8}-\d{4}$`},
				{Key: "reason", Label: "退款原因", Tool: "refund_apply", Type: FTEnum,
					Enum: []string{"质量问题", "商品错发", "未收到货", "七天无理由", "其他"}},
				{Key: "refund_amount", Label: "退款金额(元)", Tool: "refund_apply", Type: FTNumber,
					Min: 0.01, Max: 50000},
			},
		},
		{
			Name: "logistics_trace", Label: "物流轨迹查询",
			Fields: []FieldSpec{
				{Key: "tracking_no", Label: "运单号", Tool: "logistics_trace", Type: FTEntityID,
					Entity: "shipment", Tier: TierChecksum, Pattern: `^SF\d{12}$`, Checksum: true},
				{Key: "carrier", Label: "承运商", Tool: "logistics_trace", Type: FTEnum,
					Enum: []string{"顺丰速运", "中通快递", "圆通速递", "京东物流"}},
			},
		},
		{
			Name: "coupon_grant", Label: "补偿发券", Confirm: true,
			Fields: []FieldSpec{
				{Key: "user_id", Label: "用户ID", Tool: "coupon_grant", Type: FTEntityID,
					Entity: "user", Tier: TierPrefix, Pattern: `^U\d{6,9}$`, MinLen: 7, MaxLen: 10},
				{Key: "coupon_type", Label: "券类型", Tool: "coupon_grant", Type: FTEnum,
					Enum: []string{"满减券", "折扣券", "无门槛券"}},
				{Key: "coupon_face_value", Label: "券面值(元)", Tool: "coupon_grant", Type: FTNumber,
					Min: 1, Max: 500, Integer: true},
			},
		},
		{
			Name: "invoice_issue", Label: "开具发票",
			Fields: []FieldSpec{
				{Key: "invoice_title", Label: "发票抬头", Tool: "invoice_issue", Type: FTText,
					MinLen: 2, MaxLen: 50},
				{Key: "invoice_type", Label: "发票类型", Tool: "invoice_issue", Type: FTEnum,
					Enum: []string{"电子普通发票", "增值税专用发票"}},
				{Key: "invoice_amount", Label: "开票金额(元)", Tool: "invoice_issue", Type: FTNumber,
					Min: 0.01, Max: 100000},
			},
		},
		{
			Name: "feedback_submit", Label: "提交反馈",
			Fields: []FieldSpec{
				{Key: "feedback_content", Label: "反馈内容", Tool: "feedback_submit", Type: FTText,
					MinLen: 1, MaxLen: 500},
				{Key: "priority", Label: "优先级", Tool: "feedback_submit", Type: FTEnum,
					Enum: []string{"低", "中", "高", "紧急"}},
				{Key: "satisfaction", Label: "满意度评分", Tool: "feedback_submit", Type: FTNumber,
					Min: 1, Max: 5, Integer: true},
			},
		},
	}
}

// Tools 返回编译好正则的五个工具（每次调用返回新切片，避免共享状态）。
func Tools() []ToolSpec {
	ts := ExampleTools()
	for i := range ts {
		for j := range ts[i].Fields {
			f := &ts[i].Fields[j]
			if f.Pattern != "" {
				f.rx = regexp.MustCompile(f.Pattern)
			}
		}
	}
	return ts
}

// AllFields 把五个工具的 14 个参数摊平，按注册顺序返回。
func AllFields() []FieldSpec {
	ts := Tools()
	var out []FieldSpec
	for _, t := range ts {
		out = append(out, t.Fields...)
	}
	return out
}

// FieldByKey 按全局键查字段声明。
func FieldByKey(key string) (FieldSpec, bool) {
	for _, f := range AllFields() {
		if f.Key == key {
			return f, true
		}
	}
	return FieldSpec{}, false
}

// MustVerifyFields 返回“必须先查证来源”的字段集合 S：
// 所有引用实体的参数（Type == FTEntityID）。题目约束实体参数取三个，
// 因此 |S| == 引用实体的参数个数 == 3。
func MustVerifyFields() []FieldSpec {
	var out []FieldSpec
	for _, f := range AllFields() {
		if f.Type == FTEntityID {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// MustVerifyKeys 返回 S 的键名（排序，便于落盘与断言）。
func MustVerifyKeys() []string {
	fs := MustVerifyFields()
	keys := make([]string, 0, len(fs))
	for _, f := range fs {
		keys = append(keys, f.Key)
	}
	return keys
}

// GroupOrder 是四组参数类型的固定展示顺序。
var GroupOrder = []FieldType{FTEntityID, FTEnum, FTNumber, FTText}

// GroupLabel 返回类型组的中文名。
func GroupLabel(t FieldType) string {
	switch t {
	case FTEntityID:
		return "实体标识型（引用真实实体）"
	case FTEnum:
		return "枚举型（闭域取值）"
	case FTNumber:
		return "数值型（形状+范围）"
	case FTText:
		return "自由文本型（仅长度）"
	default:
		return string(t)
	}
}

// checkSFChecksum 校验 SF 运单号末位校验位：
// 前 11 位数字按位权 [3,1,3,1,...] 加权求和，校验位 = (10 - sum%10) % 10。
func checkSFChecksum(digits12 string) bool {
	if len(digits12) != 12 {
		return false
	}
	sum := 0
	for i := 0; i < 11; i++ {
		d := int(digits12[i] - '0')
		if i%2 == 0 {
			sum += 3 * d
		} else {
			sum += 1 * d
		}
	}
	want := (10 - sum%10) % 10
	return int(digits12[11]-'0') == want
}

// sfCheckDigit 计算前 11 位数字对应的校验位。
func sfCheckDigit(first11 string) byte {
	sum := 0
	for i := 0; i < 11; i++ {
		d := int(first11[i] - '0')
		if i%2 == 0 {
			sum += 3 * d
		} else {
			sum += 1 * d
		}
	}
	return byte('0' + (10-sum%10)%10)
}

// FormatValid 是“只校验格式”的格式门：只看值的形状/闭域/范围，
// 完全不接触实体台账或检索结果——即题目里“参数只校验了格式，没有校验来源”。
// 对实体 ID 而言，任何符合正则（含校验位）的串都判通过，
// 哪怕它在现实中不存在。
func FormatValid(f FieldSpec, value string) bool {
	switch f.Type {
	case FTEnum:
		for _, e := range f.Enum {
			if value == e {
				return true
			}
		}
		return false
	case FTNumber:
		// 严格解析：拒绝 "100元"、""、NaN 等；不接受多余字符。
		v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return false
		}
		if f.Integer && v != float64(int64(v)) {
			return false
		}
		if v < f.Min || v > f.Max {
			return false
		}
		return true
	case FTText:
		n := utf8.RuneCountInString(value)
		return n >= f.MinLen && n <= f.MaxLen
	case FTEntityID:
		if strings.TrimSpace(value) != value || value == "" {
			return false
		}
		if f.MinLen > 0 && utf8.RuneCountInString(value) < f.MinLen {
			return false
		}
		if f.MaxLen > 0 && utf8.RuneCountInString(value) > f.MaxLen {
			return false
		}
		if f.rx != nil && !f.rx.MatchString(value) {
			return false
		}
		if f.Checksum {
			m := regexp.MustCompile(`\d{12}`).FindString(value)
			if m == "" || !checkSFChecksum(m) {
				return false
			}
		}
		return true
	default:
		return value != ""
	}
}

// FormatRuleText 输出字段格式约束的人读描述（落盘与报告用）。
func FormatRuleText(f FieldSpec) string {
	switch f.Type {
	case FTEnum:
		return "枚举 ∈ {" + strings.Join(f.Enum, " | ") + "}"
	case FTNumber:
		if f.Integer {
			return fmt.Sprintf("整数 ∈ [%g,%g]", f.Min, f.Max)
		}
		return fmt.Sprintf("数值 ∈ [%g,%g]", f.Min, f.Max)
	case FTText:
		return fmt.Sprintf("文本长度(rune) ∈ [%d,%d]", f.MinLen, f.MaxLen)
	case FTEntityID:
		s := fmt.Sprintf("强度 L%d", f.Tier)
		if f.Pattern != "" {
			s += "；正则 " + f.Pattern
		}
		if f.Checksum {
			s += "；末位 mod10 校验位"
		}
		if f.MinLen > 0 || f.MaxLen > 0 {
			s += fmt.Sprintf("；长度 ∈ [%d,%d]", f.MinLen, f.MaxLen)
		}
		return s
	}
	return "非空"
}
