// Package prompt 管槽位替换与上下文预算裁剪。
package prompt

import (
	"sort"
	"strings"

	"goagent/internal/chunk"
	"goagent/internal/model"
)

// Context 是一段可裁剪的上下文，Priority 越大越先保留。
// Key 是调用方自带的关联键（如命中切片下标），Trim 按值复制时原样带回，
// 便于预算裁剪后把保留的上下文映射回原始命中（重复文本也不会串号）。
type Context struct {
	Text     string
	Priority int
	Key      int
}

// Fill 把 {{key}} 槽位替换成值，未提供的槽位原样保留。
func Fill(tmpl string, vars map[string]string) string {
	out := tmpl
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	return out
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
