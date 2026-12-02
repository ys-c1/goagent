package evidence

import (
	"fmt"
	"testing"

	"goagent/internal/model"
)

// 主张 1：无逐项状态时，失败会被吞；吞掉的条数等于失败项数。
//
// 前提是存在成功项（非整批失败）：整批全失败时聚合状态本身就是 failed，
// 汇报器会说“全部失败”，此时吞没条数为 0。测试同时覆盖两条边界。
func TestSummarySwallowsExactlyFailures(t *testing.T) {
	cases := 0
	for _, batch := range []int{2, 10, 50, 100} {
		for seed := uint64(1); seed <= 8; seed++ {
			items := Simulate(seed, batch, 0.2)
			log := CallLog(items)
			fail := 0
			for _, e := range log {
				if e.Status == StatusFailed {
					fail++
				}
			}
			cases++
			for _, mode := range []SummaryMode{SummaryCollapse, SummaryPartial} {
				e := BuildSummary(items, mode)
				v := Report(e)
				sw := Swallowed(log, v)
				want := fail
				if fail == len(items) {
					want = 0 // 全失败已由聚合状态暴露
				}
				if sw != want {
					t.Fatalf("batch=%d seed=%d mode=%s: 吞掉 %d 条，失败 %d 条，应为 %d",
						batch, seed, mode, sw, fail, want)
				}
			}
		}
	}
	if cases != 32 {
		t.Fatalf("应覆盖 4×8=32 组，实为 %d", cases)
	}
}

// 定理边界：全失败批次，汇总形态如实上报，不吞。
func TestAllFailedBatchNotSwallowed(t *testing.T) {
	items := make([]Item, 10)
	for i := range items {
		items[i] = Item{ID: fmt.Sprintf("c%03d", i), Status: StatusFailed, Kind: KindPermanent, Err: "HTTP 500"}
	}
	log := CallLog(items)
	for _, mode := range []SummaryMode{SummaryCollapse, SummaryPartial} {
		e := BuildSummary(items, mode)
		if e.Status != StatusFailed {
			t.Fatalf("mode=%s 全失败应聚合为 failed，实为 %s", mode, e.Status)
		}
		if sw := Swallowed(log, Report(e)); sw != 0 {
			t.Fatalf("mode=%s 全失败不应被吞，实为 %d", mode, sw)
		}
	}
}

// 主张 2（上）：汇总形态强制吞掉所有失败——即使聚合状态写着 partial。
func TestSummaryCannotRecoverAfterCollapse(t *testing.T) {
	items := Simulate(1, 10, 0.2)
	e := BuildSummary(items, SummaryPartial)
	v := Report(e)
	if v.SawWhichFailed {
		t.Fatal("汇总形态不应能指出具体失败项")
	}
	if len(v.Cited) != 10 {
		t.Fatalf("汇总形态会点名整批成功，实为 %d 条", len(v.Cited))
	}
}

// 主张 2（下）：返回逐项状态能让模型区分。
func TestItemizedDistinguishesFailures(t *testing.T) {
	for _, batch := range []int{2, 10, 50, 100} {
		for seed := uint64(1); seed <= 8; seed++ {
			items := Simulate(seed, batch, 0.2)
			e := BuildItemized(items)
			v := Report(e)
			log := CallLog(items)
			if Swallowed(log, v) != 0 {
				t.Fatalf("batch=%d seed=%d: 逐项形态仍有误报", batch, seed)
			}
			// 汇报失败条数、点名成功条数都与日志逐条吻合。
			fail := 0
			for _, it := range items {
				if it.Status == StatusFailed {
					fail++
				}
			}
			if v.ReportedFailed != fail {
				t.Fatalf("batch=%d seed=%d: 汇报失败 %d 条，日志 %d 条", batch, seed, v.ReportedFailed, fail)
			}
			for _, id := range v.Cited {
				for _, it := range items {
					if it.ID == id && it.Status == StatusFailed {
						t.Fatalf("失败项 %s 被点名成功", id)
					}
				}
			}
		}
	}
}

// 主张 3：逐项状态使结果体积随批大小线性增长，汇总形态近乎恒定。
func TestItemizedSizeIsLinear(t *testing.T) {
	items := Simulate(1, 100, 0.2)
	sum := BuildSummary(items, SummaryPartial)
	if sum.Size > 60 {
		t.Fatalf("汇总体积应恒定，实为 %d", sum.Size)
	}
	// 逐项体积对同一批是严格线性的：S(n) = base + n*per，per 为常数。
	per := 0
	for _, it := range items {
		per += 20 + len(it.ID) + len(it.Out) + len(it.Err)
	}
	full := BuildItemized(items)
	if full.Size != 40+per {
		t.Fatalf("逐项体积应为 base+Σper，got %d want %d", full.Size, 40+per)
	}
	// 批大小每增加 10，体积增加约 10 份单项成本；汇总侧不增长。
	if full.Size < 100*20 {
		t.Fatalf("逐项体积应随批大小线性增长，实为 %d", full.Size)
	}
}

// 主张 4：规则数等于可选补救动作数。
func TestRuleCountEqualsActions(t *testing.T) {
	if len(Rules) != len(Actions) {
		t.Fatalf("规则数 %d 应等于动作数 %d", len(Rules), len(Actions))
	}
	seen := map[Action]bool{}
	for _, r := range Rules {
		seen[r.Action] = true
	}
	for _, a := range Actions {
		if !seen[a] {
			t.Fatalf("动作 %s 没有对应规则", a)
		}
	}
}

// 规则选取依赖逐项状态：汇总形态只能 abort，逐项形态能分派 retry/reprompt。
func TestRuleSelectionNeedsItemization(t *testing.T) {
	items := Simulate(1, 10, 0.2)
	e := BuildItemized(items)
	got := Choose(e.Items).Name
	if got == "" || got == "none" {
		t.Fatalf("有失败时应选中规则，实为 %q", got)
	}
	sum := BuildSummary(items, SummaryPartial)
	if n := ChooseSummary(sum.Status).Name; n != "abort-undetermined" {
		t.Fatalf("汇总 partial 形态应只能中止，实为 %q", n)
	}
	collapse := BuildSummary(items, SummaryCollapse)
	if n := ChooseSummary(collapse.Status).Name; n != "none" {
		t.Fatalf("汇总 collapse 形态看不到失败，实为 %q", n)
	}
}

// 对账：逐项形态的汇报与调用日志零误报；汇总形态的误报条数恰好等于失败数。
func TestReconcileAgainstCallLog(t *testing.T) {
	for _, batch := range []int{2, 10, 50, 100} {
		for seed := uint64(1); seed <= 8; seed++ {
			items := Simulate(seed, batch, 0.2)
			log := CallLog(items)
			c, p, it := Eval(seed, batch, 0.2)
			if it.Swallowed != 0 {
				t.Fatalf("逐项形态误报 %d 条", it.Swallowed)
			}
			if c.Swallowed != c.ActualFail || p.Swallowed != p.ActualFail {
				t.Fatalf("汇总形态应吞掉全部失败：collapse=%d partial=%d fail=%d",
					c.Swallowed, p.Swallowed, c.ActualFail)
			}
			if len(log) != batch {
				t.Fatalf("日志条数 %d != 批大小 %d", len(log), batch)
			}
		}
	}
}

// 生产路径：编排产出的 []model.Result 走同一套汇报器与规则集。
func TestProductionResultsFlow(t *testing.T) {
	var rs []model.Result
	for i := 0; i < 10; i++ {
		r := model.Result{Tool: "echo", Status: model.StatusOK, Out: "ok"}
		switch i {
		case 2, 5, 8:
			r.Status = model.StatusFailed
			r.Err = errRateLimited
		case 4:
			r.Status = model.StatusSkipped
			r.Out = "skipped"
		}
		rs = append(rs, r)
	}
	items := ResultToItems(rs)
	log := CallLog(items)

	sum := Report(BuildSummary(items, SummaryCollapse))
	sw := Swallowed(log, sum)
	if sw != 3 {
		t.Fatalf("汇总形态应吞掉 3 条失败，实为 %d", sw)
	}
	item := Report(BuildItemized(items))
	if got := Swallowed(log, item); got != 0 {
		t.Fatalf("逐项形态误报 %d 条", got)
	}
	if item.ReportedFailed != 3 {
		t.Fatalf("逐项形态应报 3 条失败，实为 %d", item.ReportedFailed)
	}
	// 429 被归为可重试；被跳过的项触发确认规则（优先级高于重试）。
	if k := items[2].Kind; k != KindTransient {
		t.Fatalf("429 应为 transient，实为 %q", k)
	}
	if k := items[4].Kind; k != KindConfirm {
		t.Fatalf("跳过项应为 confirm，实为 %q", k)
	}
	if r := Choose(items).Name; r != "confirm-skipped" {
		t.Fatalf("混合批次应优先确认，实为 %q", r)
	}
}

var errRateLimited = fmt.Errorf("HTTP 429: rate limited")

// 确定性：同一 seed/batch 的序列逐位稳定。
func TestSimulateDeterministic(t *testing.T) {
	a := Simulate(7, 100, 0.2)
	b := Simulate(7, 100, 0.2)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("第 %d 项不确定", i)
		}
	}
	// 不同批量的抽样不应共享随机前缀：batch 参与播种。
	// 同时有 20% 成功/失败是常态，重合几项属正常；只需证明前缀不全等。
	short := Simulate(7, 10, 0.2)
	same := 0
	for i := range short {
		if short[i] == a[i] {
			same++
		}
	}
	if same == len(short) {
		t.Fatalf("10 与 100 的抽样前缀完全相同，批大小未参与播种")
	}
}
