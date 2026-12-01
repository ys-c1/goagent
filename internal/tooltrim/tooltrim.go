// Package tooltrim 对工具输出做裁剪：可以按字节长度，也可以按结构段。
//
// 按长度裁剪以字节为最小单位，会把末行结论切在中间；按结构裁剪以整段为
// 最小单位，策略集合的大小等于结构段数（每段一个锚定策略）。
package tooltrim

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Segment 是一个结构段（按行切分）。Start/End 是字节偏移，Text 含行尾换行。
type Segment struct {
	Text  string
	Start int
	End   int
}

// Split 按换行切出结构段；纯空白行只作分隔，不单独成段。
func Split(text string) []Segment {
	var out []Segment
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '\n' {
			continue
		}
		if strings.TrimSpace(text[start:i]) != "" {
			out = append(out, Segment{Text: text[start : i+1], Start: start, End: i + 1})
		}
		start = i + 1
	}
	if start < len(text) && strings.TrimSpace(text[start:]) != "" {
		out = append(out, Segment{Text: text[start:], Start: start, End: len(text)})
	}
	return out
}

// Policy 是一个以结构段为锚的保留策略。Anchor 为段下标。
type Policy struct {
	Name   string
	Anchor int
}

// Policies 为每个结构段生成一个策略：策略数恒等于结果的结构段数。
func Policies(segs []Segment) []Policy {
	out := make([]Policy, len(segs))
	for i := range segs {
		out[i] = Policy{Name: "S" + strconv.Itoa(i+1), Anchor: i}
	}
	return out
}

// Cut 是一次裁剪的结果。
type Cut struct {
	Text             string // 裁剪后文本
	KeptBytes        int    // 保留字节数
	KeptSegments     []int  // 完整保留的段下标
	CutOffset        int    // 裁剪发生处（字节）
	MidLine          bool   // 是否切在结构段中间
	AnchorOverBudget bool   // 结构裁剪时锚段本身已超预算
}

func fullCut(text string, segs []Segment) Cut {
	kept := make([]int, len(segs))
	for i := range segs {
		kept[i] = i
	}
	return Cut{Text: text, KeptBytes: len(text), KeptSegments: kept, CutOffset: len(text)}
}

// TrimByLength 保留前 limit 字节。若切点落在 UTF-8 字符中间，向前退到
// 字符边界，因此 KeptBytes 可能略小于 limit。
func TrimByLength(text string, limit int) Cut {
	if limit < 0 {
		limit = 0
	}
	if limit >= len(text) {
		return fullCut(text, Split(text))
	}
	n := limit
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	cut := Cut{Text: text[:n], KeptBytes: n, CutOffset: n}
	for i, s := range Split(text) {
		if s.End <= n {
			cut.KeptSegments = append(cut.KeptSegments, i)
		}
		if s.Start < n && n < s.End {
			cut.MidLine = true
		}
	}
	return cut
}

// TrimByStructure 以 p.Anchor 为中心保留完整结构段。先用锚段，再按“先向
// 后、再向前”的顺序逐段扩展；某侧下一段放不下时该侧停止，保证结果仍是
// 连续的整段，绝不切在行中。
func TrimByStructure(text string, limit int, p Policy) Cut {
	segs := Split(text)
	if len(segs) == 0 || limit <= 0 {
		return Cut{}
	}
	if p.Anchor < 0 || p.Anchor >= len(segs) {
		return Cut{}
	}
	if len(segs[p.Anchor].Text) > limit {
		return Cut{AnchorOverBudget: true}
	}

	lo, hi := p.Anchor, p.Anchor
	used := len(segs[lo].Text)
	afterOpen, beforeOpen := true, true
	for afterOpen || beforeOpen {
		progressed := false
		if afterOpen {
			if hi+1 < len(segs) && used+len(segs[hi+1].Text) <= limit {
				hi++
				used += len(segs[hi].Text)
				progressed = true
			} else {
				afterOpen = false
			}
		}
		if beforeOpen {
			if lo-1 >= 0 && used+len(segs[lo-1].Text) <= limit {
				lo--
				used += len(segs[lo].Text)
				progressed = true
			} else {
				beforeOpen = false
			}
		}
		if !progressed {
			break
		}
	}

	var b strings.Builder
	kept := make([]int, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		b.WriteString(segs[i].Text)
		kept = append(kept, i)
	}
	return Cut{
		Text:         b.String(),
		KeptBytes:    used,
		KeptSegments: kept,
		CutOffset:    segs[lo].Start,
	}
}

// KeyRetention 返回关键行是否完整保留，以及关键行被保留的比例。
// 只对“裁剪结果是原文本前缀”（按长度裁剪）计算部分比例；结构裁剪整段
// 保留或整段丢弃，比例为 0 或 1。
func KeyRetention(original, trimmed, key string) (bool, float64) {
	if key == "" {
		return true, 1
	}
	start := strings.Index(original, key)
	if start < 0 {
		return false, 0
	}
	if strings.Contains(trimmed, key) {
		return true, 1
	}
	if strings.HasPrefix(original, trimmed) {
		kept := len(trimmed) - start
		if kept < 0 {
			kept = 0
		}
		if kept > len(key) {
			kept = len(key)
		}
		return false, float64(kept) / float64(len(key))
	}
	return false, 0
}

// RateAtLength 在“总量 total、等分 segments 段、关键行即末段”的模型下，
// 计算按长度裁剪到 limit 字节时末段（关键行）的保留率。
func RateAtLength(total, segments, limit int) float64 {
	if total <= 0 {
		return 1
	}
	if segments < 1 {
		segments = 1
	}
	s := float64(total) / float64(segments)
	r := (float64(limit) - (float64(total) - s)) / s
	return clamp01(r)
}

// LengthForRate 是 RateAtLength 的反解：要达到保留率 r，按长度裁剪至少
// 需要多少字节。区间为 [LengthForRate(total, segments, r), total]。
// r<1 时，段数越多（段越短），下界越高。
func LengthForRate(total, segments int, r float64) float64 {
	if total <= 0 {
		return 0
	}
	if segments < 1 {
		segments = 1
	}
	if r <= 0 {
		return float64(total) - float64(total)/float64(segments)
	}
	if r >= 1 {
		return float64(total)
	}
	s := float64(total) / float64(segments)
	v := float64(total) - (1-r)*s
	if v < 0 {
		return 0
	}
	return v
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
