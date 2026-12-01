// Package numcn 做中文数量表述的数值归一与抽取。
//
// 事故背景：上下文写「两千三」（=2300），旧抽取只认数字字形、不认量级词，
// 把「千」当分隔丢弃，只把数字字素「两、三」拼成 23（即「二三」），
// 答案数量整体错位。结论是：**必须先做数值归一（把量级词代表的位权并入数值），
// 再做数字抽取**；先抽取会把单位（量级词）与数值拆散，且不可逆。
//
// 规则集合 ℛ 与「中文数量词（量级词）种类」一一对应：支持的量级词类型为
// 十、百、千、万、亿 共 5 种，Rules 恰好给出 5 条规则，一种类型一条。
// 数字字形归一（零〇一二两…九 → 0..9）是字素映射，不承载量级，不计入
// 数量词规则条数；组合与口语尾位继承是规则的执行子句。
package numcn

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// QuantityWordType 是一种中文数量词（量级词）类型。Power 是 10 的幂次，
// Scale 是该数量词代表的位权。
type QuantityWordType struct {
	Word   string // 字形
	RuleID string // 对应规则 ID
	Power  int    // 10^Power
	Scale  int64  // 位权
}

// QuantityWordTypes 是本包支持的全部中文数量词（量级词）种类。
// 评测的八种示例只采样其中的「百」「万」两型；事故句「两千三」用到「千」。
var QuantityWordTypes = []QuantityWordType{
	{Word: "十", RuleID: "R_SHI", Power: 1, Scale: 10},
	{Word: "百", RuleID: "R_BAI", Power: 2, Scale: 100},
	{Word: "千", RuleID: "R_QIAN", Power: 3, Scale: 1000},
	{Word: "万", RuleID: "R_WAN", Power: 4, Scale: 10000},
	{Word: "亿", RuleID: "R_YI", Power: 8, Scale: 100000000},
}

// Rule 是一条归一规则：一种数量词类型对应且仅对应一条。
type Rule struct {
	ID      string // 规则号
	Word    string // 数量词（种类）
	Scale   int64  // 该规则赋予的位权
	Trigger string // 触发形态
	Effect  string // 归一动效
}

// Rules 返回归一规则集合。条数恒等于 len(QuantityWordTypes)：
// 规则条数 == 中文数量词种类数（5）。
func Rules() []Rule {
	out := make([]Rule, 0, len(QuantityWordTypes))
	triggers := map[string]string{
		"R_SHI":  `(数字系数)? 十 [尾数字]?`,
		"R_BAI":  `(数字系数)? 百 [尾数字]?`,
		"R_QIAN": `(数字系数)? 千 [尾数字]?`,
		"R_WAN":  `(数字系数)? 万 [尾数字]?`,
		"R_YI":   `(数字系数)? 亿 [尾数字]?`,
	}
	effects := map[string]string{
		"R_SHI":  "系数 ×10 并入当前段；裸「十」系数取 1",
		"R_BAI":  "系数 ×100 并入当前段；裸「百」系数取 1",
		"R_QIAN": "系数 ×1000 并入当前段；裸「千」系数取 1",
		"R_WAN":  "当前段 ×10000 闭合入高位累计；段内残余系数按个位并入",
		"R_YI":   "当前段 ×100000000 闭合入高位累计；段内残余系数按个位并入",
	}
	for _, t := range QuantityWordTypes {
		out = append(out, Rule{
			ID:      t.RuleID,
			Word:    t.Word,
			Scale:   t.Scale,
			Trigger: triggers[t.RuleID],
			Effect:  effects[t.RuleID],
		})
	}
	return out
}

var scaleByRune = func() map[rune]QuantityWordType {
	m := make(map[rune]QuantityWordType, len(QuantityWordTypes))
	for _, t := range QuantityWordTypes {
		m[[]rune(t.Word)[0]] = t
	}
	return m
}()

// digitCN 把中文数字字素映射到数值；「两」是数字 2 的变体（两百/两万），
// 不是量级词。「零/〇」是占位数字 0。
var digitCN = map[rune]int64{
	'〇': 0, '零': 0,
	'一': 1, '二': 2, '两': 2,
	'三': 3, '四': 4, '五': 5,
	'六': 6, '七': 7, '八': 8, '九': 9,
}

// quantitySpanRe 匹配一个数量表述 span：阿数数字、中文数字字素与量级词的
// 连续串。纯阿数串（如 300）也会被匹配，但 ParseQuantity 因无量级词而
// 不改写——它本来就是规范形式。
var quantitySpanRe = regexp.MustCompile(`[0-9零〇一二两三四五六七八九十百千万亿]+`)

// ParseQuantity 按规则集合把一个数量 span 解析为整数真值。
//
// 执行子句：
//   - 阿数串按十进制累积为系数（12百 的系数是 12）；中文数字单字作系数；
//   - 十/百/千 把「系数×位权」并入当前段；万/亿 把当前段按段权闭合到高位；
//   - 口语省略尾位继承：末位裸数字继承最近量级词的下一位权
//     （两千三 的「三」在百位 → 3×100；三万五 的「五」在千位 → 5×1000；
//     两百三 的「三」在十位 → 3×10）；
//   - 尾数字前若出现「零/〇」，说明低位已被零占位，尾数字在个位
//     （三百零二=302；一万零三百零五=10305）。
func ParseQuantity(s string) (int64, bool) {
	var total, section int64 // total：万/亿段闭合后的高位累计；section：当前段
	var num int64            // 当前系数；hasNum 区分「无系数」与「系数 0」
	hasNum := false
	lastScale := int64(0) // 最近一个量级词位权
	zeroAfterScale := false
	hasScale := false

	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			if !hasNum {
				num, hasNum = 0, true
			}
			num = num*10 + int64(r-'0')
		default:
			if d, ok := digitCN[r]; ok {
				if r == '零' || r == '〇' {
					zeroAfterScale = true
					num, hasNum = 0, true
				} else {
					num, hasNum = d, true
				}
				continue
			}
			if t, ok := scaleByRune[r]; ok {
				hasScale = true
				u := t.Scale
				switch t.RuleID {
				case "R_SHI", "R_BAI", "R_QIAN":
					if !hasNum {
						num = 1 // 裸「十/百/千」= 1×该量级
						hasNum = true
					}
					section += num * u
					lastScale = u
				case "R_WAN", "R_YI":
					// 万/亿是段边界：段内已由十百千复合出的值整体乘段权；
					// 若万前还有未合并的个位系数（十二万的「二」），先并入段。
					if hasNum {
						section += num
					} else if section == 0 {
						section = 1 // 裸「万/亿」= 1 万 / 1 亿
					}
					total += section * u
					section = 0
					lastScale = u
				}
				num, hasNum = 0, false
				zeroAfterScale = false
			}
		}
	}
	if !hasScale {
		return 0, false
	}
	// 尾部残余系数：口语省略的尾位继承，或零占位后的个位数字。
	if hasNum && num > 0 {
		weight := int64(1)
		switch {
		case zeroAfterScale:
			weight = 1
		case lastScale > 0:
			weight = lastScale / 10
		}
		section += num * weight
	}
	return total + section, true
}

// NormalizeText 先归一：把文本中所有含量级词的数量 span 改写为规范阿数串，
// 其余字符原样保留。这是「先归一」阶段的入口。
func NormalizeText(text string) string {
	return quantitySpanRe.ReplaceAllStringFunc(text, func(span string) string {
		if v, ok := ParseQuantity(span); ok {
			return strconv.FormatInt(v, 10)
		}
		return span
	})
}

// ExtractArabicNumbers 是归一之后的抽取器：只认规范阿数整数串。
func ExtractArabicNumbers(text string) []int64 {
	var out []int64
	for _, m := range regexp.MustCompile(`[0-9]+`).FindAllString(text, -1) {
		if n, err := strconv.ParseInt(m, 10, 64); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// ExtractNormalized 是正确管线：先 NormalizeText 归一再抽取第一个阿数数值。
func ExtractNormalized(raw string) (int64, bool) {
	ns := NormalizeText(raw)
	nums := ExtractArabicNumbers(ns)
	if len(nums) == 0 {
		return 0, false
	}
	return nums[0], true
}

// ExtractNaive 复现事故中的旧抽取逻辑（对照基线）：数字字形（阿数与中文
// 数字字素）按出现顺序拼接，量级词 十/百/千/万/亿 不属于数字模式，被当作
// 分隔符丢弃。于是「两千三」→ 字素 两(2)、三(3) 拼成 23，「千」的位权
// 信息在抽取阶段被永久删除。
func ExtractNaive(raw string) (int64, bool) {
	var b strings.Builder
	found := false
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
			found = true
		default:
			if d, ok := digitCN[r]; ok {
				b.WriteByte(byte('0' + d))
				found = true
			}
		}
	}
	if !found || b.Len() == 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(b.String(), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// Deviation 计算「占比偏差」与量级档差：
//
//	rel = (extracted - truth) / truth      相对偏差（-0.99 即抽出值仅真值 1%）
//	gap = round(log10(truth / extracted))  十进制量级档差（extracted<truth 时为正）
func Deviation(truth, extracted int64) (rel float64, gap int) {
	if truth == 0 {
		return 0, 0
	}
	rel = float64(extracted-truth) / float64(truth)
	if extracted > 0 && truth > extracted {
		gap = int(math.Round(math.Log10(float64(truth) / float64(extracted))))
	}
	return rel, gap
}

// IsMagnitudeError 判定抽取错误是否跨量级（档差 ≥ 1；含完全抽不出）。
func IsMagnitudeError(truth, extracted int64, ok bool) bool {
	if !ok || extracted != truth {
		if !ok || extracted == 0 {
			return true
		}
		_, gap := Deviation(truth, extracted)
		return gap >= 1
	}
	return false
}
