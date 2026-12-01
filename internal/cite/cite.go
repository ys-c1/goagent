// Package cite 维护块编号（切分时固定）与渲染位置（重排后）之间的映射。
//
// 约定：块号为 1..n 的稳定编号；位置为渲染列表中的 1-based 下标。
// 重排只改变 display 的顺序，不改变 Ref.No，因此编号不能直接当位置用。
package cite

import "sort"

// Ref 是渲染列表中的一块。No 是切分时分配的稳定块号，Text 是原文。
type Ref struct {
	No   int
	Text string
}

// Map 是块号到渲染位置的映射，在渲染前对最终顺序一次扫描建立。
type Map struct {
	display []Ref
	pos     map[int]int
}

// Build 一次性建立块号→位置映射。display 必须按最终渲染顺序给出。
// 复杂度 O(n)，应在任何渲染/回查之前调用。
func Build(display []Ref) *Map {
	m := &Map{display: display, pos: make(map[int]int, len(display))}
	for i, r := range display {
		m.pos[r.No] = i + 1
	}
	return m
}

// Position 返回块号 no 的渲染位置（1-based）。
func (m *Map) Position(no int) (int, bool) {
	p, ok := m.pos[no]
	return p, ok
}

// Ref 按块号取回原文。这是正确回查：先查映射，再按下标取。
func (m *Map) Ref(no int) (Ref, bool) {
	p, ok := m.pos[no]
	if !ok {
		return Ref{}, false
	}
	return m.display[p-1], true
}

// Moved 返回位置与块号不一致的块号，按块号升序。
// 迁移集合 M = {(b, p(b)) : p(b) != b} 的定义域正是这个切片。
func (m *Map) Moved() []int {
	out := make([]int, 0, len(m.pos))
	for no, p := range m.pos {
		if p != no {
			out = append(out, no)
		}
	}
	sort.Ints(out)
	return out
}

// MovedPosition 返回块号 no 的最终渲染位置。
func (m *Map) MovedPosition(no int) int { return m.pos[no] }

// Slots 返回 {位置: 该位置的块号}，即 display 的块号序列。
func (m *Map) Slots() map[int]int {
	out := make(map[int]int, len(m.display))
	for i, r := range m.display {
		out[i+1] = r.No
	}
	return out
}

// MovedSet 返回 {块号: 位移}，仅含被移动的块；位移 d(b) = p(b) - b。
func (m *Map) MovedSet() map[int]int {
	out := map[int]int{}
	for no, p := range m.pos {
		if p != no {
			out[no] = p - no
		}
	}
	return out
}

// NaiveByNumber 把块号直接当位置索引。这是“按编号回查”错位的根因，
// 仅用于对照实验；正确做法是 Map.Ref。
func NaiveByNumber(display []Ref, no int) (Ref, bool) {
	if no < 1 || no > len(display) {
		return Ref{}, false
	}
	return display[no-1], true
}

// Incremental 模拟逐条重建：按块号升序，把每块的位移累加到其后的所有槽位。
//
// 它把位移当作相对原始块号的增量，却不扣除前面块已造成的槽位变化，
// 因此会对未移动的块产生二次错位。仅用于对照实验。
// 要求 display 是 1..len(display) 的一个排列。
func Incremental(display []Ref) map[int]int {
	target := Build(display).pos
	n := len(display)
	slot := make([]int, n+1)
	for i := 1; i <= n; i++ {
		slot[i] = i
	}
	for b := 1; b <= n; b++ {
		t, ok := target[b]
		if !ok {
			continue
		}
		d := t - b
		if d == 0 {
			continue
		}
		for c := b + 1; c <= n; c++ {
			slot[c] += d
		}
		slot[b] = t
	}
	out := make(map[int]int, n)
	for b := 1; b <= n; b++ {
		out[b] = slot[b]
	}
	return out
}
