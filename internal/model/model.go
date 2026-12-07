// Package model 放 RAG 链路共用的数据类型。
package model

import "errors"

var (
	ErrBadOption = errors.New("参数非法")
	ErrBudget    = errors.New("上下文超预算")
	ErrMaxSteps  = errors.New("工具步数超限")
	ErrTooLarge  = errors.New("返回体超出可用预算")
)

// Doc 是一篇原始文档。
type Doc struct {
	ID   string
	Text string
}

// Chunk 是切分后的一段。
type Chunk struct {
	ID    string
	DocID string
	Text  string
	Start int // 源文 rune 偏移（含）
	End   int // 源文 rune 偏移（不含）
}

// Hit 是一条召回结果。
type Hit struct {
	Chunk  Chunk
	BM25   float64
	Rerank float64
}

// Msg 是一条对话消息。
type Msg struct {
	Role    string
	Content string
}

// Call 是一次工具调用。
type Call struct {
	Tool string
	Arg  string
}

// Result 是一次工具结果。
type Result struct {
	Tool string
	Out  string
	Err  error
}

// Delta 是流式返回的一个片段。
type Delta struct {
	Index int
	Text  string
	Final bool
}

// Segment 是源文里可回查的一段，编号 Seg 从 1 起、按固定宽度稳定不变。
// Start/End 是未做任何裁剪的源文 rune 偏移，用来做逐字回查。
type Segment struct {
	Seg   int
	Start int
	End   int
}

// Exsource 是裁剪后的返回体：摘要与剔除占比，另带源文定位信息。
// 不变量：全体 Segments 覆盖源文 [0,SourceRunes) 且互不重叠；
// Excerpt 是源文的逐字前缀切片，可凭 Segment 区间回查。
type Exsource struct {
	DocID        string
	SourceRunes  int
	Segments     []Segment
	Excerpt      string
	ExcerptRunes int
	Source       string // 原始返回体，仅供回查，不进入 Render
	Kept         int    // 完整保留的段数
	Partial      bool   // 是否有一段被预算从中间截断
	OmittedRunes int
	OmitRatio    float64 // 剔除占比，[0,1]
	Budget       int
	Width        int // 分段宽度（rune），回查时用来复算段边界
}

// Failed 报告这次工具调用是否失败（Err 非 nil 时 Out 为空）。
func (r Result) Failed() bool { return r.Err != nil }
