package budget

import (
	"math"
	"strings"
	"testing"

	"goagent/internal/chunk"
)

func near(a, b, eps float64) bool { return math.Abs(a-b) <= eps }

// TestDescTokensMatchEstimator 确认「200 字≈200 token」与仓库的粗估一致，
// 否则模型里的 L 与实际提示词预算对不上。
func TestDescTokensMatchEstimator(t *testing.T) {
	s := strings.Repeat("描", 200)
	if got := chunk.EstimateTokens(s); got != 200 {
		t.Fatalf("200 个中文字被估成 %d token", got)
	}
	if DefaultDescTokens != 200 {
		t.Fatalf("模型描述原长=%.0f，与标定不符", DefaultDescTokens)
	}
}

func TestStaticTokensLinearInToolCount(t *testing.T) {
	m := Default()
	for _, r := range []float64{0, 0.1, 0.25, 0.5, 1} {
		prev := m.StaticTokens(1, r)
		for n := 2; n <= 16; n++ {
			got := m.StaticTokens(n, r)
			want := float64(n) * m.DescTokens * (1 - r)
			if !near(got, want, 1e-9) {
				t.Fatalf("n=%d r=%v 静态开销=%.4f，期望 %.4f", n, r, got, want)
			}
			if !near(got-prev, m.DescTokens*(1-r), 1e-9) {
				t.Fatalf("n=%d r=%v 不是等量增长：%.4f -> %.4f", n, r, prev, got)
			}
			prev = got
		}
	}
}

func TestStaticTokensIndependentOfQuestion(t *testing.T) {
	// 同一 (n, r) 下，静态部分不随问题复杂度变化；动态部分会。
	m := Default()
	const n, r = 12, 0.25
	static, dynShort := m.Split(n, r, 600)  // 一句话能答的问题
	static2, dynLong := m.Split(n, r, 3000) // 需要读长文档的问题
	if static != static2 {
		t.Fatalf("静态开销随问题变化：%.2f vs %.2f", static, static2)
	}
	if !near(static, m.StaticTokens(n, r), 1e-9) {
		t.Fatalf("静态开销=%.2f，期望 %.2f", static, m.StaticTokens(n, r))
	}
	if dynShort == dynLong {
		t.Fatalf("动态部分应随问题复杂度变化：%v vs %v", dynShort, dynLong)
	}
}

func TestDescCutTradesAgainstAccuracy(t *testing.T) {
	m := Default()
	const n = 12
	prevP, prevDoc := m.Accuracy(n, 0), m.DocShare(n, 0)
	for _, r := range []float64{0.05, 0.1, 0.15, 0.2, 0.25, 0.3, 0.4} {
		p, doc := m.Accuracy(n, r), m.DocShare(n, r)
		if p >= prevP {
			t.Fatalf("r=%v 时选对率未下降：%.4f >= %.4f", r, p, prevP)
		}
		if doc <= prevDoc {
			t.Fatalf("r=%v 时文档占比未上升：%.4f <= %.4f", r, doc, prevDoc)
		}
		prevP, prevDoc = p, doc
	}
}

func TestAccuracyFallsWithMoreTools(t *testing.T) {
	m := Default()
	prev := m.Accuracy(1, 0.2)
	for n := 2; n <= 16; n++ {
		p := m.Accuracy(n, 0.2)
		if p >= prev {
			t.Fatalf("n=%d 时选对率未随工具数下降：%.4f >= %.4f", n, p, prev)
		}
		prev = p
	}
}

func TestRangeIntersection(t *testing.T) {
	m := Default()
	cases := []struct {
		n      int
		wantLo float64
		wantHi float64
		ok     bool
	}{
		{2, 0, 0.6414, true},
		{4, 0, 0.4621, true},
		{8, 0, 0.3238, true},
		{10, 0.04, 0.2828, true},
		{12, 0.20, 0.2500, true},
		{13, 0.2615, 0.2358, false},
		{16, 0.40, 0.1994, false},
	}
	for _, c := range cases {
		lo, hi, ok := m.Range(c.n)
		if ok != c.ok {
			t.Fatalf("n=%d 可行性=%v，期望 %v（lo=%.4f hi=%.4f）", c.n, ok, c.ok, lo, hi)
		}
		if c.ok && (!near(lo, c.wantLo, 1e-3) || !near(hi, c.wantHi, 1e-3)) {
			t.Fatalf("n=%d 区间 [%.4f, %.4f]，期望 [%.4f, %.4f]", c.n, lo, hi, c.wantLo, c.wantHi)
		}
	}
}

func TestRMaxPinnedAtTwelve(t *testing.T) {
	m := Default()
	if got := m.MinDescTokens(12); !near(got, 150, 1e-9) {
		t.Fatalf("12 工具最短描述=%.4f，期望 150", got)
	}
	if got := m.RMax(12); !near(got, 0.25, 1e-9) {
		t.Fatalf("12 工具 RMax=%.4f，期望 0.25", got)
	}
	if !m.MeetsAccuracy(12, 0.25) {
		t.Fatalf("r=RMax 时应恰好达标，实为 %.4f", m.Accuracy(12, 0.25))
	}
	if m.MeetsAccuracy(12, 0.2501) {
		t.Fatal("越过 RMax 仍达标，约束失效")
	}
}

func TestSaturatedToolsHaveNoFeasibleCut(t *testing.T) {
	// 12 是这套参数下最后一个有解的工具数；再多一个工具，
	// 「压到 40% 文档」与「留足辨识度」就无交集。
	m := Default()
	if _, _, ok := m.Range(12); !ok {
		t.Fatal("12 工具应有可行解")
	}
	lo, hi, ok := m.Range(13)
	if ok {
		t.Fatalf("13 工具不应有可行解：[%.3f, %.3f]", lo, hi)
	}
	if _, _, ok := m.Range(40); ok {
		t.Fatal("40 工具不应有可行解")
	}
}

func TestDescCutReachesTarget(t *testing.T) {
	m := Default()
	// r=0 时 12 工具吃掉 50%，文档只剩 30%，不达标。
	if m.MeetsDocShare(12, 0) {
		t.Fatal("r=0 不应满足文档占比目标")
	}
	// 恰好到 RMin 时达标。
	if !m.MeetsDocShare(12, 0.2) {
		t.Fatalf("r=RMin 时应达标，实为 %.3f", m.DocShare(12, 0.2))
	}
	if !m.Pass(12, 0.2) {
		t.Fatal("n=12 r=0.20 应同时满足预算与辨识度")
	}
}
