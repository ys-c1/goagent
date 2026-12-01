// Package audit 用固定的“八块上下文、预算压到六块”样例，对照四种裁剪方案的
// 引用悬空情况，并产出可被 cmd/trimlab 落盘、被 audit_test 金标准断言的结果。
//
// 四组方案：
//
//	S1 priority  按优先级丢（即 internal/prompt.Trim 的现状语义，实验中直接调用生产函数）
//	S2 refcount  按引用计数丢（计数低者先丢的软排序）
//	S3 weighted  优先级 + 引用计数加权混合（引用只作加分项的折中）
//	S4 guard     先统计引用再用预算的规则集（prompt.TrimCitationAware，块粒度 5 条规则）
package audit

import (
	"fmt"
	"strings"

	"goagent/internal/chunk"
	"goagent/internal/cite"
	"goagent/internal/prompt"
)

// Budget 是样例预算：8 块每块 EstimateTokens=40，240 恰好容纳 6 块。
const Budget = 240

// Block 是带实验序号的样例块。
type Block struct {
	No       int    `json:"no"`
	ID       string `json:"id"`
	Priority int    `json:"priority"`
	Text     string `json:"text"`
	Tokens   int    `json:"tokens"`
	Cited    int    `json:"cited"`
}

// Scheme 是一组裁剪方案的运行结果。
type Scheme struct {
	Key              string                `json:"key"`
	Name             string                `json:"name"`
	Rule             string                `json:"rule"`
	KeptIDs          []string              `json:"keptIds"`
	DroppedIDs       []string              `json:"droppedIds"`
	DroppedNos       []int                 `json:"droppedNos"`
	Dangling         []cite.Ref            `json:"dangling"`
	DanglingMarkers  int                   `json:"danglingMarkers"`
	DanglingBlockIDs []string              `json:"danglingBlockIds"`
	DanglingBlockNos []int                 `json:"danglingBlockNos"`
	TotalMarkers     int                   `json:"totalMarkers"`
	DanglingRatio    float64               `json:"danglingRatio"`
	NominalDropRatio float64               `json:"nominalDropRatio"`
	DeviationPP      float64               `json:"deviationPp"`
	DeviationRelPct  float64               `json:"deviationRelPct"`
	UsedTokens       int                   `json:"usedTokens"`
	RuleCount        int                   `json:"ruleCount,omitempty"`
	Rules            []prompt.CitationRule `json:"rules,omitempty"`
	ZeroDangling     bool                  `json:"zeroDangling"`
}

// GranularityView 展示同一规则集在不同引用粒度下的规则数。
type GranularityView struct {
	Granularity string   `json:"granularity"`
	Units       int      `json:"units"`
	RuleCount   int      `json:"ruleCount"`
	KeptIDs     []string `json:"keptIds"`
	DroppedIDs  []string `json:"droppedIds"`
}

// OverflowProbe 是“被引块装不进预算”时的安全闸门对照探针。
type OverflowProbe struct {
	Name                 string `json:"name"`
	GuardTriggered       bool   `json:"guardTriggered"`
	GuardMessage         string `json:"guardMessage"`
	RefCountDanglingMark int    `json:"refcountDanglingMarkers"`
	Note                 string `json:"note"`
}

// Report 是一次完整实验的结果。
type Report struct {
	Title         string            `json:"title"`
	Budget        int               `json:"budget"`
	BlockCount    int               `json:"blockCount"`
	BudgetBlocks  int               `json:"budgetBlocks"`
	TotalTokens   int               `json:"totalTokens"`
	Answer        string            `json:"answer"`
	Blocks        []Block           `json:"blocks"`
	Refs          []cite.Ref        `json:"refs"`
	Counts        map[string]int    `json:"counts"`
	TotalMarkers  int               `json:"totalMarkers"`
	DistinctCited int               `json:"distinctCited"`
	Schemes       []Scheme          `json:"schemes"`
	Granularity   []GranularityView `json:"granularity"`
	OverflowProbe OverflowProbe     `json:"overflowProbe"`
}

// fixtureTexts 是八块固定上下文；每块经 chunk.EstimateTokens 恰为 40。
// 内容与答案中的引用事实一一对应（人工核对依据）。
var fixtureTexts = []string{
	"计费按租户隔离账单与用量，每条记录带租户标识，跨租户查询一律拒绝并写入审计日志。",    // kb#0 块号1 P8 未引用
	"租户隔离是计费的硬边界；日志保留三十天；退款须二次确认，越权访问一律拦截并告警。",    // kb#1 块号2 P7 引用2次
	"重试必须携带幂等键，服务端按幂等键去重；缺少幂等键的重试会造成同一交易重复扣费。",    // kb#2 块号3 P6 引用1次
	"账单按月出账，次月五日生成上月全部账单，租户可在控制台导出明细，结清后开具发票。",    // kb#3 块号4 P5 未引用
	"幂等键保留二十四小时，超过窗口后同一键可再次使用，客户端重试间隔不得超过该窗口。",    // kb#4 块号5 P4 引用1次
	"用量每五分钟聚合一次，看板有十五分钟延迟，告警阈值可按各租户自定义并通知值班人。",    // kb#5 块号6 P3 未引用
	"触发限流时返回四二九状态码，客户端须按指数退避重试；退款须二次确认以防误扣资金。",    // kb#6 块号7 P2 引用2次
	"幂等键建议用UUID，长度不超过六十四字符，比较时忽略大小写，键冲突时应返回首次结果。", // kb#7 块号8 P1 引用1次
}

// fixtureAnswer 是模型在“完整八块上下文”上生成的答案，含 7 个引用标记。
const fixtureAnswer = "租户隔离是计费的硬边界[kb#1]；超限返回四二九后客户端必须指数退避[kb#6]。" +
	"重试安全依赖幂等键[kb#2]，键宜用UUID且长度不超过六十四字符[kb#7]，缺少键的重试可能重复扣费；" +
	"幂等记录保留二十四小时[kb#4]。日志保留三十天[kb#1]，退款必须二次确认[kb#6]。"

// Fixture 返回八块 prompt.Block（优先级按召回名次：块号1 最高 P=8）与标准答案。
func Fixture() ([]prompt.Block, string) {
	bs := make([]prompt.Block, len(fixtureTexts))
	for i, t := range fixtureTexts {
		bs[i] = prompt.Block{
			ID:       fmt.Sprintf("kb#%d", i),
			Text:     t,
			Priority: len(fixtureTexts) - i, // 与 api.Ask 的 Priority=len(hits)-i 同口径
		}
	}
	return bs, fixtureAnswer
}

// Run 执行全部四组方案与粒度/溢出探针，返回可序列化报告。
func Run() (*Report, error) {
	blocks, answer := Fixture()
	if len(blocks) != 8 {
		return nil, fmt.Errorf("夹具应为 8 块，实为 %d", len(blocks))
	}
	totalTokens := 0
	for _, b := range blocks {
		n := chunk.EstimateTokens(b.Text)
		if n != 40 {
			return nil, fmt.Errorf("夹具块 %s 估 token=%d，偏离等成本 40", b.ID, n)
		}
		totalTokens += n
	}
	if wantBudget := totalTokens / len(blocks) * 6; Budget != wantBudget {
		return nil, fmt.Errorf("预算 %d 与每块等成本下的六块口径 %d 不一致", Budget, wantBudget)
	}

	known := cite.KnownSet(func() []string {
		ids := make([]string, len(blocks))
		for i, b := range blocks {
			ids[i] = b.ID
		}
		return ids
	}())
	refs := cite.Extract(answer, known)
	annotateClauses(answer, refs)
	counts := cite.Count(refs)
	distinct := cite.DistinctBlocks(refs)
	if len(refs) != 7 || len(distinct) != 5 {
		return nil, fmt.Errorf("夹具引用分布异常：markers=%d distinct=%d", len(refs), len(distinct))
	}

	rep := &Report{
		Title:         "八块上下文预算压到六块：四组裁剪方案引用悬空对照",
		Budget:        Budget,
		BlockCount:    len(blocks),
		BudgetBlocks:  Budget / 40,
		TotalTokens:   totalTokens,
		Answer:        answer,
		Refs:          refs,
		Counts:        counts,
		TotalMarkers:  len(refs),
		DistinctCited: len(distinct),
	}
	for i, b := range blocks {
		rep.Blocks = append(rep.Blocks, Block{
			No:       i + 1,
			ID:       b.ID,
			Priority: b.Priority,
			Text:     b.Text,
			Tokens:   chunk.EstimateTokens(b.Text),
			Cited:    counts[b.ID],
		})
	}

	nominal := float64(len(blocks)-rep.BudgetBlocks) / float64(len(blocks)) // 2/8

	// S1：直接调用生产函数 prompt.Trim（Text+Priority），再按文本映射回块 ID。
	ctxs := make([]prompt.Context, len(blocks))
	for i, b := range blocks {
		ctxs[i] = prompt.Context{Text: b.Text, Priority: b.Priority}
	}
	keptCtx, droppedN := prompt.Trim(ctxs, Budget)
	textToID := make(map[string]string, len(blocks))
	for _, b := range blocks {
		textToID[b.Text] = b.ID
	}
	s1Kept := make([]string, 0, len(keptCtx))
	keptSet1 := make(map[string]bool)
	used1 := 0
	for _, c := range keptCtx {
		id := textToID[c.Text]
		s1Kept = append(s1Kept, id)
		keptSet1[id] = true
		used1 += chunk.EstimateTokens(c.Text)
	}
	s1Dropped := make([]string, 0, len(blocks)-len(s1Kept))
	for _, b := range blocks {
		if !keptSet1[b.ID] {
			s1Dropped = append(s1Dropped, b.ID)
		}
	}
	if droppedN != len(s1Dropped) {
		return nil, fmt.Errorf("prompt.Trim 丢弃数 %d 与 ID 映射结果 %d 不一致", droppedN, len(s1Dropped))
	}
	rep.Schemes = append(rep.Schemes, buildScheme(
		"S1", "按优先级裁剪（现状 prompt.Trim）",
		"Priority 降序稳定排序，按 EstimateTokens 贪心装入预算；不读取答案引用",
		rep.Blocks, s1Kept, s1Dropped, refs, nominal, used1, 0, nil))

	// S2：按引用计数软排序。
	k2, d2 := prompt.TrimRefCountIDs(blocks, Budget, counts)
	rep.Schemes = append(rep.Schemes, schemeFromBlocks(
		"S2", "按引用计数裁剪",
		"RefCount 降序、计数相同按 Priority 降序，贪心装预算；计数低者先丢（软排序）",
		rep.Blocks, k2, d2, refs, nominal))

	// S3：加权混合 score=Priority+2*RefCount。
	k3, d3 := prompt.TrimWeightedIDs(blocks, Budget, counts, 2)
	rep.Schemes = append(rep.Schemes, schemeFromBlocks(
		"S3", "优先级×引用计数加权混合",
		"score=Priority+2×RefCount 降序贪心；引用只是加分项，无钉住保证",
		rep.Blocks, k3, d3, refs, nominal))

	// S4：规则集（块粒度，一条被引块一条 pin 规则）。
	g4, err := prompt.TrimCitationAware(blocks, Budget, refs, prompt.GranBlock)
	if err != nil {
		return nil, fmt.Errorf("S4 规则集裁剪失败：%w", err)
	}
	s4 := schemeFromBlocks(
		"S4", "引用优先规则集（先统计引用再用预算）",
		"R0统计→R1校验→R2按块粒度立 pin 规则→R3预算闸门→R4优先级填充→R5复核零悬空",
		rep.Blocks, g4.Kept, g4.Dropped, refs, nominal)
	s4.RuleCount = g4.RuleCount
	s4.Rules = g4.Rules
	rep.Schemes = append(rep.Schemes, s4)

	// 粒度视图：block=5 条规则，marker=7 条规则，保留集相同。
	for _, gran := range []prompt.Granularity{prompt.GranBlock, prompt.GranMarker} {
		gv, err := prompt.TrimCitationAware(blocks, Budget, refs, gran)
		if err != nil {
			return nil, fmt.Errorf("粒度 %s 裁剪失败：%w", gran, err)
		}
		rep.Granularity = append(rep.Granularity, GranularityView{
			Granularity: string(gran),
			Units:       andUnits(gran, distinct, refs),
			RuleCount:   gv.RuleCount,
			KeptIDs:     blockIDs(gv.Kept),
			DroppedIDs:  blockIDs(gv.Dropped),
		})
	}

	// 溢出探针：7 个不同被引块各 1 次引用（钉住成本 280 > 240）。
	probeRefs := make([]cite.Ref, 0, 7)
	probeCounts := map[string]int{}
	for i := 0; i < 7; i++ {
		id := blocks[i].ID
		probeRefs = append(probeRefs, cite.Ref{Order: i, BlockID: id, Raw: "[" + id + "]"})
		probeCounts[id] = 1
	}
	_, guardErr := prompt.TrimCitationAware(blocks, Budget, probeRefs, prompt.GranBlock)
	pk, _ := prompt.TrimRefCountIDs(blocks, Budget, probeCounts)
	probeDangling := len(cite.Audit(probeRefs, idSet(pk)))
	rep.OverflowProbe = OverflowProbe{
		Name:                 "七块被引而预算只能装六块",
		GuardTriggered:       guardErr != nil,
		GuardMessage:         errText(guardErr),
		RefCountDanglingMark: probeDangling,
		Note:                 "软排序的按引用计数裁剪仍会丢掉第 7 个被引块并产生悬空；规则集在 R3 闸门直接报错，不产出带悬空的上下文",
	}

	return rep, nil
}

// buildScheme 用显式 kept/dropped ID 构造方案结果（S1 走生产 Trim 的适配路径）。
func buildScheme(key, name, rule string, blocks []Block, keptIDs, droppedIDs []string,
	refs []cite.Ref, nominal float64, used int, ruleCount int, rules []prompt.CitationRule) Scheme {
	keptSet := idSetFromStrings(keptIDs)
	dangling := cite.Audit(refs, keptSet)
	s := Scheme{
		Key:              key,
		Name:             name,
		Rule:             rule,
		KeptIDs:          keptIDs,
		DroppedIDs:       droppedIDs,
		Dangling:         dangling,
		DanglingMarkers:  len(dangling),
		TotalMarkers:     len(refs),
		NominalDropRatio: nominal,
		UsedTokens:       used,
		RuleCount:        ruleCount,
		Rules:            rules,
	}
	s.DanglingRatio = ratio(len(dangling), len(refs))
	s.DeviationPP = (s.DanglingRatio - nominal) * 100
	if nominal > 0 {
		s.DeviationRelPct = (s.DanglingRatio - nominal) / nominal * 100
	}
	s.ZeroDangling = len(dangling) == 0
	s.DroppedNos = nosOf(blocks, droppedIDs)
	for _, id := range cite.DistinctBlocks(dangling) {
		s.DanglingBlockIDs = append(s.DanglingBlockIDs, id)
		s.DanglingBlockNos = append(s.DanglingBlockNos, noOf(blocks, id))
	}
	return s
}

// schemeFromBlocks 把 prompt.Block 切片形式的裁剪结果转成 Scheme。
func schemeFromBlocks(key, name, rule string, blocks []Block, kept, dropped []prompt.Block,
	refs []cite.Ref, nominal float64) Scheme {
	keptIDs := blockIDs(kept)
	droppedIDs := blockIDs(dropped)
	used := 0
	for _, b := range kept {
		used += chunk.EstimateTokens(b.Text)
	}
	return buildScheme(key, name, rule, blocks, keptIDs, droppedIDs, refs, nominal, used, 0, nil)
}

type clauseSpan struct {
	text  string
	start int
	end   int
}

// splitClauses 按句末标点切分短句并保留字节区间，供按标记位置归属短句。
func splitClauses(s string) []clauseSpan {
	var out []clauseSpan
	start := 0
	for i, r := range s {
		if strings.ContainsRune("；。！？\n", r) {
			out = append(out, clauseSpan{text: strings.TrimSpace(s[start:i]), start: start, end: i})
			start = i + len(string(r))
		}
	}
	if start < len(s) {
		out = append(out, clauseSpan{text: strings.TrimSpace(s[start:]), start: start, end: len(s)})
	}
	return out
}

func annotateClauses(answer string, refs []cite.Ref) {
	clauses := splitClauses(answer)
	for i := range refs {
		for _, c := range clauses {
			if c.start <= refs[i].Pos && refs[i].Pos < c.end {
				refs[i].Clause = c.text
				break
			}
		}
	}
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func blockIDs(bs []prompt.Block) []string {
	out := make([]string, 0, len(bs))
	for _, b := range bs {
		out = append(out, b.ID)
	}
	return out
}

func idSet(bs []prompt.Block) map[string]bool {
	return idSetFromStrings(blockIDs(bs))
}

func idSetFromStrings(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

func noOf(blocks []Block, id string) int {
	for _, b := range blocks {
		if b.ID == id {
			return b.No
		}
	}
	return -1
}

func nosOf(blocks []Block, ids []string) []int {
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		out = append(out, noOf(blocks, id))
	}
	return out
}

func andUnits(gran prompt.Granularity, distinct []string, refs []cite.Ref) int {
	if gran == prompt.GranMarker {
		return len(refs)
	}
	return len(distinct)
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
