// Package api 是 goagent 的对外入口。
package api

import (
	"fmt"

	"goagent/internal/chunk"
	"goagent/internal/cite"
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

// AuditAnswer 核对答案引用是否都落在裁剪后的保留集 kept 中。
// universe 是裁剪前全部上下文块（答案生成时可见的块 ID 宇宙）：
// 引用解析必须以 universe 为白名单，否则已被丢弃块的标记会在解析阶段
// 被当成“未知标记”滤掉，悬空引用反而检不出来。
// 返回的列表即悬空引用（目标块不在 kept 中）。
func AuditAnswer(answer string, universe, kept []Hit) []cite.Ref {
	allIDs := make([]string, 0, len(universe))
	keptSet := make(map[string]bool, len(kept))
	for _, h := range universe {
		allIDs = append(allIDs, h.Chunk.ID)
	}
	for _, h := range kept {
		keptSet[h.Chunk.ID] = true
	}
	refs := cite.Extract(answer, cite.KnownSet(allIDs))
	return cite.Audit(refs, keptSet)
}

// ExtractCitations 以 universe（答案可见的全量块）为白名单解析引用标记，
// 这是“先统计引用”步骤的入口。
func ExtractCitations(answer string, universe []Hit) []cite.Ref {
	ids := make([]string, 0, len(universe))
	for _, h := range universe {
		ids = append(ids, h.Chunk.ID)
	}
	return cite.Extract(answer, cite.KnownSet(ids))
}

// TrimCitationAware 执行“先统计引用、再用预算”的规则集裁剪，
// 规则数等于引用粒度单元数（block=被引块数，marker=引用标记数）。
func TrimCitationAware(blocks []prompt.Block, budget int, refs []cite.Ref, gran prompt.Granularity) (*prompt.GuardResult, error) {
	return prompt.TrimCitationAware(blocks, budget, refs, gran)
}
