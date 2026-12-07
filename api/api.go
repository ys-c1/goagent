// Package api 是 goagent 的对外入口。
package api

import (
	"fmt"

	"goagent/internal/chunk"
	"goagent/internal/excerpt"
	"goagent/internal/fetch"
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
	Segment  = model.Segment
)

// 摘要层类型别名。
type (
	Exsource   = model.Exsource
	Policy     = excerpt.Policy
	Verdict    = excerpt.Verdict
	Tool       = tools.Tool
	Outcome    = tools.Outcome
	Fetched    = fetch.Doc
	Summarizer = tools.Summarizer
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	ChunkSize int     // 窗口字符数，默认 120
	Overlap   int     // 相邻窗口重叠字符数，默认 24
	TopK      int     // 召回条数，默认 3
	WBM25     float64 // 重排里 BM25 权重，默认 0.7
	Budget    int     // 上下文 token 预算，默认 400
	MaxSteps  int     // 工具最大步数，默认 5

	// 抓取工具返回体的摘要层。
	// 长文与短文不能共用同一阈值：ShortSegs 管短文，LongSegs 管达到 LongRunes 的长文。
	SegRunes   int // 摘要分段宽度（rune），默认 400
	LongRunes  int // 长文阈值（rune），默认 8000
	ShortSegs  int // 短文保留段数，默认 0=整篇保留（仍受 Budget 约束）
	LongSegs   int // 长文保留段数，默认 3
	ToolBudget int // 单个工具返回体预算，默认等于 Budget
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{
		ChunkSize: 120, Overlap: 24, TopK: 3, WBM25: 0.7, Budget: 400, MaxSteps: 5,
		SegRunes: 400, LongRunes: 8000, ShortSegs: 0, LongSegs: 3,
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
	if o.SegRunes <= 0 || o.LongRunes <= 0 || o.ShortSegs < 0 || o.LongSegs < 0 || o.ToolBudget < 0 {
		return fmt.Errorf("%w: 摘要层参数非法 SegRunes=%d LongRunes=%d ShortSegs=%d LongSegs=%d ToolBudget=%d",
			model.ErrBadOption, o.SegRunes, o.LongRunes, o.ShortSegs, o.LongSegs, o.ToolBudget)
	}
	if o.LongSegs > 0 && o.ShortSegs > 0 && o.LongSegs < o.ShortSegs {
		return fmt.Errorf("%w: 长文保留段数不应少于短文 ShortSegs=%d LongSegs=%d",
			model.ErrBadOption, o.ShortSegs, o.LongSegs)
	}
	return nil
}

// Policy 由 Options 推出摘要层配置；ToolBudget 未设时取总预算。
func (o Options) Policy() excerpt.Policy {
	b := o.ToolBudget
	if b == 0 {
		b = o.Budget
	}
	return excerpt.Policy{
		Budget:       b,
		SegmentRunes: o.SegRunes,
		LongRunes:    o.LongRunes,
		ShortSegs:    o.ShortSegs,
		LongSegs:     o.LongSegs,
	}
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

// NewRegistry 建一个工具注册表。
func NewRegistry() *Registry { return tools.NewRegistry() }

// CountTokens 估 token。
func CountTokens(s string) int { return chunk.EstimateTokens(s) }

// CleanPage 把整页 HTML 清成供分段与回查的正文。
func CleanPage(html string) string { return fetch.Clean(html) }

// FetchSummarizer 返回抓取类工具的摘要器，按 Options 里的长短文阈值裁剪。
func FetchSummarizer(opt Options) Summarizer { return fetch.Summarizer(opt.Policy()) }

// SummaryToken 渲染摘要体（带分段编号与省略区间）。
func SummaryToken(e Exsource) string { return excerpt.Render(e) }

// SummaryCites 生成第 seg 段的回查引用标签。
func SummaryCites(docID string, seg int) string { return excerpt.Label(docID, seg) }

// CheckCites 核对一段回答里的引用能否回查到源文，返回可追溯比例与丢失清单。
func CheckCites(src string, e Exsource, answer string) Verdict { return excerpt.Audit(src, e, answer) }

// CheckAllCites 汇总一次编排的全部摘要体：引用总数、可追溯数与去重后的丢失标签。
func CheckAllCites(oc Outcome, answers map[string]string) (total, traceable int, missing []string) {
	return oc.AuditTotals(answers)
}
