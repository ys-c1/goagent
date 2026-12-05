package toolcode

import (
	"fmt"
	"math"
	"sort"
)

// Record 是调用日志中的一条逐调用记录。它同时携带：
//   - 日志权威语义 TruthClass（来自工具网关 + 异步任务库的真实处置，独立于模型判定）；
//   - 现状模型的零/非零二分判定 BinaryLabel/BinaryWrong；
//   - 两种策略下的确定性重试生命周期模拟字段（供重试账本与独立审计重算）。
type Record struct {
	CallID string `json:"call_id"`
	Seq    int    `json:"seq"`
	Group  string `json:"group"`
	Tool   string `json:"tool"`
	Code   int    `json:"code"`

	// 权威日志真值
	TruthClass   Class  `json:"truth_class"`
	TruthFailure bool   `json:"truth_failure"` // 真实错误（400/403/429/503）；202 不是失败
	Retryable    bool   `json:"retryable"`     // 码是否属于可重试集合 R
	SemanticAct  Action `json:"semantic_action"`

	// 模型现状：只看是否为零
	BinaryLabel  string `json:"binary_label"`  // "success"（code==0）或 "failure"（code!=0）
	BinaryAction Action `json:"binary_action"` // 0→complete；非零一律 retry
	BinaryWrong  bool   `json:"binary_wrong"`  // 二分把非失败调用判成失败（恰为 202）

	// 生命周期模拟（最多 3 次尝试；规则见 BuildRecords 注释）
	BinaryExtraAttempts   int  `json:"binary_extra_attempts"`   // 二分策略在首调之外的重试次数
	SemanticExtraAttempts int  `json:"semantic_extra_attempts"` // 语义策略在首调之外的重试次数
	DuplicateJobs         int  `json:"duplicate_jobs"`          // 二分误重试 202 造成的多余异步任务
	PollCalls             int  `json:"poll_calls"`              // 语义策略对 202 的轮询次数
	Recovered             bool `json:"recovered"`               // 可重试错误经重试恢复
}

// BuildRecords 把固定计数矩阵展开为逐调用日志。展开顺序按工具注册顺序、
// 码按 AllCodes 顺序分块；计数严格等于矩阵，因此日志总量与设计完全一致、可复算。
//
// 生命周期模拟规则（确定性、保守、可在审计脚本中逐行重算）：
//   - code=0：两策略都直接完成，无额外动作；
//   - code=202：真值 accepted。二分判失败并重试到 3 次尝试上限，每次重提都
//     新建一个异步任务（二分重试路径不带幂等键），故每条产生 2 个重复任务；
//     语义策略改为轮询，设计上每个任务 2 次轮询内完成，不重提；
//   - 400/403 永久错误：二分同样重试 2 次（共 3 次）且结果不变，全部是浪费；
//     语义策略按 ActionFix 立即停止；
//   - 429/503 可重试错误：两策略都重试 1 次即恢复（瞬时故障设计）；
//     区别在语义策略的重试由 R 集合显式授权并带退避/幂等要求。
func BuildRecords(tools []ToolDesign) []Record {
	recs := make([]Record, 0, 1600)
	seq := 0
	call := 0
	for _, t := range tools {
		for _, code := range AllCodes() {
			n := t.Counts[code]
			for i := 0; i < n; i++ {
				seq++
				call++
				r := Record{
					CallID: fmt.Sprintf("C%04d", call),
					Seq:    seq,
					Group:  t.GroupID,
					Tool:   t.Tool,
					Code:   code,
				}
				fillRecord(&r)
				recs = append(recs, r)
			}
		}
	}
	return recs
}

func fillRecord(r *Record) {
	// 现状二分判定（题目所述模型行为）。
	if r.Code == CodeOK {
		r.BinaryLabel = "success"
		r.BinaryAction = ActionComplete
	} else {
		r.BinaryLabel = "failure"
		r.BinaryAction = ActionRetry
	}

	switch r.Code {
	case CodeOK:
		r.TruthClass = ClassOK
		r.SemanticAct = ActionComplete
	case CodeAccepted:
		r.TruthClass = ClassAccepted
		r.SemanticAct = ActionPoll
		r.BinaryWrong = true // 202 被当成失败：唯一的系统性误判来源
		// 二分：重试 2 次 → 3 次提交、3 个任务；原任务之外 2 个重复。
		r.BinaryExtraAttempts = 2
		r.DuplicateJobs = 2
		// 语义：轮询 2 次内完成，不重提。
		r.PollCalls = 2
	case CodeBadRequest, CodeForbidden:
		sem := codeSemantics[r.Code]
		r.TruthClass = sem.Class
		r.TruthFailure = true
		r.SemanticAct = sem.Action
		// 二分对永久错误也盲目重试 2 次，全部浪费。
		r.BinaryExtraAttempts = 2
	case CodeRateLimited, CodeUnavailable:
		sem := codeSemantics[r.Code]
		r.TruthClass = sem.Class
		r.TruthFailure = true
		r.Retryable = true
		r.SemanticAct = sem.Action
		// 可重试错误：两条策略都重试 1 次并恢复。
		r.BinaryExtraAttempts = 1
		r.SemanticExtraAttempts = 1
		r.Recovered = true
	default:
		// 码域外（如漂移实验的 409 不进主日志）：fail-closed。
		r.TruthClass = ClassUnknown
		r.SemanticAct = ActionEscalate
	}
}

// ToolStat 是单个示例工具的对账统计。
type ToolStat struct {
	GroupID string      `json:"group"`
	Group   string      `json:"group_name"`
	Tool    string      `json:"tool"`
	Title   string      `json:"title"`
	N       int         `json:"calls"`
	Codes   map[int]int `json:"code_counts"`

	NonZero        int `json:"nonzero_calls"` // code!=0（二分判失败次数）
	Async          int `json:"async_202"`     // code=202（异步受理）
	TrueError      int `json:"true_failure"`  // 真实错误码调用数
	RetryableCalls int `json:"retryable_calls"`
	PermanentCalls int `json:"permanent_calls"`
	Misjudged      int `json:"binary_misjudged"` // 二分误判次数 = Async

	AsyncShare         float64 `json:"async_share"`          // Async / N
	BinaryFailureShare float64 `json:"binary_failure_share"` // NonZero / N
	TrueFailureShare   float64 `json:"true_failure_share"`   // TrueError / N
	DeviationPP        float64 `json:"deviation_pp"`         // |二分失败占比 − 日志真实失败占比|（百分点）
}

// GroupStat 是四组工具的组级对账统计。
type GroupStat struct {
	GroupID string   `json:"group"`
	Group   string   `json:"group_name"`
	Tools   []string `json:"tools"`
	N       int      `json:"calls"`

	NonZero   int `json:"nonzero_calls"`
	Async     int `json:"async_202"`
	TrueError int `json:"true_failure"`
	Misjudged int `json:"binary_misjudged"`

	AsyncShare         float64 `json:"async_share"`
	BinaryFailureShare float64 `json:"binary_failure_share"`
	TrueFailureShare   float64 `json:"true_failure_share"`
	DeviationPP        float64 `json:"deviation_pp"`
}

// MisjudgeCell 是一条误判明细：某组某工具的某个码值被二分误判。
type MisjudgeCell struct {
	GroupID            string  `json:"group"`
	Group              string  `json:"group_name"`
	Tool               string  `json:"tool"`
	Code               int     `json:"code"`
	MisjudgedCalls     int     `json:"misjudged_calls"`
	ToolCalls          int     `json:"tool_calls"`
	CodeSharePP        float64 `json:"code_share_pp"`        // 该码占该工具调用的比例（百分点）
	BinaryFailureShare float64 `json:"binary_failure_share"` // 该工具二分判失败占比
	TrueFailureShare   float64 `json:"true_failure_share"`   // 日志真实失败占比
	DeviationPP        float64 `json:"deviation_pp"`         // 占比偏差
	Consequence        string  `json:"consequence"`
}

// Confusion 是以“真实失败”为正类的二分混淆矩阵。
type Confusion struct {
	N  int `json:"n"`
	TP int `json:"true_positive"`  // 真实错误且二分判失败（400/403/429/503）
	FP int `json:"false_positive"` // 202 被二分判失败
	TN int `json:"true_negative"`  // 码 0 且二分判成功
	FN int `json:"false_negative"` // 真实错误却被判成功（恒 0）

	BinaryFailureVerdicts      int     `json:"binary_failure_verdicts"` // TP+FP = 非零总数
	FalseFailureRate           float64 `json:"false_failure_rate"`      // FP/N：总体误判率
	AsyncShare                 float64 `json:"async_share"`             // N202/N：异步返回占比
	ConditionalFalseAlarm      float64 `json:"conditional_false_alarm"` // FP / 二分失败判定数
	BinaryOrientationFlipError float64 `json:"flip_orientation_error"`  // 若把非零全判成功的错误率 = TP/N
}

// Ledger 是两种策略的重试生命周期账本。
type Ledger struct {
	OriginalCalls             int `json:"original_calls"`
	BinaryExtraAttempts       int `json:"binary_extra_attempts"`
	SemanticExtraAttempts     int `json:"semantic_extra_attempts"`
	BinaryTotalInvocations    int `json:"binary_total_invocations"`
	SemanticTotalInvocations  int `json:"semantic_total_invocations"`
	DuplicateAsyncJobs        int `json:"duplicate_async_jobs"`
	PollCalls                 int `json:"poll_calls"`
	WastedPermanentRetries    int `json:"wasted_permanent_retries"`
	BlindRetryableRetries     int `json:"blind_retryable_retries"`
	AsyncFalseFailureVerdicts int `json:"async_false_failure_verdicts"`
	RecoveredRetryable        int `json:"recovered_retryable_calls"`
}

// CatalogStats 是语义目录的维护成本计量。
type CatalogStats struct {
	Entries              int   `json:"semantic_entries"`       // 目录 Spec 总数
	ZeroEntries          int   `json:"zero_entries"`           // 每工具码 0 一条
	NonZeroBindings      int   `json:"nonzero_bindings"`       // 实际出现的 工具×非零码 绑定数
	DistinctNonZeroCodes int   `json:"distinct_nonzero_codes"` // 5
	Tools                int   `json:"tools"`
	Groups               int   `json:"groups"`
	FullVocabularyMax    int   `json:"full_vocabulary_max_entries"` // 若每工具登记全部 0+5 码 = 8*6
	RetryableCodes       []int `json:"retryable_codes"`
	RetryableCount       int   `json:"retryable_count"`
}

// Report 是一次完整对账的结果。
type Report struct {
	Records    []Record       `json:"-"`
	ToolStats  []ToolStat     `json:"tool_stats"`
	GroupStats []GroupStat    `json:"group_stats"`
	Misjudges  []MisjudgeCell `json:"misjudgments"`
	Confusion  Confusion      `json:"confusion"`
	Ledger     Ledger         `json:"ledger"`
	Catalog    CatalogStats   `json:"catalog_stats"`
	ColumnSums map[int]int    `json:"column_sums"`
}

// Analyze 从逐调用日志聚合出全部对账表与恒等式数据。
func Analyze(tools []ToolDesign, cat *Catalog, recs []Record) Report {
	rep := Report{Records: recs, ColumnSums: map[int]int{}}

	toolByID := map[string]ToolDesign{}
	for _, t := range tools {
		toolByID[t.Tool] = t
	}

	// 每工具聚合。
	type tacc struct {
		stat ToolStat
	}
	acc := map[string]*tacc{}
	for _, t := range tools {
		acc[t.Tool] = &tacc{stat: ToolStat{
			GroupID: t.GroupID, Group: t.Group, Tool: t.Tool, Title: t.Title,
			Codes: map[int]int{},
		}}
	}
	for _, r := range recs {
		a := acc[r.Tool]
		a.stat.N++
		a.stat.Codes[r.Code]++
		rep.ColumnSums[r.Code]++
		if r.Code != CodeOK {
			a.stat.NonZero++
		}
		if r.Code == CodeAccepted {
			a.stat.Async++
			a.stat.Misjudged++
		}
		if r.TruthFailure {
			a.stat.TrueError++
		}
		if r.Retryable {
			a.stat.RetryableCalls++
		}
		if r.TruthClass == ClassPermanent {
			a.stat.PermanentCalls++
		}
	}

	for _, t := range tools {
		s := acc[t.Tool].stat
		s.AsyncShare = rate(s.Async, s.N)
		s.BinaryFailureShare = rate(s.NonZero, s.N)
		s.TrueFailureShare = rate(s.TrueError, s.N)
		s.DeviationPP = round2(math.Abs(s.BinaryFailureShare-s.TrueFailureShare) * 100)
		rep.ToolStats = append(rep.ToolStats, s)

		// 误判明细：只有 202 单元（二分把异步受理判成失败）。
		if s.Async > 0 {
			rep.Misjudges = append(rep.Misjudges, MisjudgeCell{
				GroupID: s.GroupID, Group: s.Group, Tool: s.Tool, Code: CodeAccepted,
				MisjudgedCalls: s.Async, ToolCalls: s.N,
				CodeSharePP:        round2(rate(s.Async, s.N) * 100),
				BinaryFailureShare: round2(s.BinaryFailureShare * 100),
				TrueFailureShare:   round2(s.TrueFailureShare * 100),
				DeviationPP:        s.DeviationPP,
				Consequence:        "202 异步受理被零/非零二分判为失败：模型重试提交，产生重复异步任务且永远不会去轮询原任务",
			})
		}
	}

	// 组级聚合（保持 Groups 顺序）。
	for _, g := range Groups() {
		gs := GroupStat{GroupID: g.ID, Group: g.Name}
		for _, t := range tools {
			if t.GroupID != g.ID {
				continue
			}
			s := acc[t.Tool].stat
			gs.Tools = append(gs.Tools, t.Tool)
			gs.N += s.N
			gs.NonZero += s.NonZero
			gs.Async += s.Async
			gs.TrueError += s.TrueError
			gs.Misjudged += s.Misjudged
		}
		gs.AsyncShare = rate(gs.Async, gs.N)
		gs.BinaryFailureShare = rate(gs.NonZero, gs.N)
		gs.TrueFailureShare = rate(gs.TrueError, gs.N)
		gs.DeviationPP = round2(math.Abs(gs.BinaryFailureShare-gs.TrueFailureShare) * 100)
		rep.GroupStats = append(rep.GroupStats, gs)
	}

	// 混淆矩阵与恒等式。
	var n0, n202, nErr int
	var led Ledger
	for _, r := range recs {
		switch r.Code {
		case CodeOK:
			n0++
		case CodeAccepted:
			n202++
		default:
			nErr++
		}
		led.BinaryExtraAttempts += r.BinaryExtraAttempts
		led.SemanticExtraAttempts += r.SemanticExtraAttempts
		led.DuplicateAsyncJobs += r.DuplicateJobs
		led.PollCalls += r.PollCalls
		if r.TruthClass == ClassPermanent {
			led.WastedPermanentRetries += r.BinaryExtraAttempts
		}
		if r.TruthClass == ClassRetryable {
			led.BlindRetryableRetries += r.BinaryExtraAttempts
		}
		if r.Code == CodeAccepted {
			led.AsyncFalseFailureVerdicts++
		}
		if r.Recovered {
			led.RecoveredRetryable++
		}
	}
	N := len(recs)
	rep.Confusion = Confusion{
		N: N, TP: nErr, FP: n202, TN: n0, FN: 0,
		BinaryFailureVerdicts:      nErr + n202,
		FalseFailureRate:           rate(n202, N),
		AsyncShare:                 rate(n202, N),
		ConditionalFalseAlarm:      rate(n202, nErr+n202),
		BinaryOrientationFlipError: rate(nErr, N),
	}
	led.OriginalCalls = N
	led.BinaryTotalInvocations = N + led.BinaryExtraAttempts
	led.SemanticTotalInvocations = N + led.SemanticExtraAttempts
	rep.Ledger = led

	// 目录/维护计量。
	specs := cat.Specs()
	retry := cat.RetryableCodes()
	rep.Catalog = CatalogStats{
		Entries:              len(specs),
		Tools:                len(tools),
		Groups:               len(Groups()),
		DistinctNonZeroCodes: len(NonZeroCodes),
		FullVocabularyMax:    len(tools) * (1 + len(NonZeroCodes)),
		RetryableCount:       cat.RetryableCodeCount(),
	}
	for _, s := range specs {
		if s.Code == CodeOK {
			rep.Catalog.ZeroEntries++
		} else {
			rep.Catalog.NonZeroBindings++
		}
	}
	codes := make([]int, 0, len(retry))
	for c := range retry {
		codes = append(codes, c)
	}
	sort.Ints(codes)
	rep.Catalog.RetryableCodes = codes

	// 误判明细按工具在 DesignTools 中的顺序已天然有序（G2 两工具、G3 一工具）。
	return rep
}

func rate(num, den int) float64 {
	if den == 0 {
		return 0
	}
	return float64(num) / float64(den)
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Check 是一条可机器判定的证据断言。
type Check struct {
	Name     string `json:"name"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	Pass     bool   `json:"pass"`
}

// RunChecks 对报告与目录执行题目要求的全部钉死断言。
// add 参数顺序统一为：名称、期望值、是否通过、实际值。
func RunChecks(tools []ToolDesign, cat *Catalog, recs []Record, rep Report) []Check {
	var checks []Check
	add := func(name, expected string, pass bool, actual string) {
		checks = append(checks, Check{Name: name, Expected: expected, Actual: actual, Pass: pass})
	}

	matrixProblems := MatrixCheck(tools)
	add("设计矩阵结构（8 工具/4 组/每组 2/每工具 200/恰五种非零码）", "无问题",
		len(matrixProblems) == 0, fmt.Sprintf("problems=%v", matrixProblems))

	N := len(recs)
	add("日志总条数", "1600", N == 1600, fmt.Sprintf("%d", N))
	add("码 0 调用数", "1055", rep.ColumnSums[CodeOK] == 1055, fmt.Sprintf("%d", rep.ColumnSums[CodeOK]))
	add("202 异步受理数", "180", rep.ColumnSums[CodeAccepted] == 180, fmt.Sprintf("%d", rep.ColumnSums[CodeAccepted]))
	add("400 计数", "79", rep.ColumnSums[CodeBadRequest] == 79, fmt.Sprintf("%d", rep.ColumnSums[CodeBadRequest]))
	add("403 计数", "62", rep.ColumnSums[CodeForbidden] == 62, fmt.Sprintf("%d", rep.ColumnSums[CodeForbidden]))
	add("429 计数", "100", rep.ColumnSums[CodeRateLimited] == 100, fmt.Sprintf("%d", rep.ColumnSums[CodeRateLimited]))
	add("503 计数", "124", rep.ColumnSums[CodeUnavailable] == 124, fmt.Sprintf("%d", rep.ColumnSums[CodeUnavailable]))

	// 核心恒等式：二分误判次数 == 202 数；误判率 == 异步返回占比。
	identity := rep.Confusion.FalseFailureRate == rep.Confusion.AsyncShare &&
		rep.Confusion.FP == rep.ColumnSums[CodeAccepted] &&
		rep.Confusion.FalseFailureRate == 0.1125
	add("恒等式：二分误判率 = 异步返回占比 = 180/1600 = 11.25%", "ε=P(202)=0.1125", identity,
		fmt.Sprintf("ε=%.4f p202=%.4f FP=%d", rep.Confusion.FalseFailureRate, rep.Confusion.AsyncShare, rep.Confusion.FP))

	// 四组非零误判次数（= 各组 202 数）。
	wantGroupMis := map[string]int{"G1": 0, "G2": 140, "G3": 40, "G4": 0}
	gotGroupMis := map[string]int{}
	for _, g := range rep.GroupStats {
		gotGroupMis[g.GroupID] = g.Misjudged
	}
	groupOK := gotGroupMis["G1"] == wantGroupMis["G1"] && gotGroupMis["G2"] == wantGroupMis["G2"] &&
		gotGroupMis["G3"] == wantGroupMis["G3"] && gotGroupMis["G4"] == wantGroupMis["G4"]
	add("四组非零误判次数 G1/G2/G3/G4", "0/140/40/0", groupOK,
		fmt.Sprintf("%d/%d/%d/%d", gotGroupMis["G1"], gotGroupMis["G2"], gotGroupMis["G3"], gotGroupMis["G4"]))

	// 误判明细三行：工具/码/偏差 pp。
	wantCells := []MisjudgeCell{
		{Tool: "export_report", Code: 202, MisjudgedCalls: 60, DeviationPP: 30},
		{Tool: "batch_index", Code: 202, MisjudgedCalls: 80, DeviationPP: 40},
		{Tool: "webhook_send", Code: 202, MisjudgedCalls: 40, DeviationPP: 20},
	}
	cellsOK := len(rep.Misjudges) == len(wantCells)
	for i, w := range wantCells {
		if i >= len(rep.Misjudges) {
			cellsOK = false
			break
		}
		got := rep.Misjudges[i]
		if got.Tool != w.Tool || got.Code != w.Code || got.MisjudgedCalls != w.MisjudgedCalls ||
			math.Abs(got.DeviationPP-w.DeviationPP) > 1e-9 {
			cellsOK = false
		}
	}
	add("误判明细恰 3 条（export_report/202/30pp, batch_index/202/40pp, webhook_send/202/20pp）", "3 cells", cellsOK,
		fmt.Sprintf("%d cells: %v", len(rep.Misjudges), misjudgeBrief(rep.Misjudges)))

	// 混淆矩阵。
	cf := rep.Confusion
	confOK := cf.TP == 365 && cf.FP == 180 && cf.TN == 1055 && cf.FN == 0
	add("混淆矩阵 TP/FP/TN/FN = 365/180/1055/0", "365/180/1055/0", confOK,
		fmt.Sprintf("%d/%d/%d/%d", cf.TP, cf.FP, cf.TN, cf.FN))
	add("模型 545 个失败判定中假警报占比 180/545 = 33.03%", "33.03%",
		math.Abs(cf.ConditionalFalseAlarm*100-33.0275) < 0.01,
		fmt.Sprintf("%.2f%%", cf.ConditionalFalseAlarm*100))

	// 语义分类对全部日志零误判（目录语义 == 日志权威真值）。
	mismatch := 0
	for _, r := range recs {
		_, class, _ := cat.Classify(r.Tool, r.Code)
		if class != r.TruthClass {
			mismatch++
		}
	}
	add("语义分类对 1600 条日志逐条判定与权威真值一致", "0 mismatch", mismatch == 0,
		fmt.Sprintf("%d mismatch", mismatch))

	// 可重试集合基数。
	R := cat.RetryableCodes()
	rOK := len(R) == 2 && R[CodeRateLimited] && R[CodeUnavailable] && !R[CodeAccepted] &&
		cat.RetryableCodeCount() == rep.Catalog.RetryableCount && rep.Catalog.RetryableCount == 2
	add("可重试错误集合 R={429,503}，|R|=2 = 语义可重试码数；202 属受理不属重试", "{429,503} size=2", rOK,
		fmt.Sprintf("%v size=%d", rep.Catalog.RetryableCodes, rep.Catalog.RetryableCount))

	// 维护目录计量。
	add("语义目录条目 = 36（8 个零码 + 28 个工具×非零码绑定）", "36 = 8+28",
		rep.Catalog.Entries == 36 && rep.Catalog.ZeroEntries == 8 && rep.Catalog.NonZeroBindings == 28,
		fmt.Sprintf("entries=%d zero=%d bindings=%d", rep.Catalog.Entries, rep.Catalog.ZeroEntries, rep.Catalog.NonZeroBindings))

	// 重试账本。
	L := rep.Ledger
	ledOK := L.DuplicateAsyncJobs == 360 && L.WastedPermanentRetries == 282 &&
		L.BinaryExtraAttempts == 866 && L.SemanticExtraAttempts == 224 &&
		L.PollCalls == 360 && L.RecoveredRetryable == 224 &&
		L.BinaryTotalInvocations == 2466 && L.SemanticTotalInvocations == 1824
	add("重试账本：重复异步任务 360、永久错误浪费重试 282、二分额外尝试 866、语义额外 224、轮询 360、恢复 224",
		"360/282/866/224/360/224", ledOK,
		fmt.Sprintf("dup=%d waste=%d binExtra=%d semExtra=%d poll=%d recov=%d binInv=%d semInv=%d",
			L.DuplicateAsyncJobs, L.WastedPermanentRetries, L.BinaryExtraAttempts, L.SemanticExtraAttempts,
			L.PollCalls, L.RecoveredRetryable, L.BinaryTotalInvocations, L.SemanticTotalInvocations))

	return checks
}

func misjudgeBrief(cells []MisjudgeCell) string {
	parts := make([]string, 0, len(cells))
	for _, c := range cells {
		parts = append(parts, fmt.Sprintf("%s/%d/%.0fpp", c.Tool, c.Code, c.DeviationPP))
	}
	return fmt.Sprintf("%v", parts)
}
