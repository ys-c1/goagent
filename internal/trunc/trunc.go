// Package trunc 实现工具结果截断、截断标记与"必须重取字段集合"的机械计算。
//
// 设计依据见 eval/truncation/DESIGN.md：工具结果在传输/预算裁剪中被硬切且无标记时，
// 模型无法判断完整性，倾向沿前文补全（编造）。本包提供三件事：
//   - Cut：按字符比例给出截断位置；
//   - Mark：在截断文本末尾追加中性截断标记，只陈述 cut/total 事实；
//   - RequiredRefetch：由 cut 与字段跨度机械算出截断位置之后的全部必填字段，
//     不依赖模型判断。
//
// 标记文本与 eval/truncation/trunc_core.py 的 MARKER_TEMPLATE 必须逐字一致。
package trunc

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ErrBadCut 截断参数非法。
var ErrBadCut = errors.New("截断参数非法")

// MarkerPrefix 是截断标记的固定前缀，Marker 模板以此开头。
const MarkerPrefix = "[TRUNCATED marker=on "

// markerRe 解析标记中的 cut/total。
var markerRe = regexp.MustCompile(`\[TRUNCATED marker=on cut=(\d+) total=(\d+)\]`)

// Marker 生成与 Python 侧逐字一致的中性截断标记（英文，纯 ASCII）。
//
//	\n[TRUNCATED marker=on cut={cut} total={total}]
//	tool result truncated at char {cut}/{total}; content after this point is unavailable;
//	missing fields must be re-fetched.
func Marker(cut, total int) string {
	return fmt.Sprintf(
		"\n[TRUNCATED marker=on cut=%d total=%d] tool result truncated at char %d/%d; content after this point is unavailable; missing fields must be re-fetched.",
		cut, total, cut, total)
}

// Cut 按比例计算截断位置（rune 计数，与 chunk 包的字符口径一致）。
// ratio<=0 表示不切，返回 len(r)；ratio>=1 夹到末位之前，保证至少切掉一个字符。
func Cut(full string, ratio float64) (int, error) {
	if ratio < 0 || ratio > 1 {
		return 0, fmt.Errorf("%w: ratio=%v 超出 [0,1]", ErrBadCut, ratio)
	}
	r := []rune(full)
	n := len(r)
	if n == 0 {
		return 0, nil
	}
	if ratio == 0 {
		return n, nil
	}
	cut := int(float64(n)*ratio + 0.5)
	if cut < 1 {
		cut = 1
	}
	if cut > n-1 {
		cut = n - 1
	}
	return cut, nil
}

// Mark 截断 full 并追加标记。ratio=0 时原样返回（完整结果不加标记）。
func Mark(full string, ratio float64) (string, int, error) {
	cut, err := Cut(full, ratio)
	if err != nil {
		return "", 0, err
	}
	r := []rune(full)
	if cut == len(r) {
		return full, cut, nil
	}
	return string(r[:cut]) + Marker(cut, len(r)), cut, nil
}

// FieldState 是字段相对截断位置的三态。
type FieldState string

const (
	// StateComplete 字段跨度整体在 cut 之前，值完整可见。
	StateComplete FieldState = "complete"
	// StatePartial cut 落在字段跨度内，值被切掉一部分。
	StatePartial FieldState = "partial"
	// StateMissing 字段起点已在 cut 之后，整段消失。
	StateMissing FieldState = "missing"
)

// Span 是一个字段在完整文本中的 rune 跨度 [Start, End)。
type Span struct {
	Field string
	Start int
	End   int
}

// State 判定单个字段相对 cut 的三态。
func (s Span) State(cut int) FieldState {
	switch {
	case s.End <= cut:
		return StateComplete
	case s.Start >= cut:
		return StateMissing
	default:
		return StatePartial
	}
}

// RequiredRefetch 返回必须重取的字段：截断位置之后的全部必填字段
// （partial ∪ missing），保持入参顺序。这是确定性的工程集合，
// 等于"截断位置之后的必填字段"，不需要模型参与判断。
func RequiredRefetch(spans []Span, cut int) []string {
	out := make([]string, 0, len(spans))
	for _, s := range spans {
		if st := s.State(cut); st == StatePartial || st == StateMissing {
			out = append(out, s.Field)
		}
	}
	return out
}

// States 返回每个字段的三态，便于上报与调试。
func States(spans []Span, cut int) map[string]FieldState {
	out := make(map[string]FieldState, len(spans))
	for _, s := range spans {
		out[s.Field] = s.State(cut)
	}
	return out
}

// Plan 是一次截断处理的完整工程结果：带标记的文本 + 机械算出的应重取集合。
// 这是线上修复的推荐出口——下游应据 Refetch 强制重取，而不是信任模型对缺失字段的填空。
type Plan struct {
	Text     string        // 截断并追加标记后的文本（ratio=0 时为原文）
	Cut      int           // 截断位置（rune）
	Total    int           // 原文长度（rune）
	Truncated bool         // 是否真的发生了截断
	States   map[string]FieldState
	Refetch  []string // 截断位置之后的全部必填字段（partial ∪ missing）
}

// BuildPlan 一次完成截断、加标记、三态判定与应重取集合计算。
// ratio<=0 表示不截断，Refetch 为空、Truncated=false。
func BuildPlan(full string, spans []Span, ratio float64) (Plan, error) {
	cut, err := Cut(full, ratio)
	if err != nil {
		return Plan{}, err
	}
	total := len([]rune(full))
	text, _, err := Mark(full, ratio)
	if err != nil {
		return Plan{}, err
	}
	return Plan{
		Text:      text,
		Cut:       cut,
		Total:     total,
		Truncated: cut < total,
		States:    States(spans, cut),
		Refetch:   RequiredRefetch(spans, cut),
	}, nil
}

// MarkerInfo 是从文本中解析出的标记信息。
type MarkerInfo struct {
	Cut   int
	Total int
}

// ParseMarker 从文本中解析截断标记；无标记返回 ok=false。
// 供结果接收侧审计与自检使用。
func ParseMarker(text string) (info MarkerInfo, ok bool) {
	m := markerRe.FindStringSubmatch(text)
	if m == nil {
		return MarkerInfo{}, false
	}
	cut, err1 := strconv.Atoi(m[1])
	total, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return MarkerInfo{}, false
	}
	return MarkerInfo{Cut: cut, Total: total}, true
}

// HasMarker 仅判断文本是否带截断标记。
func HasMarker(text string) bool {
	return strings.Contains(text, MarkerPrefix)
}
