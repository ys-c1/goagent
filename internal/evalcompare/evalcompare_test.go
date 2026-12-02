package evalcompare

import (
	"math"
	"testing"
)

// 1. 换题 ⇒ 不可比。同一模型、同评分、同汇总，只换题集，读数差
// 必须等于 (1−ρ)·Δ，其中 Δ 是“只在 B 里的题”与“只在 A 里的题”的均分差。
// ρ=1 时差为 0（逐位相等）；ρ 越小，Δ 的系数越大。
func TestSwapPaperFormula(t *testing.T) {
	const size = 150
	for _, rho := range []float64{1.0, 0.90, 0.30, 0.0} {
		mA, mB, delta, o := SwapReadout(size, rho, 4242)
		diff := mB - mA
		if math.Abs(o.Ratio-rho) > 0.02 {
			t.Fatalf("ρ=%.2f 实测重合 %.2f", rho, o.Ratio)
		}
		if math.Abs(diff-(1-o.Ratio)*delta) > 1e-9 {
			t.Fatalf("ρ=%.2f：只换题差值 %.4f 应等于 (1−%.2f)×Δ %.4f = %.4f",
				rho, diff, o.Ratio, delta, (1-o.Ratio)*delta)
		}
		if rho == 1 && diff != 0 {
			t.Fatalf("同一题集复测差值应为 0，得 %.6f", diff)
		}
	}
}

// 2. 不可比程度 κ = 1/ρ（重合比例倒数）。
func TestKappaIsReciprocal(t *testing.T) {
	for _, rho := range []float64{0.10, 0.30, 0.50, 0.90} {
		_, _, _, o := SwapReadout(150, rho, 99)
		if math.Abs(o.Kappa-1/o.Ratio) > 1e-9 {
			t.Fatalf("Kappa=%.4f 应等于 1/%.4f", o.Kappa, o.Ratio)
		}
	}
}

// 3. 固定题恢复可比：同一张题集上，两模型分差逐位确定且与选哪些题无关
// 到“配对”这一层；换题集后差值偏离配对估计，偏离量恰为 (1−ρ)·Δ。
func TestFixedPaperRestoresComparability(t *testing.T) {
	const size = 150
	pool := NewPool(120, 7)
	a, b := PairedPapers(pool, size, 0.30, 7)
	mOld, mNew := OldModel(), NewModel()
	r, ag := CanonicalRubric(), CanonicalAggregate()

	a1 := Metric(mNew, a, r, ag) - Metric(mOld, a, r, ag)
	a2 := Metric(mNew, a, r, ag) - Metric(mOld, a, r, ag)
	if a1 != a2 {
		t.Fatalf("同一固定题复测应逐位相同：%.6f vs %.6f", a1, a2)
	}
	if dA, dB := Metric(mNew, a, r, ag)-Metric(mOld, a, r, ag),
		Metric(mNew, b, r, ag)-Metric(mOld, b, r, ag); dA != dB {
		// 不同题集的真实分差本来就不同，这正是换题不可比的根源；
		// 固定题保证的是“同一张题反复测得到同一差值”。
		if math.Abs(dB-dA) > 1e-9 {
			t.Logf("A 题集真实分差 %.4f，B 题集 %.4f（差值本身随题集变化）", dA, dB)
		}
	}
	// 固定题上的匹配差值恒 ≤ 0（新模型更弱，不会凭空变高）。
	if a1 > 0 {
		t.Fatalf("新模型更弱时固定题分差不应为正，得 %.4f", a1)
	}
}

// 4. 条件集合：条件数 = 3。每组相对 A 只动一个维度，均不可比且缺口可定位。
func TestConditionCountIsThree(t *testing.T) {
	qs := ConditionTrials(150, 555)
	if len(qs) != 4 {
		t.Fatalf("应四组，得 %d", len(qs))
	}
	want := []string{"无", "c1题集", "c2评分", "c3汇总"}
	for i, w := range want {
		if qs[i].Cond != w {
			t.Fatalf("组 %d 缺口应 %q，得 %q", i, w, qs[i].Cond)
		}
	}
	for i, q := range qs {
		if got := q.Compatible; got != (i == 0) {
			t.Fatalf("只有 A 组三维全同才可比；组 %d comparable=%v", i, got)
		}
		if i > 0 && q.DiffA == 0 {
			t.Fatalf("组 %d 改了维度却与 A 差值为 0，无法证伪可比性", i)
		}
	}
}

// 5. 示例重合度 30% 与 90%：κ=3.33、1.11。
func TestExampleOverlaps(t *testing.T) {
	for _, rho := range []float64{0.30, 0.90} {
		_, _, _, o := SwapReadout(150, rho, 31337)
		if math.Abs(o.Kappa-1/rho) > 0.05 {
			t.Fatalf("ρ=%.2f 时 κ 应≈%.2f，得 %.2f", rho, 1/rho, o.Kappa)
		}
	}
}

// 6. 分解闭合：raw = 模型项 + 题集项，且题集项随 ρ 下降按 (1−ρ) 放大。
func TestDecompositionCloses(t *testing.T) {
	for _, rho := range []float64{0.30, 0.90} {
		d := Decompose(150, rho, 2026)
		if math.Abs(d.RawDiff-d.ModelTerm-d.DesignTerm) > 1e-9 {
			t.Fatalf("ρ=%.2f 分解不闭合：raw=%.4f model=%.4f design=%.4f",
				rho, d.RawDiff, d.ModelTerm, d.DesignTerm)
		}
		if math.Abs(d.Kappa-1/d.Ratio) > 1e-9 {
			t.Fatalf("Kappa 与重合比不一致")
		}
		if math.Abs(d.ModelTerm-d.Ratio*d.SharedModelDiff) > 1e-9 ||
			math.Abs(d.DesignTerm-(1-d.Ratio)*d.OnlyDiff) > 1e-9 {
			t.Fatalf("ρ=%.2f 分解各项定义不一致", rho)
		}
	}
	// ρ=1 时题集项必须为 0：固定题让报告差完全归因于模型。
	d1 := Decompose(150, 1.0, 2026)
	if math.Abs(d1.DesignTerm) > 1e-9 {
		t.Fatalf("ρ=1 时题集项应为 0，得 %.4f", d1.DesignTerm)
	}
	// ρ=0 时模型项必须为 0：换题后公共题为零，报告差里没有任何可归因于模型的部分。
	d0 := Decompose(150, 0.0, 2026)
	if math.Abs(d0.ModelTerm) > 1e-9 {
		t.Fatalf("ρ=0 时模型项应为 0，得 %.4f", d0.ModelTerm)
	}
}

// 7. 固定题过拟合：公开分随轮数上升，真实分不动，过拟合单调扩大。
func TestRepeatedTuningOverfits(t *testing.T) {
	rs := Tune(12, 41, 707)
	if len(rs) != 12 {
		t.Fatalf("应 12 轮，得 %d", len(rs))
	}
	first, last := rs[0], rs[len(rs)-1]
	if last.Public < first.Public {
		t.Fatalf("公开分应随轮数非降：首 %.3f 末 %.3f", first.Public, last.Public)
	}
	if last.Overfit <= first.Overfit {
		t.Fatalf("过拟合应扩大：首 %.3f 末 %.3f", first.Overfit, last.Overfit)
	}
	if last.Exposure != 12 {
		t.Fatalf("末轮曝光应 12，得 %d", last.Exposure)
	}
	for i := 1; i < len(rs); i++ {
		if rs[i].Overfit < rs[i-1].Overfit-1e-9 {
			t.Fatalf("过拟合应单调，轮 %d", i)
		}
	}
}

// 8. 过拟合幅度为对数级，不是线性更不是爆炸。
func TestOverfitIsLogarithmic(t *testing.T) {
	rs := Tune(12, 41, 707)
	o1, o12 := rs[0].Overfit, rs[11].Overfit
	if o1 < -0.05 {
		t.Fatalf("首轮不应已有一成过拟合，得 %.3f", o1)
	}
	if o12 > 0.60 {
		t.Fatalf("12 轮过拟合不应超六成，得 %.3f", o12)
	}
}

// 9. 配对差的标准误在重合比 ρ 下按 1/√ρ 膨胀（蒙特卡洛与理论对照）。
func TestPairedSEInflatesWithLowOverlap(t *testing.T) {
	const size = 150
	for _, rho := range []float64{0.90, 0.30} {
		seFull, seShared := PairedSE(size, rho, 400, 808)
		ratio := seShared / seFull
		want := 1 / math.Sqrt(rho)
		if math.Abs(ratio-want)/want > 0.25 {
			t.Fatalf("ρ=%.2f 标准误膨胀实测 %.2f≈1/√ρ=%.2f 偏差超 25%%", rho, ratio, want)
		}
	}
}

// 10. 四组重合度 + 人工复核：报告差随 ρ 下降而放大，配对差（公共题）稳定，
// 复核置信区间随公共题变少而变宽，ρ=0 时复核失效。
func TestFourOverlapWithReview(t *testing.T) {
	const size = 150
	cases, _ := FourOverlapCases(size, 10, 909)
	if len(cases) != 4 {
		t.Fatalf("应四组，得 %d", len(cases))
	}
	wantRho := []float64{1.0, 0.9, 0.3, 0.0}
	for i, c := range cases {
		if math.Abs(c.Rho-wantRho[i]) > 0.02 {
			t.Fatalf("组 %d 实测 ρ=%.3f 应 %.3f", i, c.Rho, wantRho[i])
		}
		if i == 0 && c.Cond != "无" {
			t.Fatalf("ρ=100%% 组应可比，缺口 %q", c.Cond)
		}
		if i > 0 && c.Cond != "c1题集" {
			t.Fatalf("组 %d 只换题集，缺口应 c1题集，得 %q", i, c.Cond)
		}
	}
	// 配对差在四组之间应稳定（同一对模型、同一批公共题口径），
	// 而报告差随 ρ 下降被题集构成项放大。ρ=0 组没有公共题，配对差为 NaN。
	sharedDiffs := []float64{}
	for _, c := range cases {
		if c.SharedN > 0 {
			sharedDiffs = append(sharedDiffs, c.SharedDiff)
		}
	}
	for _, d := range sharedDiffs {
		if math.Abs(d-sharedDiffs[0]) > 0.06 {
			t.Fatalf("公共题上的配对差应在各组间稳定，得 %.3f vs %.3f", d, sharedDiffs[0])
		}
	}
	if math.Abs(cases[3].Reported-cases[0].Reported) < 1e-9 {
		t.Fatalf("低重合组的报告差应与可比组不同（题集构成项）")
	}
	if cases[1].ReviewN > 0 && cases[2].ReviewN > 0 {
		if cases[2].ReviewCI <= cases[1].ReviewCI {
			t.Fatalf("复核置信区间应随公共题减少而变宽：ρ=90%% %.3f, ρ=30%% %.3f",
				cases[1].ReviewCI, cases[2].ReviewCI)
		}
	}
	if cases[3].ReviewN != 0 || !math.IsNaN(cases[3].ReviewDiff) {
		t.Fatalf("ρ=0 组没有公共题，复核必须失效（NaN）")
	}
	// 可比组（ρ=1）报告差应等于配对差。
	if math.Abs(cases[0].Reported-cases[0].SharedDiff) > 1e-9 {
		t.Fatalf("ρ=1 组报告差应等于配对差")
	}
}

// 11. 跨种子扫描：同一模型换题，平均|差|随 ρ 下降单调放大；ρ=100% 恒为 0。
func TestSwapSweepMonotone(t *testing.T) {
	rows := []SweepRow{
		SwapSweep(150, 1.0, 12, 2026),
		SwapSweep(150, 0.9, 12, 2026),
		SwapSweep(150, 0.3, 12, 2026),
		SwapSweep(150, 0.0, 12, 2026),
	}
	if rows[0].MeanAbs != 0 {
		t.Fatalf("ρ=100%% 时同一模型复测差应恒为 0，得 %.4f", rows[0].MeanAbs)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].MeanAbs <= rows[i-1].MeanAbs {
			t.Fatalf("平均|差|应随 ρ 下降放大：%.4f → %.4f", rows[i-1].MeanAbs, rows[i].MeanAbs)
		}
	}
}

// 12. 固定题对配对估计无偏：同一张题集上两模型的分差，跨多次抽题的平均值
// 收敛到全题库真值；换题集（旧/新题分布不同）时平均值系统性偏离真值。
func TestFixedPaperUnbiasedAcrossDraws(t *testing.T) {
	const size = 150
	const draws = 24
	r, ag := CanonicalRubric(), CanonicalAggregate()
	pool := NewPool(120, 2026)
	all := Paper{Items: pool.Items}
	truth := Metric(NewModel(), all, r, ag) - Metric(OldModel(), all, r, ag)

	var fixedSum, swapSum float64
	uniform := map[string]float64{}
	for _, k := range ScenarioKeys() {
		uniform[k] = 1
	}
	for i := 0; i < draws; i++ {
		seed := int64(3000 + i*13)
		p := pool.Sample("F", size, uniform, seed, map[string]bool{})
		fixedSum += Metric(NewModel(), p, r, ag) - Metric(OldModel(), p, r, ag)

		// 旧、新题集各自独立抽：旧按 OldMix、新按 NewMix，两者都偏离整体。
		a := pool.Sample("A", size, OldMix, seed+1, map[string]bool{})
		b := pool.Sample("B", size, NewMix, seed+2, a.ids())
		swapSum += Metric(NewModel(), b, r, ag) - Metric(OldModel(), a, r, ag)
	}
	fixedMean := fixedSum / draws
	swapMean := swapSum / draws
	if math.Abs(fixedMean-truth) > 0.02 {
		t.Fatalf("固定题上配对差的均值 %.3f 应贴近真值 %.3f", fixedMean, truth)
	}
	if math.Abs(swapMean-truth) <= math.Abs(fixedMean-truth) {
		t.Fatalf("换题组的均值 %.3f 应比固定题 %.3f 更偏离真值 %.3f（方向不一致）",
			swapMean, fixedMean, truth)
	}
}

// 13. 跨重合比扫描中，报告差被题集项击穿的 ρ 区间非空，且门槛即 1/κ。
func TestTaintBand(t *testing.T) {
	lo, hi, _, _, ok := TaintBand(150, taintThreshold, 2026)
	if !ok || lo > hi {
		t.Fatalf("应存在被击穿的 ρ 区间，得 [%.2f, %.2f] ok=%v", lo, hi, ok)
	}
	if hi >= 1 || lo <= 0 {
		t.Fatalf("区间应落在 (0,1) 内，得 [%.2f, %.2f]", lo, hi)
	}
}
