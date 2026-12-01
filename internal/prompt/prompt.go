// Package prompt 管槽位替换与上下文预算裁剪。
package prompt

import (
	"sort"
	"strings"

	"goagent/internal/chunk"
	"goagent/internal/model"
)

// Context 是一段可裁剪的上下文，Priority 越大越先保留。
type Context struct {
	Text     string
	Priority int
}

// Fill 把 {{key}} 槽位替换成值，未提供的槽位原样保留。
//
// 填充按模板单次扫描完成：只有模板文本中的 {{key}} 是语法，vars 里的值
// 一律作为数据原样写入，不再参与后续槽位匹配。因此用户问题（或检索正文）
// 中出现的 {{key}} 不会被当成槽位二次替换——“用户问题原样填入”的契约由
// 渲染器的数据边界保证，不依赖调用方转义，也不依赖 map 遍历次序。
func Fill(tmpl string, vars map[string]string) string {
	var b strings.Builder
	r := []rune(tmpl)
	for i := 0; i < len(r); {
		if i+1 < len(r) && r[i] == '{' && r[i+1] == '{' {
			if next, key, ok := readSlot(r, i); ok {
				if v, exists := vars[key]; exists {
					b.WriteString(v)
					i = next
					continue
				}
				// 未提供的槽位：token 原样保留。
				b.WriteString(string(r[i:next]))
				i = next
				continue
			}
		}
		b.WriteRune(r[i])
		i++
	}
	return b.String()
}

// readSlot 解析从 open（第一个 '{'）开始的 {{key}}，返回 token 结束后的
// rune 下标与槽位名；括号不配对或槽位名为空时 ok=false。
func readSlot(r []rune, open int) (next int, key string, ok bool) {
	j := open + 2
	for j < len(r) && r[j] != '}' {
		j++
	}
	if j+1 >= len(r) || r[j] != '}' || r[j+1] != '}' {
		return 0, "", false
	}
	key = string(r[open+2 : j])
	if key == "" {
		return 0, "", false
	}
	return j + 2, key, true
}

// Trim 按优先级保留上下文，直到预算用尽；返回保留集与丢弃数。
func Trim(ctxs []Context, budget int) ([]Context, int) {
	cp := append([]Context(nil), ctxs...)
	sort.SliceStable(cp, func(a, b int) bool { return cp[a].Priority > cp[b].Priority })
	used := 0
	kept := make([]Context, 0, len(cp))
	for _, c := range cp {
		n := chunk.EstimateTokens(c.Text)
		if used+n > budget {
			continue
		}
		used += n
		kept = append(kept, c)
	}
	return kept, len(cp) - len(kept)
}

// Build 组装最终提示词，引用块按给定顺序拼接并编号。
func Build(tmpl string, hits []model.Hit, question string) string {
	var b strings.Builder
	for i, h := range hits {
		b.WriteString("[")
		b.WriteString(strings.Repeat(" ", 0))
		b.WriteString(strings.TrimSpace(h.Chunk.ID))
		b.WriteString("] ")
		b.WriteString(h.Chunk.Text)
		if i != len(hits)-1 {
			b.WriteString("\n")
		}
	}
	return Fill(tmpl, map[string]string{"context": b.String(), "question": question})
}
