// Package api 是 goagent 的对外入口。
package api

import (
	"fmt"

	"goagent/internal/chunk"
	"goagent/internal/model"
	"goagent/internal/prompt"
	"goagent/internal/retrieve"
	"goagent/internal/selectk"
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
	KStat    = selectk.Stat
	KCurve   = selectk.Curve
	KCite    = selectk.Cite
	KLimits  = selectk.Limits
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

// Ask 跑一次检索增强：召回、重排、预算裁剪、组装提示词。
func Ask(d Doc, question string, tmpl string, opt Options) (string, []Hit, int, KStat, error) {
	ix, _, err := NewIndex(d, opt)
	if err != nil {
		return "", nil, 0, KStat{}, err
	}
	hits := retrieve.Rerank(ix.Search(question, opt.TopK*2), opt.WBM25)
	if len(hits) > opt.TopK {
		hits = hits[:opt.TopK]
	}
	// 预算实测：用与 Trim 相同的估计量，按名次累加一遍。
	stat := selectk.Budget(chunkSlice(hits), opt.Budget)
	ctxs := make([]Context, 0, len(hits))
	for i, h := range hits {
		ctxs = append(ctxs, Context{ID: h.Chunk.ID, Text: h.Chunk.Text, Priority: len(hits) - i})
	}
	kept, dropped := prompt.Trim(ctxs, opt.Budget)
	// 按块 ID 而非文本匹配回填，避免两块文本相同时的误配。
	keptID := make(map[string]bool, len(kept))
	for _, c := range kept {
		keptID[c.ID] = true
	}
	top := make([]Hit, 0, len(kept))
	for _, h := range hits {
		if keptID[h.Chunk.ID] {
			top = append(top, h)
		}
	}
	return prompt.Build(tmpl, top, question), top, dropped, stat, nil
}

// chunkSlice 从命中里取块，保持名次顺序。
func chunkSlice(hits []Hit) []Chunk {
	out := make([]Chunk, len(hits))
	for i, h := range hits {
		out[i] = h.Chunk
	}
	return out
}

// ParseStream 解析 SSE 行。
func ParseStream(lines []string) string { return stream.Join(stream.ParseSSE(lines)) }

// ParseJSON 取结构化输出。
func ParseJSON(s string) (map[string]any, error) { return stream.ExtractJSON(s) }

// CountTokens 估 token。
func CountTokens(s string) int { return chunk.EstimateTokens(s) }

// MeasureK 量一次“预算能装下多少块”：先算预算与平均块长。
// chunks 须按名次传入。
func MeasureK(chunks []Chunk, budget int) KStat { return selectk.Budget(chunks, budget) }

// AccuracyCurve 按“饱和收益 × 成对干扰衰减”给出 k 处准确率。
func AccuracyCurve(c KCurve, k int) float64 { return c.AccuracyAt(k) }

// OptimalK 在 [1, maxK] 内取曲线最优点。
func OptimalK(c KCurve, maxK int) int { return c.OptimalK(maxK) }

// CitationConcentration 统计引用集中的块。
func CitationConcentration(ids []string) KCite { return selectk.Concentration(ids) }
