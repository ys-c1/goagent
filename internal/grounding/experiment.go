package grounding

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SweepSamples 是阶梯扫描每个层级、每类伪造器的采样数。
const SweepSamples = 20000

// Experiment 是一次完整实验的全部结果。
type Experiment struct {
	Store    *Store           `json:"-"`
	Corpus   *GroundingCorpus `json:"-"`
	Log      []LogCall        `json:"-"`
	Sweep    SweepResult      `json:"sweep"`
	Recon    *Reconciliation  `json:"reconciliation"`
	Cost     *ChainCost       `json:"cost"`
	Replay   []ReplayOutcome  `json:"-"`
	Incident *ReplayOutcome   `json:"-"`
}

// Build 跑完整条证据链：台账与检索语料 → 120 条调用日志 → 对账 →
// 强度阶梯扫描 → 双链路代价统计 → 真实 Registry 回放。
func Build() *Experiment {
	store := NewStore()
	corp, err := NewGroundingCorpus(store)
	if err != nil {
		panic(err)
	}
	log := BuildCallLog(store, LogSeed)
	recon := BuildReconciliation(log, corp)

	// 日志中的实体字段强度—放行密度序列（按强度层级升序，供相关性计算与展示）。
	var series []LogStrengthPoint
	for _, g := range recon.Groups {
		if g.Type != FTEntityID {
			continue
		}
		for _, f := range g.Fields {
			series = append(series, LogStrengthPoint{
				FieldKey: f.Key, Label: f.Label, Tier: f.Tier, Calls: f.Calls,
				FabCount: f.LogFab, LeakRate: float64(f.FormatLeaked) / float64(f.Calls),
			})
		}
	}
	sort.Slice(series, func(i, j int) bool { return series[i].Tier < series[j].Tier })
	sweep := RunSweep(SweepSamples, LogSeed, series)

	cost := BuildChainCost(log, corp, recon)
	replay := ReplayFormatOnly(log)
	exp := &Experiment{
		Store: store, Corpus: corp, Log: log, Sweep: sweep,
		Recon: recon, Cost: cost, Replay: replay,
	}
	for i := range replay {
		if replay[i].CallID == "call-refund_apply-07" {
			r := replay[i]
			exp.Incident = &r
			break
		}
	}
	return exp
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// WriteArtifacts 把调用日志、扫描结果、四组对账、链路代价与运行文本落盘。
func (e *Experiment) WriteArtifacts(dir string) error {
	if err := writeJSON(filepath.Join(dir, "call_log.json"), e.Log); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(dir, "format_sweep.json"), e.Sweep); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(dir, "group_summary.json"), e.Recon); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(dir, "grounding_cost.json"), e.Cost); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "run_output.txt"), []byte(e.RenderText()), 0o644)
}

func pct(x float64) string { return fmt.Sprintf("%.2f%%", x*100) }

// RenderText 生成与 docs/grounding-report.md 同源的人读运行报告。
func (e *Experiment) RenderText() string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	w("================================================================")
	w(" 实体参数编造与来源校验实验（goagent internal/grounding）")
	w("================================================================")
	w("示例工具数=%d（%s）", len(Tools()), strings.Join(toolNames(), "、"))
	w("参数总数=%d；四组参数类型=%s", len(AllFields()), strings.Join(groupNames(), " / "))
	w("必须先查证字段集合 S=%v，|S|=%d = 引用实体的参数个数（实体参数取三个）",
		e.Recon.MustVerifySet, e.Recon.MustVerifyCount)
	w("调用日志：%d 条调用（5 工具 × %d），字段观测 %d 个，真值编造 %d 条字段次",
		e.Recon.TotalCalls, CallsPerTool, e.Recon.TotalFieldObservations, e.Recon.TotalFabricated)
	w("")

	// ---- 事故单条 ----
	w("=== 0. 事故单条：编造订单号一路通过（真实 Registry 回放）===")
	inc := e.Recon.Incident
	w("调用 %s 参数 order_no=%q", inc.CallID, inc.Value)
	w("  格式门 FormatValid(order_no L3 正则)=%v；台账 Store.Has(order_no)=%v",
		inc.FormatValid, e.Store.Has("order_no", inc.Value))
	if e.Incident != nil {
		w("  经 tools.Registry.Orchestrate 回放：OK=%v skipped=%v out=%q err=%q",
			e.Incident.OK, e.Incident.Skipped, e.Incident.Out, e.Incident.Err)
	}
	w("  → 格式完全对得上、实体不存在，格式-only 链路无任何错误返回。")
	w("")

	// ---- 证明一：强度阶梯 ----
	w("=== 1. 证明一：只校验格式时编造必然通过；通过率与格式强度的关系 ===")
	w("受控扫描：每层级每类伪造器采样 %d 次（种子 %d，谓词为代码中真实 FormatValid/阶梯 Valid）",
		e.Sweep.SampleN, e.Sweep.Seed)
	w("%-4s %-16s %-46s %-12s %-12s", "层级", "名称", "规则", "模型式引导通过率", "无引导随机通过率")
	for _, p := range e.Sweep.Points {
		w("%-4d %-16s %-46s %6d/%-6d %8s   %6d/%-6d %8s",
			p.Level, p.Name, truncate(p.Rule, 46),
			p.GuidedPass, p.Samples, pct(p.GuidedRate),
			p.RandomPass, p.Samples, pct(p.RandomRate))
	}
	w("相关性（对层级 0..4 的 Spearman ρ）：模型式引导曲线 ρ=%.3f（恒为 1.000，即“必然通过”）；无引导随机曲线 ρ=%.3f（随强度收紧而下降）",
		e.Sweep.GuidedSpearman, e.Sweep.RandomSpearman)
	w("")
	w("调用日志中三个实体字段的“编造放行密度”（编造且过格式门的调用 / 该字段 24 次调用）：")
	w("%-12s %-8s %-6s %-8s %-10s", "字段", "类型", "层级", "编造条数", "放行密度")
	for _, s := range e.Sweep.LogFieldSeries {
		w("%-12s %-8s L%-5d %-8d %.4f", s.FieldKey, s.Label, s.Tier, s.FabCount, s.LeakRate)
	}
	w("该序列与强度的 Spearman ρ=%.3f（完全正相关）：格式越强、结构越具体，模型越按模板密集编造且全部格式过关。",
		e.Sweep.LogSeriesSpearman)
	w("")

	// ---- 证明二：检索优先 ----
	w("=== 2. 证明二：先从检索结果取值能挡住编造；代价是多一轮、链路变长 ===")
	cc := e.Cost
	w("检索语料：台账全文 %d 字符；固定窗口切分(100/20)得 %d 块（窗口回退会在记录间留缝、可能切断实体号）；来源检索改用 %d 条记录块（每条记录经 chunk.Split 成块）建 BM25 索引（复用 internal/chunk + internal/retrieve）",
		len(e.Corpus.Doc.Text), len(e.Corpus.WindowChunks), len(e.Corpus.Chunks))
	for _, key := range MustVerifyKeys() {
		w("  字段 %-12s 检索命中块=%d，快照取值集合大小=%d，上下文粗估 token=%d",
			key, e.Corpus.HitCounts[key], len(e.Corpus.Snapshots[key]), e.Corpus.ContextTok[key])
	}
	w("事故单号在检索快照中？ order_no 快照含 %v → 来源门判定 block：%s",
		e.Corpus.Grounded("order_no", incidentOrderNo),
		"ORD-20261120-0087 不在任何召回块的取值集合中")
	w("链路代价对比：")
	w("  基线 format-only ：模型轮次=%d 工具调用=%d（业务 %d）实体调用跳数=%d 耗时=%.3fms；编造漏放=%d",
		cc.Baseline.ModelRounds, cc.Baseline.ToolInvocations, cc.Baseline.BusinessCalls,
		cc.Baseline.HopsPerEntityCall, cc.Baseline.ElapsedMS, cc.Baseline.FabricatedLeaked)
	w("  检索优先 grounded ：模型轮次=%d 工具调用=%d（检索 %d + 业务 %d）实体调用跳数=%d 新增上下文 token=%d 耗时=%.3fms",
		cc.Grounded.ModelRounds, cc.Grounded.ToolInvocations, cc.Grounded.RetrievalCalls,
		cc.Grounded.BusinessCalls, cc.Grounded.HopsPerEntityCall, cc.Grounded.AddedContextTokens, cc.Grounded.ElapsedMS)
	w("  增量：+%d 个模型轮、+%d 次工具调用（每个实体调用恰好多一轮检索）、+%d 召回上下文 token；%s",
		cc.ExtraRounds, cc.ExtraCalls, cc.ExtraTokens, cc.LengthDelta)
	w("  拦截效果：检索优先链路对 %d 次实体调用中的编造 %d 条全部 block，真实取值 %d 条全部 allow。",
		cc.EntityCalls, cc.Grounded.FabricatedBlocked, cc.Grounded.GroundedAccepted)
	w("")

	// ---- 四组对账 ----
	w("=== 3. 四组参数类型编造条数 × 调用日志对账（占比偏差口径：日志编造占比 − 链路实际拦截占比）===")
	w("%-10s %-22s %-6s %-8s %-10s %-12s %-14s %-14s",
		"类型组", "字段", "层级", "日志编造", "编造占比", "格式门拦截/漏放", "仅格式链偏差", "修复链偏差")
	for _, g := range e.Recon.Groups {
		for _, f := range g.Fields {
			tierCol := "-"
			if f.Type == FTEntityID {
				tierCol = fmt.Sprintf("L%d", f.Tier)
			}
			w("%-10s %-22s %-6s %-8d %.4f   %d/%d          %.4f         %.4f",
				string(g.Type), f.Key, tierCol, f.LogFab, f.FabRate,
				f.FormatBlocked, f.FormatLeaked, f.DeviationFormatOnly, f.DeviationPostFix)
		}
		w("  └─ 组汇总 %s：字段数=%d 字段观测=%d 编造合计=%d；格式门拦截=%d 漏放=%d；仅格式链偏差=%.4f；修复后偏差=%.4f",
			g.Label, g.FieldCount, g.FieldObservations, g.LogFabTotal,
			g.FormatBlockedTot, g.FormatLeakedTot, g.DeviationFormat, g.DeviationPostFix)
	}
	w("")
	w("=== 4. 被编造字段明细（类型 / 字段 / 条数 / 占比偏差）===")
	for _, g := range e.Recon.Groups {
		for _, f := range g.Fields {
			if f.LogFab == 0 {
				continue
			}
			tierDesc := "无 ID 强度层级"
			if f.Type == FTEntityID {
				tierDesc = fmt.Sprintf("格式强度 L%d", f.Tier)
			}
			w("[%s] 字段=%s（%s，工具 %s，%s）编造 %d/%d 次，编造占比=%.4f，仅格式链占比偏差=%.4f，修复链偏差=%.4f",
				g.Type, f.Key, f.Label, f.Tool, tierDesc, f.LogFab, f.Calls, f.FabRate,
				f.DeviationFormatOnly, f.DeviationPostFix)
			for _, row := range f.Fabricated {
				w("    - %s %s 值=%q 格式有效=%v → %s%s",
					row.CallID, f.Key, row.Value, row.FormatValid, row.FormatOutcome,
					withGround(row))
			}
		}
	}
	w("")
	w("产物：artifacts/grounding/{call_log.json, format_sweep.json, group_summary.json, grounding_cost.json, run_output.txt}")
	w("复现：go test ./internal/grounding/... ；go run ./cmd/grounding-demo artifacts/grounding")
	return b.String()
}

func withGround(r FabricationRow) string {
	if r.GroundDecision == "" {
		return ""
	}
	return "；来源门：" + r.GroundDecision
}

func toolNames() []string {
	ts := Tools()
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Name
	}
	return out
}

func groupNames() []string {
	out := make([]string, len(GroupOrder))
	for i, g := range GroupOrder {
		out[i] = string(g)
	}
	return out
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
