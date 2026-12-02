package prompt

import (
	"goagent/internal/chunk"
	"goagent/internal/model"
)

// Cut 按位置截断：从整串末尾往前删，直到预算内。格式约束与背景资料被同等对待。
func Cut(text string, budget int) string {
	if chunk.EstimateTokens(text) <= budget {
		return text
	}
	r := []rune(text)
	for len(r) > 0 && chunk.EstimateTokens(string(r)) > budget {
		r = r[:len(r)-1]
	}
	return string(r)
}

// CutByPriority 按优先级截断：每次挑优先级最低的种类，从该类最后一段整段删掉，
// 直到预算内。硬约束（格式）最后才动；同类内从后往前删。
// 当只剩最高优先级的一段仍超预算时，改为从尾部按字符截这段，尽量留住它的开头。
// 返回删减后的输入与按种类记录的被删段数。
func CutByPriority(p Prompt, budget int, t Truncations) (Prompt, map[model.SegmentKind]int) {
	cur := Prompt{Segments: append([]Segment(nil), p.Segments...)}
	dropped := map[model.SegmentKind]int{}
	used := t.Count(cur)
	for used > budget && len(cur.Segments) > 1 {
		low := 0
		for i, s := range cur.Segments {
			if Rank(s.Kind) < Rank(cur.Segments[low].Kind) {
				low = i
			} else if Rank(s.Kind) == Rank(cur.Segments[low].Kind) && i > low {
				low = i // 同类取靠后的一段
			}
		}
		seg := cur.Segments[low]
		dropped[seg.Kind]++
		used -= t[seg.Kind].LengthOf(seg)
		cur.Segments = append(append([]Segment(nil), cur.Segments[:low]...), cur.Segments[low+1:]...)
		used = t.Count(cur)
	}
	// 最后一段仍超预算：这段是剩下的最高优先级，改为字符截断而非整段丢弃。
	if used > budget && len(cur.Segments) == 1 {
		seg := cur.Segments[0]
		text := seg.Text
		for len(text) > 0 && t.Count(Prompt{Segments: []Segment{{Kind: seg.Kind, Text: text}}}) > budget {
			r := []rune(text)
			text = string(r[:len(r)-1])
		}
		if text != seg.Text {
			dropped[seg.Kind]++ // 记一次“被截短”
			cur.Segments[0].Text = text
		}
	}
	cur.Text = join(cur.Segments)
	cur.ByKind = map[model.SegmentKind]string{}
	for _, s := range cur.Segments {
		cur.ByKind[s.Kind] += s.Text
	}
	return cur, dropped
}
