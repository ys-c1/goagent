package evalaudit

import (
	"math"
	"strings"
	"testing"
)

func TestBiasProportionalToRate(t *testing.T) {
	a0 := 0.80
	for _, p := range []float64{0.01, 0.02, 0.05} {
		ar := Analytic(Config{N: 5000, P: p, A0: a0})
		want := (2*a0 - 1) * p * 100
		if math.Abs(ar.BiasDropPP-want) > 1e-9 {
			t.Fatalf("p=%.2f 期望偏移 %.6f，公式 %.6f", p, ar.BiasDropPP, want)
		}
		if math.Abs(ar.MeasuredAcc-(a0+p*(1-2*a0))) > 1e-9 {
			t.Fatalf("p=%.2f 被测准确率不符", p)
		}
	}
	// 偏移与 n 无关。
	a := Analytic(Config{N: 200, P: 0.05, A0: a0})
	b := Analytic(Config{N: 5000, P: 0.05, A0: a0})
	if math.Abs(a.BiasDropPP-b.BiasDropPP) > 1e-9 {
		t.Fatalf("期望偏移不应随 n 变化：%.4f vs %.4f", a.BiasDropPP, b.BiasDropPP)
	}
	// 但抽样标准差随 n 缩小：n=200 是 n=5000 的 sqrt(25)=5 倍。
	if math.Abs(a.SDDropPP/b.SDDropPP-5) > 0.05 {
		t.Fatalf("标准差比值应约为 5，实为 %.3f", a.SDDropPP/b.SDDropPP)
	}
}

func TestSmallSampleAmplifiesFixedCount(t *testing.T) {
	if got := FixedCountBiasPP(0.80, 10, 200); math.Abs(got-3.0) > 1e-9 {
		t.Fatalf("10 条错标 / 200 应偏移 3.00 点，实为 %.3f", got)
	}
	if got := FixedCountBiasPP(0.80, 10, 5000); math.Abs(got-0.12) > 1e-9 {
		t.Fatalf("10 条错标 / 5000 应偏移 0.12 点，实为 %.3f", got)
	}
	if r := FixedCountBiasPP(0.80, 10, 200) / FixedCountBiasPP(0.80, 10, 5000); math.Abs(r-25) > 1e-9 {
		t.Fatalf("放大倍数应为 25，实为 %.3f", r)
	}
}

func TestThreshold(t *testing.T) {
	ar := Analytic(Config{N: 5000, P: 0.05, A0: 0.80})
	if math.Abs(ar.ThresholdP-0.0333333333) > 1e-6 {
		t.Fatalf("阈值 p 应约 3.33%%，实为 %.4f%%", ar.ThresholdP*100)
	}
	if ar.BiasDropPP <= 2 {
		t.Fatalf("p=5%% 期望偏移应超过 2 点，实为 %.2f", ar.BiasDropPP)
	}
}

func TestFullReviewLinearAndSamplingBounded(t *testing.T) {
	for _, n := range []int{200, 1000, 5000} {
		r := Simulate(Config{N: n, P: 0.05, A0: 0.80, CostPerItemMin: 0.5, Trials: 200})
		if math.Abs(r.Full.CostMin-float64(n)*0.5) > 1e-9 {
			t.Fatalf("n=%d 全量成本应线性：%.1f", n, r.Full.CostMin)
		}
		if r.SampleReq != 59 {
			t.Fatalf("p=5%% 至少检出 1 条应抽 59 条，实为 %d", r.SampleReq)
		}
	}
	if SampleForAtLeastOne(0.01, 0.95) < 295 || SampleForAtLeastOne(0.01, 0.95) > 300 {
		t.Fatalf("p=1%% 至少检出 1 条抽样数异常：%d", SampleForAtLeastOne(0.01, 0.95))
	}
}

func TestSimulationMatchesAnalytic(t *testing.T) {
	for _, tc := range []struct {
		n int
		p float64
	}{{200, 0.01}, {200, 0.05}, {5000, 0.01}, {5000, 0.05}} {
		r := Simulate(DefaultConfig(tc.n, tc.p))
		// 允许 4 倍均值的标准误，避免固定种子下的偶然偏差误报。
		tol := 4*r.Analytic.SDDropPP/math.Sqrt(float64(r.Config.Trials)) + 0.05
		if d := math.Abs(r.MeanDropPP - r.Analytic.BiasDropPP); d > tol {
			t.Fatalf("n=%d p=%.0f%% 模拟均值 %.2f 与公式 %.2f 差 %.3f > %.3f", tc.n, tc.p*100, r.MeanDropPP, r.Analytic.BiasDropPP, d, tol)
		}
		if r.SDDropPP <= 0 {
			t.Fatalf("n=%d p=%.0f%% 标准差应大于 0", tc.n, tc.p*100)
		}
		if r.Lo95PP >= r.Hi95PP {
			t.Fatalf("n=%d p=%.0f%% 区间次序错误", tc.n, tc.p*100)
		}
	}
}

func TestSmallSampleHasWiderInterval(t *testing.T) {
	small := Simulate(DefaultConfig(200, 0.01))
	big := Simulate(DefaultConfig(5000, 0.01))
	if big.Lo95PP < small.Lo95PP || big.Hi95PP > small.Hi95PP {
		t.Fatalf("n=5000 的区间应更窄：小 [%.2f,%.2f] 大 [%.2f,%.2f]", small.Lo95PP, small.Hi95PP, big.Lo95PP, big.Hi95PP)
	}
}

func TestConditionsMatchSignals(t *testing.T) {
	if ConditionCount() != len(Signals) {
		t.Fatalf("条件数 %d 与信号数 %d 不一致", ConditionCount(), len(Signals))
	}
	if err := ValidateConditions(); err != nil {
		t.Fatal(err)
	}
	for _, s := range Signals {
		if !strings.Contains(s.CrossCheck, "一致") {
			t.Fatalf("信号 %s 缺少交叉验证一致性说明：%q", s.ID, s.CrossCheck)
		}
	}
	if r := UnionRecall(); r < 0.8 || r > 0.9 {
		t.Fatalf("合并召回应在 0.8–0.9，实为 %.2f", r)
	}
}

func TestFilterReducesResidual(t *testing.T) {
	r := Simulate(DefaultConfig(5000, 0.05))
	if r.AnyFilter.Residual >= r.Full.Residual+0.001 && r.Full.Residual > 0 {
		t.Fatalf("过滤后残差不应高于全量复核：%.2f vs %.2f", r.AnyFilter.Residual, r.Full.Residual)
	}
	if r.AnyFilter.ResidualRate(5000) >= 5.0 {
		t.Fatalf("过滤后残留错标率应远低于原始 5%%，实为 %.2f%%", r.AnyFilter.ResidualRate(5000))
	}
	if r.AnyFilter.Reviewed > float64(5000)*0.15 {
		t.Fatalf("过滤后复核量应远小于全量，实为 %.1f", r.AnyFilter.Reviewed)
	}
}
