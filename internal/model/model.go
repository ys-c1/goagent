// Package model 放 RAG 链路共用的数据类型。
package model

import "errors"

var (
	ErrBadOption = errors.New("参数非法")
	ErrBudget    = errors.New("上下文超预算")
	ErrMaxSteps  = errors.New("工具步数超限")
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
	Start int // 字节偏移
	End   int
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

// SegmentKind 是输入段的种类，共四种；截断优先级的集合大小与它相等。
type SegmentKind int

const (
	SegSystem     SegmentKind = iota // 系统/角色设定
	SegOutputFmt                     // 输出格式约束（硬约束）
	SegBackground                    // 背景资料与检索块
	SegQuestion                      // 用户问题
	NumSegmentKinds
)

// String 返回中文名。
func (k SegmentKind) String() string {
	switch k {
	case SegSystem:
		return "system"
	case SegOutputFmt:
		return "output_format"
	case SegBackground:
		return "background"
	case SegQuestion:
		return "question"
	default:
		return "unknown"
	}
}
