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
	BM25   float64 // 关键词路原始分（BM25-lite，无界）
	Vector float64 // 向量路原始分（余弦相似度，有界 [0,1]）；无向量路时为 0
	Rerank float64 // 融合/重排分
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
