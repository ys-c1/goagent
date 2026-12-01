package stream

import (
	"strings"
	"unicode/utf8"
)

// Boundary 是一次增量到达形成的可见边界。
//
// 边界只保证字节完整：所有帧按序拼接后与原始增量流逐字节相等，
// 且边界不落在 UTF-8 字符的编码中间（不撕裂 rune）。
// 边界不保证语义完整：切分点可以落在句中、逗号处、甚至一个词内部，
// 现场解说里"一句话被切成两半、断在逗号上"就是语义不完整的可见边界。
type Boundary struct {
	Index   int   // 到达序号
	ByteOff int   // 在完整字节流中的偏移
	AtMs    int64 // 到达时刻（毫秒）
}

// Frame 是一次对观众可见的展示（一次冲刷）。
type Frame struct {
	Text   string
	AtMs   int64 // 冲刷时刻（毫秒）
	Forced bool  // true 表示窗口到期强制冲刷，未等到句末标点
}

// sentenceFinal 是句末标点集合；逗号、顿号、分号不算句末。
const sentenceFinal = "。！？…!?"

// IsSentenceFinal 判断 rune 是否句末标点。
func IsSentenceFinal(r rune) bool { return strings.ContainsRune(sentenceFinal, r) }

// Broken 报告该帧是否断句：可见文本的结尾不是句末标点。
// 断在逗号（"，"）处同样算断句。
func (f Frame) Broken() bool {
	t := strings.TrimRight(f.Text, " \n")
	if t == "" {
		return false
	}
	r, _ := lastRune(t)
	return !IsSentenceFinal(r)
}

func lastRune(s string) (rune, int) {
	var last rune
	off := 0
	for i, r := range s {
		last, off = r, i
	}
	return last, off
}

// Merger 按标点合并增量片段：
// 缓冲到达的文本，在句末标点处冲刷；
// 若最老未冲刷片段的等待时间超过 WindowMs，则强制冲刷（断句帧由此产生）。
// WindowMs <= 0 表示不合并，每个增量到达即冲刷。
type Merger struct {
	WindowMs int64

	buf      strings.Builder
	oldestMs int64
	hasBuf   bool
	boundary int // 已形成的边界计数
}

// NewMerger 构造合并器，windowMs 为合并窗口（毫秒）。
func NewMerger(windowMs int64) *Merger { return &Merger{WindowMs: windowMs} }

// Push 喂入一个增量片段，返回本次触发的可见帧（可能为空）。
// 一个增量内部可能带着句末标点（如 "繁。主"），所以冲刷点按
// 缓冲里最后一个句末标点切，标点之后的残余留在缓冲里继续等。
func (m *Merger) Push(text string, atMs int64) []Frame {
	if text == "" {
		return nil
	}
	if !m.hasBuf {
		m.oldestMs = atMs
		m.hasBuf = true
	}
	m.buf.WriteString(text)
	cur := m.buf.String()
	cut := 0 // 最后一个句末标点之后的字节位置
	for i, r := range cur {
		if IsSentenceFinal(r) {
			cut = i + utf8.RuneLen(r)
		}
	}
	if cut > 0 {
		f := Frame{Text: cur[:cut], AtMs: atMs}
		m.buf.Reset()
		m.buf.WriteString(cur[cut:])
		if m.buf.Len() == 0 {
			m.hasBuf = false
		} else {
			m.oldestMs = atMs // 残余片段从当前时刻重新计龄
		}
		return []Frame{f}
	}
	if m.WindowMs <= 0 || atMs-m.oldestMs >= m.WindowMs {
		return []Frame{m.emit(atMs, true)}
	}
	return nil
}

// Flush 在流结束时清空缓冲，返回残余帧。
func (m *Merger) Flush(atMs int64) []Frame {
	if !m.hasBuf {
		return nil
	}
	return []Frame{m.emit(atMs, true)}
}

func (m *Merger) emit(atMs int64, forced bool) Frame {
	f := Frame{Text: m.buf.String(), AtMs: atMs, Forced: forced}
	m.buf.Reset()
	m.hasBuf = false
	m.boundary++
	return f
}

// Boundaries 把增量到达序列写成边界序列：byteOff 累计字节偏移。
// 这些边界就是"可见边界只保证字节完整"的形式化：偏移单调、拼接无损。
func Boundaries(texts []string, atMs []int64) []Boundary {
	out := make([]Boundary, 0, len(texts))
	off := 0
	for i, t := range texts {
		off += len(t)
		var at int64
		if i < len(atMs) {
			at = atMs[i]
		}
		out = append(out, Boundary{Index: i, ByteOff: off, AtMs: at})
	}
	return out
}
