package eval

import (
	"strings"

	"goagent/internal/retrieve"
)

// Expansion 是一条字面改写：查询文本里出现 From 这个片段，就额外用 To 去检索。
// 索引本身不动，扩展只作用于查询侧。To 必须是分词器能产出的检索词
// （中文为二元组），否则即使加进查询也匹配不到索引。
type Expansion struct {
	From   string     `json:"from"`
	To     []string   `json:"to"`
	Source SourceName `json:"source"`
}

// SourceName 指认一条扩展来源。
type SourceName string

// ExpansionSources 是扩展来源的全部可选范围，规模为来源数（这里是 2）。
// A=aliases 通用别名表，B=glossary 本系统术语口径表；两者覆盖不同的知识面。
var ExpansionSources = map[SourceName][]Expansion{
	"aliases": {
		{From: "幂等", To: []string{"防重", "去重"}, Source: "aliases"},
		{From: "会话", To: []string{"凭证", "令牌"}, Source: "aliases"},
		{From: "日志", To: []string{"操作", "流水"}, Source: "aliases"},
		{From: "撤回", To: []string{"回滚"}, Source: "aliases"},
		{From: "回滚", To: []string{"撤回", "退回"}, Source: "aliases"},
		{From: "灰度", To: []string{"金丝雀", "分批"}, Source: "aliases"},
		{From: "分批上线", To: []string{"灰度"}, Source: "aliases"},
		{From: "越界", To: []string{"超限", "超额"}, Source: "aliases"},
		{From: "保留", To: []string{"留存", "保存"}, Source: "aliases"},
	},
	"glossary": {
		{From: "续期", To: []string{"刷新", "延长"}, Source: "glossary"},
		{From: "过期", To: []string{"到期", "失效"}, Source: "glossary"},
		{From: "失效", To: []string{"过期", "作废"}, Source: "glossary"},
		{From: "超限", To: []string{"超额", "越界", "限额"}, Source: "glossary"},
		{From: "令牌", To: []string{"凭据", "凭证"}, Source: "glossary"},
		{From: "凭据", To: []string{"令牌", "凭证"}, Source: "glossary"},
		{From: "上一版", To: []string{"回滚"}, Source: "glossary"},
		{From: "退回", To: []string{"回滚", "版本"}, Source: "glossary"},
		{From: "版本", To: []string{"灰度", "回滚"}, Source: "glossary"},
		{From: "换一", To: []string{"刷新", "续期"}, Source: "glossary"},
		{From: "老底子", To: []string{"日志", "留存"}, Source: "glossary"},
	},
}

// SourceOrder 固定来源展开顺序，保证评测可复现。
var SourceOrder = []SourceName{"aliases", "glossary"}

// Expand 用给定来源把查询扩展成检索词：保留原词，再追加 From 片段命中后的目标词。
// 按片段匹配而非整词匹配，因为改写会把关键术语嵌进更长的短语里。
// 去重，避免重复词在 BM25 里被重复计分。
func Expand(query string, srcs ...SourceName) []string {
	seen := map[string]bool{}
	var out []string
	add := func(t string) {
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, t := range retrieve.Terms(query) {
		add(t)
	}
	q := strings.ToLower(query)
	for _, src := range srcs {
		for _, e := range ExpansionSources[src] {
			if !strings.Contains(q, e.From) {
				continue
			}
			for _, to := range e.To {
				for _, t := range retrieve.Terms(to) {
					add(t)
				}
			}
		}
	}
	return out
}
