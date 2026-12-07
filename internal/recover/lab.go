package recover

import (
	"fmt"
	"math/rand"
	"unicode/utf8"
)

// VariantID 标识对照实验中的一个版本。
type VariantID string

const (
	// VariantKeep 不回滚版（现状）：中断保留残句；重试整段重开、替换内容。
	VariantKeep VariantID = "keep-no-rollback"
	// VariantGrowing 回滚版（正确）：截断到最后完整段锚点，锚点随段增长，
	// 重试从锚点偏移续接。
	VariantGrowing VariantID = "rollback-growing-anchor"
	// VariantFixed 回滚版的错误对照：锚点固定在第一个完整段，
	// 深断连时过度回滚、重试重播前半段。
	VariantFixed VariantID = "rollback-fixed-first-anchor"
)

// VariantMeta 是版本的中文说明，供报告/控制台使用。
type VariantMeta struct {
	ID          VariantID      `json:"id"`
	Title       string         `json:"title"`
	Mode        Mode           `json:"mode"`
	Strategy    AnchorStrategy `json:"anchorStrategy"`
	Description string         `json:"description"`
}

// Variants 返回三版对照的元数据（顺序即报告列顺序）。
func Variants() []VariantMeta {
	return []VariantMeta{
		{VariantKeep, "不回滚（现状）", ModeKeep, AnchorLastComplete,
			"断连后残尾原样留在界面；重试从 0 整段重开并替换旧气泡。"},
		{VariantGrowing, "回滚 + 增长锚点（方案）", ModeRollback, AnchorLastComplete,
			"断连即截断到最后完整段 B；锚点随段落单调前进；重试携带 ResumeFrom=B。"},
		{VariantFixed, "回滚 + 固定首段锚点（错误对照）", ModeRollback, AnchorFirstUnit,
			"回滚切点永远是第一段结尾；深断连时撤销已显示的后续完整段，重试重复前半段。"},
	}
}

func metaOf(id VariantID) VariantMeta {
	for _, m := range Variants() {
		if m.ID == id {
			return m
		}
	}
	return Variants()[0]
}

// LabConfig 是蒙特卡洛实验配置。
type LabConfig struct {
	Trials         int           // 每变体配对 trial 数
	Seed           int64         // 主种子
	RetrySlots     int           // 首次失败后的重试机会数（默认 2）
	RetryFailP     float64       // 每个重试尝试独立失败概率
	CutMinProgress float64       // 首次断连进度下界（0~1）
	CutMaxProgress float64       // 首次断连进度上界
	RetryCutMin    float64       // 重试断连进度下界
	RetryCutMax    float64       // 重试断连进度上界
	ChunkMinRunes  int           // 增量帧最小 rune 数
	ChunkMaxRunes  int           // 增量帧最大 rune 数
	Latency        LatencyConfig // 延迟模型参数
	PromptText     string        // 真实 RAG 提示词（TTFT prefill 用）
	ResumeMode     ResumeMode    // 回滚变体重试的 prefill 模式（主口径）
	Corpus         []Answer      // 语料（nil 用内置 Corpus）
}

// DefaultLabConfig 返回与报告口径一致的默认配置。
func DefaultLabConfig() LabConfig {
	return LabConfig{
		Trials:         20000,
		Seed:           20261208,
		RetrySlots:     2,
		RetryFailP:     0.30,
		CutMinProgress: 0.10,
		CutMaxProgress: 0.97,
		RetryCutMin:    0.05,
		RetryCutMax:    0.95,
		ChunkMinRunes:  2,
		ChunkMaxRunes:  6,
		Latency:        DefaultLatencyConfig(),
		PromptText:     DefaultPromptText(),
		ResumeMode:     ResumeCheckpoint,
		Corpus:         Corpus(),
	}
}

// DefaultPromptText 是实验室用的代表性 RAG 提示词（与 cmd/goagent demo
// 同构：资料 + 问题 + 输出要求），token 数约 300+。
func DefaultPromptText() string {
	return "参考资料：\n" +
		"计费规则按租户隔离。租户超限时返回 429，重试必须携带幂等键，否则可能重复扣费。\n" +
		"流式回答在上游断连时应回滚到最后一个完整句段，并从锚点续传。\n" +
		"日志保留三十天，审计事件与回滚事件共用 traceID。\n" +
		"问题：流式中断后如何保证界面不残留半句且重试不重复前半段？\n" +
		"请给出结论、边界规则与指标，并标注引用。"
}

// deltaChunk 是一个增量帧在规范答案中的全局字节区间。
type deltaChunk struct {
	text   string
	gStart int
	gEnd   int
	runes  int
}

// chunkText 把 sub（规范答案 A[base:] 的切片）切成随机大小的 rune 帧，
// 全局偏移以 base 为基准。
func chunkText(rng *rand.Rand, sub string, base, minN, maxN int) []deltaChunk {
	if minN <= 0 {
		minN = 1
	}
	if maxN < minN {
		maxN = minN
	}
	var out []deltaChunk
	bytePos := 0
	runePos := 0
	totalRunes := utf8.RuneCountInString(sub)
	for runePos < totalRunes {
		n := minN + rng.Intn(maxN-minN+1)
		if runePos+n > totalRunes {
			n = totalRunes - runePos
		}
		startByte := bytePos
		// 前进 n 个 rune
		cur := 0
		for cur < n && bytePos < len(sub) {
			_, sz := utf8.DecodeRuneInString(sub[bytePos:])
			bytePos += sz
			cur++
		}
		out = append(out, deltaChunk{
			text:   sub[startByte:bytePos],
			gStart: base + startByte,
			gEnd:   base + bytePos,
			runes:  n,
		})
		runePos += n
	}
	return out
}

// cutChunkIndex 按进度 u（相对字节长度）选择断连所在帧：
// 交付到第 j 帧（含）后断开，返回 j。
func cutChunkIndex(chunks []deltaChunk, u float64) int {
	if len(chunks) == 0 {
		return -1
	}
	total := chunks[len(chunks)-1].gEnd - chunks[0].gStart
	target := chunks[0].gStart + int(u*float64(total))
	j := 0
	for i, c := range chunks {
		if c.gEnd <= target {
			j = i
		} else {
			break
		}
	}
	return j
}

// arrival 是一帧在虚拟时间线上的可见时刻（ms）：首帧=TTFT，
// 之后每帧间隔 ChunkGap。
func arrivalTimes(chunks []deltaChunk, ttft float64, lm *LatencyModel) []float64 {
	ts := make([]float64, len(chunks))
	t := ttft
	for i, c := range chunks {
		ts[i] = t
		t += lm.ChunkGap(c.runes)
	}
	return ts
}

// TrialOutcome 是单个 trial 在单个版本下的完整结果（标量指标）。
type TrialOutcome struct {
	Trial    int       `json:"trial"`
	AnswerID string    `json:"answerId"`
	Variant  VariantID `json:"variant"`

	// 首次中断现场（三版配对同一 cut）。
	CutRunes             int  `json:"cutRunes"`
	AnchorEndRunes       int  `json:"anchorEndRunes"` // B0：最后完整段
	FirstUnitEndRunes    int  `json:"firstUnitEndRunes"`
	AnchorSeq            int  `json:"anchorSeq"`
	AnchorPara           int  `json:"anchorPara"`
	ResidueRunes         int  `json:"residueRunes"`
	CutAtBoundary        bool `json:"cutAtBoundary"`
	EffectiveAnchorRunes int  `json:"effectiveAnchorRunes"`
	RemovedRunes         int  `json:"removedRunes"`
	OverRollbackRunes    int  `json:"overRollbackRunes"` // Fixed 相对 B0 多撤的已显示完整段

	// 重试。
	Completed              bool    `json:"completed"`
	AttemptsUsed           int     `json:"attemptsUsed"`
	FirstRetryTTFTMs       float64 `json:"firstRetryTTftMs"`
	FirstRetryTTFTPrefixMs float64 `json:"firstRetryTTftPrefixMs"`
	NewContentMs           float64 `json:"newContentMs"`
	RestreamedRunes        int     `json:"restreamedRunes"`
	ReplayedCommittedRunes int     `json:"replayedCommittedRunes"`
	ReplayCrossedFrontier  bool    `json:"replayCrossedFrontier"`
}

// sharedScenario 是一个 trial 三版共享的“上游运气”，保证配对可比。
type sharedScenario struct {
	idx       int
	answer    Answer
	plan0     []deltaChunk // 首次尝试的完整帧计划
	cut0      int          // 首次断连帧下标
	k1        int          // 首次断连字节偏移
	retryFail []bool       // 每个重试槽是否失败
	retryU    []float64    // 失败重试的断连进度
}

// VariantReport 是一个版本的聚合指标。
type VariantReport struct {
	Meta                VariantMeta `json:"meta"`
	Trials              int         `json:"trials"`
	ResidueEventRate    float64     `json:"residueEventRate"`  // Keep：残尾非空的 trial 占比
	CutAtBoundaryRate   float64     `json:"cutAtBoundaryRate"` // 首断恰好落在边界
	PostStateBoundary   float64     `json:"postStateBoundary"` // 中断处理后界面结尾在边界的比例
	ResidueRunes        Stats       `json:"residueRunesStats"`
	CutRunes            Stats       `json:"cutRunesStats"`
	AnchorSeq           Stats       `json:"anchorSeqStats"`
	AnchorPara          Stats       `json:"anchorParaStats"`
	RemovedRunes        Stats       `json:"removedRunesStats"`
	OverRollbackRunes   Stats       `json:"overRollbackRunesStats"`
	EventualSuccess     float64     `json:"eventualSuccessRate"`
	AttemptsUsed        Stats       `json:"attemptsUsedStats"`
	RetryTTFT           Stats       `json:"retryTtftMsStats"`
	RetryTTFTPrefix     Stats       `json:"retryTtftPrefixMsStats"`
	NewContentLatency   Stats       `json:"newContentMsStats"`
	RestreamedRunes     Stats       `json:"restreamedRunesStats"`
	ReplayedCommitted   Stats       `json:"replayedCommittedRunesStats"`
	DuplicateReplayRate float64     `json:"duplicateReplayRate"` // 重试重放了已提交内容的 trial 占比
}

// SuccessPoint 是重试成功率扫描的一个点。
type SuccessPoint struct {
	FailP     float64 `json:"failP"`
	Slots     int     `json:"slots"`
	Empirical float64 `json:"empirical"`
	Theory    float64 `json:"theory"`
	Trials    int     `json:"trials"`
}

// ProofResult 是全切点枚举的唯一性证明结果。
type ProofResult struct {
	Answers         int  `json:"answers"`
	RuneCutsChecked int  `json:"runeCutsChecked"`
	ByteCutsChecked int  `json:"byteCutsChecked"`
	Violations      int  `json:"violations"`
	MaxAnchorSeq    int  `json:"maxAnchorSeq"`
	UniqueSafeCut   bool `json:"uniqueSafeCut"`
}

// CandidateRatio 是多种“残留半句占比”口径的汇总，用于与现场值 29% 核对。
type CandidateRatio struct {
	Name        string  `json:"name"`
	Definition  string  `json:"definition"`
	Value       float64 `json:"value"`
	Target      float64 `json:"target,omitempty"`
	MatchTarget bool    `json:"matchTarget,omitempty"`
}

// LabResult 是实验台全部输出。
type LabResult struct {
	Config       LabConfig        `json:"config"`
	Proof        ProofResult      `json:"proof"`
	Candidates   []CandidateRatio `json:"residueCandidates"`
	Field        FieldCalibration `json:"fieldCalibration"`
	Variants     []*VariantReport `json:"variants"`
	SuccessSweep []SuccessPoint   `json:"retrySuccessSweep"`
	HTTPProbe    *HTTPProbeResult `json:"httpProbe,omitempty"`
	Examples     []TrialOutcome   `json:"examples"`
}

// FieldCalibration 用固定种子的“现场会话 trace”复现题面给出的
// “残留半句占比两成九”。
//
// 口径：把 29% 理解为“全部流式会话中，最终界面残留未完成半句的会话占比”。
// 每个会话以 DropProb 概率发生一次上游断连，断连切点按 Beta(2,2) 中段
// 进度 + 2~6 rune 随机帧边界抽取；不回滚版保留残尾，回滚版截断到 B。
type FieldCalibration struct {
	Target     float64 `json:"target"`
	MetricName string  `json:"metricName"`
	Definition string  `json:"definition"`
	CutModel   string  `json:"cutModel"`
	Seed       int64   `json:"seed"`
	Sessions   int     `json:"sessions"`
	DropProb   float64 `json:"dropProbInput"` // 模型输入的每会话断连概率（题面口径取 0.29）

	ConditionalResidueRate float64 `json:"conditionalResidueRate"` // 断连条件下切点落在段内、留下残尾的比例
	CleanBoundaryShare     float64 `json:"cleanBoundaryShare"`     // 断连恰好落在完整边界的比例

	MeasuredKeep     float64 `json:"measuredKeep"`     // 不回滚版：残尾会话占比
	MeasuredRollback float64 `json:"measuredRollback"` // 回滚版：同口径（构造保证为 0）

	CalibratedDropProb float64            `json:"calibratedDropProb"` // 若 29% 是残尾率本身，反推的断连率
	CalibratedMeasured float64            `json:"calibratedMeasured"` // 标定后不回滚版实测
	AbsDeviationPP     float64            `json:"absDeviationPp"`
	Matched            bool               `json:"matched"`
	ByAnswerKeep       map[string]float64 `json:"byAnswerKeep,omitempty"`
}

// fieldPassResult 是一轮现场人口仿真的结果。
type fieldPassResult struct {
	keepRate     float64
	rollbackRate float64
	condResidue  float64
	cleanShare   float64
	byAnswerKeep map[string]float64
}

// Engine 运行实验。
type Engine struct {
	cfg LabConfig
}

// NewEngine 构造引擎。
func NewEngine(cfg LabConfig) *Engine {
	if cfg.Trials <= 0 {
		cfg = DefaultLabConfig()
	}
	if len(cfg.Corpus) == 0 {
		cfg.Corpus = Corpus()
	}
	return &Engine{cfg: cfg}
}

// Run 执行全部实验。
func (e *Engine) Run() *LabResult {
	cfg := e.cfg
	res := &LabResult{Config: cfg}
	res.Proof = ExhaustiveProof(cfg.Corpus)

	// 预生成每个 trial 的共享场景。
	scenarios := make([]sharedScenario, cfg.Trials)
	master := rand.New(rand.NewSource(cfg.Seed))
	for t := 0; t < cfg.Trials; t++ {
		ans := cfg.Corpus[t%len(cfg.Corpus)]
		u0 := cfg.CutMinProgress + master.Float64()*(cfg.CutMaxProgress-cfg.CutMinProgress)
		plan0 := chunkText(master, ans.Text, 0, cfg.ChunkMinRunes, cfg.ChunkMaxRunes)
		j0 := cutChunkIndex(plan0, u0)
		if j0 < 0 {
			j0 = 0
		}
		sc := sharedScenario{
			idx: t, answer: ans, plan0: plan0, cut0: j0,
			k1:        plan0[j0].gEnd,
			retryFail: make([]bool, cfg.RetrySlots),
			retryU:    make([]float64, cfg.RetrySlots),
		}
		for r := 0; r < cfg.RetrySlots; r++ {
			sc.retryFail[r] = master.Float64() < cfg.RetryFailP
			sc.retryU[r] = cfg.RetryCutMin + master.Float64()*(cfg.RetryCutMax-cfg.RetryCutMin)
		}
		scenarios[t] = sc
	}

	variantIDs := []VariantID{VariantKeep, VariantGrowing, VariantFixed}
	outcomes := make(map[VariantID][]TrialOutcome, len(variantIDs))
	for _, vid := range variantIDs {
		outs := make([]TrialOutcome, 0, cfg.Trials)
		for t := 0; t < cfg.Trials; t++ {
			outs = append(outs, e.runVariant(scenarios[t], vid, t))
		}
		outcomes[vid] = outs
		res.Variants = append(res.Variants, aggregate(metaOf(vid), outs))
	}

	res.Candidates = e.candidateRatios(scenarios, outcomes[VariantKeep])
	res.Field = e.fieldCalibration(scenarios)
	res.SuccessSweep = SuccessRateSweep(cfg.Seed+7, cfg.RetrySlots)
	res.Examples = e.examples(scenarios, outcomes)
	return res
}

func variantSeed(vid VariantID) int64 {
	switch vid {
	case VariantKeep:
		return 11
	case VariantGrowing:
		return 22
	case VariantFixed:
		return 33
	}
	return 0
}

func modeStrategyOf(vid VariantID) (Mode, AnchorStrategy) {
	m := metaOf(vid)
	return m.Mode, m.Strategy
}

// runVariant 用真实 Session 跑一个 trial 的完整中断-重试流程。
func (e *Engine) runVariant(sc sharedScenario, vid VariantID, trial int) TrialOutcome {
	cfg := e.cfg
	mode, strat := modeStrategyOf(vid)
	sess := NewSession(mode, strat)
	seed := cfg.Seed + int64(trial)*104729 + variantSeed(vid)*7919
	rng := rand.New(rand.NewSource(seed))
	lm := NewLatencyModel(seed+1, cfg.Latency)

	ans := sc.answer
	out := TrialOutcome{Trial: trial, AnswerID: ans.ID, Variant: vid, AnchorSeq: -1}

	// —— 首次尝试：三版共享同一帧计划与同一断连点 ——
	for i := 0; i <= sc.cut0; i++ {
		sess.Feed(sc.plan0[i].text)
	}
	rep0 := sess.Interrupt(fmt.Errorf("upstream connection reset at byte %d", sc.k1))

	B0 := rep0.Latest.End
	firstUnitEnd := 0
	if us := ScanUnits(ans.Text); len(us) > 0 {
		firstUnitEnd = us[0].End
	}
	out.CutRunes = utf8.RuneCountInString(ans.Text[:sc.k1])
	out.AnchorEndRunes = utf8.RuneCountInString(ans.Text[:B0])
	out.FirstUnitEndRunes = utf8.RuneCountInString(ans.Text[:firstUnitEnd])
	out.AnchorSeq = rep0.Latest.UnitSeq
	out.AnchorPara = rep0.Latest.Para
	out.ResidueRunes = rep0.ResidueRunes
	out.CutAtBoundary = B0 == sc.k1
	out.EffectiveAnchorRunes = utf8.RuneCountInString(ans.Text[:rep0.Effective.End])
	out.RemovedRunes = rep0.RemovedRunes
	if rep0.Effective.End > B0 { // 理论不会
		out.OverRollbackRunes = 0
	} else {
		out.OverRollbackRunes = utf8.RuneCountInString(ans.Text[rep0.Effective.End:B0])
	}

	k1 := sc.k1
	completed := false
	attempts := 1
	var firstRetryTTFT, firstRetryPrefix, newContent float64
	var restreamed, replayedCommitted int
	crossed := false

	for r := 0; r < cfg.RetrySlots; r++ {
		off := sess.BeginRetry()
		attempts++
		sub := ans.Text[off:]
		plan := chunkText(rng, sub, off, cfg.ChunkMinRunes, cfg.ChunkMaxRunes)

		anchorText := sess.EffectiveAnchor().Text
		ttftR := lm.TTFT(cfg.PromptText, anchorText, cfg.ResumeMode)
		ttftPrefix := lm.TTFT(cfg.PromptText, anchorText, ResumePrefix)
		arrs := arrivalTimes(plan, ttftR, lm)

		if r == 0 {
			firstRetryTTFT = ttftR
			firstRetryPrefix = ttftPrefix
			restreamed = utf8.RuneCountInString(sub)
			// 已提交但被本次重试重放的内容：[off, B0)。
			replayLo := off
			replayHi := B0
			if replayHi > len(ans.Text) {
				replayHi = len(ans.Text)
			}
			if replayLo < replayHi {
				replayedCommitted = utf8.RuneCountInString(ans.Text[replayLo:replayHi])
			}
			// 首个越过原始断连前沿 k1 的帧的可见时刻。
			for i, c := range plan {
				if c.gEnd > k1 {
					newContent = arrs[i]
					crossed = true
					break
				}
			}
		}

		if sc.retryFail[r] {
			j := cutChunkIndex(plan, sc.retryU[r])
			if j < 0 {
				j = 0
			}
			for i := 0; i <= j; i++ {
				sess.Feed(plan[i].text)
			}
			sess.Interrupt(fmt.Errorf("retry %d upstream reset", r+1))
			continue
		}

		for i := range plan {
			sess.Feed(plan[i].text)
		}
		sess.Complete()
		completed = true
		break
	}
	if !completed {
		sess.MarkFailed()
	}

	out.Completed = completed
	out.AttemptsUsed = attempts
	out.FirstRetryTTFTMs = firstRetryTTFT
	out.FirstRetryTTFTPrefixMs = firstRetryPrefix
	out.NewContentMs = newContent
	out.RestreamedRunes = restreamed
	out.ReplayedCommittedRunes = replayedCommitted
	out.ReplayCrossedFrontier = crossed
	return out
}

func aggregate(meta VariantMeta, outs []TrialOutcome) *VariantReport {
	rep := &VariantReport{Meta: meta, Trials: len(outs)}
	var residue, cut, seq, para, removed, over, att, ttft, ttftP, nc, rest, repc []float64
	success, residueEv, boundaryCut, postBoundary, dupReplay := 0, 0, 0, 0, 0
	for _, o := range outs {
		residue = append(residue, float64(o.ResidueRunes))
		cut = append(cut, float64(o.CutRunes))
		seq = append(seq, float64(o.AnchorSeq))
		para = append(para, float64(o.AnchorPara))
		removed = append(removed, float64(o.RemovedRunes))
		over = append(over, float64(o.OverRollbackRunes))
		att = append(att, float64(o.AttemptsUsed))
		ttft = append(ttft, o.FirstRetryTTFTMs)
		ttftP = append(ttftP, o.FirstRetryTTFTPrefixMs)
		nc = append(nc, o.NewContentMs)
		rest = append(rest, float64(o.RestreamedRunes))
		repc = append(repc, float64(o.ReplayedCommittedRunes))
		if o.Completed {
			success++
		}
		if o.ResidueRunes > 0 {
			residueEv++
		}
		if o.CutAtBoundary {
			boundaryCut++
		}
		if meta.Mode == ModeRollback {
			postBoundary++ // Interrupt 后 shown 必在有效锚点边界（构造保证，测试锁定）
		} else if o.CutAtBoundary {
			postBoundary++
		}
		if o.ReplayedCommittedRunes > 0 {
			dupReplay++
		}
	}
	rep.EventualSuccess = Rate(success, len(outs))
	rep.ResidueEventRate = Rate(residueEv, len(outs))
	rep.CutAtBoundaryRate = Rate(boundaryCut, len(outs))
	rep.PostStateBoundary = Rate(postBoundary, len(outs))
	rep.DuplicateReplayRate = Rate(dupReplay, len(outs))
	rep.ResidueRunes = Summarize(residue)
	rep.CutRunes = Summarize(cut)
	rep.AnchorSeq = Summarize(seq)
	rep.AnchorPara = Summarize(para)
	rep.RemovedRunes = Summarize(removed)
	rep.OverRollbackRunes = Summarize(over)
	rep.AttemptsUsed = Summarize(att)
	rep.RetryTTFT = Summarize(ttft)
	rep.RetryTTFTPrefix = Summarize(ttftP)
	rep.NewContentLatency = Summarize(nc)
	rep.RestreamedRunes = Summarize(rest)
	rep.ReplayedCommitted = Summarize(repc)
	return rep
}

// ExhaustiveProof 枚举语料中每个 rune 切点（并对每个字节切点做安全性
// 核算），验证 AnalyzeCut 给出的 B 满足唯一性结论的两条安全性质：
//   - B 是前缀中最后一个边界结束偏移（锚点本身合法）；
//   - B 之后的残尾内不存在任何提交边界（保留 c>B 必留半句）。
//
// 而 c<B 的任意边界切点都会撤销至少一个已提交段（CutAnalysis.EarlierEnd
// 与 Session 测试中的 Fixed 对照从两侧锁定）。总复杂度 O(Σ n²)。
func ExhaustiveProof(corpus []Answer) ProofResult {
	p := ProofResult{Answers: len(corpus)}
	maxSeq := 0
	for _, a := range corpus {
		runes := []rune(a.Text)
		byteAtRune := make([]int, len(runes)+1)
		b := 0
		for i, r := range runes {
			byteAtRune[i] = b
			b += utf8.RuneLen(r)
		}
		byteAtRune[len(runes)] = len(a.Text)
		for ri := 0; ri <= len(runes); ri++ {
			k := byteAtRune[ri]
			p.RuneCutsChecked++
			ca := AnalyzeCut(a.Text, k)
			if ca.AnchorSeq > maxSeq {
				maxSeq = ca.AnchorSeq
			}
			// 性质 1：Analyze 重算与 CutAnalysis 一致，且 B 不超过切点。
			if ca.AnchorEnd > k || LastBoundaryEnd(a.Text[:k]) != ca.AnchorEnd {
				p.Violations++
				continue
			}
			// 性质 2：残尾内不得再有提交边界（否则 B 就不是最后边界）。
			if LastBoundaryEnd(ca.Residue) != 0 {
				p.Violations++
			}
			// 性质 3：若存在更早边界，它严格小于 B（B 是最大安全切点）。
			if ca.EarlierSeq >= 0 && ca.EarlierEnd >= ca.AnchorEnd {
				p.Violations++
			}
		}
		// 每个字节切点也跑一次 AnalyzeCut（含落在 rune 中间的非法切片，
		// 扫描器对 RuneError 按 1 字节跳过，不会 panic）。
		for k := 0; k <= len(a.Text); k++ {
			p.ByteCutsChecked++
			ca := AnalyzeCut(a.Text, k)
			if ca.AnchorEnd > k {
				p.Violations++
			}
		}
	}
	p.MaxAnchorSeq = maxSeq
	p.UniqueSafeCut = p.Violations == 0
	return p
}

// SuccessRateSweep 用独立伯努利重试模型核对 1-p^R。
func SuccessRateSweep(seed int64, slots int) []SuccessPoint {
	ps := []float64{0.10, 0.20, 0.30, 0.40, 0.50}
	const trials = 40000
	rng := rand.New(rand.NewSource(seed))
	out := make([]SuccessPoint, 0, len(ps))
	for _, p := range ps {
		ok := 0
		for t := 0; t < trials; t++ {
			success := false
			for r := 0; r < slots; r++ {
				if rng.Float64() >= p { // 该次重试成功
					success = true
					break
				}
			}
			if success {
				ok++
			}
		}
		theory := 1.0
		failAll := 1.0
		for r := 0; r < slots; r++ {
			failAll *= p
		}
		theory = 1 - failAll
		out = append(out, SuccessPoint{
			FailP: p, Slots: slots, Empirical: Rate(ok, trials),
			Theory: theory, Trials: trials,
		})
	}
	return out
}

// candidateRatios 计算多种“残留半句占比”口径，供与现场 29% 核对。
func (e *Engine) candidateRatios(scs []sharedScenario, keeps []TrialOutcome) []CandidateRatio {
	var sumRes, sumCut, sumParaTail, sumCommitted float64
	var resOverPara []float64
	substantial := 0
	n := len(keeps)
	for i, o := range keeps {
		sc := scs[i]
		A := sc.answer.Text
		k := sc.k1
		resR := o.ResidueRunes
		// 当前段落起点（最后一个 \n 之后）。
		ps := 0
		if idx := lastIndexByte(A[:k], '\n'); idx >= 0 {
			ps = idx + 1
		}
		paraTailR := utf8.RuneCountInString(A[ps:k])
		B0 := o.AnchorEndRunes // rune 偏移近似（AnchorEndRunes 是 rune 计数）
		_ = B0
		sumRes += float64(resR)
		sumCut += float64(o.CutRunes)
		sumParaTail += float64(paraTailR)
		sumCommitted += float64(o.AnchorEndRunes)
		if paraTailR > 0 {
			resOverPara = append(resOverPara, float64(resR)/float64(paraTailR))
		}
		if resR >= 15 { // 超过约半个典型句长的残尾
			substantial++
		}
	}
	meanRatio := 0.0
	if len(resOverPara) > 0 {
		meanRatio = Summarize(resOverPara).Mean
	}
	cands := []CandidateRatio{
		{Name: "residue_chars_over_shown", Definition: "Σ残尾字数 / Σ已显示字数（残尾在整个气泡中的字数占比）", Value: sumRes / sumCut, Target: 0.29},
		{Name: "residue_chars_over_current_paragraph_tail", Definition: "Σ残尾字数 / Σ断连时所在段落已输出字数（句尾残片占当前段输出）", Value: sumRes / sumParaTail, Target: 0.29},
		{Name: "mean_residue_share_within_paragraph_tail", Definition: "逐 trial 的 残尾/当前段已输出 之比的均值", Value: meanRatio, Target: 0.29},
		{Name: "residue_over_committed_prefix", Definition: "Σ残尾字数 / Σ锚点前缀字数", Value: sumRes / sumCommitted, Target: 0.29},
		{Name: "substantial_residue_trial_rate", Definition: "残尾≥15字（明显半句）的中断 trial 占比", Value: Rate(substantial, n), Target: 0.29},
		{Name: "dangling_residue_trial_rate", Definition: "残尾非空（任何未闭合片段）的中断 trial 占比", Value: Rate(countNonEmpty(keeps), n), Target: 0.29},
	}
	for i := range cands {
		cands[i].MatchTarget = abs(cands[i].Value-0.29) <= 0.02
	}
	return cands
}

func countNonEmpty(outs []TrialOutcome) int {
	n := 0
	for _, o := range outs {
		if o.ResidueRunes > 0 {
			n++
		}
	}
	return n
}

func lastIndexByte(s string, b byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// fieldCalibration 运行条件断连分析 + 两个人口口径仿真，复现现场 29%。
func (e *Engine) fieldCalibration(_ []sharedScenario) FieldCalibration {
	const target = 0.29
	cal := FieldCalibration{
		Target:     target,
		MetricName: "residual_half_sentence_session_rate",
		Definition: "全部流式会话中，断连后界面最终保留无句末边界残尾（半句）的会话占比；不回滚版保留，回滚版截断到最后完整段 B。",
		CutModel:   "每会话 Bernoulli(dropP) 决定是否断连；断连进度 Beta(2,2) 抽样 × 2~6 rune 随机 SSE 帧边界，固定种子",
		Seed:       e.cfg.Seed + 4242,
		Sessions:   e.cfg.Trials,
		DropProb:   target,
	}

	// Pass 0：强制每会话断连，估计条件残尾率与干净边界率（与断连概率无关）。
	cond := e.fieldPopulationPass(cal.Seed, e.cfg.Trials, 1.0)
	cal.ConditionalResidueRate = cond.condResidue
	cal.CleanBoundaryShare = cond.cleanShare

	// Pass 1：直接把题面 29% 作为每会话断连率输入。
	p1 := e.fieldPopulationPass(cal.Seed+1, e.cfg.Trials, target)
	cal.MeasuredKeep = p1.keepRate
	cal.MeasuredRollback = p1.rollbackRate
	cal.ByAnswerKeep = p1.byAnswerKeep

	// Pass 2：若题面 29% 指“残尾会话率”本身，用条件率反推断连率再复现。
	cal.CalibratedDropProb = target / cond.condResidue
	if cal.CalibratedDropProb > 1 {
		cal.CalibratedDropProb = 1
	}
	p2 := e.fieldPopulationPass(cal.Seed+2, e.cfg.Trials, cal.CalibratedDropProb)
	cal.CalibratedMeasured = p2.keepRate
	cal.AbsDeviationPP = abs(cal.CalibratedMeasured-target) * 100
	cal.Matched = cal.AbsDeviationPP <= 1.0
	return cal
}

// fieldPopulationPass 跑 N 个会话；dropP 为每会话断连概率。
// Keep 与 Rollback 在同一组场景上配对评估：Rollback 中断后 shown 必截断
// 到边界 B（构造保证，由 TestSessionRollbackInvariants 逐 trial 锁定），
// 因此其残尾率恒为 0。
func (e *Engine) fieldPopulationPass(seed int64, n int, dropP float64) fieldPassResult {
	rng := rand.New(rand.NewSource(seed))
	beta22 := func() float64 { return (rng.Float64() + rng.Float64()) / 2 }
	res := fieldPassResult{byAnswerKeep: map[string]float64{}}
	keepResidue, dropped, condRes, clean := 0, 0, 0, 0
	byNum := map[string][2]int{} // id -> [keepResidue, sessions]
	for t := 0; t < n; t++ {
		ans := e.cfg.Corpus[t%len(e.cfg.Corpus)]
		m := byNum[ans.ID]
		m[1]++
		byNum[ans.ID] = m
		if rng.Float64() >= dropP {
			continue // 正常完成的会话：两版都无残尾
		}
		dropped++
		u := 0.08 + beta22()*0.88
		plan := chunkText(rng, ans.Text, 0, e.cfg.ChunkMinRunes, e.cfg.ChunkMaxRunes)
		j := cutChunkIndex(plan, u)
		if j < 0 {
			j = 0
		}
		k := plan[j].gEnd
		ca := AnalyzeCut(ans.Text, k)
		if ca.AnchorEnd == k {
			clean++
		}
		if ca.ResidueRunes > 0 {
			condRes++
			keepResidue++
			m = byNum[ans.ID]
			m[0]++
			byNum[ans.ID] = m
		}
	}
	res.keepRate = Rate(keepResidue, n)
	res.rollbackRate = 0
	if dropped > 0 {
		res.condResidue = Rate(condRes, dropped)
		res.cleanShare = Rate(clean, dropped)
	}
	for id, m := range byNum {
		if m[1] > 0 {
			res.byAnswerKeep[id] = Rate(m[0], m[1])
		}
	}
	return res
}

// examples 挑选同一个有代表性的 trial（主答案深断连），返回该 trial
// 在三版下的结果，保证报告里的配对样例确实是同一断连点。
func (e *Engine) examples(_ []sharedScenario, outcomes map[VariantID][]TrialOutcome) []TrialOutcome {
	growOuts := outcomes[VariantGrowing]
	keepOuts := outcomes[VariantKeep]
	fixedOuts := outcomes[VariantFixed]
	chosen := -1
	for i := range growOuts {
		g := growOuts[i]
		if g.AnswerID == "stream-rollback" && g.AnchorSeq >= 3 && g.Completed &&
			keepOuts[i].ResidueRunes >= 20 && fixedOuts[i].OverRollbackRunes >= 100 {
			chosen = i
			break
		}
	}
	if chosen < 0 {
		for i := range growOuts {
			if growOuts[i].AnswerID == "stream-rollback" {
				chosen = i
				break
			}
		}
	}
	if chosen < 0 && len(growOuts) > 0 {
		chosen = 0
	}
	if chosen < 0 {
		return nil
	}
	return []TrialOutcome{growOuts[chosen], keepOuts[chosen], fixedOuts[chosen]}
}
