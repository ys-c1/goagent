// Package fieldorder 审计“按位置取字段”与“按名字取字段”两类解析器在字段顺序
// 变动下的正确性、体积代价，以及契约里必须保序的最小字段组。
//
// 工单场景：结构化输出契约没有约定字段顺序，旧解析器却按槽位位置绑定字段；
// 本次模型把结论字段写到最前面（等价于一个循环移位排列），位置解析器把记录里
// 的字段全部错配。本包用“排列普查 + 真实解析器对拍 + 日志回读核对”把结论钉死：
//
//   - 位置解析器在一条记录上的错配字段数，恰好等于发射排列的非不动点数；
//   - 对全部 n! 个排列普查：平均字段错配占比 = 1−1/n，记录级出错率 = 1−1/n!；
//     循环移位（结论先行）是 n-循环，即错位排列，n=4 与 n=12 下都是 100% 全错；
//   - 名字解析器以字段名为键，对任意排列不变；代价是每个字段都要带名，
//     每条记录的名字开销随字段数 n 线性增长（斜率 = 每个名字的字节数 + 3）；
//   - 把“顺序无关正确性”和“体积预算”写成约束，位置解析器对应的最小保序组就是
//     它绑定的整个字段元组；对四组字段数 G1..G4（n=4,6,8,12）逐一删除保序
//     约束，位置解析器在每组上都必然产生错配，名字解析器始终正确。
package fieldorder

// Field 是一个 schema 字段。Key 是契约里的字段名（位置解析器假定的槽位名），
// Label 是中文说明，Value 是该字段在本次记录里的真值（字符串化后的线值）。
type Field struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// Group 是一个审计字段组：一份独立 schema，也是位置解析器的一个最小保序块。
//
// Fields 按“位置解析器假定的规范顺序”排列；四组都把 conclusion 放在末位，
// 于是“模型把结论写在前面”的发射顺序就是 IncidentPerm 的循环移位。
type Group struct {
	ID     string  `json:"id"`     // G1..G4
	Name   string  `json:"name"`   // 组名 / 契约名
	N      int     `json:"n"`      // 字段数
	Anchor bool    `json:"anchor"` // 是否为工单指定示例（字段数 4 与 12）
	Fields []Field `json:"fields"` // 规范顺序的字段
}

// Keys 返回规范顺序的字段名，即位置解析器的槽位映射 table[i] -> Keys[i]。
func (g Group) Keys() []string {
	out := make([]string, len(g.Fields))
	for i, f := range g.Fields {
		out[i] = f.Key
	}
	return out
}

// Values 返回规范顺序的真值序列。
func (g Group) Values() []string {
	out := make([]string, len(g.Fields))
	for i, f := range g.Fields {
		out[i] = f.Value
	}
	return out
}

// DefaultGroups 是工单要求的四组字段数：{4, 6, 8, 12}。
//
// 其中 G1(n=4) 与 G4(n=12) 是工单点名的两个示例；G2(n=6)、G3(n=8) 是中间
// 档位，用来验证占比偏差随 n 单调收敛到 100% 附近、以及小 n 全排列普查的
// 精确计数。四组都围绕 goagent 的 RAG 结构化应答设计，结论字段在规范顺序末位。
func DefaultGroups() []Group {
	return []Group{
		{
			ID: "G1", Name: "迷你应答契约", N: 4, Anchor: true,
			Fields: []Field{
				{Key: "citations", Label: "引用", Value: `["kb#1","kb#3"]`},
				{Key: "evidence", Label: "证据", Value: "计费按租户隔离，超限返回 429。"},
				{Key: "next_action", Label: "后续动作", Value: "所有重试携带幂等键"},
				{Key: "conclusion", Label: "结论", Value: "带幂等键重试不会重复扣费"},
			},
		},
		{
			ID: "G2", Name: "检索应答契约", N: 6, Anchor: false,
			Fields: []Field{
				{Key: "trace_id", Label: "追踪号", Value: "tr-20261206-0201"},
				{Key: "question", Label: "问题", Value: "幂等键有什么用"},
				{Key: "citations", Label: "引用", Value: `["kb#1"]`},
				{Key: "evidence", Label: "证据", Value: "重试必须带幂等键，否则可能重复扣费。"},
				{Key: "next_action", Label: "后续动作", Value: "生成 Idempotency-Key 并随请求发送"},
				{Key: "conclusion", Label: "结论", Value: "幂等键让重复请求只生效一次"},
			},
		},
		{
			ID: "G3", Name: "带召回明细契约", N: 8, Anchor: false,
			Fields: []Field{
				{Key: "trace_id", Label: "追踪号", Value: "tr-20261206-0308"},
				{Key: "question", Label: "问题", Value: "租户超限怎么办"},
				{Key: "retrieved_ids", Label: "召回块", Value: `["chunk-007","chunk-012","chunk-021"]`},
				{Key: "chunk_count", Label: "块数", Value: "3"},
				{Key: "citations", Label: "引用", Value: `["kb#1","kb#2"]`},
				{Key: "evidence", Label: "证据", Value: "租户超限返回 429，重试需带幂等键。"},
				{Key: "risk_flags", Label: "风险标记", Value: `["rate_limited","duplicate_charge"]`},
				{Key: "conclusion", Label: "结论", Value: "先退避再重试，且必须带幂等键"},
			},
		},
		{
			ID: "G4", Name: "全链路结构化应答契约", N: 12, Anchor: true,
			Fields: []Field{
				{Key: "trace_id", Label: "追踪号", Value: "tr-20261206-0412"},
				{Key: "question", Label: "问题", Value: "幂等键有什么用"},
				{Key: "retrieved_ids", Label: "召回块", Value: `["chunk-007","chunk-012"]`},
				{Key: "chunk_count", Label: "块数", Value: "3"},
				{Key: "citations", Label: "引用", Value: `["kb#1","kb#2"]`},
				{Key: "evidence_text", Label: "证据原文", Value: "重试必须带幂等键，否则可能重复扣费。"},
				{Key: "bm25_score", Label: "BM25 分", Value: "12.48"},
				{Key: "rerank_score", Label: "重排分", Value: "0.91"},
				{Key: "budget_tokens", Label: "预算 token", Value: "198"},
				{Key: "risk_flags", Label: "风险标记", Value: `["duplicate_charge"]`},
				{Key: "next_action", Label: "后续动作", Value: "为所有重试请求生成 Idempotency-Key"},
				{Key: "conclusion", Label: "结论", Value: "幂等键保证同一操作多次执行只生效一次"},
			},
		},
	}
}

// GroupByID 按组号取组。
func GroupByID(gs []Group, id string) (Group, bool) {
	for _, g := range gs {
		if g.ID == id {
			return g, true
		}
	}
	return Group{}, false
}
