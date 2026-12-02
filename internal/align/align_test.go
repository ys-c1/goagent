package align

import (
	"math"
	"testing"
)

// TestCorpusShape 固化示例规模：八块、十二句、端点 3 与 12。
func TestCorpusShape(t *testing.T) {
	if len(Corpus) != ChunkCount || ChunkCount != 8 {
		t.Fatalf("示例片段应为 8 块，实为 %d", len(Corpus))
	}
	if len(SampleSentences) != 12 {
		t.Fatalf("示例句子应为 12 句，实为 %d", len(SampleSentences))
	}
	if Groups[0] != 3 || Groups[len(Groups)-1] != 12 || len(Groups) != 4 {
		t.Fatalf("四组句数应覆盖 3 与 12，实为 %v", Groups)
	}
}

// TestWholeMisalignFormula 证明整体挂引用时错位条数 = 句数 − 问题命中块的支撑句数。
// 本样例问题命中块 1 只支撑第 1 句，因此错位恒为 n−1，n≥2 时必然发生。
func TestWholeMisalignFormula(t *testing.T) {
	m := New()
	for n := 2; n <= 12; n++ {
		sents := Suffix(n)
		w := WholeResult(m.ix, Question, sents)
		support := GoldSupport(sents, w.Cites[0].Chunk)
		want := n - support
		if got := MisalignedCount(w, sents); got != want {
			t.Errorf("n=%d：整体引用错位 %d 条，公式给出 %d（支撑 %d 句）", n, got, want, support)
		}
		if want == 0 {
			t.Errorf("n=%d：答案跨多个片段时整体引用不应零错位", n)
		}
	}
}

// TestWholeRateMonotone 证明错位率与句数正相关：秩相关为 1，且严格递增。
func TestWholeRateMonotone(t *testing.T) {
	m := New()
	scan := m.Scan()
	ns, rates, _, _ := ScanRows(scan)
	if got := Spearman(ns, rates); math.Abs(got-1) > 1e-12 {
		t.Fatalf("Spearman(句数, 错位率)=%.6f，应为 1", got)
	}
	for i := 1; i < len(scan); i++ {
		if scan[i].Rate <= scan[i-1].Rate {
			t.Fatalf("错位率不随句数上升：n=%d %.4f -> n=%d %.4f",
				scan[i-1].N, scan[i-1].Rate, scan[i].N, scan[i].Rate)
		}
	}
	// 端点实测：3 句 2/3，12 句 11/12。
	if got := scan[1].Rate; math.Abs(got-2.0/3.0) > 1e-12 { // n=3
		t.Errorf("n=3 错位率 %.6f，应为 2/3", got)
	}
	last := scan[len(scan)-1]
	if math.Abs(last.Rate-11.0/12.0) > 1e-12 {
		t.Errorf("n=12 错位率 %.6f，应为 11/12", last.Rate)
	}
	// 错位条数 = n − 1（问题命中块只支撑第 1 句），故错位率 = 1 − 1/n。
	for _, c := range scan {
		if c.Mis != c.N-1 {
			t.Errorf("n=%d：错位 %d 条，应为 n−1=%d", c.N, c.Mis, c.N-1)
		}
	}
}

// TestWholeLowerBound 是更强的下界：任何单一全局引用，错位条数至少 n − max_j 支撑句数。
func TestWholeLowerBound(t *testing.T) {
	for _, n := range Groups {
		sents := Suffix(n)
		best := n - MaxGoldSupport(sents)
		actual := MisalignedCount(WholeResult(New().ix, Question, sents), sents)
		if actual < best {
			t.Errorf("n=%d：整体错位 %d 条，低于下界 %d", n, actual, best)
		}
	}
}

// TestPerSentenceFixes 证明按句对齐能修正：四组错位为 0，六条条件全部满足。
func TestPerSentenceFixes(t *testing.T) {
	m := New()
	for _, n := range Groups {
		sents := Suffix(n)
		p := PerSentenceAlignedResult(m.ix, sents)
		if mis := Misaligned(p, sents); len(mis) != 0 {
			t.Errorf("n=%d：按句引用仍有错位 %v", n, mis)
		}
		if failed := FailedConditionIDs(Check(m.ix, p, sents)); len(failed) != 0 {
			t.Errorf("n=%d：按句引用未满足条件 %v", n, failed)
		}
		if !CheckAlignment(m.ix, p, sents) {
			t.Errorf("n=%d：按句引用未通过全量对齐检查", n)
		}
	}
}

// TestUnsupportedSentenceMustBeWithheld 证明「第二句没依据」时正确做法是弃引：
// 按句检索但不做 R4 会把头号片段硬挂上去（错位），做完 R4 后该句没有引用。
func TestUnsupportedSentenceMustBeWithheld(t *testing.T) {
	m := New()
	sents := Suffix(12)
	raw := PerSentenceResult(m.ix, sents)
	aligned := PerSentenceAlignedResult(m.ix, sents)
	last := 12
	if sents[last-1].Gold != 0 {
		t.Fatalf("第 %d 句应为无依据句", last)
	}
	var rawCite, alignedCite = -1, -1
	for _, c := range raw.Cites {
		if c.Sentence == last {
			rawCite = c.Chunk
		}
	}
	for _, c := range aligned.Cites {
		if c.Sentence == last {
			alignedCite = c.Chunk
		}
	}
	if rawCite == 0 {
		t.Fatalf("无 R4 时应把头号片段挂上去，实际未引用")
	}
	if alignedCite != 0 {
		t.Fatalf("做完 R4 后无依据句应弃引，实际引用了块 %d", alignedCite)
	}
	if got := MisalignedCount(aligned, sents); got != 0 {
		t.Fatalf("按句对齐后仍有 %d 条错位", got)
	}
	if got := FailedConditionIDs(Check(m.ix, aligned, sents)); len(got) != 0 {
		t.Fatalf("按句对齐后未满足条件 %v", got)
	}
}

// TestPerSentenceCallsLinear 证明逐句检索的调用次数随句数线性上升。
func TestPerSentenceCallsLinear(t *testing.T) {
	m := New()
	scan := m.Scan()
	ns, _, perCalls, wholeCalls := ScanRows(scan)
	slope, intercept := LinearFit(ns, perCalls)
	if math.Abs(slope-1) > 1e-12 || math.Abs(intercept) > 1e-12 {
		t.Fatalf("逐句调用拟合为 %.6fx%+.6f，应为 y=x", slope, intercept)
	}
	for _, c := range scan {
		if c.PerCalls != c.N {
			t.Errorf("n=%d：逐句调用 %d 次，应等于句数", c.N, c.PerCalls)
		}
		if c.Calls != 1 {
			t.Errorf("n=%d：整体引用应只调用 1 次，实为 %d", c.N, c.Calls)
		}
	}
	var total int
	for _, c := range wholeCalls {
		total += int(c)
	}
	if total != len(scan) { // n=2..12 每个句数一次
		t.Errorf("扫描中整体引用共 %d 次，应为 %d 次", total, len(scan))
	}
	if sum(perCalls) != 77 { // 2+3+…+12
		t.Errorf("扫描中逐句调用共 %v 次，应为 77", sum(perCalls))
	}
	m2 := New()
	var w, p int
	for _, n := range Groups {
		r := m2.RunGroup(n)
		w += r.Whole.Calls
		p += r.Per.Calls
	}
	if w != len(Groups) || p != 30 { // 3+6+9+12
		t.Errorf("四组整体/逐句调用为 %d/%d，应为 4/30", w, p)
	}
}

func sum(xs []float64) float64 {
	var s float64
	for _, x := range xs {
		s += x
	}
	return s
}

// TestConditionsMatchRules 证明条件数等于句—片段对应规则数，且一一对应。
func TestConditionsMatchRules(t *testing.T) {
	conds := Conditions()
	if len(conds) != len(Rules) {
		t.Fatalf("条件 %d 条，规则 %d 条", len(conds), len(Rules))
	}
	if len(Rules) != 6 {
		t.Fatalf("规则应为 6 条，实为 %d", len(Rules))
	}
	for i, c := range conds {
		if c.Rule != Rules[i].ID {
			t.Errorf("条件 %s 绑定规则 %s，应为 %s", c.ID, c.Rule, Rules[i].ID)
		}
	}
}

// TestWholeFailsExpectedConditions 固化整体引用未满足的条件集合。
func TestWholeFailsExpectedConditions(t *testing.T) {
	m := New()
	want := "C2,C3,C4,C6"
	for _, n := range Groups {
		sents := Suffix(n)
		got := FailedConditionIDs(Check(m.ix, WholeResult(m.ix, Question, sents), sents))
		if join(got) != want {
			t.Errorf("n=%d：整体引用未满足 %v，期望 [C2 C3 C4 C6]", n, got)
		}
	}
}

func join(xs []string) string {
	out := ""
	for i, x := range xs {
		if i > 0 {
			out += ","
		}
		out += x
	}
	return out
}

// TestSpotReview 固化抽检规则：样本 ≤ 4、覆盖首末句，且
// 对「整体引用」与「按句对齐」两种结果都复核一遍。
func TestSpotReview(t *testing.T) {
	m := New()
	for _, n := range Groups {
		sents := Suffix(n)
		sample := SpotSample(sents)
		if len(sample) == 0 || len(sample) > 4 {
			t.Fatalf("n=%d：抽检样本 %v，应为 1~4 句", n, sample)
		}
		if sample[0] != 1 || sample[len(sample)-1] != n {
			t.Errorf("n=%d：抽检未覆盖首末句 %v", n, sample)
		}
		for _, res := range []Result{WholeResult(m.ix, Question, sents), PerSentenceAlignedResult(m.ix, sents)} {
			reviews, mis := SpotReview(res, sents, sample)
			misaligned := Misaligned(res, sents)
			want := 0
			for _, no := range sample {
				if contains(misaligned, no) {
					want++
				}
			}
			if mis != want {
				t.Errorf("%s n=%d：抽检错位 %d，全量口径给出 %d", res.Mode, n, mis, want)
			}
			for _, rv := range reviews {
				// 证据判定依据「引用片段里有没有实词」，不直接看金标；
				// 它必须与金标口径一致，否则说明复核口径本身不可用。
				if !rv.Agrees {
					t.Errorf("%s n=%d 句%d：证据复核判 %s，与金标块 %d 不一致",
						res.Mode, n, rv.Sentence, rv.Verdict, rv.Gold)
				}
				if rv.Verdict == "错位" && rv.Missing == "" {
					t.Errorf("%s n=%d 句%d：错位复核未给出缺失证据词", res.Mode, n, rv.Sentence)
				}
				if rv.Verdict == "支持" && rv.Missing != "" {
					t.Errorf("%s n=%d 句%d：对齐句不应有缺失词", res.Mode, n, rv.Sentence)
				}
				if rv.Cited == 0 && rv.Verdict == "正确弃引" && rv.Missing == "" {
					t.Errorf("%s n=%d 句%d：弃引复核未给出缺失证据词", res.Mode, n, rv.Sentence)
				}
			}
		}
	}
}

func contains(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// TestDeviationIsSamplingGap 固化「占比偏差」的口径：全量错位率 − 抽检错位率。
func TestDeviationIsSamplingGap(t *testing.T) {
	m := New()
	for _, n := range Groups {
		r := m.RunGroup(n)
		want := (Rate(len(r.WholeMis), r.N) - Rate(r.WholeRevMis, len(r.Sample))) * 100
		if math.Abs(r.WholeDevPP-want) > 1e-12 {
			t.Errorf("n=%d：占比偏差 %.4f，应为 %.4f", n, r.WholeDevPP, want)
		}
	}
}
