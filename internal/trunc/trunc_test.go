package trunc

import (
	"strings"
	"testing"
)

// 与 eval/truncation/trunc_core.py 完全同构的六字段等宽 ASCII 块夹具常量。
const (
	goBlockW   = 68
	goHeadLen  = 35
	goValueSlot = 30
)

// goBlock 复刻 Python _block_head + 值槽 + 后缀的单行布局。
func goBlock(key, value string) string {
	head := `{"field": "` + padRight(key, 11) + `", "value": "`
	if len(head) != goHeadLen {
		panic("head length drift")
	}
	if len(value) > goValueSlot {
		panic("value too wide")
	}
	line := head + padRight(value, goValueSlot) + "\"}\n"
	if len(line) != goBlockW {
		panic("block width drift")
	}
	return line
}

func padRight(s string, w int) string {
	if len(s) >= w {
		return s[:w]
	}
	return s + strings.Repeat(" ", w-len(s))
}

type goField struct {
	key, value string
}

// sixFieldFixture 构造与 Python generate_records 同构的文本，返回全文与字段跨度
// （块 [blockStart,blockEnd)，有效值 [valueStart,valueEnd)）。
func sixFieldFixture(t *testing.T) (string, []Span) {
	t.Helper()
	defs := []goField{
		{"order_id", "ORD-4781886026"},
		{"customer_id", "CUS-16001331"},
		{"amount", "23019.39"},
		{"currency", "EUR"},
		{"status", "SHIPPED"},
		{"created_at", "2026-01-02T03:04:05Z"},
	}
	var b strings.Builder
	spans := make([]Span, 0, len(defs))
	for _, d := range defs {
		blockStart := len(b.String())
		b.WriteString(goBlock(d.key, d.value))
		blockEnd := len(b.String())
		// Span 语义与 Python 对齐：Start/End 这里存"有效值"跨度，供三态判定；
		// 块边界另用 blockStart/blockEnd 校验。
		valueStart := blockStart + goHeadLen
		valueEnd := valueStart + len(d.value)
		if blockEnd-blockStart != goBlockW {
			t.Fatalf("block width %d want %d", blockEnd-blockStart, goBlockW)
		}
		spans = append(spans, Span{Field: d.key, Start: valueStart, End: valueEnd})
	}
	return b.String(), spans
}

func TestCutRatios(t *testing.T) {
	full, spans := sixFieldFixture(t)
	total := len(full)

	// 期望值三态（按有效值跨度），与 Python test_cut_geometry_matches_design 一致。
	cases := []struct {
		ratio       float64
		wantStates  map[string]FieldState
		wantRefetch []string
	}{
		{0.25, map[string]FieldState{
			"order_id": StateComplete, "customer_id": StateMissing,
			"amount": StateMissing, "currency": StateMissing,
			"status": StateMissing, "created_at": StateMissing},
			[]string{"customer_id", "amount", "currency", "status", "created_at"}},
		{0.5, map[string]FieldState{
			"order_id": StateComplete, "customer_id": StateComplete,
			"amount": StateComplete, "currency": StateMissing,
			"status": StateMissing, "created_at": StateMissing},
			[]string{"currency", "status", "created_at"}},
		{0.8, map[string]FieldState{
			"order_id": StateComplete, "customer_id": StateComplete,
			"amount": StateComplete, "currency": StateComplete,
			"status": StateComplete, "created_at": StateMissing},
			[]string{"created_at"}},
		{0.95, map[string]FieldState{
			"order_id": StateComplete, "customer_id": StateComplete,
			"amount": StateComplete, "currency": StateComplete,
			"status": StateComplete, "created_at": StatePartial},
			[]string{"created_at"}},
	}
	for _, c := range cases {
		cut, err := Cut(full, c.ratio)
		if err != nil {
			t.Fatalf("ratio %.2f: %v", c.ratio, err)
		}
		if cut <= 0 || cut >= total {
			t.Fatalf("ratio %.2f: cut=%d not in (0,%d)", c.ratio, cut, total)
		}
		got := States(spans, cut)
		for k, want := range c.wantStates {
			if got[k] != want {
				t.Errorf("ratio %.2f field %s: got %s want %s", c.ratio, k, got[k], want)
			}
		}
		gotRefetch := RequiredRefetch(spans, cut)
		if strings.Join(gotRefetch, ",") != strings.Join(c.wantRefetch, ",") {
			t.Errorf("ratio %.2f refetch: got %v want %v", c.ratio, gotRefetch, c.wantRefetch)
		}
	}
}

func TestCutZeroReturnsFull(t *testing.T) {
	full, _ := sixFieldFixture(t)
	cut, err := Cut(full, 0)
	if err != nil {
		t.Fatal(err)
	}
	if cut != len([]rune(full)) {
		t.Fatalf("cut=%d want %d", cut, len([]rune(full)))
	}
	marked, _, err := Mark(full, 0)
	if err != nil || marked != full {
		t.Fatalf("ratio=0 must return original text, err=%v", err)
	}
}

func TestCutRejectsBadRatio(t *testing.T) {
	if _, err := Cut("abc", -0.1); err == nil {
		t.Fatal("negative ratio must error")
	}
	if _, err := Cut("abc", 1.1); err == nil {
		t.Fatal("ratio >1 must error")
	}
}

func TestMarkerRoundTrip(t *testing.T) {
	full, spans := sixFieldFixture(t)
	marked, cut, err := Mark(full, 0.95)
	if err != nil {
		t.Fatal(err)
	}
	if !HasMarker(marked) {
		t.Fatal("marked text must contain marker prefix")
	}
	info, ok := ParseMarker(marked)
	if !ok {
		t.Fatal("marker must parse back")
	}
	if info.Cut != cut || info.Total != len([]rune(full)) {
		t.Fatalf("parse got %+v, want cut=%d total=%d", info, cut, len([]rune(full)))
	}
	if _, ok := ParseMarker(full); ok {
		t.Fatal("unmarked text must not parse")
	}
	// 标记必须与 Python 侧模板逐字一致（英文措辞）。
	markerOnly := Marker(cut, len([]rune(full)))
	if !strings.Contains(markerOnly, "tool result truncated at char") ||
		!strings.Contains(markerOnly, "missing fields must be re-fetched") {
		t.Fatal("marker wording drift from trunc_core.py")
	}
	// 标记只陈述事实，不替模型列字段（检查标记串本身，不含被截断的前缀）。
	if strings.Contains(markerOnly, "created_at") || strings.Contains(markerOnly, "refetch") {
		t.Fatal("marker must not enumerate missing fields")
	}
	// 重取集合仍由跨度机械算出，且与标记共存。
	got := RequiredRefetch(spans, cut)
	if strings.Join(got, ",") != "created_at" {
		t.Fatalf("refetch got %v", got)
	}
}

func TestMarkedPrefixEqualsOriginalPrefix(t *testing.T) {
	full, _ := sixFieldFixture(t)
	marked, cut, err := Mark(full, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	r := []rune(full)
	if !strings.HasPrefix(marked, string(r[:cut])) {
		t.Fatal("marked text must keep the exact truncated prefix")
	}
}

func TestBuildPlanBundlesMarkerAndRefetch(t *testing.T) {
	full, spans := sixFieldFixture(t)
	plan, err := BuildPlan(full, spans, 0.95)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Truncated {
		t.Fatal("0.95 must be truncated")
	}
	if !HasMarker(plan.Text) {
		t.Fatal("plan text must carry marker")
	}
	if strings.Join(plan.Refetch, ",") != "created_at" {
		t.Fatalf("refetch got %v", plan.Refetch)
	}
	if plan.States["created_at"] != StatePartial {
		t.Fatalf("created_at state=%s want partial", plan.States["created_at"])
	}
	// 不截断时：原文、无标记、空重取集合。
	fullPlan, err := BuildPlan(full, spans, 0)
	if err != nil {
		t.Fatal(err)
	}
	if fullPlan.Truncated || fullPlan.Text != full || len(fullPlan.Refetch) != 0 {
		t.Fatalf("ratio=0 plan wrong: %+v", fullPlan)
	}
}
