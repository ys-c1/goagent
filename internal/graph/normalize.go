package graph

import (
	"fmt"

	"goagent/internal/alias"
)

// LinkInput 是一条待入图的抽取链接；端点语种用于选择对应的别名分表。
type LinkInput struct {
	ID       string // 核对用链接 ID，可空
	FromLang string
	From     string
	Rel      string
	ToLang   string
	To       string
}

// EndpointReport 记录单个端点经过别名解析的全过程。
type EndpointReport struct {
	LinkID    string
	Side      string // from / to
	Raw       string
	Lang      string
	NodeID    string // 实际入图使用的节点 ID
	EntityID  string // 词典给出的规范实体 ID（未命中时等于归一化字面量）
	Canonical string
	Via       string // forward / reverse / unknown
	Known     bool
}

// NormalizedLink 是归一后实际（或被折叠/去重）的链接记录。
type NormalizedLink struct {
	ID           string
	Edge         Edge
	FromLang     string
	ToLang       string
	Collapsed    bool // 两端归一到同一实体（别名等价链接），未写入图
	Duplicate    bool // 与已入图的规范边完全相同，去重跳过
	CollapseNote string
}

// NormalizeReport 是入图归一的核对报告。
type NormalizeReport struct {
	Links []NormalizedLink
	// Endpoints 是全部端点的解析明细。
	Endpoints []EndpointReport
	// ForwardHits 正查（别名 -> 规范实体）命中的端点数。
	ForwardHits int
	// ReverseFallbackHits 反查兜底（规范名 -> 词条）命中的端点数。
	ReverseFallbackHits int
	// Unknown 词典未收录、按字面量入图的端点数。
	Unknown int
	// DedupEdges 是归一后与既有规范边重复而跳过的条数。
	DedupEdges int
	// Merged 记录每个规范实体 ID 吸收了哪些原始写法（去重保序）。
	Merged map[string][]string
	// CollapsedIDs 是因两端归一为同一实体而被折叠的链接 ID。
	CollapsedIDs []string
}

type normalizeConfig struct {
	reverseFallback bool
}

// NormalizeOption 调整归一构建行为。
type NormalizeOption func(*normalizeConfig)

// WithReverseFallback 控制是否启用“正查未命中 -> 反查兜底”。
// 默认启用；传 false 可做仅正查的消融对照。
func WithReverseFallback(ok bool) NormalizeOption {
	return func(c *normalizeConfig) { c.reverseFallback = ok }
}

// BuildLiteral 构建不归一化的基线图：端点原样作为节点 ID。
func BuildLiteral(links []LinkInput) (*Graph, error) {
	g := New()
	for _, l := range links {
		if err := g.Add(Edge{From: l.From, To: l.To, Rel: l.Rel}); err != nil {
			return nil, fmt.Errorf("链接 %s 字面入图失败: %w", l.ID, err)
		}
	}
	return g, nil
}

// BuildNormalized 是“可证明实体必须按别名表归一之后再入图”的闸门：
// 每个端点先在对应语种分表中双向解析为规范实体 ID，再调用 Graph.Add。
// 两端归一到同一实体的链接属于别名等价断言，由词典吸收并折叠，
// 不写入图（图本身禁止自环）。
func BuildNormalized(links []LinkInput, r *alias.Resolver, opts ...NormalizeOption) (*Graph, *NormalizeReport, error) {
	cfg := normalizeConfig{reverseFallback: true}
	for _, o := range opts {
		o(&cfg)
	}
	g := New()
	rep := &NormalizeReport{Merged: map[string][]string{}}
	seenEdge := map[string]bool{}

	for _, l := range links {
		fr := resolveOne(r, l.FromLang, l.From, cfg.reverseFallback)
		tr := resolveOne(r, l.ToLang, l.To, cfg.reverseFallback)

		rep.Endpoints = append(rep.Endpoints,
			EndpointReport{LinkID: l.ID, Side: "from", Raw: l.From, Lang: fr.Lang,
				NodeID: fr.EntityID, EntityID: fr.EntityID, Canonical: fr.Canonical, Via: fr.Via, Known: fr.Known},
			EndpointReport{LinkID: l.ID, Side: "to", Raw: l.To, Lang: tr.Lang,
				NodeID: tr.EntityID, EntityID: tr.EntityID, Canonical: tr.Canonical, Via: tr.Via, Known: tr.Known},
		)
		countEndpoint(rep, fr)
		countEndpoint(rep, tr)
		if fr.Known {
			rep.Merged[fr.EntityID] = appendUnique(rep.Merged[fr.EntityID], l.From)
		}
		if tr.Known {
			rep.Merged[tr.EntityID] = appendUnique(rep.Merged[tr.EntityID], l.To)
		}

		nl := NormalizedLink{
			ID:       l.ID,
			Edge:     Edge{From: fr.EntityID, To: tr.EntityID, Rel: l.Rel},
			FromLang: fr.Lang,
			ToLang:   tr.Lang,
		}
		if fr.EntityID == tr.EntityID {
			nl.Collapsed = true
			nl.CollapseNote = "两端归一到同一实体，别名等价链接由词典吸收"
			rep.CollapsedIDs = append(rep.CollapsedIDs, l.ID)
			rep.Links = append(rep.Links, nl)
			continue
		}
		key := nl.Edge.From + "\x00" + nl.Edge.Rel + "\x00" + nl.Edge.To
		if seenEdge[key] {
			nl.Duplicate = true
			rep.DedupEdges++
			rep.Links = append(rep.Links, nl)
			continue
		}
		seenEdge[key] = true
		if err := g.Add(nl.Edge); err != nil {
			return nil, rep, fmt.Errorf("链接 %s 归一后入图失败: %w", l.ID, err)
		}
		rep.Links = append(rep.Links, nl)
	}
	return g, rep, nil
}

func resolveOne(r *alias.Resolver, lang, surface string, fallback bool) alias.Resolution {
	if fallback {
		res, _ := r.Resolve(lang, surface)
		return res
	}
	res, _ := r.ResolveForwardOnly(lang, surface)
	return res
}

func countEndpoint(rep *NormalizeReport, res alias.Resolution) {
	switch res.Via {
	case alias.ViaForward:
		rep.ForwardHits++
	case alias.ViaReverseFallback:
		rep.ReverseFallbackHits++
	default:
		rep.Unknown++
	}
}

func appendUnique(xs []string, s string) []string {
	for _, x := range xs {
		if x == s {
			return xs
		}
	}
	return append(xs, s)
}
