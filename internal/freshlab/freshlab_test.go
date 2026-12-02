package freshlab

import (
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// TestAgeLawMonotonicAndInversion 钉死证明一的解析内核：
// p(a)=1-e^{-κa} 严格单调、p(0)=0、渐近 1；反解 T_max 与 ε 闭合；
// 蒙特卡洛探针计数与解析值在抽样容差内一致。
func TestAgeLawMonotonicAndInversion(t *testing.T) {
	grid := []float64{0, 10, 60, 100, 100.503, 300, 600, 1800}
	prev := -1.0
	for _, a := range grid {
		p := PErrAge(Kappa, a)
		if p < 0 || p > 1 {
			t.Fatalf("p_err(%v)=%v 越界", a, p)
		}
		if a > 0 && p <= prev {
			t.Fatalf("年龄-错误率非严格单调：a=%v p=%v prev=%v", a, p, prev)
		}
		prev = p
	}
	if PErrAge(Kappa, 0) != 0 {
		t.Fatal("p(0) 必须为 0")
	}
	if got := PErrAge(Kappa, 600); math.Abs(got-0.0582) > 0.001 {
		t.Fatalf("p(600s)=%.4f，期望约 0.0582（十分钟事故锚点）", got)
	}

	tmax := TMaxForEps(EpsBiz, Kappa)
	if math.Abs(tmax-100.503) > 0.05 {
		t.Fatalf("T_max=%.3f，期望 100.503", tmax)
	}
	if math.Abs(PErrAge(Kappa, tmax)-EpsBiz) > 1e-9 {
		t.Fatal("反解未闭合：PErrAge(T_max) != ε")
	}

	// 探针计数（独立模拟）应贴住解析曲线。
	pts := AgeProbeCurve(1, 20000, Kappa)
	if len(pts) != len(AgeGridSec) {
		t.Fatalf("探针网格点数=%d", len(pts))
	}
	for _, p := range pts {
		if math.Abs(p.EmpiricalP-p.AnalyticP) > 0.02 {
			t.Fatalf("探针在 a=%v 偏差过大：emp=%.4f ana=%.4f", p.AgeSec, p.EmpiricalP, p.AnalyticP)
		}
	}
}

// TestRangeEndpoints 钉死取值范围两端的反解公式与敏感性。
func TestRangeEndpoints(t *testing.T) {
	r := DeriveRange(Kappa, EpsBiz)
	if math.Abs(r.TMaxErrorSec-100.503) > 0.05 {
		t.Fatalf("右端 T_max=%.2f", r.TMaxErrorSec)
	}
	if math.Abs(r.TMinCostSec-1.6) > 0.01 {
		t.Fatalf("成本左端 T_min_cost=%.3f，期望 1.6", r.TMinCostSec)
	}
	if r.TMinSec < r.TMinCostSec || r.TMinSec < r.TMinLatencySec {
		t.Fatalf("T_min 应取成本/延迟两者最大：%+v", r)
	}
	if r.RecommendedLowSec != 10 || r.RecommendedHighSec != 90 {
		t.Fatalf("工程推荐带=%v–%v", r.RecommendedLowSec, r.RecommendedHighSec)
	}
	want := map[float64]float64{0.005: 50.127, 0.01: 100.503, 0.02: 202.027}
	for _, s := range r.Sensitivity {
		if math.Abs(s.TMaxSec-want[s.Eps]) > 0.2 {
			t.Fatalf("ε=%v 的 T_max=%.1f，期望 %.1f", s.Eps, s.TMaxSec, want[s.Eps])
		}
	}
	// 成本/延迟公式的单调性：预算越紧（CallBudget 越小）左端越大。
	if TMinFromCost(OrderRate, 100, 1800) <= TMinFromCost(OrderRate, 1000, 1800) {
		t.Fatal("调用预算收紧应抬高 T_min 左端")
	}
}

// scriptedInput 构造一个边界清晰的配对输入：
// 到达 t=0/10s/20s/600s；唯一事实变更在 t=300s。
func scriptedInput() WindowInput {
	return WindowInput{
		Seed:     42,
		Arrivals: []int64{0, 10_000, 20_000, 600_000},
		Qty:      []int{1, 1, 1, 1},
		Changes:  []int64{300_000},
	}
}

// TestPolicyMechanicsBoundary 用脚本输入钉死三种策略的缓存判定与边界语义：
// legacy 无限复用 → 600s 订单命中 300s 后的事实变更而失败；
// TTL=600s 在 t=600s 边界用 >= 触发刷新而得救；TTL=10s/always 全部刷新。
func TestPolicyMechanicsBoundary(t *testing.T) {
	in := scriptedInput()
	rng := func() *rand.Rand { return rand.New(rand.NewSource(7)) }

	// legacy
	leg := RunWindow(in, CanonicalProfile(), PolicyLegacy, 0, rng(), true)
	if leg.Row.StaleErrors != 1 {
		t.Fatalf("legacy 期望 1 个 stale（600s 订单）， got %d", leg.Row.StaleErrors)
	}
	last := leg.Records[len(leg.Records)-1]
	if last.OrderSeq != 4 || last.ServedAgeMS != 600_000 || last.Stale != 1 {
		t.Fatalf("legacy 末行不符：%+v", last)
	}
	if last.OutputStamped {
		t.Fatal("legacy 输出不得带时效标记")
	}
	if au := AuditRecords(leg.Records, 4); !au.AllPass {
		t.Fatalf("legacy 日志审计应全过：%+v", au)
	}

	// TTL=600s：边界时刻刷新
	g4 := Catalog()[3]
	w4 := RunWindow(in, g4, PolicyTTL, 0, rng(), true)
	if w4.Row.StaleErrors != 0 {
		t.Fatalf("TTL600 边界刷新后应 0 stale，got %d", w4.Row.StaleErrors)
	}
	if w4.Row.Refreshes != 2 { // t=0 首取 + t=600s 边界刷新
		t.Fatalf("TTL600 刷新次数=%d，期望 2", w4.Row.Refreshes)
	}
	boundary := w4.Records[len(w4.Records)-1]
	if boundary.CacheState != string(StateRefresh) || boundary.ServedAgeMS != 0 {
		t.Fatalf("t=600s 应触发边界刷新：%+v", boundary)
	}
	if au := AuditRecords(w4.Records, 4); !au.AllPass {
		t.Fatalf("TTL600 日志审计应全过：ageBad=%d ttlBad=%d", au.AgeMismatches, au.TTLVIolations)
	}

	// TTL=10s：每次到达都过期（10s 边界也是 >=）
	g1 := Catalog()[0]
	w1 := RunWindow(in, g1, PolicyTTL, 0, rng(), false)
	if w1.Row.StaleErrors != 0 || w1.Row.Refreshes != 4 {
		t.Fatalf("TTL10 期望 4 次刷新 0 stale，got ref=%d err=%d", w1.Row.Refreshes, w1.Row.StaleErrors)
	}

	// always：每单刷新
	wa := RunWindow(in, CanonicalProfile(), PolicyAlways, 0, rng(), false)
	if wa.Row.StaleErrors != 0 || wa.Row.Refreshes != 4 {
		t.Fatalf("always 期望 4 次刷新 0 stale，got ref=%d err=%d", wa.Row.Refreshes, wa.Row.StaleErrors)
	}
}

// TestIncidentScript 钉死题目场景的精确数字：
// legacy 在 t=600s 给出 age=600000ms、无 fetched_at 的 t=0 快照，
// 快照库存 12 vs 真相 0 → stale_error；G4(600s) 在 599s 仍失败、600s 边界得救；
// G1/G2/G3 与 always 零失败。
func TestIncidentScript(t *testing.T) {
	rows := RunIncident()
	if len(rows) != 6 {
		t.Fatalf("事故对照策略数=%d，期望 6", len(rows))
	}
	anchor, ok := IncidentAnchorRow()
	if !ok {
		t.Fatal("找不到 legacy ORD-B-600s 锚点行")
	}
	if anchor.ServedAgeMS != 600_000 {
		t.Fatalf("锚点年龄=%d，期望 600000", anchor.ServedAgeMS)
	}
	if anchor.OutputStamped {
		t.Fatal("legacy 事故输出必须不带 fetched_at 标记")
	}
	if anchor.SnapAvailable != 12 || anchor.TruthAvailable != 0 || anchor.Outcome != OutcomeStaleError {
		t.Fatalf("锚点业务结局错误：%s", anchor.String())
	}

	byPolicy := map[string]IncidentPolicyResult{}
	for _, pr := range rows {
		byPolicy[pr.Policy] = pr
	}
	leg := byPolicy[string(PolicyLegacy)]
	if leg.StaleFailures != 2 { // ORD-A@599 与 ORD-B@600 都失败
		t.Fatalf("legacy 失败订单=%d，期望 2", leg.StaleFailures)
	}
	g4 := byPolicy["ttl_G4_600s"]
	if g4.StaleFailures != 1 { // 只有 ORD-A@599（年龄 599<600 仍命中旧快照）
		t.Fatalf("G4 失败订单=%d，期望 1（599s 近边界）", g4.StaleFailures)
	}
	g4A := g4.Rows[1]
	if g4A.OrderID != "ORD-A-599s" || g4A.Outcome != OutcomeStaleError || g4A.ServedAgeMS != 599_000 {
		t.Fatalf("G4 的 599s 行不符：%+v", g4A)
	}
	for _, label := range []string{"ttl_G1_10s", "ttl_G2_60s", "ttl_G3_300s", string(PolicyAlways)} {
		pr := byPolicy[label]
		if pr.StaleFailures != 0 || !pr.AlwaysFresh {
			t.Fatalf("%s 应零失败，got %d", label, pr.StaleFailures)
		}
	}
}

// TestStudyEndToEnd 跑完整研究并钉死四组单调性与超期判定（固定种子，可逐位复现）。
func TestStudyEndToEnd(t *testing.T) {
	res := RunStudy("test")
	if len(res.Groups) != 4 || len(res.Baselines) != 2 {
		t.Fatalf("组/基线数量错误：groups=%d baselines=%d", len(res.Groups), len(res.Baselines))
	}
	if len(res.AgeCurve) != len(AgeGridSec) || len(res.Sweep) != len(SweepTTLSec) {
		t.Fatal("曲线点数错误")
	}
	// 错误数随 TTL 单调上升（题目要求的核心结论）。
	for i := 1; i < len(res.Groups); i++ {
		if res.Groups[i].PooledErrors <= res.Groups[i-1].PooledErrors {
			t.Fatalf("四组错误数非单调：%s=%d <= %s=%d",
				res.Groups[i].Group, res.Groups[i].PooledErrors,
				res.Groups[i-1].Group, res.Groups[i-1].PooledErrors)
		}
	}
	wantOver := map[string]bool{"G1": false, "G2": false, "G3": true, "G4": true}
	for _, g := range res.Groups {
		if g.OverRange != wantOver[g.Group] {
			t.Fatalf("%s OverRange=%v，期望 %v（T_max=100.5s）", g.Group, g.OverRange, wantOver[g.Group])
		}
		if g.RateOverEps != wantOver[g.Group] {
			t.Fatalf("%s RateOverEps=%v（rate=%.4f%%）", g.Group, g.RateOverEps, g.ErrorRate*100)
		}
		if !g.AuditAllPass {
			t.Fatalf("%s 日志审计未全过", g.Group)
		}
	}
	if !res.Audit.AllPass {
		t.Fatal("总体日志审计失败")
	}
	// canonical 日志为种子 20261203 的 r=0 窗口（9043 笔到达）。
	if n := len(res.CanonLogs["G4"]); n != 9043 {
		t.Fatalf("G4 canonical 日志行数=%d，期望 9043", n)
	}
	// 基线极端：always 错误率接近 0 但调用数=决策数；legacy 最大年龄到窗末。
	var leg, alw *PoolStat
	for i := range res.Baselines {
		switch res.Baselines[i].Group {
		case "BASE-LEGACY":
			leg = &res.Baselines[i]
		case "BASE-ALWAYS":
			alw = &res.Baselines[i]
		}
	}
	if leg == nil || alw == nil {
		t.Fatal("缺少基线")
	}
	if leg.MaxAgeMS < WindowMS-1000 {
		t.Fatalf("legacy 最大年龄=%d，应接近整窗 %d", leg.MaxAgeMS, WindowMS)
	}
	if alw.PooledRefreshes != alw.PooledOrders || alw.PooledErrors > 20 {
		t.Fatalf("always 应每单刷新且仅余在途错误：calls=%d orders=%d err=%d",
			alw.PooledRefreshes, alw.PooledOrders, alw.PooledErrors)
	}

	// 产物落盘校验。
	dir := t.TempDir()
	if err := WriteArtifacts(dir, res); err != nil {
		t.Fatalf("WriteArtifacts: %v", err)
	}
	for _, name := range []string{"study.json", "group_summary.csv", "baseline_summary.csv",
		"window_summary.csv", "call_log_G1.csv", "call_log_G2.csv", "call_log_G3.csv",
		"call_log_G4.csv", "call_log_baselines.csv", "age_curve.csv", "ttl_sweep.csv",
		"incident_timeline.csv", "log_audit.json", "log_audit_sample.csv", "tables.md"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("产物缺失 %s: %v", name, err)
		}
	}
}

// TestRegistryWiring 验证四个工具确实注册在仓库自带 tools.Registry 上，
// 且 Orchestrate 路径返回带 fetched_at 的快照。
func TestRegistryWiring(t *testing.T) {
	in := NewWindowInput(SeedMaster)
	up := NewUpstream(&in, SeedMaster+999)
	reg := RegisterTools(up)
	if names := reg.Names(); len(names) != 4 {
		t.Fatalf("注册工具数=%d", len(names))
	}
	results, err := OrchestrateFour(reg)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 4 {
		t.Fatalf("编排结果数=%d", len(results))
	}
	for _, r := range results {
		if r.Err != nil {
			t.Fatalf("%s 调用出错: %v", r.Tool, r.Err)
		}
		snap, err := ParseSnapshot(r.Out)
		if err != nil {
			t.Fatalf("%s 输出非快照 JSON: %v", r.Tool, err)
		}
		if snap.FetchedAt != 0 || snap.SKU != SKU {
			t.Fatalf("%s 快照字段异常: %+v", r.Tool, snap)
		}
	}
}

// TestWindowInputDeterministic 固定种子可复现。
func TestWindowInputDeterministic(t *testing.T) {
	a := NewWindowInput(SeedMaster)
	b := NewWindowInput(SeedMaster)
	if len(a.Arrivals) != len(b.Arrivals) || len(a.Changes) != len(b.Changes) {
		t.Fatal("同种子窗口长度不一致")
	}
	for i := range a.Arrivals {
		if a.Arrivals[i] != b.Arrivals[i] || a.Qty[i] != b.Qty[i] {
			t.Fatal("同种子到达/数量序列不一致")
		}
	}
}
