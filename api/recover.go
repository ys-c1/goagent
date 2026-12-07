package api

import "goagent/internal/recover"

// 流式中断回滚能力的对外别名与构造入口。
//
// 典型用法（SSE 循环内）：
//
//	sess := api.NewRecoverSession(api.RecoverRollback, api.RecoverLastComplete)
//	for each SSE delta { sess.Feed(delta.Content) }
//	if streamBroken {
//	    rep := sess.Interrupt(err)          // 界面回滚到最后完整段
//	    off := sess.BeginRetry()            // 锚点续传游标（随段落增长）
//	    // 以 off 为 ResumeFrom 重新发起流，继续 Feed
//	}
//	sess.Complete()
type (
	RecoverSession   = recover.Session
	RecoverMode      = recover.Mode
	RecoverStrategy  = recover.AnchorStrategy
	RecoverAnchor    = recover.Anchor
	RecoverReport    = recover.RollbackRecord
	RecoverLabConfig = recover.LabConfig
	RecoverLabResult = recover.LabResult
	RecoverHTTPProbe = recover.HTTPProbeResult
	RecoverAnswer    = recover.Answer
)

// 两版策略与锚点策略常量。
const (
	RecoverKeep         RecoverMode     = recover.ModeKeep
	RecoverRollback     RecoverMode     = recover.ModeRollback
	RecoverLastComplete RecoverStrategy = recover.AnchorLastComplete
	RecoverFirstUnit    RecoverStrategy = recover.AnchorFirstUnit
)

// NewRecoverSession 构造一个流式回滚会话。
func NewRecoverSession(mode RecoverMode, strategy RecoverStrategy) *RecoverSession {
	return recover.NewSession(mode, strategy)
}

// AnalyzeRecoverCut 核算规范答案在 cut 处断连时必须回滚的边界。
func AnalyzeRecoverCut(answer string, cut int) recover.CutAnalysis {
	return recover.AnalyzeCut(answer, cut)
}

// RunRecoverLab 运行两版对照蒙特卡洛实验（默认配置见 recover.DefaultLabConfig）。
func RunRecoverLab(cfg RecoverLabConfig) *RecoverLabResult {
	return recover.NewEngine(cfg).Run()
}

// DefaultRecoverLabConfig 返回实验台默认配置。
func DefaultRecoverLabConfig() RecoverLabConfig { return recover.DefaultLabConfig() }
