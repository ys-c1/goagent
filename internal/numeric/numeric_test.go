package numeric

import (
	"math/big"
	"testing"
)

func rat(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		panic("bad rat: " + s)
	}
	return r
}

func TestParseSurfaceForms(t *testing.T) {
	cases := []struct {
		in   string
		want *big.Rat
	}{
		{"两成", rat("2/10")},
		{"百分之十八", rat("18/100")},
		{"18%", rat("18/100")},
		{"0.18", rat("18/100")},
		{"三", rat("3")},
		{"十五", rat("15")},
		{"3%", rat("3/100")},
		{"百分之三", rat("3/100")},
		{"0.03", rat("3/100")},
		{"十分之三", rat("3/10")},
		{"十二分之五", rat("5/12")},
	}
	for _, c := range cases {
		got, ok := Parse(c.in)
		if !ok {
			t.Fatalf("%q 解析失败", c.in)
		}
		if got.Cmp(c.want) != 0 {
			t.Fatalf("%q = %v，期望 %v", c.in, got, c.want)
		}
	}
	if _, ok := Parse("abc"); ok {
		t.Fatal("非数值不应解析成功")
	}
}

func TestOpeningExampleConflicts(t *testing.T) {
	// 题面：正文说“增长两成”，表格写“百分之十八”。
	full := "增长两成。\n\n| 指标 | 增长 |\n| --- | --- |\n| 值 | 18% |\n"
	rep := Analyze(full, DefaultFields())
	if len(rep.Conflicts) != 1 {
		t.Fatalf("应有 1 条分叉，实为 %d：%+v", len(rep.Conflicts), rep.Conflicts)
	}
	c := rep.Conflicts[0]
	if c.Field != "增长" {
		t.Fatalf("字段错：%s", c.Field)
	}
	if c.Count != 2 {
		t.Fatalf("数值个数错：%d", c.Count)
	}
	if c.DeltaPct < 9.99 || c.DeltaPct > 10.01 {
		t.Fatalf("相对偏差错：%.4f", c.DeltaPct)
	}
	if c.DeltaPts < 1.99 || c.DeltaPts > 2.01 {
		t.Fatalf("百分点差错：%.4f", c.DeltaPts)
	}
}

func TestEquivalentFormatsDoNotConflict(t *testing.T) {
	full := "增长 0.18。\n\n| 指标 | 增长 |\n| --- | --- |\n| 值 | 百分之十八 |\n"
	rep := Analyze(full, DefaultFields())
	if len(rep.Conflicts) != 0 {
		t.Fatalf("等价写法不应判为分叉：%+v", rep.Conflicts)
	}
}

func TestWithinSectionConflict(t *testing.T) {
	full := "增长 3%，随后又说增长 15%。\n\n| 指标 | 增长 |\n| --- | --- |\n| 值 | 3% |\n"
	rep := Analyze(full, DefaultFields())
	if len(rep.Conflicts) != 1 {
		t.Fatalf("正文内部矛盾也应为分叉，实为 %d", len(rep.Conflicts))
	}
}

func TestSingleSectionFieldsCannotConflict(t *testing.T) {
	f := append(DefaultFields(), Field{Name: "毛利", Aliases: []string{"毛利率", "毛利"}})
	// 毛利只出现在正文，不参与跨段校验。
	full := "增长 3%。毛利 40%。\n\n| 指标 | 增长 |\n| --- | --- |\n| 值 | 3% |\n"
	rep := Analyze(full, f)
	if len(rep.Conflicts) != 0 {
		t.Fatalf("单段字段不应产生分叉：%+v", rep.Conflicts)
	}
}

func TestReusedFieldsEqualsCrossSectionSet(t *testing.T) {
	probeBody := "增长 3%。份额 3%。留存 3%。超时 3%。毛利率 40%。\n\n" +
		"| 项目 | 增长 | 份额 | 留存 | 超时 | 客单价 |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 值 | 3% | 3% | 3% | 3% | 88 |\n"
	probe := Split(probeBody)
	cands := append(DefaultFields(),
		Field{Name: "毛利率", Aliases: []string{"毛利率"}},
		Field{Name: "客单价", Aliases: []string{"客单价"}},
	)
	got := ReusedFields([]Answer{probe}, cands)
	want := []string{"增长", "份额", "留存", "超时"}
	if len(got) != len(want) {
		t.Fatalf("跨段字段数错：got %d want %d（%v）", len(got), len(want), got)
	}
	for i, f := range got {
		if f.Name != want[i] {
			t.Fatalf("第 %d 个字段错：got %s want %s", i, f.Name, want[i])
		}
	}
	// 毛利率只在正文、客单价只在表格，各缺一段，故不入集合。
	for i := len(DefaultFields()); i < len(cands); i++ {
		f := cands[i]
		if Hits(probeBody, f, Body) && Hits(probeBody, f, Table) {
			t.Fatalf("%s 不应同时出现在两段", f.Name)
		}
	}
}
