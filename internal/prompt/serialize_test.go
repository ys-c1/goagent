package prompt

import (
	"strings"
	"testing"
)

func sampleTable(t *testing.T) Table {
	t.Helper()
	w := []string{"计费", "租户", "限流", "超限", "重试", "幂等"}
	tb, err := TableForShape(w, Shape{Rows: 3, Cols: 2})
	if err != nil {
		t.Fatal(err)
	}
	return tb
}

func TestSerializeShapes(t *testing.T) {
	tb := sampleTable(t)
	cases := map[Scheme]string{
		SchemeFlat:    "计费租户限流超限重试幂等",
		SchemeTab:     "计费\t租户\n限流\t超限\n重试\t幂等",
		SchemePipe:    "计费 | 租户\n限流 | 超限\n重试 | 幂等",
		SchemeBracket: "[计费][租户]\n[限流][超限]\n[重试][幂等]",
		SchemeLabeled: "r1c1=计费; r1c2=租户\nr2c1=限流; r2c2=超限\nr3c1=重试; r3c2=幂等",
		SchemeDims:    "3x2: 计费租户限流超限重试幂等",
		SchemeJSON:    `[["计费","租户"],["限流","超限"],["重试","幂等"]]`,
	}
	for s, want := range cases {
		got, err := tb.Serialize(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if got != want {
			t.Errorf("%s:\n got %q\nwant %q", s, got, want)
		}
	}
}

func TestBoundaryCountMatchesRepresentations(t *testing.T) {
	if len(BoundarySchemes) != len(BoundaryRepresentations) {
		t.Fatalf("方案数 %d 与边界表示法数 %d 不等", len(BoundarySchemes), len(BoundaryRepresentations))
	}
	if len(AllSchemes) != len(BoundarySchemes)+1 {
		t.Fatalf("方案全集应为 1 个基线 + %d 个有边界方案，实为 %d", len(BoundarySchemes), len(AllSchemes))
	}
	seen := map[Scheme]bool{}
	for _, r := range BoundaryRepresentations {
		if seen[r.Scheme] {
			t.Fatalf("表示法 %s 与其它表示法共用方案 %s", r.ID, r.Scheme)
		}
		seen[r.Scheme] = true
	}
	for _, s := range BoundarySchemes {
		if !seen[s] {
			t.Fatalf("方案 %s 没有对应的边界表示法", s)
		}
	}
}

func TestEveryBoundarySchemeMarksRowsAndCols(t *testing.T) {
	tb := sampleTable(t)
	for _, s := range BoundarySchemes {
		out, err := tb.Serialize(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if s == SchemeDims {
			// 维度方案只声明总维度，依靠行优先规则隐式确定行列。
			if !strings.HasPrefix(out, "3x2: ") {
				t.Errorf("dims 缺少维度表头：%q", out)
			}
			continue
		}
		if s == SchemeJSON {
			// 结构化语法用嵌套方括号标记行，不依赖换行。
			if !strings.Contains(out, "],[") {
				t.Errorf("json 未标记行边界：%q", out)
			}
			continue
		}
		if !strings.Contains(out, "\n") {
			t.Errorf("%s 未标记行边界：%q", s, out)
		}
		line := strings.SplitN(out, "\n", 2)[0]
		if !strings.ContainsAny(line, "\t|[]") && !strings.Contains(line, "=") {
			t.Errorf("%s 未标记列边界：%q", s, line)
		}
	}
}

func TestFlatKeepsNoBoundary(t *testing.T) {
	tb := sampleTable(t)
	out, _ := tb.Serialize(SchemeFlat)
	if strings.ContainsAny(out, "\n\t|[]") {
		t.Fatalf("基线不应含边界标记：%q", out)
	}
}

func TestOverheadIsPositiveForBoundarySchemes(t *testing.T) {
	tb := sampleTable(t)
	base, err := tb.OverheadTokens(SchemeFlat)
	if err != nil {
		t.Fatal(err)
	}
	if base < 0 {
		t.Fatalf("基线开销不应为负：%d", base)
	}
	for _, s := range BoundarySchemes {
		o, err := tb.OverheadTokens(s)
		if err != nil {
			t.Fatal(err)
		}
		if o <= base {
			t.Errorf("%s 的边界开销 %d 不应小于等于基线的 %d", s, o, base)
		}
	}
}

func TestBudgetCapacityDecreasesWithBoundaries(t *testing.T) {
	tb := sampleTable(t)
	budget := 40
	flat := tb.Budget(SchemeFlat, budget)
	for _, s := range BoundarySchemes {
		bl := tb.Budget(s, budget)
		if bl.PerChunkTokens <= flat.PerChunkTokens {
			t.Errorf("%s 单块 %d 应大于基线 %d", s, bl.PerChunkTokens, flat.PerChunkTokens)
		}
		if bl.MaxChunks > flat.MaxChunks {
			t.Errorf("%s 容量 %d 不应超过基线 %d", s, bl.MaxChunks, flat.MaxChunks)
		}
		if bl.SeparatorShare <= 0 || bl.SeparatorShare >= 1 {
			t.Errorf("%s 分隔占比异常：%v", s, bl.SeparatorShare)
		}
	}
}

func TestShapeValidation(t *testing.T) {
	bad := Table{Rows: [][]string{{"a", "b"}, {"c"}}}
	if _, _, err := bad.Shape(); err == nil {
		t.Fatal("非矩形表应报错")
	}
	if _, err := (Table{}).Serialize(SchemePipe); err == nil {
		t.Fatal("空表应报错")
	}
}
