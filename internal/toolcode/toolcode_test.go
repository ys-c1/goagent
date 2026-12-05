package toolcode

import (
	"math"
	"testing"
)

func newLab(t *testing.T) ([]ToolDesign, *Catalog, []Record, Report) {
	t.Helper()
	tools := DesignTools()
	if probs := MatrixCheck(tools); len(probs) != 0 {
		t.Fatalf("设计矩阵约束失败: %v", probs)
	}
	cat := DefaultCatalog()
	recs := BuildRecords(tools)
	rep := Analyze(tools, cat, recs)
	return tools, cat, recs, rep
}

func TestDesignMatrixShape(t *testing.T) {
	tools := DesignTools()
	if len(tools) != 8 {
		t.Fatalf("示例工具应为 8 个，实际 %d", len(tools))
	}
	groups := map[string]int{}
	for _, td := range tools {
		groups[td.GroupID]++
		sum := 0
		for code, n := range td.Counts {
			if n <= 0 && code != 0 {
				// 矩阵中只允许显式列出的正计数。
			}
			sum += n
		}
		if sum != CallsPerTool {
			t.Errorf("%s 计数合计 %d ≠ %d", td.Tool, sum, CallsPerTool)
		}
	}
	if len(groups) != 4 {
		t.Fatalf("应有 4 组，实际 %d", len(groups))
	}
	for g, n := range groups {
		if n != 2 {
			t.Errorf("组 %s 应有 2 个工具，实际 %d", g, n)
		}
	}
	if len(NonZeroCodes) != 5 {
		t.Fatalf("非零码应取五种，实际 %d: %v", len(NonZeroCodes), NonZeroCodes)
	}
	want := map[int]int{202: 180, 400: 79, 403: 62, 429: 100, 503: 124, 0: 1055}
	for code, wantN := range want {
		got := 0
		for _, td := range tools {
			got += td.Counts[code]
		}
		if got != wantN {
			t.Errorf("码 %d 总计数 = %d，期望 %d", code, got, wantN)
		}
	}
}

func TestRetryableSetCardinality(t *testing.T) {
	_, cat, _, _ := newLab(t)
	R := cat.RetryableCodes()
	if len(R) != 2 {
		t.Fatalf("可重试集合基数应为 2，实际 %d (%v)", len(R), R)
	}
	if !R[CodeRateLimited] || !R[CodeUnavailable] {
		t.Errorf("R 应恰为 {429,503}，实际 %v", R)
	}
	if R[CodeAccepted] {
		t.Errorf("202 是异步受理而非可重试错误，不得进入 R")
	}
	// 题目要求：集合等于语义上可重试的返回码数——派生计数与集合基数一致。
	if n := cat.RetryableCodeCount(); n != len(R) || n != 2 {
		t.Errorf("RetryableCodeCount=%d, len(R)=%d", n, len(R))
	}
	// 目录中语义类为 retryable 的不同码种数同样为 2。
	classCodes := map[int]bool{}
	for _, s := range cat.Specs() {
		if s.Class == ClassRetryable {
			classCodes[s.Code] = true
		}
	}
	if len(classCodes) != 2 {
		t.Errorf("ClassRetryable 码种数 = %d，期望 2", len(classCodes))
	}
}

func TestCodeSemantics(t *testing.T) {
	_, cat, _, _ := newLab(t)
	cases := []struct {
		tool       string
		code       int
		wantClass  Class
		wantAction Action
		retryable  bool
	}{
		{"export_report", 202, ClassAccepted, ActionPoll, false},
		{"batch_index", 202, ClassAccepted, ActionPoll, false},
		{"webhook_send", 202, ClassAccepted, ActionPoll, false},
		{"kb_search", 0, ClassOK, ActionComplete, false},
		{"kb_search", 429, ClassRetryable, ActionRetry, true},
		{"llm_generate", 503, ClassRetryable, ActionRetry, true},
		{"payment_charge", 503, ClassRetryable, ActionRetry, true},
		{"create_ticket", 400, ClassPermanent, ActionFix, false},
		{"doc_read", 403, ClassPermanent, ActionFix, false},
	}
	for _, tc := range cases {
		spec, class, action := cat.Classify(tc.tool, tc.code)
		if class != tc.wantClass || action != tc.wantAction || spec.Retryable != tc.retryable {
			t.Errorf("%s/%d => class=%s action=%s retry=%v，期望 %s/%s/%v",
				tc.tool, tc.code, class, action, spec.Retryable, tc.wantClass, tc.wantAction, tc.retryable)
		}
	}
	// 未登记码 fail-closed。
	_, class, action := cat.Classify("create_ticket", 409)
	if class != ClassUnknown || action != ActionEscalate {
		t.Errorf("未登记 409 应 Unknown/Escalate，实际 %s/%s", class, action)
	}
}

func TestBinaryIdentityAndConfusion(t *testing.T) {
	_, _, recs, rep := newLab(t)
	if len(recs) != 1600 {
		t.Fatalf("日志应为 1600 条，实际 %d", len(recs))
	}
	cf := rep.Confusion
	if cf.FP != 180 || cf.TP != 365 || cf.TN != 1055 || cf.FN != 0 {
		t.Fatalf("混淆矩阵错误: %+v", cf)
	}
	// 核心命题：二分误判次数 = 202 数；误判率恒等于异步返回占比。
	if cf.FalseFailureRate != cf.AsyncShare {
		t.Errorf("误判率 %.6f ≠ 异步占比 %.6f", cf.FalseFailureRate, cf.AsyncShare)
	}
	if math.Abs(cf.FalseFailureRate-0.1125) > 1e-12 {
		t.Errorf("误判率应为 11.25%%，实际 %.6f", cf.FalseFailureRate)
	}
	if math.Abs(cf.ConditionalFalseAlarm-180.0/545.0) > 1e-12 {
		t.Errorf("条件假警报率应为 180/545，实际 %.6f", cf.ConditionalFalseAlarm)
	}
	// 反向翻转（非零全判成功）牺牲的是真实错误：22.8125%。
	if math.Abs(cf.BinaryOrientationFlipError-365.0/1600) > 1e-12 {
		t.Errorf("翻转方向错误率应为 365/1600，实际 %.6f", cf.BinaryOrientationFlipError)
	}
}

func TestGroupMisjudgmentCounts(t *testing.T) {
	_, _, _, rep := newLab(t)
	want := map[string]int{"G1": 0, "G2": 140, "G3": 40, "G4": 0}
	for _, g := range rep.GroupStats {
		if g.Misjudged != want[g.GroupID] {
			t.Errorf("组 %s 误判次数 = %d，期望 %d", g.GroupID, g.Misjudged, want[g.GroupID])
		}
		if g.N != 400 {
			t.Errorf("组 %s 调用数 = %d，期望 400", g.GroupID, g.N)
		}
	}
}

func TestMisjudgmentCellsAndDeviation(t *testing.T) {
	_, _, _, rep := newLab(t)
	if len(rep.Misjudges) != 3 {
		t.Fatalf("误判明细应为 3 条，实际 %d: %+v", len(rep.Misjudges), rep.Misjudges)
	}
	want := []struct {
		tool string
		n    int
		dev  float64
	}{
		{"export_report", 60, 30},
		{"batch_index", 80, 40},
		{"webhook_send", 40, 20},
	}
	for i, w := range want {
		c := rep.Misjudges[i]
		if c.Tool != w.tool || c.Code != 202 || c.MisjudgedCalls != w.n {
			t.Errorf("明细[%d] = %+v，期望工具 %s 次数 %d 码 202", i, c, w.tool, w.n)
		}
		if math.Abs(c.DeviationPP-w.dev) > 1e-9 {
			t.Errorf("%s 偏差 = %.2fpp，期望 %.0fpp", c.Tool, c.DeviationPP, w.dev)
		}
	}
}

func TestSemanticPolicyZeroMismatch(t *testing.T) {
	_, cat, recs, _ := newLab(t)
	for _, r := range recs {
		_, class, _ := cat.Classify(r.Tool, r.Code)
		if class != r.TruthClass {
			t.Errorf("记录 %s %s/%d：分类 %s ≠ 真值 %s", r.CallID, r.Tool, r.Code, class, r.TruthClass)
		}
	}
}

func TestRetryLedger(t *testing.T) {
	_, _, _, rep := newLab(t)
	L := rep.Ledger
	cases := []struct {
		name string
		got  int
		want int
	}{
		{"重复异步任务", L.DuplicateAsyncJobs, 360},
		{"永久错误浪费重试", L.WastedPermanentRetries, 282},
		{"二分额外尝试", L.BinaryExtraAttempts, 866},
		{"语义额外尝试", L.SemanticExtraAttempts, 224},
		{"轮询次数", L.PollCalls, 360},
		{"可重试恢复", L.RecoveredRetryable, 224},
		{"二分总调用", L.BinaryTotalInvocations, 2466},
		{"语义总调用", L.SemanticTotalInvocations, 1824},
		{"202 假失败判定", L.AsyncFalseFailureVerdicts, 180},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %d，期望 %d", c.name, c.got, c.want)
		}
	}
}

func TestCatalogMaintenanceCount(t *testing.T) {
	_, cat, _, rep := newLab(t)
	if len(cat.Specs()) != 36 {
		t.Fatalf("目录条目应为 36，实际 %d", len(cat.Specs()))
	}
	if rep.Catalog.ZeroEntries != 8 || rep.Catalog.NonZeroBindings != 28 {
		t.Errorf("零码条目 %d/非零绑定 %d，期望 8/28", rep.Catalog.ZeroEntries, rep.Catalog.NonZeroBindings)
	}
	if rep.Catalog.FullVocabularyMax != 48 {
		t.Errorf("全码位文档上限应为 48，实际 %d", rep.Catalog.FullVocabularyMax)
	}
}

func TestDriftCodeRequiresRegistration(t *testing.T) {
	cat := DefaultCatalog()
	const tool, driftCode = "create_ticket", 409
	_, class, action := cat.Classify(tool, driftCode)
	if class != ClassUnknown || action != ActionEscalate {
		t.Fatalf("漂移码 409 登记前应 unknown/escalate，实际 %s/%s", class, action)
	}
	if err := cat.Register(Spec{
		Group: "G3", Tool: tool, Code: driftCode,
		Class: ClassRetryable, Retryable: true, Action: ActionRetry,
		Meaning: "冲突（乐观锁版本过期）", Hint: "刷新状态并带版本号/幂等键重试",
	}); err != nil {
		t.Fatalf("登记漂移码失败: %v", err)
	}
	spec, class, action := cat.Classify(tool, driftCode)
	if class != ClassRetryable || action != ActionRetry || !spec.Retryable {
		t.Fatalf("登记后 409 应 retryable/retry，实际 %s/%s", class, action)
	}
	// 重复登记必须报错。
	if err := cat.Register(Spec{Tool: tool, Code: driftCode, Class: ClassRetryable}); err == nil {
		t.Error("重复登记同一 (tool,code) 应返回错误")
	}
}

func TestRunChecksAllPass(t *testing.T) {
	tools, cat, recs, rep := newLab(t)
	checks := RunChecks(tools, cat, recs, rep)
	failed := 0
	for _, c := range checks {
		if !c.Pass {
			failed++
			t.Errorf("断言失败: %s | expected=%s actual=%s", c.Name, c.Expected, c.Actual)
		}
	}
	if len(checks) < 10 {
		t.Errorf("证据断言数量应≥10，实际 %d", len(checks))
	}
	if failed != 0 {
		t.Fatalf("%d/%d 条证据断言失败", failed, len(checks))
	}
}
