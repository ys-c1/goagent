// Package model 放 RAG 链路共用的数据类型。
package model

import "errors"

var (
	ErrBadOption = errors.New("参数非法")
	ErrBudget    = errors.New("上下文超预算")
	ErrMaxSteps  = errors.New("工具步数超限")
	// ErrReadFailed 表示读工具失败，编排器据此中断并拦下队列里的写步骤。
	ErrReadFailed = errors.New("读工具失败")
	// ErrBlocked 表示因前序步骤失败，该步骤未执行。
	ErrBlocked = errors.New("步骤已拦截")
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

// Result 是一次工具结果。Blocked 为 true 时表示因前序失败被拦截、未执行。
type Result struct {
	Tool    string
	Out     string
	Err     error
	Blocked bool
}

// Delta 是流式返回的一个片段。
type Delta struct {
	Index int
	Text  string
	Final bool
}
