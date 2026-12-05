// Package corpus 生成可控同质度的配置类语料与带金标准意图的问题集。
//
// 规模：4 个主题 × 5 个同质度档 × 每格 4 篇 = 80 篇文档；
// 每篇含定义/步骤/排障/参数 4 个类型块，共 320 个带类型标签的块。
//
// 同质度 H 的控制方式：每个块固定 6 句，其中 round(H*6) 句取自"共享主题句池"
// （只含主题词、不含任何类型标记），其余取自该类型专属句池（含类型标记词）。
// H 越高，同主题下不同类型块的用词越趋同，类型信号被稀释。
package corpus

import (
	"fmt"
	"math/rand"

	"goagent/internal/intent"
)

// Tier 是一个同质度档位。
type Tier struct {
	Level int
	H     float64
}

// TypedChunk 是带意图类型标签的块。
type TypedChunk struct {
	ID    string
	DocID string
	Topic string
	Noun  string
	Tier  int
	H     float64
	Type  intent.Intent
	Text  string
}

// Query 是一条带金标准意图的问题。
type Query struct {
	Text  string
	Gold  intent.Intent
	Topic string
	Noun  string
	Tier  int
}

// topic 描述一个主题的表层词。
type topic struct {
	Key  string
	Noun string
}

// Tiers 是 5 个同质度档，H 从 0.15 升到 0.90；
// 对应每块 6 句中共享句数 1/2/3/4/5，类型句数 5/4/3/2/1，各档互不相同。
var Tiers = []Tier{
	{0, 0.15}, {1, 0.35}, {2, 0.50}, {3, 0.70}, {4, 0.90},
}

var topics = []topic{
	{"whitelist", "白名单"},
	{"ratelimit", "限流"},
	{"auditlog", "审计日志"},
	{"secretkey", "密钥管理"},
}

// 共享主题句池：只含主题词 {T}，不含定义/步骤/排障/参数标记。
var sharedPool = []string{
	"{T}在控制台对应独立的配置项。",
	"{T}的变更会记录操作人、时间与来源。",
	"生产环境的{T}按租户与环境分别维护。",
	"{T}下发后通常在数分钟内对所有节点生效。",
	"可以通过 OpenAPI 批量导入或导出{T}。",
	"{T}与灰度发布、回滚流程相互配合。",
	"跨区域部署时{T}需要逐区域核对一致性。",
	"{T}的历史版本支持回溯与对比。",
	"管理员可在设置页查看{T}的当前状态。",
	"{T}相关操作均需具备对应角色权限。",
}

// 各类型专属句池：含明确的类型标记词，同时仍带主题词 {T}。
var typePool = map[intent.Intent][]string{
	intent.Def: {
		"{T}是用于控制访问边界的一项基础能力。",
		"从概念上讲，{T}描述了允许通过的主体范围。",
		"{T}的含义是预先登记可信对象再据此放行。",
		"背景上，{T}最早用于网络层的访问控制。",
		"定义层面，{T}属于安全策略的组成部分。",
		"理解{T}，关键是区分可信与不可信两类对象。",
	},
	intent.Proc: {
		"第一步进入控制台的{T}管理页并点击新建。",
		"接着填写目标对象并保存，随后在列表中启用该规则。",
		"操作流程为新增、校验、发布、验证四步。",
		"配置{T}时先选择作用范围，再逐条添加条目。",
		"完成填写后点击发布，并按提示确认变更。",
		"建议先在测试环境演练一遍{T}的配置步骤再上生产。",
	},
	intent.Ts: {
		"若{T}不生效，先排查规则是否已发布到对应环境。",
		"{T}报错通常源于条目格式非法或权限不足。",
		"当{T}出现异常，按发布状态、网络、缓存的顺序定位。",
		"失败时查看事件流中的错误码并对照文档处理。",
		"无法命中{T}多因作用范围或优先级配置冲突。",
		"排查{T}问题应先复现并保留当时的请求标识。",
	},
	intent.Ref: {
		"{T}单条条目的默认值为空，表示不预置任何对象。",
		"条目数量上限默认 1000，取值范围为 1 到 10000。",
		"优先级参数取 1 到 100 的整数，默认值为 100。",
		"生效时长参数单位为秒，默认值 300，可填范围 0 至 3600。",
		"开关参数为枚举类型，仅可取 enabled 或 disabled。",
		"匹配模式参数支持精确与前缀两种取值，默认精确。",
	},
}

// 问题模板，每类 3 个变体，均带类型标记词（规则分类器据此识别）。
var queryTmpl = map[intent.Intent][]string{
	intent.Def:  {"什么是{T}", "{T}的定义是什么", "{T}是什么概念"},
	intent.Proc: {"怎么配置{T}", "如何操作{T}", "配置{T}的步骤有哪些"},
	intent.Ts:   {"为什么{T}不生效", "{T}报错怎么排查", "{T}失败的原因是什么"},
	intent.Ref:  {"{T}的默认值是多少", "{T}参数取值范围", "{T}上限填什么"},
}

const sentencesPerChunk = 6
const docsPerCell = 4

func fill(noun, s string) string {
	out := make([]rune, 0, len([]rune(s))+len([]rune(noun)))
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		if i+2 < len(runes) && runes[i] == '{' && runes[i+1] == 'T' && runes[i+2] == '}' {
			out = append(out, []rune(noun)...)
			i += 2
			continue
		}
		out = append(out, runes[i])
	}
	return string(out)
}

// buildChunkText 按 H 精确拼出 6 句：sharedN 句共享句 + 其余类型句，顺序用种子洗牌。
// 强制至少保留 1 句类型句，避免最高档完全失去类型信号而退化成确定性伪结果。
func buildChunkText(noun string, h float64, typ intent.Intent, rng *rand.Rand) string {
	sharedN := int(h*sentencesPerChunk + 0.5) // round
	if sharedN > sentencesPerChunk-1 {
		sharedN = sentencesPerChunk - 1
	}
	typeN := sentencesPerChunk - sharedN

	shared := append([]string(nil), sharedPool...)
	rng.Shuffle(len(shared), func(i, j int) { shared[i], shared[j] = shared[j], shared[i] })
	spec := append([]string(nil), typePool[typ]...)
	rng.Shuffle(len(spec), func(i, j int) { spec[i], spec[j] = spec[j], spec[i] })

	picked := make([]string, 0, sentencesPerChunk)
	for i := 0; i < sharedN && i < len(shared); i++ {
		picked = append(picked, fill(noun, shared[i]))
	}
	for i := 0; i < typeN && i < len(spec); i++ {
		picked = append(picked, fill(noun, spec[i]))
	}
	rng.Shuffle(len(picked), func(i, j int) { picked[i], picked[j] = picked[j], picked[i] })
	text := ""
	for _, s := range picked {
		text += s
	}
	return text
}

// Corpus 是一次生成的完整语料。
type Corpus struct {
	Chunks  []TypedChunk
	Queries []Query
	Topics  []topic
}

// Build 用固定种子生成可复现语料。
func Build(seed int64) *Corpus {
	c := &Corpus{Topics: topics}
	for ti, tp := range topics {
		for _, tier := range Tiers {
			for d := 0; d < docsPerCell; d++ {
				docID := fmt.Sprintf("%s_t%d_d%d", tp.Key, tier.Level, d)
				for typ := intent.Intent(0); typ < intent.Count; typ++ {
					// 每个块独立、确定的种子，保证可复现且彼此不同。
					chunkSeed := seed + int64(ti)*10000 + int64(tier.Level)*1000 + int64(d)*100 + int64(typ)
					rng := rand.New(rand.NewSource(chunkSeed))
					text := buildChunkText(tp.Noun, tier.H, typ, rng)
					c.Chunks = append(c.Chunks, TypedChunk{
						ID:    fmt.Sprintf("%s#%s", docID, intent.Names[typ]),
						DocID: docID,
						Topic: tp.Key,
						Noun:  tp.Noun,
						Tier:  tier.Level,
						H:     tier.H,
						Type:  typ,
						Text:  text,
					})
				}
			}
		}
	}
	// 问题集：每个 主题×档×类型 3 个变体 = 4*5*4*3 = 240。
	for _, tp := range topics {
		for _, tier := range Tiers {
			for typ := intent.Intent(0); typ < intent.Count; typ++ {
				for _, tmpl := range queryTmpl[typ] {
					c.Queries = append(c.Queries, Query{
						Text:  fill(tp.Noun, tmpl),
						Gold:  typ,
						Topic: tp.Key,
						Noun:  tp.Noun,
						Tier:  tier.Level,
					})
				}
			}
		}
	}
	return c
}

// DocCount / ChunkCount / QueryCount 返回规模，便于断言。
func (c *Corpus) DocCount() int {
	seen := map[string]bool{}
	for _, ch := range c.Chunks {
		seen[ch.DocID] = true
	}
	return len(seen)
}
