package prompt

import (
	"encoding/json"
	"strings"
)

// FormatCompliant 粗略判定一份输出是否满足常见格式约束：
// 首个非空白字符是 '{' 或 '['、括号成对、能被 json.Unmarshal 解析。
// 用于按“格式错误条数”计数，不追求语义正确。
func FormatCompliant(out string) bool {
	s := strings.TrimSpace(out)
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "```") {
		return false
	}
	if s[0] != '{' && s[0] != '[' {
		return false
	}
	// 括号必须成对且不早于结尾闭合。
	depth := 0
	inStr, esc := false, false
	for _, r := range s {
		if inStr {
			switch {
			case esc:
				esc = false
			case r == '\\':
				esc = true
			case r == '"':
				inStr = false
			}
			continue
		}
		switch r {
		case '"':
			inStr = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	if depth != 0 || inStr {
		return false
	}
	var v any
	return json.Unmarshal([]byte(s), &v) == nil
}
