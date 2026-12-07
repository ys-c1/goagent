package excerpt

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"goagent/internal/chunk"
	"goagent/internal/model"
)

// body 生成一篇长文，每段有唯一编号，便于断言"第几段"落在哪里。
func body(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "第%d段：这一段是源文的一部分，用来核对分段编号与回查定位。", i)
	}
	return b.String()
}

func mustBuild(t *testing.T, src string, p Policy) model.Exsource {
	t.Helper()
	e, err := Build("kb", src, p)
	if err != nil {
		t.Fatalf("Build 失败：%v", err)
	}
	if err := Verify(src, e); err != nil {
		t.Fatalf("Verify 失败：%v", err)
	}
	return e
}

// 预算硬约束：任何预算下渲染结果都不超预算。
func TestRenderNeverExceedsBudget(t *testing.T) {
	src := body(200)
	for _, budget := range []int{100, 140, 240, 400, 900} {
		e, err := Build("kb", src, Policy{Budget: budget, SegmentRunes: 100, ShortSegs: 2, LongSegs: 3})
		if err != nil {
			t.Fatalf("budget=%d 连摘要头都应放得下：%v", budget, err)
		}
		if err := Verify(src, e); err != nil {
			t.Fatal(err)
		}
		got := chunk.EstimateTokens(Render(e))
		if got > budget {
			t.Fatalf("budget=%d 渲染 %d token 超限", budget, got)
		}
	}
}

// 预算太小连摘要头都放不下时必须报错，不能静默返回整页。
func TestBudgetTooSmallFails(t *testing.T) {
	_, err := Build("kb", body(50), Policy{Budget: 5})
	if err == nil || !errors.Is(err, model.ErrTooLarge) {
		t.Fatalf("应返回 ErrTooLarge，实为 %v", err)
	}
}

// 摘要是源文的逐字前缀切片：摘出来的每个字都能在源文同位置找到。
func TestExcerptIsVerbatimPrefix(t *testing.T) {
	src := body(30)
	e := mustBuild(t, src, Policy{Budget: 200, SegmentRunes: 50})
	if !strings.HasPrefix(src, e.Excerpt) {
		t.Fatal("摘要不是源文前缀")
	}
	if e.OmittedRunes != len([]rune(src))-len([]rune(e.Excerpt)) {
		t.Fatalf("省略字数不符：%d", e.OmittedRunes)
	}
}

// 分段编号从 1 起稳定；保留段数与短文字段配置一致。
func TestShortDocKeepsConfiguredSegments(t *testing.T) {
	src := body(4) // 约 140 字，远短于默认长文阈值
	// 每句约 31 字，20 字一段时第 4 句落在第 6 段（末段可能不满）。
	e := mustBuild(t, src, Policy{SegmentRunes: 20, ShortSegs: 3, LongSegs: 1, LongRunes: 800})
	if len(e.Segments) < 4 {
		t.Fatalf("短文应切成至少 4 段，实为 %d", len(e.Segments))
	}
	if e.Kept != 3 || e.Partial {
		t.Fatalf("短文应整段保留 3 段，实为 kept=%d partial=%v", e.Kept, e.Partial)
	}
	if e.Segments[0].Seg != 1 {
		t.Fatalf("段号应从 1 起：%d", e.Segments[0].Seg)
	}
	rendered := Render(e)
	if !strings.Contains(rendered, "[kb@第1段]") || !strings.Contains(rendered, "[kb@第3段]") {
		t.Fatalf("摘要缺少分段编号：\n%s", rendered)
	}
}

// 同一阈值下长文只保留长文段数，且明确写出省略区间。
func TestLongDocUsesLongSegmentLimit(t *testing.T) {
	src := body(400) // 远超长文阈值
	p := Policy{SegmentRunes: 50, ShortSegs: 4, LongSegs: 2, LongRunes: 1000}
	e := mustBuild(t, src, p)
	if e.Kept != 2 || e.Partial {
		t.Fatalf("长文应只留 2 整段，实为 kept=%d partial=%v", e.Kept, e.Partial)
	}
	rendered := Render(e)
	if !strings.Contains(rendered, "第3段至第") {
		t.Fatalf("应写明省略段区间：\n%s", rendered)
	}
	if e.OmittedRunes <= 0 || e.OmitRatio <= 0 {
		t.Fatalf("应记录省略占比：%+v", e)
	}
}

// 长文与短文不能共用阈值：同一段数配置下，短文整篇保留，长文被截。
func TestLongAndShortUseDifferentThresholds(t *testing.T) {
	short := mustBuild(t, body(3), Policy{SegmentRunes: 40, ShortSegs: 0, LongSegs: 2, LongRunes: 5000})
	if short.OmittedRunes != 0 {
		t.Fatalf("短文应整篇保留，实为省略 %d 字", short.OmittedRunes)
	}
	long := mustBuild(t, body(200), Policy{SegmentRunes: 40, ShortSegs: 0, LongSegs: 2, LongRunes: 5000})
	if long.Kept != 2 {
		t.Fatalf("长文应只留 2 段，实为 %d", long.Kept)
	}
}

// 引用回查：保留的段逐字可取回，被省略的段取不回。
// 可追溯比例按引用条数统计，不按引用去重。
func TestTraceAndAuditRatio(t *testing.T) {
	src := body(20)
	e := mustBuild(t, src, Policy{SegmentRunes: 30, ShortSegs: 2, LongSegs: 2})
	if e.Kept != 2 {
		t.Fatalf("应保留 2 段，实为 %d", e.Kept)
	}
	var want strings.Builder
	for i := 0; i < e.Kept; i++ {
		want.WriteString(string([]rune(src)[e.Segments[i].Start:e.Segments[i].End]))
	}
	for i := 0; i < e.Kept; i++ {
		got, ok := Trace(src, e, Label("kb", e.Segments[i].Seg))
		if !ok || got != string([]rune(src)[e.Segments[i].Start:e.Segments[i].End]) {
			t.Fatalf("第 %d 段应可回查：ok=%v", i+1, ok)
		}
	}
	if _, ok := Trace(src, e, Label("kb", e.Kept+1)); ok {
		t.Fatal("被省略的段不应可回查")
	}
	if _, ok := Trace(src, e, "[other@第1段]"); ok {
		t.Fatal("别的文档的引用不应可回查")
	}

	// 5 条引用里 3 条指向保留段、2 条指向省略段：比例应为 3/5。
	ans := strings.Join([]string{
		Label("kb", 1), Label("kb", 1), Label("kb", 2),
		Label("kb", 3), Label("kb", 9),
	}, " ")
	v := Audit(src, e, ans)
	if v.Total != 5 || v.Traceable != 3 {
		t.Fatalf("核对结果不符：%+v", v)
	}
	if fmt.Sprintf("%.2f", v.Ratio()) != "0.60" {
		t.Fatalf("可追溯比例应为 0.60，实为 %.2f", v.Ratio())
	}
	if len(v.Missing) != 2 {
		t.Fatalf("应列出 2 条不可回查引用：%v", v.Missing)
	}
}

// 预算决策是单调的：预算越大保留越多，且渲染 token 随之不降。
func TestBudgetMonotonicity(t *testing.T) {
	src := body(80)
	p := Policy{SegmentRunes: 60, ShortSegs: 0, LongSegs: 0}
	lastRunes, lastTok := 0, 0
	for _, budget := range []int{70, 90, 160, 320, 640} {
		e, err := Build("kb", src, p.withBudget(budget))
		if err != nil {
			t.Fatalf("budget=%d 失败：%v", budget, err)
		}
		if err := Verify(src, e); err != nil {
			t.Fatal(err)
		}
		tok := chunk.EstimateTokens(Render(e))
		if e.ExcerptRunes < lastRunes || tok < lastTok {
			t.Fatalf("budget=%d 反而不单调：runes %d->%d tok %d->%d", budget, lastRunes, e.ExcerptRunes, lastTok, tok)
		}
		lastRunes, lastTok = e.ExcerptRunes, tok
	}
}

func (p Policy) withBudget(b int) Policy { p.Budget = b; return p }
