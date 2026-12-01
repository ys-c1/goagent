// Package prompt 管槽位替换与上下文预算裁剪。
package prompt

import (
	"fmt"
	"sort"
	"strings"

	"goagent/internal/chunk"
	"goagent/internal/model"
)

// Context 是一段可裁剪的上下文，Priority 越大越先保留。
// No 是块的稳定编号，裁剪与重排都不改它。
type Context struct {
	No       int
	Text     string
	Priority int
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
// 返回顺序保持优先级顺序，即最终渲染顺序。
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

// Build 组装最终提示词。引用固定写成块编号（Chunk.No），
// hits 的切片顺序即可见重排顺序；重排只改顺序，不改编号。
func Build(tmpl string, hits []model.Hit, question string) string {
	var b strings.Builder
	for i, h := range hits {
		no := h.Chunk.No
		if no == 0 { // 未编号的块只可能来自手工构造，退回位置编号
			no = i + 1
		}
		fmt.Fprintf(&b, "[%d] %s", no, h.Chunk.Text)
		if i != len(hits)-1 {
			b.WriteString("\n")
		}
	}
	// 编号即块号，渲染顺序由调用方给定的 hits 顺序决定。
	return Fill(tmpl, map[string]string{"context": b.String(), "question": question})
}
