package sanitizeaudit

import (
	"testing"

	"goagent/internal/sanitize"
)

func TestEntryRateEqualsRichShare(t *testing.T) {
	for _, g := range Groups {
		as := BuildAnswers(g)
		e := MeasureEntry(g, as)
		if e.EntryRate != g.P {
			t.Fatalf("%s: 进入率 %.4f != 富文本占比 %.4f", g.Name, e.EntryRate, g.P)
		}
		if e.MarkerSegs != e.RichSegs {
			t.Fatalf("%s: 带标记片段 %d != 富文本片段 %d", g.Name, e.MarkerSegs, e.RichSegs)
		}
		if e.AnswerDirty != len(as) && g.P > 0 {
			t.Fatalf("%s: 有脏标记的答案 %d/%d", g.Name, e.AnswerDirty, len(as))
		}
	}
}

func TestCleanGuaranteesClean(t *testing.T) {
	for _, g := range Groups {
		as := BuildAnswers(g)
		c := CleanGroup(g, as)
		if c.MarkersAfterClean != 0 || c.ErrorsAfterClean != 0 {
			t.Fatalf("%s: 清洗后 markers=%d errors=%d", g.Name, c.MarkersAfterClean, c.ErrorsAfterClean)
		}
	}
	for _, a := range AuditClean() {
		if !a.Clean {
			t.Fatalf("对抗样例清洗不干净：%q -> %q", a.Before, a.After)
		}
	}
}

func TestReconcileTotals(t *testing.T) {
	for _, g := range Groups {
		as := BuildAnswers(g)
		log := CollectLogs(g, as)
		r := ReconcileGroup(g, as, log)
		if r.Markers == 0 {
			t.Fatalf("%s: 无标记", g.Name)
		}
		sum := 0
		for _, v := range r.ByRule {
			sum += v
		}
		if sum != r.Markers {
			t.Fatalf("%s: 规则计数和 %d != 标记数 %d", g.Name, sum, r.Markers)
		}
		gapSum := 0
		for _, v := range r.GapByRule {
			gapSum += v
		}
		if gapSum != r.Gap {
			t.Fatalf("%s: 差额分解和 %d != 差额 %d", g.Name, gapSum, r.Gap)
		}
	}
}

func TestRuleSetSize(t *testing.T) {
	if len(sanitize.Rules) != len(sanitize.MarkerTypes) || len(sanitize.MarkerTypes) != 5 {
		t.Fatalf("规则/标记类型不匹配：%d/%d", len(sanitize.Rules), len(sanitize.MarkerTypes))
	}
}
