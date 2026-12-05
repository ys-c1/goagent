package selectk

import (
	"math"
	"testing"

	"goagent/internal/model"
	"goagent/internal/prompt"
)

// 预算实测必须和 prompt.Trim 的保留数口径一致。
func TestBudgetMatchesTrim(t *testing.T) {
	chunks := []model.Chunk{
		{ID: "a", Text: "一二三四五六七八九十"},   // 10 token
		{ID: "b", Text: "一二三四五六七八九十十一"}, // 12 token
		{ID: "c", Text: "short"},        // 2 token
		{ID: "d", Text: "一二三四五六七八九十"},   // 10 token
	}
	budget := 23
	stat := Budget(chunks, budget)

	ctxs := make([]prompt.Context, len(chunks))
	for i, c := range chunks {
		ctxs[i] = prompt.Context{ID: c.ID, Text: c.Text, Priority: len(chunks) - i}
	}
	kept, _ := prompt.Trim(ctxs, budget)
	if stat.KByTrim != len(kept) {
		t.Fatalf("KByTrim=%d 与 Trim 保留 %d 不一致", stat.KByTrim, len(kept))
	}
	if stat.AvgTokens <= 0 {
		t.Fatalf("平均块长应为正：%+v", stat)
	}
	if stat.KByPrefix > stat.KByTrim {
		t.Fatalf("连续前缀不能多于可保留数：%+v", stat)
	}
}

// 块长不均时，“预算 / 平均块长”的估算会与实测产生偏差，不能替代实测。
func TestAvgEstimateCanDifferFromActual(t *testing.T) {
	big := ""
	for i := 0; i < 30; i++ {
		big += "一"
	}
	chunks := []model.Chunk{
		{ID: "big", Text: big}, // 30 token，单独就超预算
		{ID: "s1", Text: "短"},  // 1
		{ID: "s2", Text: "短"},  // 1
	}
	stat := Budget(chunks, 20)
	// 平均约 10.7 → 估算 k≈1；但首个大块就放不下，连续前缀为 0。
	if stat.KByPrefix >= stat.KByAvg {
		t.Fatalf("块长不均时估算应高估连续可用的块数：%+v", stat)
	}
	if stat.KByTrim != 2 {
		t.Fatalf("Trim 会跳过大块保留两个小块：%+v", stat)
	}
}

// 曲线：存在内部唯一最优点；最优点两侧都下降。
func TestCurveHasSingleInteriorOptimum(t *testing.T) {
	c := Curve{GainCap: 0.9, GainScale: 6, CrowdRate: 0.0008}
	if !c.Valid() {
		t.Fatal("参数应有效")
	}
	opt := c.OptimalK(200)
	if opt <= 1 || opt >= 200 {
		t.Fatalf("最优点应在内部：%d", opt)
	}
	if c.AccuracyAt(opt) <= c.AccuracyAt(opt+1) {
		t.Fatalf("最优点右侧应下降：a(%d)=%.4f a(%d)=%.4f", opt, c.AccuracyAt(opt), opt+1, c.AccuracyAt(opt+1))
	}
	if c.AccuracyAt(opt) <= c.AccuracyAt(opt-1) {
		t.Fatalf("最优点左侧应下降：a(%d)=%.4f a(%d)=%.4f", opt, c.AccuracyAt(opt), opt-1, c.AccuracyAt(opt-1))
	}
}

// 5→20 上升、20→50 掉约一成的观测，能用一组参数同时表达。
// 这只是“该形状可被本模型复现”，不是本仓库实验测得的结论。
func TestStatedRegimeIsRepresentable(t *testing.T) {
	c := Curve{GainCap: 1, GainScale: 8, CrowdRate: 0.0002}
	a5, a20, a50 := c.AccuracyAt(5), c.AccuracyAt(20), c.AccuracyAt(50)
	if a20 <= a5 {
		t.Fatalf("5→20 应上升：%.3f → %.3f", a5, a20)
	}
	if a50 >= a20 {
		t.Fatalf("20→50 应下降：%.3f → %.3f", a20, a50)
	}
	drop := (a20 - a50) / a20
	if drop < 0.07 || drop > 0.13 {
		t.Fatalf("20→50 跌幅应约一成，实为 %.1f%%", drop*100)
	}
	if opt := c.OptimalK(200); opt < 20 || opt > 50 {
		t.Fatalf("最优点应落在 20–50 之间，实为 %d", opt)
	}
}

// 拥挤项必须真按 C(k,2) 二次增长：ln a(k) = -λk(k-1)/2（饱和项取近常数）。
func TestCrowdGrowsQuadratically(t *testing.T) {
	c := Curve{GainCap: 1, GainScale: 0.01, CrowdRate: 1}
	for k := 2; k <= 10; k++ {
		want := -float64(k*(k-1)) / 2
		got := math.Log(c.AccuracyAt(k))
		if diff := got - want; math.Abs(diff) > 1e-9 {
			t.Fatalf("k=%d 衰减指数 %v，应为 %v", k, got, want)
		}
	}
}

// HHI 会随 k 机械下降，跨 k 比较时要看 Excess/NEff：均匀时 Excess=0、NEff=k。
func TestConcentrationNormalized(t *testing.T) {
	for _, k := range []int{3, 10, 20} {
		ids := make([]string, 0, k)
		for i := 0; i < k; i++ {
			ids = append(ids, string(rune('A'+i)))
		}
		c := Concentration(ids)
		if math.Abs(c.NEff-float64(k)) > 1e-9 || c.Excess > 1e-9 {
			t.Fatalf("均匀分布 k=%d：HHI=%.4f NEff=%.2f Excess=%.4f", k, c.HHI, c.NEff, c.Excess)
		}
	}
	c := Concentration([]string{"a", "a", "a", "b"})
	if c.NEff >= 2 {
		t.Fatalf("偏斜引用 NEff 应小于块数：%+v", c)
	}
	if c.Excess <= 0 {
		t.Fatalf("偏斜引用 Excess 应为正：%+v", c)
	}
}

// 预算给 L 上界、最小语义单元给 L 下界；k·Lmin ≤ B 才能相交。
func TestLimitsFeasibleRegion(t *testing.T) {
	l := Limits{Budget: 400, MinUnitTokens: 8, DocTokens: 1000}
	kmin, kmax := l.KBounds()
	if kmin != 1 || kmax != 50 {
		t.Fatalf("k 区间应为 [1,50]，实为 [%d,%d]", kmin, kmax)
	}
	if _, lmax := l.LBounds(50); lmax != 8 {
		t.Fatalf("k=50 时 L 上界应为 8，实为 %v", lmax)
	}
	if lmin, lmax := l.LBounds(51); lmin != 0 || lmax != 0 {
		t.Fatalf("k=51 应不可行，实为 [%v,%v]", lmin, lmax)
	}
}

// 固定预算下 k 的矩形上界只由 B/Lmin 决定、不随文档长度变；
// 长文档收窄的是覆盖率 k·L/T，这是“可行区域在长文档下明显变窄”的准确表述。
func TestLongDocNarrowsCoverage(t *testing.T) {
	l := Limits{Budget: 400, MinUnitTokens: 8}
	if a, b := l.KBounds(); a != 1 || b != 50 {
		t.Fatalf("k 上界只由预算与 Lmin 决定：%d %d", a, b)
	}
	l.DocTokens = 1000
	if c := l.CoverageAt(4, 40); c <= 0.1 {
		t.Fatalf("短文档覆盖率应过一成：%.3f", c)
	}
	l.DocTokens = 20000
	if c := l.CoverageAt(4, 40); c > 0.01 {
		t.Fatalf("长文档覆盖率应收窄到 1%% 以下：%.3f", c)
	}
}
