package retrieve

import (
	"math"
	"testing"

	"goagent/internal/model"
)

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

func TestNormalizeMinMax(t *testing.T) {
	got := NormalizeMinMax([]float64{0, 2, 4})
	want := []float64{0, 0.5, 1}
	for i := range want {
		if !approx(got[i], want[i]) {
			t.Fatalf("NormalizeMinMax = %v, want %v", got, want)
		}
	}
	// 全相等（无命中）-> 全 0，不产生 NaN
	if got := NormalizeMinMax([]float64{3, 3, 3}); len(got) != 3 || got[0] != 0 || got[1] != 0 || got[2] != 0 {
		t.Fatalf("constant input should map to zeros, got %v", got)
	}
	if got := NormalizeMinMax(nil); len(got) != 0 {
		t.Fatalf("empty input should return empty, got %v", got)
	}
}

func TestFuseNormalizedIsScaleInvariant(t *testing.T) {
	kw := []float64{0, 12, 24}   // BM25 式大尺度
	vec := []float64{0.1, 0.5, 0.8} // 余弦式小尺度
	a, err := FuseNormalized(kw, vec, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	// 关键词路整体放大 100 倍（量纲差异），min-max 后融合结果必须不变
	b, err := FuseNormalized([]float64{0, 1200, 2400}, vec, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	for i := range a {
		if !approx(a[i], b[i]) {
			t.Fatalf("fusion not scale invariant: %v vs %v", a, b)
		}
	}
	// 端点权重：alpha=1 即关键词归一序，alpha=0 即向量归一序
	fk, _ := FuseNormalized(kw, vec, 1)
	kn := NormalizeMinMax(kw)
	for i := range kw {
		if !approx(fk[i], kn[i]) {
			t.Fatalf("alpha=1 should equal normalized keyword, got %v vs %v", fk, kn)
		}
	}
	fv, _ := FuseNormalized(kw, vec, 0)
	vn := NormalizeMinMax(vec)
	for i := range vec {
		if !approx(fv[i], vn[i]) {
			t.Fatalf("alpha=0 should equal normalized vector, got %v vs %v", fv, vn)
		}
	}
	if _, err := FuseNormalized(kw, []float64{1}, 0.5); err == nil {
		t.Fatal("length mismatch should error")
	}
	if _, err := FuseNormalized(kw, vec, 1.2); err == nil {
		t.Fatal("alpha out of range should error")
	}
}

// TestRerankHybridFixesScaleDominance 复现研究中的退化场景：
// BM25 极差 40、余弦极差 0.7。原始分 5:5 相加时 BM25 单路主导
// （A 的原始融合分 20.05 远高于 C 的 10.25）；归一化 5:5 后
// 两路都起作用，双高分的 C 排第一，A/B 并列居中。
func TestRerankHybridFixesScaleDominance(t *testing.T) {
	hits := []model.Hit{
		{Chunk: model.Chunk{ID: "A"}, BM25: 40, Vector: 0.10}, // 词面极强、语义弱
		{Chunk: model.Chunk{ID: "B"}, BM25: 0, Vector: 0.80},  // 词面无命中、语义强
		{Chunk: model.Chunk{ID: "C"}, BM25: 20, Vector: 0.50}, // 两路中等偏强
	}
	// 对照组：旧的原始分直接 5:5 加权（模拟未归一的错误融合）
	raw := make([]float64, len(hits))
	for i, h := range hits {
		raw[i] = 0.5*h.BM25 + 0.5*h.Vector
	}
	if !(raw[0] > raw[2] && raw[2] > raw[1]) {
		t.Fatalf("precondition: raw fusion should be BM25-dominated, raw=%v", raw)
	}
	got, err := RerankHybrid(hits, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Chunk.ID != "C" {
		t.Fatalf("normalized fusion should rank dual-strong C first, order=%s,%s,%s",
			got[0].Chunk.ID, got[1].Chunk.ID, got[2].Chunk.ID)
	}
	// A、B 归一后融合分均为 0.5，稳定排序保持 A 在 B 前
	if got[1].Chunk.ID != "A" || got[2].Chunk.ID != "B" {
		t.Fatalf("tie order should stay stable, got %s,%s", got[1].Chunk.ID, got[2].Chunk.ID)
	}
}

// TestTermsTokenizerParity 锁定 Python 研究脚本逐行移植的分词语义。
func TestTermsTokenizerParity(t *testing.T) {
	cases := map[string][]string{
		"混合检索":          {"混合", "合检", "检索"},
		"苹果新款手机":       {"苹果", "果新", "新款", "款手", "手机"},
		"BM25 k1":         {"bm25", "k1"},
		"b=0 时":          {"b=0", "时"},
		"怎么设置？":         {"怎么", "么设", "设置"},
		"a":               {},    // 单个拉丁字符不满足长度 >=2，不产出词
		"中":              {"中"},  // 单个 CJK 字成段保留单字
	}
	for in, want := range cases {
		got := terms(in)
		if len(got) != len(want) {
			t.Fatalf("terms(%q)=%v, want %v", in, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("terms(%q)[%d]=%q, want %q (full=%v)", in, i, got[i], want[i], got)
			}
		}
	}
}
