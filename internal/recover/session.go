package recover

import (
	"errors"
	"unicode/utf8"
)

// ErrStreamIncomplete 表示上游在 [DONE] 之前结束（连接断开/EOF），
// 但没有收到正常终止帧。SSE 扫描返回 nil 错误时由编排层用它判定中断。
var ErrStreamIncomplete = errors.New("stream ended before [DONE]")

// Mode 决定中断后的界面行为（“两版摊开”的两版）。
type Mode int

const (
	// ModeKeep 不回滚（现状）：断连后已显示文本原样保留，残尾（半句）
	// 留在界面上，用户容易误以为答案已经结束。
	ModeKeep Mode = iota
	// ModeRollback 回滚：断连时把界面文本截断到锚点（最后一个完整段
	// 边界），移除未完成残尾；重试从锚点偏移之后续接。
	ModeRollback
)

// AnchorStrategy 只在 ModeRollback 下有意义，用于对照“锚点怎么长”。
type AnchorStrategy int

const (
	// AnchorLastComplete 正确策略：锚点 = 最后一个完整段边界，随段落
	// 单调前进。
	AnchorLastComplete AnchorStrategy = iota
	// AnchorFirstUnit 错误对照：锚点永远停在第一个完整段的结尾。
	// 断连位置越深，被过度回滚的已显示段落越多，重试反复重播前半段。
	AnchorFirstUnit
)

// Status 是会话的界面状态。
type Status int

const (
	StatusStreaming   Status = iota // 正在接收增量
	StatusInterrupted               // ModeKeep：中断，残句留存
	StatusAwaitRetry                // ModeRollback：已回滚，等待重试
	StatusRetrying                  // 重试流接收中
	StatusComplete                  // 收到 [DONE]，全文完整
	StatusFailed                    // 重试次数耗尽
)

// Anchor 是一个已显示、可作为续传游标的检查点。
type Anchor struct {
	// End 锚点在规范答案字节流中的偏移（= 界面保留前缀的长度）。
	End int
	// UnitSeq 锚点段序号；-1 表示尚无完整段（End=0）。
	UnitSeq int
	// Para 锚点段所在段落序号。
	Para int
	// Text 锚点前缀文本，即回滚后仍留在界面上的内容 A[:End]。
	Text string
}

// RollbackRecord 记录一次中断/回滚事件，供审计与实验核对。
type RollbackRecord struct {
	Attempt      int // 发生中断时的尝试序号（0 起）
	CutLen       int // 中断时界面已接收文本长度 k
	Mode         Mode
	Strategy     AnchorStrategy
	Effective    Anchor // 本次实际采用的回滚锚点
	Latest       Anchor // 当时最后一个完整段锚点（对照 Fixed 策略的过度回滚）
	Residue      string // 最后完整边界之后的残尾（Keep 保留 / Rollback 移除）
	Removed      string // 实际从界面移除的文本（Rollback 非空；Keep 为空）
	ResidueRunes int
	RemovedRunes int
	Reason       error
}

// FailureReport 是 Interrupt 的返回值，口径与实验指标一一对应。
type FailureReport = RollbackRecord

// EventKind 是会话向外抛出的界面事件类型。
type EventKind int

const (
	EvDelta      EventKind = iota // 收到增量文本
	EvUnitCommit                  // 有新的完整段提交，锚点前进
	EvInterrupt                   // 上游中断
	EvRollback                    // 已按策略回滚
	EvRetryBegin                  // 重试开始
	EvComplete                    // 正常完成
)

// Event 是 Session 状态变化的通知。
type Event struct {
	Kind   EventKind
	Text   string
	Anchor Anchor
	Report *RollbackRecord
}

// Session 是流式回答的界面视图模型 + 回滚检查点。
//
// 它不做任何 I/O：上游 SSE 帧经 Feed 进入，断连由 Interrupt 告知，
// 重试游标由 BeginRetry 给出。单消费者使用，无需加锁。
type Session struct {
	Mode     Mode
	Strategy AnchorStrategy

	shown   string // 当前界面文本（始终是某个规范前缀或其拼接结果）
	latest  Anchor // 最后一个完整段锚点（随段增长）
	first   *Anchor
	status  Status
	attempt int
	records []RollbackRecord
	events  []Event // 最近一次操作产生的事件，调用方用 DrainEvents 取走
}

// NewSession 构造会话。ModeKeep 时 Strategy 被忽略。
func NewSession(mode Mode, strategy AnchorStrategy) *Session {
	return &Session{Mode: mode, Strategy: strategy, status: StatusStreaming}
}

// Shown 返回当前界面文本。
func (s *Session) Shown() string { return s.shown }

// Status 返回当前状态。
func (s *Session) Status() Status { return s.status }

// Attempt 返回当前尝试序号（首次为 0）。
func (s *Session) Attempt() int { return s.attempt }

// Records 返回历次中断/回滚记录。
func (s *Session) Records() []RollbackRecord { return s.records }

// LatestAnchor 返回最后一个完整段锚点（无论采用哪种回滚策略）。
func (s *Session) LatestAnchor() Anchor { return s.latest }

// EffectiveAnchor 返回本次回滚实际使用的锚点：
// Rollback+AnchorFirstUnit 永远是第一段；其余情况是最后完整段。
func (s *Session) EffectiveAnchor() Anchor {
	if s.Mode == ModeRollback && s.Strategy == AnchorFirstUnit && s.first != nil {
		return *s.first
	}
	return s.latest
}

// DrainEvents 取走并清空自上次调用以来累积的事件。
func (s *Session) DrainEvents() []Event {
	ev := s.events
	s.events = nil
	return ev
}

func (s *Session) emit(ev Event) { s.events = append(s.events, ev) }

// Feed 喂入一个上游增量片段（SSE delta.content）。
// 增量可以在任意 rune/标点边界处切开；锚点分析只依赖拼接后的完整文本。
func (s *Session) Feed(text string) {
	if text == "" {
		return
	}
	s.shown += text
	s.emit(Event{Kind: EvDelta, Text: text})
	s.refreshAnchor()
}

// refreshAnchor 依据当前 shown 重算最后完整段锚点；锚点前进时发事件。
func (s *Session) refreshAnchor() {
	an := Analyze(s.shown)
	if an.BoundaryEnd <= s.latest.End {
		return
	}
	a := Anchor{End: an.BoundaryEnd, Text: s.shown[:an.BoundaryEnd], UnitSeq: -1}
	if an.Last != nil {
		a.UnitSeq = an.Last.Seq
		a.Para = an.Last.Para
	}
	s.latest = a
	if s.first == nil && an.Last != nil {
		// 第一段锚点只在第一个完整段出现时固化一次（Fixed 对照策略用）。
		f := a
		s.first = &f
	}
	s.emit(Event{Kind: EvUnitCommit, Anchor: a})
}

// Interrupt 告知上游在当前位置断开。按 Mode 执行保留或回滚，
// 返回本次中断核算（同时存入 Records）。
func (s *Session) Interrupt(reason error) FailureReport {
	an := Analyze(s.shown)
	latest := Anchor{End: an.BoundaryEnd, Text: s.shown[:an.BoundaryEnd], UnitSeq: -1}
	if an.Last != nil {
		latest.UnitSeq = an.Last.Seq
		latest.Para = an.Last.Para
	}
	// 以分析结果为准同步一次锚点（防止最后一次 Feed 后状态未刷新）。
	if an.BoundaryEnd > s.latest.End {
		s.latest = latest
		if s.first == nil && an.Last != nil {
			f := latest
			s.first = &f
		}
	}

	rep := RollbackRecord{
		Attempt:      s.attempt,
		CutLen:       len(s.shown),
		Mode:         s.Mode,
		Strategy:     s.Strategy,
		Latest:       s.latest,
		Residue:      an.Residue,
		ResidueRunes: utf8.RuneCountInString(an.Residue),
		Reason:       reason,
	}

	if s.Mode == ModeKeep {
		// 现状行为：什么都不回滚，残尾留在界面。
		rep.Effective = s.latest
		s.status = StatusInterrupted
		s.records = append(s.records, rep)
		s.emit(Event{Kind: EvInterrupt, Report: &rep})
		return rep
	}

	// ModeRollback：截断到有效锚点。
	eff := s.EffectiveAnchor()
	rep.Effective = eff
	removed := s.shown[eff.End:]
	rep.Removed = removed
	rep.RemovedRunes = utf8.RuneCountInString(removed)
	s.shown = s.shown[:eff.End]
	s.status = StatusAwaitRetry
	s.records = append(s.records, rep)
	s.emit(Event{Kind: EvInterrupt, Report: &rep})
	s.emit(Event{Kind: EvRollback, Text: removed, Anchor: eff, Report: &rep})
	return rep
}

// BeginRetry 开始下一次尝试，返回本次重试应使用的续传字节偏移：
//   - ModeRollback：有效锚点 End（增长策略下即最后完整段边界，单调前进）；
//   - ModeKeep：0（整段重开，界面在首个新增量到达时替换旧内容）。
//
// Keep 模式会清空旧 shown 与锚点（替换语义）；Rollback 保留锚点前缀，
// 新增量直接追加。
func (s *Session) BeginRetry() int {
	s.attempt++
	if s.Mode == ModeKeep {
		s.shown = ""
		s.latest = Anchor{}
		s.first = nil
	}
	s.status = StatusRetrying
	off := 0
	if s.Mode == ModeRollback {
		off = s.EffectiveAnchor().End
	}
	s.emit(Event{Kind: EvRetryBegin, Anchor: s.EffectiveAnchor()})
	return off
}

// MarkFailed 在重试次数耗尽后调用。
func (s *Session) MarkFailed() { s.status = StatusFailed }

// Complete 在收到 [DONE]（或等价的正常终止）后调用。
// 对 Rollback+增长策略，全文应以最后一个边界收尾；对任意策略，
// 若 shown 末尾已是完整边界则把锚点推进到全文末尾。
func (s *Session) Complete() {
	an := Analyze(s.shown)
	if an.BoundaryEnd >= s.latest.End && an.BoundaryEnd > 0 {
		s.latest = Anchor{End: an.BoundaryEnd, Text: s.shown[:an.BoundaryEnd], UnitSeq: -1}
		if an.Last != nil {
			s.latest.UnitSeq = an.Last.Seq
			s.latest.Para = an.Last.Para
		}
	}
	s.status = StatusComplete
	s.emit(Event{Kind: EvComplete, Anchor: s.latest})
}
