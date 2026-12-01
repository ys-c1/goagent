package report_test

import (
	"strings"
	"testing"

	"goagent/internal/cacheplan"
	"goagent/internal/report"
)

func sample(t *testing.T) []cacheplan.Result {
	t.Helper()
	chunks := []cacheplan.Chunk{
		{No: 1, Text: "a", Citations: 2},
		{No: 2, Text: "b", Citations: 8},
		{No: 3, Text: "c", Citations: 1},
		{No: 4, Text: "d", Citations: 3},
	}
	m, err := cacheplan.New(chunks, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	var rs []cacheplan.Result
	for _, o := range []cacheplan.Order{cacheplan.OrderDoc, cacheplan.OrderHeat} {
		for _, p := range []int{1, 2} {
			r, err := m.Analyze(o, p)
			if err != nil {
				t.Fatal(err)
			}
			rs = append(rs, r)
		}
	}
	return rs
}

func TestTableHasThreeColumns(t *testing.T) {
	out := report.Table([]cacheplan.Chunk{{No: 1, Text: "计费入口", Citations: 2}})
	for _, h := range []string{"块号", "块文本", "被引用次数"} {
		if !strings.Contains(out, h) {
			t.Fatalf("表头缺列 %q：\n%s", h, out)
		}
	}
	if !strings.Contains(out, "计费入口") || !strings.Contains(out, "| 2") {
		t.Fatalf("行内容缺失：\n%s", out)
	}
}

func TestSplitsIncludeOnlineRow(t *testing.T) {
	rs := sample(t)
	out := report.Splits(cacheplan.Result{Order: cacheplan.OrderDyn, Coverage: 4, Recall: 0.5}, rs)
	if !strings.Contains(out, "线上动态序") {
		t.Fatalf("缺线上基线行：\n%s", out)
	}
	for _, r := range rs {
		if !strings.Contains(out, r.Order.Label()) {
			t.Fatalf("缺切分行 %s：\n%s", r.Order.Label(), out)
		}
	}
}

func TestShortfallsNameSplitAndGap(t *testing.T) {
	rs := sample(t)
	out := report.Shortfalls(rs, cacheplan.ReuseFloor)
	if !strings.Contains(out, "P=") {
		t.Fatalf("短板行应写出切分：\n%s", out)
	}
	if !strings.Contains(out, "%") || !strings.Contains(out, "差值") {
		t.Fatalf("短板行应写出复用率与差值：\n%s", out)
	}
}

func TestFeasibleBinder(t *testing.T) {
	if got := report.Feasible(12, 6, 5, nil); !strings.Contains(got, "前缀上限") {
		t.Fatalf("前缀上限应压住集合：%s", got)
	}
	if got := report.Feasible(12, 6, 20, nil); !strings.Contains(got, "容量 K") {
		t.Fatalf("容量应压住集合：%s", got)
	}
}
