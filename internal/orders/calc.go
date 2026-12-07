package orders

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// EvalArith 是一个只支持 + - * /、括号、小数与一元负号的安全算术求值器，
// 不执行任何代码或外部输入。供 calc 工具使用。
func EvalArith(expr string) (float64, error) {
	p := &arithParser{src: strings.TrimSpace(expr)}
	if err := p.lex(); err != nil {
		return 0, err
	}
	v, err := p.parseExpr()
	if err != nil {
		return 0, err
	}
	if p.pos != len(p.tokens) {
		return 0, fmt.Errorf("算术表达式有多余内容: %q", expr)
	}
	return v, nil
}

type arithToken struct {
	kind  byte // 'n' 数字, '+' '-' '*' '/' '(' ')'
	value float64
	text  string
}

type arithParser struct {
	src    string
	tokens []arithToken
	pos    int
}

func (p *arithParser) lex() error {
	s := p.src
	i := 0
	for i < len(s) {
		r := rune(s[i])
		if unicode.IsSpace(r) {
			i++
			continue
		}
		if s[i] >= '0' && s[i] <= '9' || s[i] == '.' {
			j := i
			dot := false
			for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.') {
				if s[j] == '.' {
					if dot {
						return fmt.Errorf("数字中多个小数点")
					}
					dot = true
				}
				j++
			}
			v, err := strconv.ParseFloat(s[i:j], 64)
			if err != nil {
				return fmt.Errorf("非法数字 %q", s[i:j])
			}
			p.tokens = append(p.tokens, arithToken{kind: 'n', value: v, text: s[i:j]})
			i = j
			continue
		}
		switch s[i] {
		case '+', '-', '*', '/', '(', ')':
			p.tokens = append(p.tokens, arithToken{kind: s[i], text: string(s[i])})
			i++
		default:
			return fmt.Errorf("算术表达式含非法字符 %q", s[i])
		}
	}
	if len(p.tokens) == 0 {
		return fmt.Errorf("空表达式")
	}
	return nil
}

func (p *arithParser) peek() *arithToken {
	if p.pos < len(p.tokens) {
		return &p.tokens[p.pos]
	}
	return nil
}

// expr = term (('+'|'-') term)*
func (p *arithParser) parseExpr() (float64, error) {
	v, err := p.parseTerm()
	if err != nil {
		return 0, err
	}
	for {
		t := p.peek()
		if t == nil || (t.kind != '+' && t.kind != '-') {
			return v, nil
		}
		p.pos++
		rhs, err := p.parseTerm()
		if err != nil {
			return 0, err
		}
		if t.kind == '+' {
			v += rhs
		} else {
			v -= rhs
		}
	}
}

// term = factor (('*'|'/') factor)*
func (p *arithParser) parseTerm() (float64, error) {
	v, err := p.parseFactor()
	if err != nil {
		return 0, err
	}
	for {
		t := p.peek()
		if t == nil || (t.kind != '*' && t.kind != '/') {
			return v, nil
		}
		p.pos++
		rhs, err := p.parseFactor()
		if err != nil {
			return 0, err
		}
		if t.kind == '*' {
			v *= rhs
		} else {
			if rhs == 0 {
				return 0, fmt.Errorf("除数为零")
			}
			v /= rhs
		}
	}
}

// factor = ['-'] primary
func (p *arithParser) parseFactor() (float64, error) {
	t := p.peek()
	if t != nil && t.kind == '-' {
		p.pos++
		v, err := p.parseFactor()
		if err != nil {
			return 0, err
		}
		return -v, nil
	}
	return p.parsePrimary()
}

func (p *arithParser) parsePrimary() (float64, error) {
	t := p.peek()
	if t == nil {
		return 0, fmt.Errorf("表达式不完整")
	}
	if t.kind == '(' {
		p.pos++
		v, err := p.parseExpr()
		if err != nil {
			return 0, err
		}
		closeT := p.peek()
		if closeT == nil || closeT.kind != ')' {
			return 0, fmt.Errorf("缺少右括号")
		}
		p.pos++
		return v, nil
	}
	if t.kind == 'n' {
		p.pos++
		return t.value, nil
	}
	return 0, fmt.Errorf("意外的符号 %q", t.text)
}
