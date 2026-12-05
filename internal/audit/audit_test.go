package audit

import (
	"math"
	"testing"
)

// TestPredictedDivergenceGrows 说明分头生成时分叉率随数值个数单调趋近 1。
func TestPredictedDivergenceGrows(t *testing.T) {
	p := 0.03
	prev := 0.0
	for _, k := range GroupKs {
		got := PredictRate(k, p)
		if got <= prev && k > GroupKs[0] {
			t.Fatalf("k=%d 的分叉率 %.4f 未单调增长（上一个 %.4f）", k, got, prev)
		}
		prev = got
	}
	if PredictRate(GroupKs[len(GroupKs)-1], p) < 0.6 {
		t.Fatalf("最大组的分叉率 %.4f 过低", PredictRate(GroupKs[len(GroupKs)-1], p))
	}
}

// TestPredictedDivergencePositive 说明只要 p>0，分叉概率对任何 k 都严格为正，
// 且随 k 增大严格单调。
func TestPredictedDivergencePositive(t *testing.T) {
	p := 0.03
	prev := 0.0
	for k := 8; k <= 128; k += 8 {
		got := PredictRate(k, p)
		if got <= 0 {
			t.Fatalf("k=%d 分叉率 %.6f 应为正", k, got)
		}
		if got <= prev {
			t.Fatalf("k=%d 分叉率 %.6f 应严格大于上一档 %.6f", k, got, prev)
		}
		prev = got
	}
}

// TestObservedMatchesPrediction 用固定种子核对蒙特卡洛结果贴近模型预测。
func TestObservedMatchesPrediction(t *testing.T) {
	const p = 0.03
	res := Run(42, 100, p)
	if len(res.Groups) != len(GroupKs) {
		t.Fatalf("应有 %d 组，实为 %d", len(GroupKs), len(res.Groups))
	}
	for _, g := range res.Groups {
		// 每份样本按 p 漂移，100 份分组的标准误约 0.05，容忍 3 倍。
		want := PredictRate(g.K, p)
		if math.Abs(g.Rate()-want) > 0.15 {
			t.Fatalf("k=%d 实测 %.3f 理论 %.3f 偏差过大", g.K, g.Rate(), want)
		}
	}
	if len(res.Fields) != 4 {
		t.Fatalf("自洽校验字段集合应为 4：%+v", res.Fields)
	}
}

// TestReconcileClearsAllConflicts 证明统一核对能把分叉清零。
func TestReconcileClearsAllConflicts(t *testing.T) {
	res := Run(7, 100, 0.03)
	for _, g := range res.Groups {
		if g.Divergent == 0 {
			t.Fatalf("k=%d 应有分叉答案", g.K)
		}
		if g.AfterConflicts != 0 {
			t.Fatalf("k=%d 核对后仍有 %d 条分叉", g.K, g.AfterConflicts)
		}
	}
}

// TestEveryDivergenceHasDetail 要求每条分叉都带数值个数与占比偏差。
func TestEveryDivergenceHasDetail(t *testing.T) {
	res := Run(11, 100, 0.03)
	for _, g := range res.Groups {
		if len(g.Details) == 0 {
			t.Fatalf("k=%d 缺分叉明细", g.K)
		}
		for _, d := range g.Details {
			if d.Count < 2 {
				t.Fatalf("分叉明细数值个数非法：%+v", d)
			}
			if d.DeltaPct <= 0 || d.DeltaPts <= 0 {
				t.Fatalf("分叉明细缺偏差：%+v", d)
			}
		}
	}
}

// TestReconcileCostsMoreThanScan 证明统一核对多一遍扫描，耗时不小于仅扫描。
func TestReconcileCostsMoreThanScan(t *testing.T) {
	res := Run(7, 100, 0.03)
	for _, g := range res.Groups {
		if g.RepairPerAnswer <= g.ScanPerAnswer {
			t.Fatalf("k=%d 核对耗时 %v 应大于扫描 %v", g.K, g.RepairPerAnswer, g.ScanPerAnswer)
		}
	}
}

// TestReviewSampleCoversEachGroup 保证人工抽检每组都有样本。
func TestReviewSampleCoversEachGroup(t *testing.T) {
	res := Run(7, 100, 0.03)
	rows := Sample(res.Cases, 7, 5)
	if len(rows) != 5*len(GroupKs) {
		t.Fatalf("抽检行数错：%d", len(rows))
	}
	seen := map[int]bool{}
	for _, r := range rows {
		seen[r.K] = true
	}
	for _, k := range GroupKs {
		if !seen[k] {
			t.Fatalf("k=%d 未被抽检覆盖", k)
		}
	}
}

// TestSweepRatesRiseWithK 用多种子重复取样，要求分叉率均值随数值个数上升，
// 且与 k 的 Pearson 相关接近 1。
func TestSweepRatesRiseWithK(t *testing.T) {
	const p = 0.03
	rows := Sweep(1000, 20, 100, p)
	var ks, rates []float64
	for _, r := range rows {
		ks = append(ks, float64(r.K))
		rates = append(rates, r.MeanRate)
		if r.MaxRate < r.Predicted-0.15 || r.MinRate > r.Predicted+0.15 {
			t.Fatalf("k=%d 抽样区间 [%.3f,%.3f] 偏离理论 %.3f 过大", r.K, r.MinRate, r.MaxRate, r.Predicted)
		}
	}
	if Pearson(ks, rates) < 0.95 {
		t.Fatalf("分叉率与数值个数的相关系数过低：%.3f", Pearson(ks, rates))
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].MeanRate <= rows[i-1].MeanRate {
			t.Fatalf("k=%d 均值 %.3f 未高于 k=%d 的 %.3f",
				rows[i].K, rows[i].MeanRate, rows[i-1].K, rows[i-1].MeanRate)
		}
	}
}

// TestFieldProbeGivesFourFields 校验字段集合 = 跨段落复用的数值字段数。
func TestFieldProbeGivesFourFields(t *testing.T) {
	rows, names := FieldProbe()
	if len(names) != 4 {
		t.Fatalf("入集字段应为 4 个：%v", names)
	}
	for _, r := range rows {
		want := r.Body && r.Table
		if r.InFieldSet != want {
			t.Fatalf("%s body=%v table=%v 入集=%v，应为 %v", r.Name, r.Body, r.Table, r.InFieldSet, want)
		}
	}
}

// TestOpeningExampleReconciles 校验题面示例：两成 vs 18% 分叉，核对后消掉。
func TestOpeningExampleReconciles(t *testing.T) {
	r := OpeningExample()
	if len(r.Before.Conflicts) != 1 || r.Replaced != 1 {
		t.Fatalf("题面示例应 1 条分叉、改写 1 格：%d %d", len(r.Before.Conflicts), r.Replaced)
	}
	if len(r.After.Conflicts) != 0 {
		t.Fatalf("核对后应无分叉：%+v", r.After.Conflicts)
	}
}
