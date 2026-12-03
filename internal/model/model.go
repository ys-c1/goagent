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
	Start int // rune 偏移（切分均按 []rune 定位）
	End   int
	// 语义切分元数据；旧的窗口切分（chunk.Split）保持零值。
	Kind      string // normal / clause_pack / oversize_sentence / oversize_clause / hard_truncated
	Oversize  bool   // 块长超过目标上限：超长句（或超长子句）单独成块
	Truncated bool   // 经过无标点硬切降级，片段可能缺少完整主谓
	Note      string // 截断/超长标记文案，由呈现层决定是否追加到上下文
}

// Hit 是一条召回结果。
type Hit struct {
	Chunk Chunk
	BM25  float64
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
