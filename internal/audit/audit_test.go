package audit

import (
	"math"
	"testing"

	"goagent/internal/cite"
)

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

func eqStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func eqInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func refOrders(refs []cite.Ref) []int {
	out := make([]int, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.Order)
	}
	return out
}

// TestFourSchemesGolden 钉死“八块/预算六块”样例下四组方案的全部关键数字，
// 同时充当任务要求的“机器核对”；人工逐标记核对见 artifacts/citation-budget/ 报告。
func TestFourSchemesGolden(t *testing.T) {
	r, err := Run()
	if err != nil {
		t.Fatal(err)
	}
	if r.BlockCount != 8 || r.Budget != 240 || r.BudgetBlocks != 6 || r.TotalTokens != 320 {
		t.Fatalf("夹具口径错：blocks=%d budget=%d budgetBlocks=%d total=%d",
			r.BlockCount, r.Budget, r.BudgetBlocks, r.TotalTokens)
	}
	if r.TotalMarkers != 7 || r.DistinctCited != 5 {
		t.Fatalf("引用口径错：markers=%d distinct=%d", r.TotalMarkers, r.DistinctCited)
	}
	if len(r.Schemes) != 4 {
		t.Fatalf("应有四组方案，实为 %d", len(r.Schemes))
	}
	byKey := map[string]Scheme{}
	for _, s := range r.Schemes {
		byKey[s.Key] = s
		if len(s.KeptIDs) != 6 || len(s.DroppedIDs) != 2 {
			t.Fatalf("%s 必须压到六块（留6丢2），got kept=%d dropped=%d",
				s.Key, len(s.KeptIDs), len(s.DroppedIDs))
		}
	}

	// S1 现状优先级裁剪：保留 B1..B6，丢 B7(kb#6)、B8(kb#7)；
	// 二者都被答案引用 → 3 条悬空标记（[kb#6]×2、[kb#7]×1）。
	s1 := byKey["S1"]
	if want := []string{"kb#0", "kb#1", "kb#2", "kb#3", "kb#4", "kb#5"}; !eqStrings(s1.KeptIDs, want) {
		t.Fatalf("S1 保留集=%v want %v", s1.KeptIDs, want)
	}
	if want := []string{"kb#6", "kb#7"}; !eqStrings(s1.DroppedIDs, want) {
		t.Fatalf("S1 丢弃集=%v want %v", s1.DroppedIDs, want)
	}
	if wantNos := []int{7, 8}; !eqInts(s1.DroppedNos, wantNos) {
		t.Fatalf("S1 丢弃块号=%v want %v", s1.DroppedNos, wantNos)
	}
	if s1.DanglingMarkers != 3 || s1.ZeroDangling {
		t.Fatalf("S1 悬空标记应为 3，got %d zero=%v", s1.DanglingMarkers, s1.ZeroDangling)
	}
	if got := refOrders(s1.Dangling); !eqInts(got, []int{1, 3, 6}) {
		t.Fatalf("S1 悬空标记序号=%v want [1 3 6]", got)
	}
	if wantBlocks := []string{"kb#6", "kb#7"}; !eqStrings(s1.DanglingBlockIDs, wantBlocks) {
		t.Fatalf("S1 悬空块=%v want %v", s1.DanglingBlockIDs, wantBlocks)
	}
	if !approx(s1.DanglingRatio, 3.0/7.0) {
		t.Fatalf("S1 悬空占比=%v want 3/7", s1.DanglingRatio)
	}
	if !approx(s1.DeviationPP, (3.0/7.0-0.25)*100) {
		t.Fatalf("S1 偏差 pp=%v", s1.DeviationPP)
	}
	if !approx(s1.DeviationRelPct, (3.0/7.0-0.25)/0.25*100) {
		t.Fatalf("S1 相对偏差=%v", s1.DeviationRelPct)
	}
	if s1.UsedTokens != 240 {
		t.Fatalf("S1 used=%d", s1.UsedTokens)
	}

	// S2 按引用计数裁剪：丢计数为 0 且优先级最低的 B4(kb#3)、B6(kb#5)，零悬空。
	s2 := byKey["S2"]
	if want := []string{"kb#0", "kb#1", "kb#2", "kb#4", "kb#6", "kb#7"}; !eqStrings(s2.KeptIDs, want) {
		t.Fatalf("S2 保留集=%v want %v", s2.KeptIDs, want)
	}
	if want := []string{"kb#3", "kb#5"}; !eqStrings(s2.DroppedIDs, want) {
		t.Fatalf("S2 丢弃集=%v want %v", s2.DroppedIDs, want)
	}
	if s2.DanglingMarkers != 0 || !s2.ZeroDangling {
		t.Fatalf("S2 应零悬空，got %d", s2.DanglingMarkers)
	}
	if !approx(s2.DeviationPP, -25.0) || !approx(s2.DeviationRelPct, -100.0) {
		t.Fatalf("S2 偏差异常 pp=%v rel=%v", s2.DeviationPP, s2.DeviationRelPct)
	}

	// S3 加权混合：丢 B6(kb#5, 未引用) 与 B8(kb#7, 被引 1 次) → 恰 1 条悬空。
	s3 := byKey["S3"]
	if want := []string{"kb#0", "kb#1", "kb#2", "kb#3", "kb#4", "kb#6"}; !eqStrings(s3.KeptIDs, want) {
		t.Fatalf("S3 保留集=%v want %v", s3.KeptIDs, want)
	}
	if want := []string{"kb#5", "kb#7"}; !eqStrings(s3.DroppedIDs, want) {
		t.Fatalf("S3 丢弃集=%v want %v", s3.DroppedIDs, want)
	}
	if s3.DanglingMarkers != 1 {
		t.Fatalf("S3 悬空标记应为 1，got %d", s3.DanglingMarkers)
	}
	if got := refOrders(s3.Dangling); !eqInts(got, []int{3}) {
		t.Fatalf("S3 悬空标记序号=%v want [3]", got)
	}
	if !approx(s3.DanglingRatio, 1.0/7.0) {
		t.Fatalf("S3 悬空占比=%v want 1/7", s3.DanglingRatio)
	}
	if !approx(s3.DeviationPP, (1.0/7.0-0.25)*100) {
		t.Fatalf("S3 偏差 pp=%v", s3.DeviationPP)
	}

	// S4 规则集（块粒度）：与 S2 同保留集，5 条 pin 规则 == 5 个被引块。
	s4 := byKey["S4"]
	if want := []string{"kb#0", "kb#1", "kb#2", "kb#4", "kb#6", "kb#7"}; !eqStrings(s4.KeptIDs, want) {
		t.Fatalf("S4 保留集=%v want %v", s4.KeptIDs, want)
	}
	if want := []string{"kb#3", "kb#5"}; !eqStrings(s4.DroppedIDs, want) {
		t.Fatalf("S4 丢弃集=%v want %v", s4.DroppedIDs, want)
	}
	if s4.DanglingMarkers != 0 || !s4.ZeroDangling {
		t.Fatalf("S4 必须零悬空")
	}
	if s4.RuleCount != r.DistinctCited || len(s4.Rules) != 5 {
		t.Fatalf("S4 规则数应等于块粒度单元数 %d，got %d rules=%d",
			r.DistinctCited, s4.RuleCount, len(s4.Rules))
	}
	wantRuleIDs := []string{"kb#1", "kb#6", "kb#2", "kb#7", "kb#4"} // 按首次引用出现顺序
	for i, rule := range s4.Rules {
		if rule.BlockID != wantRuleIDs[i] || rule.Seq != i+1 || rule.Kind != "pin" {
			t.Fatalf("S4 第 %d 条规则错误：%+v", i+1, rule)
		}
	}
	wantCounts := []int{2, 2, 1, 1, 1}
	for i, rule := range s4.Rules {
		if rule.RefCount != wantCounts[i] || rule.Tokens != 40 {
			t.Fatalf("S4 规则 %s 计数/成本错：%+v", rule.BlockID, rule)
		}
	}

	// 核心证明：按优先级丢与按引用计数丢的结果不同，且前者丢掉被引低优先块。
	if eqStrings(s1.DroppedIDs, s2.DroppedIDs) {
		t.Fatal("S1 与 S2 丢弃集不应相同")
	}
	if s1.DanglingMarkers == 0 || s2.DanglingMarkers != 0 {
		t.Fatal("对照前提被破坏：S1 应有悬空、S2 应无悬空")
	}
	for _, id := range s1.DroppedIDs {
		if r.Counts[id] == 0 {
			t.Fatalf("S1 丢弃块 %s 竟未被引用，与样例设计不符", id)
		}
	}
	for _, id := range s2.DroppedIDs {
		if r.Counts[id] != 0 {
			t.Fatalf("S2 丢弃块 %s 被引用，引用计数方案前提被破坏", id)
		}
	}

	// 粒度视图：block→5 规则，marker→7 规则，保留集一致。
	if len(r.Granularity) != 2 {
		t.Fatalf("应有两个粒度视图，got %d", len(r.Granularity))
	}
	gBlock, gMarker := r.Granularity[0], r.Granularity[1]
	if gBlock.Granularity != "block" || gBlock.Units != 5 || gBlock.RuleCount != 5 {
		t.Fatalf("块粒度视图错：%+v", gBlock)
	}
	if gMarker.Granularity != "marker" || gMarker.Units != 7 || gMarker.RuleCount != 7 {
		t.Fatalf("标记粒度视图错：%+v", gMarker)
	}
	if !eqStrings(gBlock.KeptIDs, gMarker.KeptIDs) || !eqStrings(gBlock.DroppedIDs, gMarker.DroppedIDs) {
		t.Fatal("粒度不应改变裁剪集合")
	}

	// 溢出探针：规则集报错（ErrBudget 语义），软引用计数仍产生 1 条悬空。
	p := r.OverflowProbe
	if !p.GuardTriggered || p.RefCountDanglingMark != 1 {
		t.Fatalf("溢出探针结果异常：%+v", p)
	}
	if p.GuardMessage == "" {
		t.Fatal("闸门报错信息不应为空")
	}
}
