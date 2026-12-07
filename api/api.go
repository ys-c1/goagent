// Package api 是 goagent 的对外入口。
package api

import (
	"fmt"

	"goagent/internal/chunk"
	"goagent/internal/model"
	"goagent/internal/prompt"
	"goagent/internal/retrieve"
	"goagent/internal/stream"
	"goagent/internal/timeidx"
	"goagent/internal/tools"
)

// 类型别名。
type (
	Doc       = model.Doc
	Chunk     = model.Chunk
	Hit       = model.Hit
	Call      = model.Call
	Result    = model.Result
	Index     = retrieve.Index
	Registry  = tools.Registry
	Context   = prompt.Context
	TimeRange = model.TimeRange
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	ChunkSize int     // 窗口字符数，默认 120
	Overlap   int     // 相邻窗口重叠字符数，默认 24
	TopK      int     // 召回条数，默认 3
	WBM25     float64 // 重排里 BM25 权重，默认 0.7
	Budget    int     // 上下文 token 预算，默认 400
	MaxSteps  int     // 工具最大步数，默认 5
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{ChunkSize: 120, Overlap: 24, TopK: 3, WBM25: 0.7, Budget: 400, MaxSteps: 5}
}

func (o Options) validate() error {
	if o.ChunkSize <= 0 || o.Overlap < 0 || o.Overlap >= o.ChunkSize {
		return fmt.Errorf("%w: ChunkSize=%d Overlap=%d", model.ErrBadOption, o.ChunkSize, o.Overlap)
	}
	if o.TopK <= 0 || o.Budget <= 0 || o.MaxSteps <= 0 {
		return fmt.Errorf("%w: TopK/Budget/MaxSteps 需为正", model.ErrBadOption)
	}
	if o.WBM25 < 0 || o.WBM25 > 1 {
		return fmt.Errorf("%w: WBM25=%v", model.ErrBadOption, o.WBM25)
	}
	return nil
}

// NewIndex 切分并建索引。
func NewIndex(d Doc, opt Options) (*Index, []Chunk, error) {
	if err := opt.validate(); err != nil {
		return nil, nil, err
	}
	cs, err := chunk.Split(d, opt.ChunkSize, opt.Overlap)
	if err != nil {
		return nil, nil, err
	}
	return retrieve.NewIndex(cs), cs, nil
}

// NewTimeIndex 切分并按发布时间建月分片索引；Doc.Published 必须非零。
func NewTimeIndex(docs []Doc, opt Options) (*timeidx.Index, []Chunk, error) {
	if err := opt.validate(); err != nil {
		return nil, nil, err
	}
	cs, err := chunk.SplitAll(docs, opt.ChunkSize, opt.Overlap)
	if err != nil {
		return nil, nil, err
	}
	ix, err := timeidx.Build(cs)
	if err != nil {
		return nil, nil, err
	}
	return ix, cs, nil
}

// NewTimeStore 建可增量重建的分片库。
func NewTimeStore(docs []Doc, opt Options) (*timeidx.Store, []Chunk, error) {
	if err := opt.validate(); err != nil {
		return nil, nil, err
	}
	cs, err := chunk.SplitAll(docs, opt.ChunkSize, opt.Overlap)
	if err != nil {
		return nil, nil, err
	}
	st, err := timeidx.NewStore(cs)
	if err != nil {
		return nil, nil, err
	}
	return st, cs, nil
}

// AskRange 在给定时间区间内检索；区间外块不进入打分，也不会出现在引用里。
func AskRange(docs []Doc, question string, tmpl string, opt Options, r TimeRange) (string, []Hit, int, error) {
	ix, _, err := NewTimeIndex(docs, opt)
	if err != nil {
		return "", nil, 0, err
	}
	hits := retrieve.Rerank(ix.Search(question, opt.TopK*2, r), opt.WBM25)
	if len(hits) > opt.TopK {
		hits = hits[:opt.TopK]
	}
	ctxs := make([]Context, 0, len(hits))
	for i, h := range hits {
		ctxs = append(ctxs, Context{Text: h.Chunk.Text, Priority: len(hits) - i})
	}
	kept, dropped := prompt.Trim(ctxs, opt.Budget)
	top := make([]Hit, 0, len(kept))
	for _, k := range kept {
		for _, h := range hits {
			if h.Chunk.Text == k.Text {
				top = append(top, h)
				break
			}
		}
	}
	return prompt.Build(tmpl, top, question), top, dropped, nil
}

// Ask 跑一次检索增强：召回、重排、预算裁剪、组装提示词。
func Ask(d Doc, question string, tmpl string, opt Options) (string, []Hit, int, error) {
	ix, _, err := NewIndex(d, opt)
	if err != nil {
		return "", nil, 0, err
	}
	hits := retrieve.Rerank(ix.Search(question, opt.TopK*2), opt.WBM25)
	if len(hits) > opt.TopK {
		hits = hits[:opt.TopK]
	}
	ctxs := make([]Context, 0, len(hits))
	for i, h := range hits {
		ctxs = append(ctxs, Context{Text: h.Chunk.Text, Priority: len(hits) - i})
	}
	kept, dropped := prompt.Trim(ctxs, opt.Budget)
	top := make([]Hit, 0, len(kept))
	for _, k := range kept {
		for _, h := range hits {
			if h.Chunk.Text == k.Text {
				top = append(top, h)
				break
			}
		}
	}
	return prompt.Build(tmpl, top, question), top, dropped, nil
}

// ParseStream 解析 SSE 行。
func ParseStream(lines []string) string { return stream.Join(stream.ParseSSE(lines)) }

// ParseJSON 取结构化输出。
func ParseJSON(s string) (map[string]any, error) { return stream.ExtractJSON(s) }

// CountTokens 估 token。
func CountTokens(s string) int { return chunk.EstimateTokens(s) }
