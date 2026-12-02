// Package prompt 管槽位替换、分段组装与按优先级截断。
package prompt

import (
	"strings"

	"goagent/internal/chunk"
	"goagent/internal/model"
)

// Segment 是一段带种类的输入，Prompt 是各段按出现顺序排好的输入。
// Priority 由种类决定，位置与种类互不影响。
type Segment struct {
	Kind     model.SegmentKind
	Text     string
	Priority int
}

// Prompt 是完整输入：整串文本，以及构成它的段。
type Prompt struct {
	Text     string
	Segments []Segment
	ByKind   map[model.SegmentKind]string
}

// Assemble 按出现顺序把各段拼成一条提示词，并记录各段种类文本。
// 原文整串仍是上下文的计量单位，各段只是它上面的标注。
func Assemble(segs []Segment) Prompt {
	p := Prompt{
		Segments: make([]Segment, 0, len(segs)),
		ByKind:   map[model.SegmentKind]string{},
	}
	for _, s := range segs {
		s := s
		if s.Priority == 0 {
			s.Priority = Rank(s.Kind)
		}
		p.Segments = append(p.Segments, s)
		p.ByKind[s.Kind] += s.Text
	}
	p.Text = join(p.Segments)
	return p
}

// Rank 返回种类对应的截断优先级：数值越大越先保留。
// 硬约束最高：输出格式 > 系统设定 > 问题 > 背景资料。
func Rank(k model.SegmentKind) int {
	switch k {
	case model.SegOutputFmt:
		return 4
	case model.SegSystem:
		return 3
	case model.SegQuestion:
		return 2
	case model.SegBackground:
		return 1
	default:
		return 0
	}
}

// Truncations 是截断策略的集合，大小等于输入段的种类数。
// 序号即种类，零值对应“无策略”。
type Truncations [model.NumSegmentKinds]Truncation

// Truncation 给出一种段在超限时的截断顺序：从尾部删，直到回到预算内。
type Truncation struct {
	Kind    model.SegmentKind
	Details bool // 为真时整段材料的长度计入预算；为假时只算段首
}

// DefaultTruncations 给出与 DefaultRank 一致的集合。
func DefaultTruncations() Truncations {
	var t Truncations
	for k := 0; k < int(model.NumSegmentKinds); k++ {
		t[k] = Truncation{Kind: model.SegmentKind(k)}
	}
	return t
}

// HeadOnly 表示该段在预算里只计首行（问题只需保留首句进入预算）。
func HeadOnly(k model.SegmentKind) bool {
	return k == model.SegQuestion
}

// LengthOf 按策略给出该段在预算里的计费长度。
func (t Truncation) LengthOf(s Segment) int {
	r := []rune(s.Text)
	if t.Details || !HeadOnly(s.Kind) {
		return chunk.EstimateTokens(s.Text)
	}
	if i := strings.IndexAny(string(r), "。\n"); i >= 0 {
		return chunk.EstimateTokens(string(r[:i+1]))
	}
	return chunk.EstimateTokens(s.Text)
}

// Count 返回整条提示词在该策略集合下的预算用量。
func (t Truncations) Count(p Prompt) int {
	used := 0
	for _, s := range p.Segments {
		used += t[s.Kind].LengthOf(s)
	}
	return used
}

// join 按顺序拼接各段，必要时补换行。
func join(segs []Segment) string {
	var b []byte
	for i, s := range segs {
		if i > 0 && !hasNL(segs[i-1].Text) && !hasPrefixNL(s.Text) {
			b = append(b, '\n')
		}
		b = append(b, s.Text...)
	}
	return string(b)
}

func hasNL(s string) bool { return len(s) > 0 && s[len(s)-1] == '\n' }

func hasPrefixNL(s string) bool { return len(s) > 0 && s[0] == '\n' }
