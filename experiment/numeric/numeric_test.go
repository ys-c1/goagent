package numeric

import "testing"

func TestChineseRoundTrip(t *testing.T) {
	cases := []int{0, 8, 10, 15, 45, 100, 128, 329, 500, 509, 599, 1000, 1500, 2600, 10000, 12000, 50000}
	for _, n := range cases {
		cn, err := FormatChinese(n)
		if err != nil {
			t.Fatalf("FormatChinese(%d): %v", n, err)
		}
		got, err := ParseChinese(cn)
		if err != nil {
			t.Fatalf("ParseChinese(%q): %v", cn, err)
		}
		if got != n {
			t.Errorf("round-trip %d -> %q -> %d", n, cn, got)
		}
	}
}

func TestParseChineseKnown(t *testing.T) {
	cases := map[string]int{
		"五百": 500, "五百零九": 509, "五百九十九": 599, "两千": 2000,
		"一万": 10000, "一万两千": 12000, "一百二十八": 128, "八": 8,
		"一千四百": 1400, "四百六十": 460,
	}
	for cn, want := range cases {
		got, err := ParseChinese(cn)
		if err != nil {
			t.Fatalf("ParseChinese(%q): %v", cn, err)
		}
		if got != want {
			t.Errorf("ParseChinese(%q)=%d want %d", cn, got, want)
		}
	}
}

func TestParseNumberDecimals(t *testing.T) {
	cases := map[string]float64{
		"四点七": 4.7, "4.6": 4.6, "四点五分": 0, // 带单位应失败
		"四点八": 4.8,
	}
	for s, want := range cases {
		got, err := ParseNumber(s)
		if s == "四点五分" {
			if err == nil {
				t.Errorf("ParseNumber(%q) 应失败，得到 %v", s, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("ParseNumber(%q)=(%v,%v) want %v", s, got, err, want)
		}
	}
}

func TestEdgeCaseExtraction(t *testing.T) {
	for _, p := range edgeCases() {
		rec := Extract(p)
		// 每个字段都应有判定结果或显式 missing，不允许静默丢失。
		if len(rec.Values)+len(rec.Missing) != 5 {
			t.Errorf("%s: 字段 accounting 不平 values=%d missing=%d",
				p.ID, len(rec.Values), len(rec.Missing))
		}
	}
}

// 干扰句必须被识别或导致错抽标记，而不是悄悄当成正确值。
func TestDistractorVisible(t *testing.T) {
	var found bool
	for _, p := range edgeCases() {
		if len(p.Distractors) == 0 {
			continue
		}
		rec := Extract(p)
		for _, e := range rec.Errors {
			if e.Kind == "distractor" || e.Kind == "misassign" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("没有任何干扰句被审计到，抽取器审计失效")
	}
}

func TestStructuredFilterExact(t *testing.T) {
	products := Generate(60, 42)
	conds := Conditions()
	records := map[string]ExtractedRecord{}
	for _, p := range products {
		records[p.ID] = Extract(p)
	}
	for _, cond := range conds {
		gold := BuildGold(products, cond)
		hits := RunGroups(products, cond, records, 20)
		got := map[string]bool{}
		for _, id := range hits[GroupC] {
			got[id] = true
		}
		if len(got) != len(gold.IDs) {
			t.Fatalf("条件 %s: C 组命中 %d 与金标 %d 不一致", cond.ID, len(got), len(gold.IDs))
		}
		for id := range gold.IDs {
			if !got[id] {
				t.Errorf("条件 %s: C 组漏召 %s", cond.ID, id)
			}
		}
	}
}

func TestParseCondition(t *testing.T) {
	conds := Conditions()
	for i, nl := range []string{
		"价格大于五百元的商品有哪些",
		"库存大于一百件并且月销量超过一万件的商品",
		"库存大于一百件并且月销量超过一万件，或者重量低于两千克且评分不低于四点五分的商品",
	} {
		pred, err := ParseCondition(nl)
		if err != nil {
			t.Fatalf("ParseCondition(%q): %v", nl, err)
		}
		if len(pred.Clauses) != len(conds[i].Pred.Clauses) {
			t.Errorf("条件 %s 解析子句数 %d want %d", conds[i].ID, len(pred.Clauses), len(conds[i].Pred.Clauses))
		}
	}
}

func TestDeterministicDataset(t *testing.T) {
	a := Generate(40, 7)
	b := Generate(40, 7)
	if len(a) != len(b) {
		t.Fatal("同种子长度不一致")
	}
	for i := range a {
		if a[i].Para != b[i].Para || a[i].Price != b[i].Price {
			t.Fatalf("同种子语料不确定: index %d", i)
		}
	}
}

func TestSpearman(t *testing.T) {
	if got := Spearman([]float64{1, 2, 3}, []float64{10, 20, 30}); got != 1.0 {
		t.Errorf("完全正相关 = %v want 1.0", got)
	}
	if got := Spearman([]float64{1, 2, 3}, []float64{30, 20, 10}); got != -1.0 {
		t.Errorf("完全负相关 = %v want -1.0", got)
	}
	// 并列名次：[10,10,30] 的秩为 [1.5,1.5,3]
	got := Spearman([]float64{1, 2, 3}, []float64{10, 10, 30})
	if got < 0.8 || got > 0.9 {
		t.Errorf("并列秩相关 = %v，预期约 0.866", got)
	}
}
