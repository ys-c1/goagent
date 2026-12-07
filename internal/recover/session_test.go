package recover

import (
	"errors"
	"strings"
	"testing"
)

var errUp = errors.New("upstream reset")

// 一个三段六句的规范答案，便于手工核算偏移。
const sessAnswer = "第一段第一句完整。第一段第二句也完整。\n\n第二段第一句完整。第二段第二句残" +
	"尾在这里断。\n\n第三段第一句完整。"

func feedAll(s *Session, text string) {
	// 故意按 3 rune 一帧切碎，验证任意增量边界不影响锚点结论。
	rs := []rune(text)
	for i := 0; i < len(rs); i += 3 {
		end := i + 3
		if end > len(rs) {
			end = len(rs)
		}
		s.Feed(string(rs[i:end]))
	}
}

func TestKeepPolicyRetainsResidue(t *testing.T) {
	s := NewSession(ModeKeep, AnchorLastComplete)
	feedAll(s, "第一句完整。第二句是半句")
	rep := s.Interrupt(errUp)

	if s.Status() != StatusInterrupted {
		t.Fatalf("Keep 中断后状态应为 Interrupted，实得 %v", s.Status())
	}
	if s.Shown() != "第一句完整。第二句是半句" {
		t.Fatalf("不回滚版必须原样保留界面文本：%q", s.Shown())
	}
	if rep.Residue != "第二句是半句" || rep.Removed != "" {
		t.Fatalf("记录口径错误：residue=%q removed=%q", rep.Residue, rep.Removed)
	}
	if rep.Effective.End != len("第一句完整。") {
		t.Fatalf("Keep 的 would-be 锚点应为第一句末，End=%d", rep.Effective.End)
	}
}

func TestRollbackGrowingTruncatesToAnchor(t *testing.T) {
	s := NewSession(ModeRollback, AnchorLastComplete)
	feedAll(s, "第一句完整。第二句是半句")
	rep := s.Interrupt(errUp)

	if s.Status() != StatusAwaitRetry {
		t.Fatalf("回滚后状态应为 AwaitRetry，实得 %v", s.Status())
	}
	if s.Shown() != "第一句完整。" {
		t.Fatalf("回滚后界面应只剩锚点前缀，实得 %q", s.Shown())
	}
	if rep.Removed != "第二句是半句" || rep.Residue != "第二句是半句" {
		t.Fatalf("应移除且仅移除残尾：removed=%q residue=%q", rep.Removed, rep.Residue)
	}
	if rep.Effective.End != len("第一句完整。") {
		t.Fatalf("有效锚点偏移=%d，期望 %d", rep.Effective.End, len("第一句完整。"))
	}
	// 回滚后界面结尾必须是边界。
	if LastBoundaryEnd(s.Shown()) != len(s.Shown()) {
		t.Fatal("回滚后 shown 必须以完整边界收尾")
	}
}

func TestRollbackBeforeAnyBoundaryShowsEmpty(t *testing.T) {
	s := NewSession(ModeRollback, AnchorLastComplete)
	s.Feed("还没有任何句号")
	rep := s.Interrupt(errUp)
	if s.Shown() != "" {
		t.Fatalf("无完整段时回滚应清空界面，实得 %q", s.Shown())
	}
	if rep.Effective.End != 0 || rep.Removed != "还没有任何句号" {
		t.Fatalf("锚点应为 0 且移除全部已收文本：%+v", rep)
	}
	off := s.BeginRetry()
	if off != 0 {
		t.Fatalf("无锚点时重试游标应为 0，实得 %d", off)
	}
}

func TestAnchorAdvancesWithParagraphs(t *testing.T) {
	s := NewSession(ModeRollback, AnchorLastComplete)
	paras := strings.Split(MainAnswer, "\n\n")
	if len(paras) < 5 {
		t.Fatalf("主答案应至少 5 段，实得 %d", len(paras))
	}
	var prevEnd, prevSeq, prevPara int = -1, -1, -1
	for i, p := range paras {
		if i > 0 {
			s.Feed("\n\n")
		}
		// 每段按句喂入，模拟段内多帧。
		feedAll(s, p)
		a := s.LatestAnchor()
		if a.End <= prevEnd {
			t.Fatalf("锚点偏移必须单调前进：第 %d 段后 End=%d，前值 %d", i, a.End, prevEnd)
		}
		if a.UnitSeq <= prevSeq && i > 0 {
			t.Fatalf("锚点段序号必须随完整段增长：seq=%d 前值 %d", a.UnitSeq, prevSeq)
		}
		if a.Para < prevPara {
			t.Fatalf("段落序号不得回退：para=%d 前值 %d", a.Para, prevPara)
		}
		prevEnd, prevSeq, prevPara = a.End, a.UnitSeq, a.Para
	}
	// 全部喂完且主答案以句号收尾：锚点应到全文末尾。
	if s.LatestAnchor().End != len(MainAnswer) {
		t.Fatalf("全文接收后锚点应到末尾：%d/%d", s.LatestAnchor().End, len(MainAnswer))
	}
}

func TestFixedFirstAnchorOverRolls(t *testing.T) {
	// 喂到第三段中间才断。
	cut := len("第一段第一句完整。第一段第二句也完整。\n\n第二段第一句完整。第二段第二句残")
	s := NewSession(ModeRollback, AnchorFirstUnit)
	feedAll(s, sessAnswer[:cut])
	rep := s.Interrupt(errUp)

	firstEnd := len("第一段第一句完整。")
	if rep.Effective.End != firstEnd {
		t.Fatalf("Fixed 策略锚点必须固定在第一段末：%d vs %d", rep.Effective.End, firstEnd)
	}
	// 被移除的内容包含已完整显示的第一/二段后续句（过度回滚）。
	if rep.RemovedRunes <= rep.ResidueRunes {
		t.Fatalf("Fixed 回滚移除量应大于残尾量：removed=%d residue=%d",
			rep.RemovedRunes, rep.ResidueRunes)
	}
	if rep.Latest.End <= rep.Effective.End {
		t.Fatal("Latest 锚点应远早于 Effective（Fixed 故意不用最新锚点）")
	}
	off := s.BeginRetry()
	if off != firstEnd {
		t.Fatalf("Fixed 重试游标必须是第一段末 %d，实得 %d", firstEnd, off)
	}
}

func TestGrowingRetryResumeMergesExactly(t *testing.T) {
	// 在主答案约 40% 处制造断连，走完整 回滚→续传→完成。
	runes := []rune(MainAnswer)
	kRune := len(runes) * 4 / 10
	kByte := 0
	for i := 0; i < kRune; i++ {
		kByte += len(string(runes[i]))
	}
	s := NewSession(ModeRollback, AnchorLastComplete)
	feedAll(s, MainAnswer[:kByte])
	rep := s.Interrupt(errUp)
	B := rep.Effective.End
	if B <= 0 || B >= kByte {
		t.Fatalf("锚点 B 必须在 (0,k) 内：B=%d k=%d", B, kByte)
	}
	off := s.BeginRetry()
	if off != B {
		t.Fatalf("增长锚点重试游标必须等于回滚锚点 B=%d，实得 %d", B, off)
	}
	// 上游从 B 精确续发剩余全文（断点续传语义）。
	feedAll(s, MainAnswer[B:])
	s.Complete()
	if s.Status() != StatusComplete {
		t.Fatalf("应完成，状态=%v", s.Status())
	}
	if s.Shown() != MainAnswer {
		t.Fatalf("续传合并必须与规范答案逐字节相等（len shown=%d want=%d）",
			len(s.Shown()), len(MainAnswer))
	}
}

func TestFixedRetryStillMergesButReplays(t *testing.T) {
	// 断在最后一段尾句中间（切点取 rune 对齐的前缀字面量）。
	cutPrefix := "第一段第一句完整。第一段第二句也完整。\n\n第二段第一句完整。第二段第二句残尾在这里"
	cut := len(cutPrefix)
	if sessAnswer[:cut] != cutPrefix {
		t.Fatal("测试前缀与规范答案不一致")
	}
	s := NewSession(ModeRollback, AnchorFirstUnit)
	feedAll(s, sessAnswer[:cut])
	rep := s.Interrupt(errUp)
	off := s.BeginRetry()
	// 重试从第一段末开始，重发了大量已显示完整段。
	feedAll(s, sessAnswer[off:])
	s.Complete()
	if s.Shown() != sessAnswer {
		t.Fatal("即使锚点固定，截断+重放的最终拼接仍应等于原文（冗余但不损坏）")
	}
	if rep.Latest.End <= off {
		t.Fatalf("断连点晚于固定锚点时，Latest=%d 应 > off=%d", rep.Latest.End, off)
	}
}

func TestKeepRetryRestartsAndReplaces(t *testing.T) {
	s := NewSession(ModeKeep, AnchorLastComplete)
	feedAll(s, "第一段第一句完整。第一段第二句也完整。")
	s.Interrupt(errUp)
	if s.Shown() == "" {
		t.Fatal("中断时残句应保留")
	}
	off := s.BeginRetry()
	if off != 0 {
		t.Fatalf("Keep 重试应从 0 整段重开，off=%d", off)
	}
	if s.Shown() != "" {
		t.Fatal("BeginRetry 替换语义应清空旧气泡内容")
	}
	feedAll(s, sessAnswer)
	s.Complete()
	if s.Shown() != sessAnswer {
		t.Fatal("整段重开后应得到完整答案")
	}
}

func TestSecondFailureAdvancesAnchor(t *testing.T) {
	// 第一次回滚到 B1；重试流又推进了两个完整段后再次断连，
	// 第二次回滚锚点必须前进到 B2 > B1（锚点随段落增长、不回退）。
	s := NewSession(ModeRollback, AnchorLastComplete)
	firstCut := len("第一段第一句完整。第一段第二句也完整。")
	feedAll(s, sessAnswer[:firstCut])
	r1 := s.Interrupt(errUp)
	B1 := r1.Effective.End

	off := s.BeginRetry()
	if off != B1 {
		t.Fatalf("首次重试游标=%d != B1=%d", off, B1)
	}
	// 重试只喂到第二段第二句中间（包含第二段第一句这个新完整段）。
	secondCutRel := len("\n\n第二段第一句完整。第二段第二句残")
	feedAll(s, sessAnswer[off:off+secondCutRel])
	r2 := s.Interrupt(errUp)
	if r2.Effective.End <= B1 {
		t.Fatalf("第二次回滚锚点应随新完整段前进：B2=%d <= B1=%d", r2.Effective.End, B1)
	}
	if len(s.Records()) != 2 {
		t.Fatalf("应有两条回滚记录，实得 %d", len(s.Records()))
	}
	off2 := s.BeginRetry()
	if off2 != r2.Effective.End {
		t.Fatalf("第二次重试游标应等于新锚点 %d，实得 %d", r2.Effective.End, off2)
	}
}

func TestEventsAreEmitted(t *testing.T) {
	s := NewSession(ModeRollback, AnchorLastComplete)
	s.Feed("第一句。")
	s.Feed("半句")
	s.Interrupt(errUp)
	s.BeginRetry()
	evs := s.DrainEvents()
	kinds := map[EventKind]int{}
	for _, e := range evs {
		kinds[e.Kind]++
	}
	// DrainEvents 只返回最近一次 Drain 之后的事件；上面 Feed 的事件在
	// 第一次 Drain 时才取走，这里至少应包含 Interrupt/Rollback/RetryBegin。
	if kinds[EvInterrupt] == 0 || kinds[EvRollback] == 0 || kinds[EvRetryBegin] == 0 {
		t.Fatalf("缺少关键事件：%+v", kinds)
	}
}
