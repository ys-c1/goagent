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
	ID        string
	Text      string
	Published int64 // 发布时间 Unix 秒；0 表示未知（入库时必须显式给出）
}

// Chunk 是切分后的一段。
type Chunk struct {
	ID        string
	DocID     string
	Text      string
	Start     int // 字节偏移
	End       int
	Published int64 // 继承自 Doc，索引层按此字段做时间过滤与分片
}

// TimeRange 是左闭右开的时间区间 [From, To)，单位 Unix 秒；零值字段不设限。
type TimeRange struct {
	From int64
	To   int64
}

// Contains 判断 t 是否落在区间内。
func (r TimeRange) Contains(t int64) bool {
	if r.From != 0 && t < r.From {
		return false
	}
	if r.To != 0 && t >= r.To {
		return false
	}
	return true
}

// Empty 表示两端都不设限。
func (r TimeRange) Empty() bool { return r.From == 0 && r.To == 0 }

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
