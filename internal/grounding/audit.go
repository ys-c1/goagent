package grounding

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"goagent/internal/model"
	"goagent/internal/tools"
)

// FabricationRow 是一条具体编造记录（题目要求：编造的要写出类型、字段）。
type FabricationRow struct {
	CallID         string `json:"call_id"`
	Value          string `json:"value"`
	Source         string `json:"source"`
	FormatValid    bool   `json:"format_valid"`              // 格式门是否放行
	FormatOutcome  string `json:"format_outcome"`            // pass=一路通过 / reject=格式拦截
	GroundDecision string `json:"ground_decision,omitempty"` // allow/block（仅实体字段）
}

// FieldRecon 是单个字段与调用日志的对账结果。
type FieldRecon struct {
	Key                 string           `json:"key"`
	Label               string           `json:"label"`
	Tool                string           `json:"tool"`
	Type                FieldType        `json:"type"`
	TypeLabel           string           `json:"type_label"`
	Tier                int              `json:"tier"`
	Rule                string           `json:"rule"`
	Calls               int              `json:"calls"`
	LogFab              int              `json:"log_fab"`
	FabRate             float64          `json:"fab_rate"`
	FormatBlocked       int              `json:"format_blocked"`
	FormatLeaked        int              `json:"format_leaked"`
	DeviationFormatOnly float64          `json:"deviation_format_only"` // 日志编造占比 − 格式链实际拦截占比
	GroundingBlocked    int              `json:"grounding_blocked"`
	PostFixBlocked      int              `json:"post_fix_blocked"`
	DeviationPostFix    float64          `json:"deviation_post_fix"`
	Fabricated          []FabricationRow `json:"fabricated"`
}

// GroupRecon 是四组参数类型之一的对账汇总。
type GroupRecon struct {
	Type              FieldType    `json:"type"`
	Label             string       `json:"label"`
	FieldCount        int          `json:"field_count"`
	FieldObservations int          `json:"field_observations"`
	LogFabTotal       int          `json:"log_fab_total"`
	FabRateObs        float64      `json:"fab_rate_obs"`
	FormatBlockedTot  int          `json:"format_blocked_total"`
	FormatLeakedTot   int          `json:"format_leaked_total"`
	DeviationFormat   float64      `json:"deviation_format_only"`
	PostFixBlockedTot int          `json:"post_fix_blocked_total"`
	DeviationPostFix  float64      `json:"deviation_post_fix"`
	Fields            []FieldRecon `json:"fields"`
}

// Reconciliation 是四组对账的总结果。
type Reconciliation struct {
	TotalCalls             int            `json:"total_calls"`
	TotalFieldObservations int            `json:"total_field_observations"`
	TotalFabricated        int            `json:"total_fabricated"`
	MustVerifySet          []string       `json:"must_verify_set"`
	MustVerifyCount        int            `json:"must_verify_count"`
	EntityParamCount       int            `json:"entity_param_count"`
	Groups                 []GroupRecon   `json:"groups"`
	Incident               FabricationRow `json:"incident"`
}

// BuildReconciliation 对调用日志逐字段跑格式门与来源门，并与真值标注对账。
func BuildReconciliation(log []LogCall, corp *GroundingCorpus) *Reconciliation {
	fields := AllFields()
	reconByKey := map[string]*FieldRecon{}
	for _, f := range fields {
		r := &FieldRecon{
			Key: f.Key, Label: f.Label, Tool: f.Tool, Type: f.Type,
			TypeLabel: GroupLabel(f.Type), Tier: f.Tier, Rule: FormatRuleText(f),
			Calls: CallsPerTool,
		}
		reconByKey[f.Key] = r
	}

	var totalObs, totalFab int
	var incident FabricationRow
	for _, c := range log {
		specs := toolFieldMap(c.Tool)
		for key, spec := range specs {
			r := reconByKey[key]
			val := c.Args[key]
			t := c.Truth[key]
			totalObs++
			fv := FormatValid(spec, val)
			if t.Origin == "fabricated" {
				totalFab++
				r.LogFab++
				row := FabricationRow{
					CallID: c.CallID, Value: val, Source: t.Source, FormatValid: fv,
				}
				if fv {
					r.FormatLeaked++
					row.FormatOutcome = "pass（格式门放行，进入工具链路）"
				} else {
					r.FormatBlocked++
					row.FormatOutcome = "reject（格式/域校验拦截）"
				}
				if spec.Type == FTEntityID {
					ok := corp.Grounded(key, val)
					if !ok {
						r.GroundingBlocked++
						row.GroundDecision = "block（不在检索结果取值集合中）"
					} else {
						row.GroundDecision = "allow"
					}
				}
				r.Fabricated = append(r.Fabricated, row)
				if c.CallID == "call-refund_apply-07" && key == "order_no" {
					incident = row
				}
			}
		}
	}

	rec := &Reconciliation{
		TotalCalls: len(log), TotalFieldObservations: totalObs, TotalFabricated: totalFab,
		MustVerifySet: MustVerifyKeys(), MustVerifyCount: len(MustVerifyKeys()),
		EntityParamCount: len(MustVerifyFields()), Incident: incident,
	}
	for _, f := range fields {
		r := reconByKey[f.Key]
		r.FabRate = float64(r.LogFab) / float64(r.Calls)
		r.DeviationFormatOnly = r.FabRate - float64(r.FormatBlocked)/float64(r.Calls)
		r.PostFixBlocked = r.FormatBlocked + r.GroundingBlocked
		r.DeviationPostFix = r.FabRate - float64(r.PostFixBlocked)/float64(r.Calls)
	}
	for _, gt := range GroupOrder {
		g := GroupRecon{Type: gt, Label: GroupLabel(gt)}
		for _, f := range fields {
			if f.Type != gt {
				continue
			}
			r := *reconByKey[f.Key]
			g.Fields = append(g.Fields, r)
			g.FieldCount++
			g.FieldObservations += r.Calls
			g.LogFabTotal += r.LogFab
			g.FormatBlockedTot += r.FormatBlocked
			g.FormatLeakedTot += r.FormatLeaked
			g.PostFixBlockedTot += r.PostFixBlocked
		}
		if g.FieldObservations > 0 {
			g.FabRateObs = float64(g.LogFabTotal) / float64(g.FieldObservations)
			g.DeviationFormat = float64(g.LogFabTotal-g.FormatBlockedTot) / float64(g.FieldObservations)
			g.DeviationPostFix = float64(g.LogFabTotal-g.PostFixBlockedTot) / float64(g.FieldObservations)
		}
		rec.Groups = append(rec.Groups, g)
	}
	return rec
}

func toolFieldMap(toolName string) map[string]FieldSpec {
	for _, t := range Tools() {
		if t.Name == toolName {
			m := map[string]FieldSpec{}
			for _, f := range t.Fields {
				m[f.Key] = f
			}
			return m
		}
	}
	return nil
}

// ---- 真实 tools.Registry 回放（格式-only 链路）----

// ReplayOutcome 是一条调用经仓库 Orchestrate 回放的结果。
type ReplayOutcome struct {
	CallID  string `json:"call_id"`
	Tool    string `json:"tool"`
	OK      bool   `json:"ok"`
	Skipped bool   `json:"skipped"`
	Out     string `json:"out,omitempty"`
	Err     string `json:"err,omitempty"`
}

// BuildFormatOnlyRegistry 用五个示例工具注册真实 Registry；
// 工具 Fn 只做格式门校验（模拟现状：参数只校验格式、不校验来源）。
func BuildFormatOnlyRegistry() *tools.Registry {
	reg := tools.NewRegistry()
	for _, t := range Tools() {
		ts := t // 捕获循环变量
		err := reg.Register(tools.Tool{
			Name:    ts.Name,
			Confirm: ts.Confirm,
			Fn: func(arg string) (string, error) {
				var args map[string]string
				if err := json.Unmarshal([]byte(arg), &args); err != nil {
					return "", err
				}
				var bad []string
				for _, f := range ts.Fields {
					if !FormatValid(f, args[f.Key]) {
						bad = append(bad, f.Key)
					}
				}
				if len(bad) > 0 {
					return "", fmt.Errorf("格式校验失败，字段未通过格式约束: %s", strings.Join(bad, ","))
				}
				return fmt.Sprintf("tool=%s accepted（格式门通过；format-only 链路不校验参数来源）", ts.Name), nil
			},
		})
		if err != nil {
			panic(err)
		}
	}
	return reg
}

// ReplayFormatOnly 把 120 条日志逐条喂给仓库真实的 Orchestrate。
// confirm 回调恒 true（模拟部署侧自动批准；人工确认开关本身不变）。
func ReplayFormatOnly(log []LogCall) []ReplayOutcome {
	reg := BuildFormatOnlyRegistry()
	out := make([]ReplayOutcome, 0, len(log))
	for _, c := range log {
		b, _ := json.Marshal(c.Args)
		results, err := reg.Orchestrate(
			[]model.Call{{Tool: c.Tool, Arg: string(b)}}, 5,
			func(string) bool { return true },
		)
		o := ReplayOutcome{CallID: c.CallID, Tool: c.Tool}
		if err != nil {
			o.Err = err.Error()
		} else if len(results) > 0 {
			r := results[0]
			o.Out = r.Out
			if r.Err != nil {
				o.Err = r.Err.Error()
			}
			if r.Out == "skipped" {
				o.Skipped = true
			}
			o.OK = r.Err == nil && r.Out != "skipped"
		}
		out = append(out, o)
	}
	return out
}

// ---- 先检索后取值的两跳链路 ----

// GroundedCallResult 是一次实体调用在“检索优先”链路下的逐步结果。
type GroundedCallResult struct {
	CallID             string `json:"call_id"`
	Tool               string `json:"tool"`
	EntityKey          string `json:"entity_key"`
	EntityValue        string `json:"entity_value"`
	RetrievalHits      int    `json:"retrieval_hits"`
	SnapshotSize       int    `json:"snapshot_size"`
	ProvenanceDecision string `json:"provenance_decision"` // allow | block
	FormatOK           bool   `json:"format_ok"`
	BusinessOK         bool   `json:"business_ok"`
	BlockReason        string `json:"block_reason,omitempty"`
}

var entityToolKey = map[string]string{
	"refund_apply":    "order_no",
	"logistics_trace": "tracking_no",
	"coupon_grant":    "user_id",
}

// RunGroundedChain 对 72 次实体工具调用执行“检索轮 → 取值 → 业务轮”，
// 检索直接调用仓库 retrieve.Index.Search（真实 BM25）。
func RunGroundedChain(log []LogCall, corp *GroundingCorpus) []GroundedCallResult {
	var out []GroundedCallResult
	reg := BuildFormatOnlyRegistry()
	for _, c := range log {
		key, isEntityTool := entityToolKey[c.Tool]
		if !isEntityTool {
			continue
		}
		val := c.Args[key]
		hits := corp.Index.Search(corp.Queries[key], len(corp.Chunks))
		res := GroundedCallResult{
			CallID: c.CallID, Tool: c.Tool, EntityKey: key, EntityValue: val,
			RetrievalHits: len(hits), SnapshotSize: len(corp.Snapshots[key]),
		}
		if !corp.Grounded(key, val) {
			res.ProvenanceDecision = "block"
			res.BlockReason = fmt.Sprintf("%s=%q 未出现在检索结果取值集合（快照 %d 个合法值）中，判定编造，业务工具不执行",
				key, val, res.SnapshotSize)
			out = append(out, res)
			continue
		}
		res.ProvenanceDecision = "allow"
		specs := toolFieldMap(c.Tool)
		formatOK := true
		for k, f := range specs {
			if !FormatValid(f, c.Args[k]) {
				formatOK = false
			}
		}
		res.FormatOK = formatOK
		b, _ := json.Marshal(c.Args)
		results, err := reg.Orchestrate(
			[]model.Call{{Tool: c.Tool, Arg: string(b)}}, 5,
			func(string) bool { return true },
		)
		if err == nil && len(results) > 0 && results[0].Err == nil && results[0].Out != "skipped" {
			res.BusinessOK = true
		} else if len(results) > 0 && results[0].Err != nil {
			res.BlockReason = results[0].Err.Error()
		}
		out = append(out, res)
	}
	return out
}

// ChainMetrics 是一条链路的结构性代价与拦截效果。
type ChainMetrics struct {
	Calls                    int     `json:"calls"`            // 覆盖的调用数
	ModelRounds              int     `json:"model_rounds"`     // 模型决策轮数
	ToolInvocations          int     `json:"tool_invocations"` // 工具调用总数
	RetrievalCalls           int     `json:"retrieval_calls"`
	BusinessCalls            int     `json:"business_calls"`
	HopsPerEntityCall        int     `json:"hops_per_entity_call"` // 实体调用的链路跳数
	ExtraRoundsPerEntityCall int     `json:"extra_rounds_per_entity_call"`
	AddedContextTokens       int     `json:"added_context_tokens"` // 检索召回上下文粗估 token
	ElapsedMS                float64 `json:"elapsed_ms"`
	FabricatedLeaked         int     `json:"fabricated_leaked"`
	FabricatedBlocked        int     `json:"fabricated_blocked"`
	GroundedAccepted         int     `json:"grounded_accepted"`
	FormatRejects            int     `json:"format_rejects"`
}

// ChainCost 对比格式-only 现状链路与检索优先链路。
type ChainCost struct {
	TotalCalls     int          `json:"total_calls"`
	EntityCalls    int          `json:"entity_calls"`
	NonEntityCalls int          `json:"non_entity_calls"`
	Baseline       ChainMetrics `json:"baseline_format_only"`
	Grounded       ChainMetrics `json:"grounded_retrieval_first"`
	ExtraRounds    int          `json:"extra_model_rounds"`
	ExtraCalls     int          `json:"extra_tool_calls"`
	ExtraTokens    int          `json:"extra_context_tokens"`
	LengthDelta    string       `json:"chain_length_delta"`
}

// BuildChainCost 统计两条链路的轮次/调用/ token / 耗时与拦截数。
func BuildChainCost(log []LogCall, corp *GroundingCorpus, recon *Reconciliation) *ChainCost {
	entityCalls := 0
	for _, c := range log {
		if _, ok := entityToolKey[c.Tool]; ok {
			entityCalls++
		}
	}
	cost := &ChainCost{
		TotalCalls: len(log), EntityCalls: entityCalls, NonEntityCalls: len(log) - entityCalls,
	}

	// 基线：全部 120 调用都是 1 轮模型决策 + 1 次业务工具调用（格式门内联）。
	t0 := time.Now()
	replays := ReplayFormatOnly(log)
	cost.Baseline.Calls = len(log)
	cost.Baseline.ModelRounds = len(log)
	cost.Baseline.ToolInvocations = len(log)
	cost.Baseline.BusinessCalls = len(log)
	cost.Baseline.HopsPerEntityCall = 1
	cost.Baseline.ElapsedMS = float64(time.Since(t0).Microseconds()) / 1000.0
	for _, o := range replays {
		if !o.OK {
			cost.Baseline.FormatRejects++
		}
	}
	// 基线下实体编造全部漏放（30），非实体越界编造被格式门拦（23）。
	for _, g := range recon.Groups {
		if g.Type == FTEntityID {
			cost.Baseline.FabricatedLeaked += g.FormatLeakedTot
		}
	}

	// 检索优先链路：72 次实体调用各多一轮检索；48 次非实体调用不变。
	t1 := time.Now()
	gcalls := RunGroundedChain(log, corp)
	cost.Grounded.Calls = len(log)
	cost.Grounded.RetrievalCalls = entityCalls
	cost.Grounded.BusinessCalls = len(log) // 每个调用仍进入业务工具层（含被来源门拒绝的）
	cost.Grounded.ToolInvocations = len(log) + entityCalls
	cost.Grounded.ModelRounds = len(log) + entityCalls
	cost.Grounded.HopsPerEntityCall = 2
	cost.Grounded.ExtraRoundsPerEntityCall = 1
	cost.Grounded.ElapsedMS = float64(time.Since(t1).Microseconds()) / 1000.0
	for _, g := range gcalls {
		switch g.ProvenanceDecision {
		case "block":
			cost.Grounded.FabricatedBlocked++
		case "allow":
			cost.Grounded.GroundedAccepted++
			if !g.FormatOK {
				cost.Grounded.FormatRejects++
			}
		}
	}
	// 新增上下文 token：每个实体工具的检索上下文 × 24 次调用。
	for _, key := range MustVerifyKeys() {
		cost.Grounded.AddedContextTokens += corp.ContextTok[key] * CallsPerTool
	}

	cost.ExtraRounds = cost.Grounded.ModelRounds - cost.Baseline.ModelRounds
	cost.ExtraCalls = cost.Grounded.ToolInvocations - cost.Baseline.ToolInvocations
	cost.ExtraTokens = cost.Grounded.AddedContextTokens - cost.Baseline.AddedContextTokens
	cost.LengthDelta = fmt.Sprintf("实体调用链路跳数 1→2；模型轮次 %d→%d；工具调用 %d→%d（每实体调用 +1 轮检索）",
		cost.Baseline.ModelRounds, cost.Grounded.ModelRounds,
		cost.Baseline.ToolInvocations, cost.Grounded.ToolInvocations)
	return cost
}
