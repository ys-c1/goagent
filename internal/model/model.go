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

// Status 是单次工具调用或整批的结局。
type Status string

const (
	StatusOK      Status = "ok"
	StatusFailed  Status = "failed"
	StatusSkipped Status = "skipped"
	StatusPartial Status = "partial" // 仅批量汇总状态
)

// Call 是一次工具调用。
type Call struct {
	Tool string
	Arg  string
}

// Result 是一次工具结果。
type Result struct {
	Tool   string
	Status Status // 逐项状态：ok / failed / skipped
	Out    string
	Err    error
}

// Batch 是一次批量调用的结果：既有逐项状态，也有汇总状态。
// Items 让模型能区分哪几条失败，Aggregate 只适合做概览。
type Batch struct {
	Status Status
	Items  []Result
	Failed int
}

// Delta 是流式返回的一个片段。
type Delta struct {
	Index int
	Text  string
	Final bool
}
