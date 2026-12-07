package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"goagent/internal/excerpt"
	"goagent/internal/fetch"
	"goagent/internal/model"
)

// 端到端：整页 HTML 进工具、摘要体出上下文、引用可回查。
func TestFetchToolBudgetedEndToEnd(t *testing.T) {
	opt := DefaultOptions()
	opt.Budget = 500
	opt.ToolBudget = 260
	opt.SegRunes = 150
	opt.LongRunes = 1200
	opt.LongSegs = 2
	opt.ShortSegs = 0
	raw := fetch.Page("计费规则", 400) // 约二十万字级别的整页：远超预算

	reg := NewRegistry()
	if err := reg.Register(Tool{Name: "fetch", Fn: func(string) (string, error) { return raw, nil }}); err != nil {
		t.Fatal(err)
	}
	if needs, _ := reg.SplitBySummary(); len(needs) != 1 || needs[0] != "fetch" {
		t.Fatalf("抓取工具应先出现在需要摘要的清单：%v", needs)
	}
	if err := reg.Summarize("fetch", FetchSummarizer(opt)); err != nil {
		t.Fatal(err)
	}
	if needs, has := reg.SplitBySummary(); len(needs) != 0 || len(has) != 1 || has[0] != "fetch" {
		t.Fatalf("补装摘要后清单不对：needs=%v has=%v", needs, has)
	}

	oc, err := reg.OrchestrateBudget([]model.Call{{Tool: "fetch", Arg: "kb/pricing"}}, opt.MaxSteps, opt.ToolBudget, nil)
	if err != nil {
		t.Fatal(err)
	}
	if oc.Tokens > opt.ToolBudget {
		t.Fatalf("进入上下文 %d token > 工具预算 %d", oc.Tokens, opt.ToolBudget)
	}
	if oc.FullTokens <= opt.Budget*4 {
		t.Fatalf("样本应显著大于预算：full=%d budget=%d", oc.FullTokens, opt.Budget)
	}
	if got := oc.OverflowRatio(opt.ToolBudget); got < 3 {
		t.Fatalf("不裁剪时上下文应被挤爆数倍，实为 %.1f 倍", got)
	}
	if got := oc.SqueezeRatio(); got < 0.9 {
		t.Fatalf("摘要层应省下九成以上，实为 %.2f", got)
	}

	e := oc.Exsources["fetch"]
	if err := excerpt.Verify(CleanPage(raw), e); err != nil {
		t.Fatalf("摘要体与源文不一致：%v", err)
	}
	if e.OmitRatio < 0.9 {
		t.Fatalf("整页抓取剔除占比应超过九成，实为 %.2f", e.OmitRatio)
	}
	// 摘要里每段都带编号，点回去能定位到第几段。
	sum := SummaryToken(e)
	if !strings.Contains(sum, excerpt.Label("kb/pricing", 1)) {
		t.Fatalf("摘要缺少第 1 段编号：\n%s", sum)
	}
	if e.Kept > 0 {
		if txt, ok := excerpt.Trace("", e, excerpt.Label("kb/pricing", 1)); !ok || !strings.Contains(txt, "计费规则") {
			t.Fatalf("第 1 段应回查到页标题正文：ok=%v", ok)
		}
	}

	// 引用核对：保留段可追溯，省略段不可追溯。
	answer := fmt.Sprintf("依据 %s 与 %s。", excerpt.Label("kb/pricing", 1), excerpt.Label("kb/pricing", e.Kept+2))
	v := CheckCites("", e, answer)
	if v.Total != 2 || v.Traceable != 1 || fmt.Sprintf("%.2f", v.Ratio()) != "0.50" {
		t.Fatalf("可追溯比例应为 0.50：%+v", v)
	}
}

// 抓取工具不装摘要层时，超预算的整页必须被拦下。
func TestUnsummarizedFetchRejected(t *testing.T) {
	reg := NewRegistry()
	_ = reg.Register(Tool{Name: "fetch", Fn: func(string) (string, error) { return fetch.Page("x", 500), nil }})
	_, err := reg.OrchestrateBudget([]model.Call{{Tool: "fetch", Arg: "u"}}, 5, 400, nil)
	if err == nil || !errors.Is(err, model.ErrTooLarge) {
		t.Fatalf("应以超预算拦截，实为 %v", err)
	}
}

// 短文整篇保留；长文按长文段数裁；阈值可配。
func TestPolicyLongVsShortConfigurable(t *testing.T) {
	opt := DefaultOptions()
	opt.SegRunes = 100
	opt.LongRunes = 1000
	opt.ShortSegs = 0 // 短文不设段数上限
	opt.LongSegs = 2
	p := opt.Policy()
	short, err := excerpt.Build("short", CleanPage(fetch.Page("短", 2)), p)
	if err != nil {
		t.Fatal(err)
	}
	if short.OmittedRunes != 0 {
		t.Fatalf("短文应整篇保留，实为省略 %d 字", short.OmittedRunes)
	}
	long, err := excerpt.Build("long", CleanPage(fetch.Page("长", 300)), p)
	if err != nil {
		t.Fatal(err)
	}
	if long.Kept != 2 {
		t.Fatalf("长文应留 2 段，实为 %d", long.Kept)
	}
	if opt.ShortSegs != 0 || p.SegLimit(500) != 0 || p.SegLimit(9000) != 2 {
		t.Fatalf("阈值分派不对：%+v", p)
	}
}

func TestRejectBadSummaryOptions(t *testing.T) {
	opt := DefaultOptions()
	opt.LongSegs = 1
	opt.ShortSegs = 4 // 长文比短文留得更少，配置自相矛盾
	if err := opt.validate(); err == nil {
		t.Fatal("长短文段数倒挂应报错")
	}
	opt = DefaultOptions()
	opt.SegRunes = 0
	if err := opt.validate(); err == nil {
		t.Fatal("分段宽度为 0 应报错")
	}
}
