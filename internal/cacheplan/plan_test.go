// Package cacheplan 的回归测试：钉住复用/召回口径、可用集合与折点反解。
package cacheplan_test

import (
	"math"
	"testing"

	"goagent/internal/cacheplan"
)

// 十二块示例：引用集中在少数热点，文档序下前缀会踩空。
func chunks() []cacheplan.Chunk {
	return []cacheplan.Chunk{
		{No: 1, Text: "计费入口", Citations: 2},
		{No: 2, Text: "租户隔离", Citations: 1},
		{No: 3, Text: "超限 429", Citations: 3},
		{No: 4, Text: "重试策略", Citations: 4},
		{No: 5, Text: "幂等键", Citations: 8},
		{No: 6, Text: "重复扣费", Citations: 5},
		{No: 7, Text: "日志保留", Citations: 2},
		{No: 8, Text: "审计导出", Citations: 1},
		{No: 9, Text: "配额调整", Citations: 3},
		{No: 10, Text: "限流窗口", Citations: 2},
		{No: 11, Text: "灰度开关", Citations: 1},
		{No: 12, Text: "回滚步骤", Citations: 3},
	}
}

// 默认口径：容量 K=6，前缀上限 5。总引用 35，基线（热度前 6）覆盖 26。
const (
	k        = 6
	prefixCp = 5
	total    = 35
	baseline = 26
)

func mustModel(t *testing.T, kk, cap int) *cacheplan.Model {
	t.Helper()
	m, err := cacheplan.New(chunks(), kk, cap)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func closeTo(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestTotalAndBaseline(t *testing.T) {
	m := mustModel(t, k, prefixCp)
	online := m.Online()
	if got := online.Recall * total; !closeTo(got, baseline) {
		t.Fatalf("基线覆盖应为 %d，实为 %.4f", baseline, got)
	}
	if online.Loss != 0 || online.Reuse != 0 {
		t.Fatalf("线上基线应无复用、无损失：%+v", online)
	}
}

func TestFeasiblePrefixes(t *testing.T) {
	m := mustModel(t, k, prefixCp)
	got := m.FeasiblePrefixes()
	if len(got) != 5 || got[0] != 1 || got[4] != 5 {
		t.Fatalf("可用集合应为 [1,5]：%v", got)
	}
	if _, err := m.Analyze(cacheplan.OrderDoc, 6); err == nil {
		t.Fatal("P=6 超出前缀上限，应报错")
	}
}

func TestSizeBoundsFeasibleSet(t *testing.T) {
	// 容量与前缀上限都放宽，集合仍被块数 12 压住。
	m := mustModel(t, 12, 20)
	if got := m.FeasiblePrefixes(); len(got) != 12 {
		t.Fatalf("集合应被块数压到 12：%v", got)
	}
	// 容量收紧，集合被 K 压住。
	m = mustModel(t, 2, 20)
	if got := m.FeasiblePrefixes(); len(got) != 2 {
		t.Fatalf("集合应被容量压到 2：%v", got)
	}
}

func TestDocPrefixReuseAndLoss(t *testing.T) {
	m := mustModel(t, k, prefixCp)
	r, err := m.Analyze(cacheplan.OrderDoc, 3)
	if err != nil {
		t.Fatal(err)
	}
	// 文档序 P=3 前缀 = 块 1,2,3，引用 6；余下 3 槽补热度序 5,6,4 → 17
	if got := r.Reuse * total; !closeTo(got, 6) {
		t.Fatalf("前缀引用应为 6，实为 %.4f", got)
	}
	if r.Coverage != 23 {
		t.Fatalf("覆盖应为 23，实为 %d", r.Coverage)
	}
	if want := 3.0 / 26.0; !closeTo(r.Loss, want) {
		t.Fatalf("召回损失应为 %.4f，实为 %.4f", want, r.Loss)
	}
	// P=5 时前缀 18，只剩 1 槽补块 6，覆盖仍 23。
	big, err := m.Analyze(cacheplan.OrderDoc, 5)
	if err != nil {
		t.Fatal(err)
	}
	if big.Coverage != 23 || !closeTo(big.Reuse, 18.0/total) {
		t.Fatalf("文档序 P=5 统计不符：%+v", big)
	}
}

func TestHeatPrefixIsOptimalForReuse(t *testing.T) {
	m := mustModel(t, k, prefixCp)
	r, err := m.Analyze(cacheplan.OrderHeat, 3)
	if err != nil {
		t.Fatal(err)
	}
	// 热度序 P=3 = 块 5,6,4，前缀 17；补 3、9 后覆盖 = 基线 26。
	if !closeTo(r.Reuse, 17.0/total) {
		t.Fatalf("热度序前缀引用应为 17，实为 %.4f", r.Reuse*total)
	}
	if r.Coverage != baseline || r.Loss != 0 {
		t.Fatalf("热度序 P=3 覆盖应等于基线且无损失：%+v", r)
	}
	big, err := m.Analyze(cacheplan.OrderHeat, 5)
	if err != nil {
		t.Fatal(err)
	}
	// P=5 前缀 23，补块 12 的 3 次引用后覆盖仍 26。
	if big.Coverage != baseline || !closeTo(big.Reuse, 23.0/total) {
		t.Fatalf("热度序 P=5 统计不符：%+v", big)
	}
}

func TestReverseSolveFindsKnee(t *testing.T) {
	m := mustModel(t, k, prefixCp)
	// 动态余量 ≥2 时，热度序折点落在 P=4：复用 57.1%，损失 0，留 2 槽给新块。
	r, ok, err := m.ReverseSolve(cacheplan.OrderHeat, cacheplan.ReuseFloor, cacheplan.MaxLoss, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || r.Prefix != 4 {
		t.Fatalf("热度序折点应为 P=4，实为 ok=%v %+v", ok, r)
	}
	if !closeTo(r.Reuse, 20.0/total) || r.Loss != 0 || r.Headroom != 2 {
		t.Fatalf("折点统计不符：%+v", r)
	}
	// 文档序：小 P 复用不足 40%，大 P 损失超过 10%，无解。
	if _, ok, _ := m.ReverseSolve(cacheplan.OrderDoc, cacheplan.ReuseFloor, cacheplan.MaxLoss, 2); ok {
		t.Fatal("文档序在给定约束下应无折点")
	}
}

func TestShortfallBelowFloor(t *testing.T) {
	m := mustModel(t, k, prefixCp)
	r, err := m.Analyze(cacheplan.OrderDoc, 3)
	if err != nil {
		t.Fatal(err)
	}
	if r.Reuse >= cacheplan.ReuseFloor {
		t.Fatalf("文档序 P=3 复用 %.2f 应低于 40%%", r.Reuse)
	}
	h, err := m.Analyze(cacheplan.OrderHeat, 3)
	if err != nil {
		t.Fatal(err)
	}
	if h.Reuse < cacheplan.ReuseFloor {
		t.Fatalf("热度序 P=3 复用 %.2f 不应低于 40%%", h.Reuse)
	}
}
