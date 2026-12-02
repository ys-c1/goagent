package numeric

import (
	"fmt"
	"strconv"
	"strings"
)

// 本文件实现中文数字与阿拉伯数字的互转。
// 支持范围：0-99999 的整数，以及“四点七分”这类一位小数。
// 刻意不做完备中文数词文法（如“一万零三百零五”的部分省略写法只覆盖常见形式），
// 因为非结构化抽取本身就不保证完备——这正是 D 组（非结构化+过滤）失败的来源之一。

var cnDigits = map[rune]int{
	'零': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
	'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
}

var cnUnits = map[rune]int{
	'十': 10, '百': 100, '千': 1000, '万': 10000,
}

// ParseChinese 解析中文整数，失败返回错误。
func ParseChinese(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("空中文数字")
	}
	runes := []rune(s)
	total, section := 0, 0 // section 是“万”以下的累加值
	seenDigit := false
	for _, r := range runes {
		if d, ok := cnDigits[r]; ok {
			section = d
			seenDigit = true
			continue
		}
		u, ok := cnUnits[r]
		if !ok {
			return 0, fmt.Errorf("非法字符 %q in %q", r, s)
		}
		if r == '万' {
			if section == 0 {
				section = 1 // “万”“两万”
			}
			total += section * u
			section = 0
			continue
		}
		if section == 0 {
			section = 1 // “十”“百”开头，如 十五、一百二
		}
		total += section * u
		section = 0
	}
	total += section
	if !seenDigit && total == 0 {
		return 0, fmt.Errorf("不含数字: %q", s)
	}
	return total, nil
}

// cnOnes 用于格式化个位。
var cnOnes = []string{"零", "一", "二", "三", "四", "五", "六", "七", "八", "九"}

// FormatChinese 把 0-99999 的整数格式化成中文数字。
func FormatChinese(n int) (string, error) {
	if n < 0 || n > 99999 {
		return "", fmt.Errorf("超出支持范围: %d", n)
	}
	if n == 0 {
		return "零", nil
	}
	var b strings.Builder
	if n >= 10000 {
		w := n / 10000
		b.WriteString(section4(w))
		b.WriteRune('万')
		n %= 10000
		if n > 0 && n < 1000 {
			b.WriteRune('零') // 一万零三百
		}
	}
	if n > 0 {
		b.WriteString(section4(n))
	}
	return b.String(), nil
}

// section4 格式化 0-9999。
func section4(n int) string {
	if n == 0 {
		return ""
	}
	var b strings.Builder
	if n >= 1000 {
		b.WriteString(cnOnes[n/1000])
		b.WriteRune('千')
		n %= 1000
		if n > 0 && n < 100 {
			b.WriteRune('零')
		}
	}
	if n >= 100 {
		b.WriteString(cnOnes[n/100])
		b.WriteRune('百')
		n %= 100
		if n > 0 && n < 10 {
			b.WriteRune('零')
		}
	}
	if n >= 10 {
		t := n / 10
		if t > 1 {
			b.WriteString(cnOnes[t])
		}
		b.WriteRune('十')
		n %= 10
	}
	if n > 0 {
		b.WriteString(cnOnes[n])
	}
	return b.String()
}

// ParseNumber 先尝试阿拉伯数字，再尝试中文数字，返回浮点。
// 支持一位小数的中文写法，如 “四点七”。
func ParseNumber(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("空数字")
	}
	// 阿拉伯：整数或小数
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f, nil
	}
	// 中文小数：x点y
	if i := strings.Index(s, "点"); i >= 0 {
		intPart := s[:i]
		fracPart := s[i+len("点"):]
		var whole int
		var err error
		if intPart == "" {
			whole = 0
		} else if whole, err = ParseChinese(intPart); err != nil {
			return 0, err
		}
		frac := 0.0
		scale := 0.1
		for _, r := range fracPart {
			d, ok := cnDigits[r]
			if !ok {
				return 0, fmt.Errorf("非法小数位 %q in %q", r, s)
			}
			frac += float64(d) * scale
			scale /= 10
		}
		return float64(whole) + frac, nil
	}
	n, err := ParseChinese(s)
	if err != nil {
		return 0, err
	}
	return float64(n), nil
}
