package tools

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"goagent/internal/excerpt"
	"goagent/internal/fetch"
	"goagent/internal/model"
)

func registry(t *testing.T) *Registry {
	t.Helper()
	r := NewRegistry()
	if err := r.Register(Tool{Name: "fetch", Fn: func(arg string) (string, error) {
		return fetch.Page("计费规则", 300), nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(Tool{Name: "lookup", Bounded: true, Fn: func(arg string) (string, error) {
		return "租户超限返回 429。", nil
	}}); err != nil {
		t.Fatal(err)
	}
	return r
}

// 需要摘要的工具清单：无界返回且未配摘要器的抓取类工具必须列出。
func TestNeedsSummaryList(t *testing.T) {
	r := registry(t)
	needs, has := r.SplitBySummary()
	if len(has) != 0 || len(needs) != 1 || needs[0] != "fetch" {
		t.Fatalf("初始清单不对：needs=%v has=%v", needs, has)
	}
	if err := r.Summarize("fetch", fetch.Summarizer(excerpt.Policy{Budget: 300, ShortSegs: 2, LongSegs: 3})); err != nil {
		t.Fatal(err)
	}
	needs, has = r.SplitBySummary()
	if len(needs) != 0 || len(has) != 1 || has[0] != "fetch" {
		t.Fatalf("补装摘要后清单不对：needs=%v has=%v", needs, has)
	}
}

// 未配摘要器的工具返回超预算时直接失败，绝不把整页塞回上下文。
func TestOversizedUnsummarizedFails(t *testing.T) {
	r := registry(t)
	_, err := r.OrchestrateBudget([]model.Call{{Tool: "fetch", Arg: "u"}}, 5, 400, nil)
	if err == nil || !errors.Is(err, model.ErrTooLarge) {
		t.Fatalf("应因超预算失败，实为 %v", err)
	}
	if strings.Contains(err.Error(), "<p>") {
		t.Fatalf("错误信息不应夹带原始返回体：%v", err)
	}
}

// 装了摘要层后：结果落在预算内、省下大量 token、摘要体可回查。
func TestSummarizedFetchFitsBudget(t *testing.T) {
	r := registry(t)
	if err := r.Summarize("fetch", fetch.Summarizer(excerpt.Policy{
		Budget: 300, SegmentRunes: 150, ShortSegs: 2, LongSegs: 3,
	})); err != nil {
		t.Fatal(err)
	}
	oc, err := r.OrchestrateBudget([]model.Call{
		{Tool: "fetch", Arg: "kb/pricing"},
		{Tool: "lookup", Arg: "429"},
	}, 5, 400, nil)
	if err != nil {
		t.Fatal(err)
	}
	if oc.Summarized != 1 || len(oc.Unsummarized) != 0 {
		t.Fatalf("摘要统计不对：%+v", oc)
	}
	if oc.Tokens > 400 {
		t.Fatalf("进入上下文 %d token 超预算 400", oc.Tokens)
	}
	if oc.FullTokens <= oc.Tokens*3 {
		t.Fatalf("整页抓取应远大于摘要后：full=%d kept=%d", oc.FullTokens, oc.Tokens)
	}
	if lv := oc.SqueezeRatio(); lv < 0.9 {
		t.Fatalf("摘要层应省下九成以上，实为 %.2f", lv)
	}
	if ov := oc.OverflowRatio(400); ov <= 0 {
		t.Fatalf("不裁剪应超出预算，实为 %.2f", ov)
	}
	e, ok := oc.Exsources["fetch"]
	if !ok {
		t.Fatal("缺少 fetch 的摘要体")
	}
	if e.DocID != "kb/pricing" {
		t.Fatalf("摘要体 docID 应取调用参数：%q", e.DocID)
	}
	if err := excerpt.Verify(fetch.Clean(fetch.Page("计费规则", 300)), e); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= e.Kept; i++ {
		if _, ok := excerpt.Trace("", e, excerpt.Label(e.DocID, i)); !ok {
			t.Fatalf("第 %d 段应可回查", i)
		}
	}
}

// 摘要器拿不到预算时返回空摘要属于配置错误，编排要把原始返回体挡在外面。
func TestSummarizerErrorKeepsRawOut(t *testing.T) {
	r := registry(t)
	_ = r.Summarize("fetch", func(tool, arg, raw string) (model.Exsource, error) {
		return model.Exsource{}, fmt.Errorf("%w: 预算连摘要头都放不下", model.ErrTooLarge)
	})
	_, err := r.OrchestrateBudget([]model.Call{{Tool: "fetch", Arg: "u"}}, 5, 400, nil)
	if err == nil || !errors.Is(err, model.ErrTooLarge) {
		t.Fatalf("应因摘要失败而报错，实为 %v", err)
	}
}

// 引用核对比例：回答里指向保留段的对得上，指向省略段的对不上。
func TestOutcomeAuditRatio(t *testing.T) {
	r := registry(t)
	_ = r.Summarize("fetch", fetch.Summarizer(excerpt.Policy{
		Budget: 200, SegmentRunes: 150, ShortSegs: 2, LongSegs: 2,
	}))
	oc, err := r.OrchestrateBudget([]model.Call{{Tool: "fetch", Arg: "kb/pricing"}}, 5, 400, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := oc.Exsources["fetch"]
	if e.Kept != 1 {
		t.Fatalf("预算 200 下只应放得下 1 段，实为 %d", e.Kept)
	}
	answer := fmt.Sprintf("结论依据 %s 与 %s；另外 %s 已省略。",
		excerpt.Label(e.DocID, 1), excerpt.Label(e.DocID, 2),
		excerpt.Label(e.DocID, 5))
	v := oc.Audit(map[string]string{"fetch": answer})["fetch"]
	if v.Total != 3 || v.Traceable != 1 {
		t.Fatalf("核对结果不符：%+v", v)
	}
	if len(v.Missing) != 2 {
		t.Fatalf("应列出 2 条不可回查引用：%v", v.Missing)
	}
	if fmt.Sprintf("%.2f", v.Ratio()) != "0.33" {
		t.Fatalf("可追溯比例应为 0.33，实为 %.2f", v.Ratio())
	}
	total, trace, missing := oc.AuditTotals(map[string]string{"fetch": answer})
	if total != 3 || trace != 1 || len(missing) != 2 {
		t.Fatalf("汇总核对不符：total=%d trace=%d missing=%v", total, trace, missing)
	}
}

// 原有编排行为不回退：确认拒绝记 skipped、步数超限报错。
func TestOrchestrateCompatibility(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(Tool{Name: "dump", Confirm: true, Fn: func(string) (string, error) { return "x", nil }})
	calls := []model.Call{{Tool: "dump", Arg: "a"}}
	rs, err := r.Orchestrate(calls, 1, func(string) bool { return false })
	if err != nil || len(rs) != 1 || rs[0].Out != "skipped" {
		t.Fatalf("拒绝确认应 skipped：%+v %v", rs, err)
	}
	if _, err := r.Orchestrate(calls, 0, nil); err == nil || !errors.Is(err, model.ErrMaxSteps) {
		t.Fatalf("步数超限应报错：%v", err)
	}
}
