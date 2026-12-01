// Package api 是 goagent 的对外入口。
package api

import (
	"fmt"

	"goagent/internal/chunk"
	"goagent/internal/dedup"
	"goagent/internal/model"
	"goagent/internal/prompt"
	"goagent/internal/retrieve"
	"goagent/internal/stream"
	"goagent/internal/tools"
)

// 类型别名。
type (
	Doc      = model.Doc
	Chunk    = model.Chunk
	Hit      = model.Hit
	Call     = model.Call
	Result   = model.Result
	Index    = retrieve.Index
	Registry = tools.Registry
	Context  = prompt.Context
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	ChunkSize      int     // 窗口字符数，默认 120
	Overlap        int     // 相邻窗口重叠字符数，默认 24
	TopK           int     // 召回条数，默认 3
	WBM25          float64 // 重排里 BM25 权重，默认 0.7
	Budget         int     // 上下文 token 预算，默认 400
	MaxSteps       int     // 工具最大步数，默认 5
	DedupThreshold float64 // 近重复字符重叠率阈值 τ∈[0,1]，默认 0.70；0 表示关闭去重
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{
		ChunkSize:      120,
		Overlap:        24,
		TopK:           3,
		WBM25:          0.7,
		Budget:         400,
		MaxSteps:       5,
		DedupThreshold: 0.70,
	}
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
	if o.DedupThreshold < 0 || o.DedupThreshold > 1 {
		return fmt.Errorf("%w: DedupThreshold=%v 需落在 [0,1]", model.ErrBadOption, o.DedupThreshold)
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

// Ask 跑一次检索增强：召回、重排、近重复去重、预算裁剪、组装提示词。
// 去重发生在 TopK 截断之前：候选先取 TopK*2，按重叠率阈值合并近重复簇，
// 每簇只留相关性最靠前的代表，再截断到 TopK，避免同一段落反复占满上下文。
func Ask(d Doc, question string, tmpl string, opt Options) (string, []Hit, int, error) {
	if err := opt.validate(); err != nil {
		return "", nil, 0, err
	}
	ix, _, err := NewIndex(d, opt)
	if err != nil {
		return "", nil, 0, err
	}
	candidates := retrieve.Rerank(ix.Search(question, opt.TopK*2), opt.WBM25)
	hits, _, _ := dedup.DedupHits(candidates, opt.DedupThreshold)
	if len(hits) > opt.TopK {
		hits = hits[:opt.TopK]
	}
	ctxs := make([]Context, 0, len(hits))
	for i, h := range hits {
		ctxs = append(ctxs, Context{Text: h.Chunk.Text, Priority: len(hits) - i, Key: i})
	}
	kept, dropped := prompt.Trim(ctxs, opt.Budget)
	top := make([]Hit, 0, len(kept))
	for _, k := range kept {
		if k.Key >= 0 && k.Key < len(hits) {
			top = append(top, hits[k.Key])
		}
	}
	return prompt.Build(tmpl, top, question), top, dropped, nil
}

// DedupHits 对召回结果做近重复去重（阈值 τ 见 dedup.Overlap）。
func DedupHits(hits []Hit, threshold float64) ([]Hit, []Hit, []dedup.Cluster) {
	return dedup.DedupHits(hits, threshold)
}

// Overlap 暴露字符重叠率度量，供演示与外部核对。
func Overlap(a, b string) float64 { return dedup.Overlap(a, b) }

// ParseStream 解析 SSE 行。
func ParseStream(lines []string) string { return stream.Join(stream.ParseSSE(lines)) }

// ParseJSON 取结构化输出。
func ParseJSON(s string) (map[string]any, error) { return stream.ExtractJSON(s) }

// CountTokens 估 token。
func CountTokens(s string) int { return chunk.EstimateTokens(s) }
