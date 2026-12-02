// Package timeparse 把中文相对时间表达式解析成「成分 → 字段」的结构化结果，
// 并结合基准时点（anchor）解析出半开日期区间 [Start, End)。
//
// 设计契约（与验证报告第 5 节对应）：
//   - 一个表达式切分为 n 个语言成分（Constituent），解析结果必须恰好产出 n 个字段（Field），
//     即 len(Result.Fields) == len(Result.Constituents) == 成分数；
//   - 字段名取自成分角色词表：deixis（序位/近指标记，必有）、
//     amount（数量，仅数量型表达式有）、unit（时间单位，必有）；
//   - Range 不是表达式成分，而是「字段集合 + 基准时点」的解析产物；
//     基准时点是查询时刻的外部输入，不占表达式字段。
//
// 所有区间端点均为基准时区的当日 00:00，区间采用半开约定 [Start, End)，
// 这样按自然日/自然月/自然周计数时边界无歧义。
package timeparse

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrTimeExpr 表示时间表达式无法解析。
var ErrTimeExpr = errors.New("时间表达式解析失败")

// Role 是时间成分的角色。
type Role string

const (
	// RoleDeixis 序位/近指成分：上、去、本、这、下、明、昨、近、最近。
	RoleDeixis Role = "deixis"
	// RoleAmount 数量成分：七、3、两、十二……
	RoleAmount Role = "amount"
	// RoleUnit 单位成分：天/日、周/星期、个月/月、年。
	RoleUnit Role = "unit"
)

// 规范化的序位取值。
const (
	DeixisRecent  = "recent"  // 近 / 最近：从基准向过去回看 N 个单位
	DeixisPrev    = "prev"    // 上 / 去 / 昨：基准所在单位之前的第 a 个单位
	DeixisCurrent = "current" // 本 / 这：基准所在单位
	DeixisNext    = "next"    // 下 / 明：基准所在单位之后的第 a 个单位
)

// 规范化的单位取值。
const (
	UnitDay   = "day"
	UnitWeek  = "week"
	UnitMonth = "month"
	UnitYear  = "year"
)

// Constituent 是表达式的一个语言成分。
type Constituent struct {
	Role  Role   `json:"role"`
	Raw   string `json:"raw"`   // 原文片段
	Value string `json:"value"` // 规范化值
}

// Field 是解析必须产出的一个字段，与 Constituent 一一对应。
type Field struct {
	Name  string `json:"name"`  // 字段名 = 成分角色（deixis/amount/unit）
	Value string `json:"value"` // 规范化值
	Raw   string `json:"raw"`   // 该字段对应的原文片段
}

// Range 是解析出的半开时间区间。
type Range struct {
	Start time.Time `json:"start"` // [Start, End)
	End   time.Time `json:"end"`
	Grain string    `json:"grain"` // day / week / month / year
}

// Contains 判断时刻是否落在区间内（半开）。
func (r Range) Contains(t time.Time) bool {
	return !t.Before(r.Start) && t.Before(r.End)
}

// Result 是一次时间表达式解析的完整产出。
type Result struct {
	Expression   string        `json:"expression"`
	Anchor       time.Time     `json:"anchor"`
	Timezone     string        `json:"timezone"`
	Kind         string        `json:"kind"` // order（序位型）/ recent（近量型）
	Constituents []Constituent `json:"constituents"`
	Fields       []Field       `json:"fields"`
	Range        Range         `json:"range"`
}

// masterPattern 覆盖本题四组表达式及其常见变体。
// 标记词按长到短排列（最近 在 近 之前）；单位按长到短排列（个月/星期 在前）。
var masterPattern = regexp.MustCompile(
	`(最近|近|上一个|上|去|本|这个|这|下一个|下|明年|明|昨)` +
		`\s*([0-9]+|[零〇一二两三四五六七八九十百]+)?` +
		`\s*(个月|星期|天|日|周|月|年)`)

// ShanghaiLocation 返回 Asia/Shanghai 时区；系统缺少 tzdata 时回退固定 +08:00。
func ShanghaiLocation() *time.Location {
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*60*60)
}

// AnchorDate 把任意时刻折算到指定时区的当日 00:00，作为相对时间的基准时点。
// 注意：必须显式传入用户所在时区；用 time.Now().UTC() 的日历日会在
// 北京时间 00:00–08:00（对应 UTC 前一日 16:00–24:00）整体错一天。
func AnchorDate(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.Local
	}
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// Parse 解析一个相对时间表达式。anchor 是基准时点（建议传当日 00:00 的本地时区时刻；
// 仅用其日历日与时区）。返回的 Result.Fields 长度严格等于成分数。
func Parse(expr string, anchor time.Time) (*Result, error) {
	s := strings.TrimSpace(expr)
	if s == "" {
		return nil, fmt.Errorf("%w: 空表达式", ErrTimeExpr)
	}
	m := masterPattern.FindStringSubmatch(s)
	if m == nil || m[0] != s {
		return nil, fmt.Errorf("%w: 无法识别的相对时间表达式 %q", ErrTimeExpr, expr)
	}
	markerRaw, numRaw, unitRaw := m[1], m[2], m[3]

	deixis, kind := normalizeMarker(markerRaw)
	unit := normalizeUnit(unitRaw)

	var amount int
	hasAmount := numRaw != ""
	if hasAmount {
		n, err := parseNumber(numRaw)
		if err != nil {
			return nil, fmt.Errorf("%w: 数量成分 %q: %v", ErrTimeExpr, numRaw, err)
		}
		amount = n
	}
	if kind == "recent" && !hasAmount {
		return nil, fmt.Errorf("%w: %q 是近量型表达式，必须含数量成分（如 近七天）", ErrTimeExpr, expr)
	}
	if kind == "order" && !hasAmount {
		amount = 1 // 「上月/上周」等价于偏移 1 个单位
	}

	anchorDay := AnchorDate(anchor, anchor.Location())
	rng, err := resolve(kind, deixis, amount, unit, anchorDay)
	if err != nil {
		return nil, err
	}

	r := &Result{
		Expression: s,
		Anchor:     anchorDay,
		Timezone:   anchorDay.Location().String(),
		Kind:       kind,
		Range:      rng,
	}
	// 成分与字段按解析顺序 1:1 构造：每个成分恰好产出一个同名字段。
	r.Constituents = append(r.Constituents, Constituent{Role: RoleDeixis, Raw: markerRaw, Value: deixis})
	r.Fields = append(r.Fields, Field{Name: string(RoleDeixis), Value: deixis, Raw: markerRaw})
	if hasAmount {
		r.Constituents = append(r.Constituents, Constituent{Role: RoleAmount, Raw: numRaw, Value: strconv.Itoa(amount)})
		r.Fields = append(r.Fields, Field{Name: string(RoleAmount), Value: strconv.Itoa(amount), Raw: numRaw})
	}
	r.Constituents = append(r.Constituents, Constituent{Role: RoleUnit, Raw: unitRaw, Value: unit})
	r.Fields = append(r.Fields, Field{Name: string(RoleUnit), Value: unit, Raw: unitRaw})

	if len(r.Fields) != len(r.Constituents) {
		// 构造上不可能发生；保留契约自检。
		return nil, fmt.Errorf("字段数 %d != 成分数 %d", len(r.Fields), len(r.Constituents))
	}
	return r, nil
}

// FindExpression 在完整问题中查找第一个相对时间表达式，返回其原文与字节偏移。
// 用于把「上月的数据」这类整句里的时间成分提取出来再 Parse。
func FindExpression(question string) (string, [2]int, bool) {
	loc := masterPattern.FindStringIndex(question)
	if loc == nil {
		return "", [2]int{}, false
	}
	return question[loc[0]:loc[1]], [2]int{loc[0], loc[1]}, true
}

func normalizeMarker(raw string) (deixis, kind string) {
	switch raw {
	case "近", "最近":
		return DeixisRecent, "recent"
	case "上", "上一个", "去", "昨":
		return DeixisPrev, "order"
	case "本", "这个", "这":
		return DeixisCurrent, "order"
	case "下", "下一个", "明", "明年":
		return DeixisNext, "order"
	default:
		return DeixisPrev, "order"
	}
}

func normalizeUnit(raw string) string {
	switch raw {
	case "天", "日":
		return UnitDay
	case "周", "星期":
		return UnitWeek
	case "个月", "月":
		return UnitMonth
	case "年":
		return UnitYear
	default:
		return raw
	}
}

// resolve 按成分字段 + 基准日计算半开区间。
//
//	序位型 prev/current/next + 单位 u + 偏移 a：
//	  以基准日所在的 u 单位为第 0 个单位，prev 取 [-a, 0)、current 取 [0,1)、next 取 [a, a+1)。
//	近量型 recent + 数量 N + 单位 u：
//	  day   -> 含基准日在内的最近 N 个自然日：[A-(N-1), A+1)
//	  month -> 含基准所在月在内的最近 N 个自然月：[m0-(N-1), m0+1)
func resolve(kind, deixis string, amount int, unit string, a time.Time) (Range, error) {
	loc := a.Location()
	day0 := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, loc)

	switch unit {
	case UnitDay:
		if kind == "recent" {
			start := day0.AddDate(0, 0, -(amount - 1))
			return Range{Start: start, End: day0.AddDate(0, 0, 1), Grain: UnitDay}, nil
		}
		switch deixis {
		case DeixisPrev:
			return Range{Start: day0.AddDate(0, 0, -amount), End: day0.AddDate(0, 0, -amount+1), Grain: UnitDay}, nil
		case DeixisCurrent:
			return Range{Start: day0, End: day0.AddDate(0, 0, 1), Grain: UnitDay}, nil
		case DeixisNext:
			return Range{Start: day0.AddDate(0, 0, amount), End: day0.AddDate(0, 0, amount+1), Grain: UnitDay}, nil
		}
	case UnitWeek:
		// 周一为一周起点：Go 的 Weekday 周日=0，换算周一偏移 (wd+6)%7。
		monday := day0.AddDate(0, 0, -((int(day0.Weekday()) + 6) % 7))
		if kind == "recent" {
			start := monday.AddDate(0, 0, -7*(amount-1))
			return Range{Start: start, End: monday.AddDate(0, 0, 7), Grain: UnitWeek}, nil
		}
		switch deixis {
		case DeixisPrev:
			start := monday.AddDate(0, 0, -7*amount)
			return Range{Start: start, End: monday, Grain: UnitWeek}, nil
		case DeixisCurrent:
			return Range{Start: monday, End: monday.AddDate(0, 0, 7), Grain: UnitWeek}, nil
		case DeixisNext:
			start := monday.AddDate(0, 0, 7*amount)
			return Range{Start: start, End: start.AddDate(0, 0, 7), Grain: UnitWeek}, nil
		}
	case UnitMonth:
		month0 := time.Date(a.Year(), a.Month(), 1, 0, 0, 0, 0, loc)
		if kind == "recent" {
			start := month0.AddDate(0, -(amount - 1), 0)
			return Range{Start: start, End: month0.AddDate(0, 1, 0), Grain: UnitMonth}, nil
		}
		switch deixis {
		case DeixisPrev:
			start := month0.AddDate(0, -amount, 0)
			return Range{Start: start, End: month0, Grain: UnitMonth}, nil
		case DeixisCurrent:
			return Range{Start: month0, End: month0.AddDate(0, 1, 0), Grain: UnitMonth}, nil
		case DeixisNext:
			start := month0.AddDate(0, amount, 0)
			return Range{Start: start, End: start.AddDate(0, 1, 0), Grain: UnitMonth}, nil
		}
	case UnitYear:
		year0 := time.Date(a.Year(), 1, 1, 0, 0, 0, 0, loc)
		switch deixis {
		case DeixisPrev:
			start := year0.AddDate(0, -amount, 0)
			return Range{Start: start, End: year0, Grain: UnitYear}, nil
		case DeixisCurrent:
			return Range{Start: year0, End: year0.AddDate(1, 0, 0), Grain: UnitYear}, nil
		case DeixisNext:
			start := year0.AddDate(1, 0, 0)
			return Range{Start: start, End: start.AddDate(1, 0, 0), Grain: UnitYear}, nil
		}
	}
	return Range{}, fmt.Errorf("%w: 不支持的单位/序位组合 kind=%s deixis=%s unit=%s", ErrTimeExpr, kind, deixis, unit)
}

// parseNumber 解析阿拉伯数字与常见中文数字（支持到 999）。
func parseNumber(s string) (int, error) {
	if n, err := strconv.Atoi(s); err == nil {
		return n, nil
	}
	digit := map[rune]int{
		'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
		'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	}
	total, section, cur := 0, 0, 0
	for _, r := range s {
		switch r {
		case '十':
			if cur == 0 {
				cur = 1
			}
			section += cur * 10
			cur = 0
		case '百':
			section += cur * 100
			cur = 0
		default:
			d, ok := digit[r]
			if !ok {
				return 0, fmt.Errorf("含未知数字字符 %q", r)
			}
			cur = d
		}
	}
	total = section + cur
	if total <= 0 {
		return 0, fmt.Errorf("数字 %q 解析为 0", s)
	}
	return total, nil
}
