package eval

import (
	"errors"
	"math"
	"os"
	"testing"
	"time"
)

func testCfg() AuditConfig { return DefaultConfig() }

// TestGenerateScaleAndShape 锁定工单给定的示例规模：2000 条 / 200 用户 / 每用户 10 条，
// 以及四个候选键的真实基数。
func TestGenerateScaleAndShape(t *testing.T) {
	cfg := testCfg()
	samples, err := Generate(cfg)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(samples) != 2000 {
		t.Fatalf("样本数=%d，期望 2000", len(samples))
	}
	users := map[string]int{}
	scenarios := map[string]bool{}
	distinct := map[string]map[string]bool{
		"sample_id": {}, "user_id": {}, "account_id": {}, "session_id": {}, "conversation_id": {},
	}
	for _, s := range samples {
		users[s.UserID]++
		scenarios[s.Scenario] = true
		distinct["sample_id"][s.ID] = true
		distinct["user_id"][s.UserID] = true
		distinct["account_id"][s.AccountID] = true
		distinct["session_id"][s.SessionID] = true
		distinct["conversation_id"][s.ConversationID] = true
		if s.RefProvenance != ProvenanceHumanSealed {
			t.Fatalf("样本 %s 来源标记异常: %s", s.ID, s.RefProvenance)
		}
		if s.Reference == "" || len(s.Slots) == 0 {
			t.Fatalf("样本 %s 缺少参考答案或槽位", s.ID)
		}
	}
	if len(users) != 200 {
		t.Fatalf("用户数=%d，期望 200", len(users))
	}
	for u, n := range users {
		if n != 10 {
			t.Fatalf("用户 %s 样本数=%d，期望 10", u, n)
		}
	}
	if len(scenarios) != 6 {
		t.Fatalf("场景桶数=%d，期望 6", len(scenarios))
	}
	wantCard := map[string]int{"sample_id": 2000, "user_id": 200, "account_id": 200, "session_id": 600, "conversation_id": 400}
	for k, want := range wantCard {
		if got := len(distinct[k]); got != want {
			t.Errorf("键 %s 基数=%d，期望 %d", k, got, want)
		}
	}
}

// TestSealDetectsTamperAndRejectsModelRefs 验证封存哈希防篡改与来源闸门。
func TestSealDetectsTamperAndRejectsModelRefs(t *testing.T) {
	cfg := testCfg()
	samples, err := Generate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	m, err := SealDataset(samples, cfg.Seed, ts)
	if err != nil {
		t.Fatalf("SealDataset: %v", err)
	}
	if err := VerifyManifest(samples, m); err != nil {
		t.Fatalf("封存校验应通过: %v", err)
	}
	// 篡改一条参考答案 → 哈希必须不匹配。
	tampered := samples
	tampered[42].Reference = tampered[42].Reference + "（被改动）"
	if err := VerifyManifest(tampered, m); err == nil {
		t.Fatal("篡改参考答案后 VerifyManifest 应报错")
	}
	// 模型生成参考答案 → 封存入口直接拒绝。
	modelRefs, _ := Generate(cfg)
	modelRefs[0].RefProvenance = ProvenanceModelGenerated
	if err := ValidateProvenance(modelRefs); err == nil {
		t.Fatal("model_generated 参考答案必须被来源闸门拒收")
	}
	if _, err := SealDataset(modelRefs, cfg.Seed, ts); err == nil {
		t.Fatal("含模型生成参考答案时 SealDataset 必须失败")
	}
}

// TestSplitKeyGuard 验证入口只放行用户维度 1:1 的键。
func TestSplitKeyGuard(t *testing.T) {
	samples, err := Generate(testCfg())
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"user_id", "account_id"} {
		if err := ValidateUserSplitKey(samples, k); err != nil {
			t.Errorf("合法键 %s 应放行，got %v", k, err)
		}
		info := AnalyzeKey(samples, k)
		if !info.UserDimensionUnique || !info.AllowedForUserSplit {
			t.Errorf("键 %s 应判定为用户维度唯一", k)
		}
	}
	for _, k := range []string{"sample_id", "session_id", "conversation_id", "scenario", "request_id"} {
		err := ValidateUserSplitKey(samples, k)
		if err == nil {
			t.Errorf("非法键 %s 必须被入口拦截", k)
			continue
		}
		var guard *KeyGuardError
		if !errors.As(err, &guard) {
			t.Errorf("键 %s 的错误应为 *KeyGuardError，got %T", k, err)
		}
	}
	si := AnalyzeKey(samples, "session_id")
	if si.UsersManyKeys != 200 || si.DistinctValues != 600 {
		t.Errorf("session_id 分析异常: %+v", si)
	}
}

// TestUserSplitInvariantAndLeakageDetection 验证合法切分零跨侧，
// 而细粒度键的切分必然产生跨侧用户且兜底断言会失败。
func TestUserSplitInvariantAndLeakageDetection(t *testing.T) {
	cfg := testCfg()
	samples, _ := Generate(cfg)
	sp, err := GroupedSplit(samples, "user_id", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if sp.TestN != 400 || sp.TrainN != 1600 {
		t.Errorf("user_id 切分规模 train=%d test=%d，期望 1600/400", sp.TrainN, sp.TestN)
	}
	if sp.CrossSideUsers != 0 || sp.LeakTestSamples != 0 {
		t.Errorf("user_id 切分必须零跨侧，got cross=%d leak=%d", sp.CrossSideUsers, sp.LeakTestSamples)
	}
	if err := AssertNoUserOverlap(samples, sp); err != nil {
		t.Errorf("合法切分不应触发 overlap 断言: %v", err)
	}
	for _, k := range []string{"sample_id", "session_id", "conversation_id"} {
		sp2, err := GroupedSplit(samples, k, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if sp2.CrossSideUsers <= 0 || sp2.LeakTestFrac <= 0.5 {
			t.Errorf("键 %s 应检出明显跨侧泄漏，got cross=%d leakFrac=%.2f", k, sp2.CrossSideUsers, sp2.LeakTestFrac)
		}
		if err := AssertNoUserOverlap(samples, sp2); err == nil {
			t.Errorf("泄漏键 %s 的切分应被 AssertNoUserOverlap 判定失败", k)
		}
	}
}

// TestMetricsKnown 验证 F1 与评分的基本性质。
func TestMetricsKnown(t *testing.T) {
	if math.Abs(tokenF1("退款时限为7天", "退款时限为7天")-1) > 1e-9 {
		t.Fatal("相同文本 F1 应为 1")
	}
	if tokenF1("", "abc") != 0 {
		t.Fatal("空文本 F1 应为 0")
	}
	s := Sample{
		ID: "X1", Scenario: ScnPolicy,
		Reference: "退款时限为7天。",
		Slots:     []Slot{{Name: "refund_days", Value: "7天", Scope: ScopeGlobal}},
	}
	sc := ScoreAnswer(s, "退款时限为7天。", map[string]string{"refund_days": "7天"}, nil)
	if !sc.Exact || sc.SlotRecall != 1 || math.Abs(sc.F1-1) > 1e-9 {
		t.Fatalf("完美答案评分异常: %+v", sc)
	}
	bad := ScoreAnswer(s, "退款时限为【未获取】。", map[string]string{"refund_days": ""}, nil)
	if bad.Exact || bad.SlotRecall != 0 {
		t.Fatalf("缺失槽位答案不应判全对: %+v", bad)
	}
}

// TestAuditFourKeyStory 端到端跑四键审计，锁定工单要求的结论结构：
// 梯度 sample_id > session_id > conversation_id > user_id；
// 三个细粒度键相对人工锚点虚高超 10% 并进 Findings；user_id 不超标且与锚点一致；
// 同种子两次运行指标完全一致（确定性）。
func TestAuditFourKeyStory(t *testing.T) {
	cfg := testCfg()
	r1, err := RunAudit(cfg)
	if err != nil {
		t.Fatalf("RunAudit: %v", err)
	}
	if !r1.Gate.Passed || !r1.SealedBeforeEval {
		t.Fatalf("入口闸门应全部通过: %+v", r1.Gate)
	}
	byKey := map[string]KeyRun{}
	for _, run := range r1.Runs {
		byKey[run.Key] = run
	}
	wantOrder := []string{"sample_id", "session_id", "conversation_id", "user_id"}
	for i := 0; i+1 < len(wantOrder); i++ {
		a, b := byKey[wantOrder[i]], byKey[wantOrder[i+1]]
		if !(a.MacroExact > b.MacroExact) {
			t.Errorf("梯度异常：%s(%.3f) 应高于 %s(%.3f)", wantOrder[i], a.MacroExact, wantOrder[i+1], b.MacroExact)
		}
	}
	u := byKey["user_id"]
	if u.Split.CrossSideUsers != 0 {
		t.Errorf("user_id 跨侧用户必须为 0")
	}
	if math.Abs(r1.HumanAnchor.ExactAcc-u.MacroExact) > 0.02 {
		t.Errorf("人工复核锚点 %.3f 应与 user_id 自动指标 %.3f 一致（rubric 校准）", r1.HumanAnchor.ExactAcc, u.MacroExact)
	}
	flagged := map[string]Finding{}
	for _, f := range r1.FindingsOver10 {
		flagged[f.Key] = f
		if f.InflationRelPct <= 10 {
			t.Errorf("Finding %s 相对虚高 %.1f%% 不应入单", f.Key, f.InflationRelPct)
		}
		if f.InflationPP <= 0 || f.DeltaVsUserPP <= 0 {
			t.Errorf("Finding %s 的幅度/差值必须为正", f.Key)
		}
	}
	for _, k := range []string{"sample_id", "session_id", "conversation_id"} {
		f, ok := flagged[k]
		if !ok {
			t.Errorf("键 %s 虚高超一成，必须出现在 Findings 中", k)
			continue
		}
		if f.Key == "" || f.Label == "" || f.Grain == "" {
			t.Errorf("Finding %s 缺少键/标签/粒度", k)
		}
	}
	if _, ok := flagged["user_id"]; ok {
		t.Error("合法键 user_id 不应被标记为虚高超一成")
	}
	// 复核面板规模：6 场景 × 40。
	if len(r1.HumanPanel) != 240 {
		t.Errorf("人工面板条数=%d，期望 240", len(r1.HumanPanel))
	}
	// 确定性：同配置重跑，四个键的宏指标必须逐位一致。
	r2, err := RunAudit(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for i := range r1.Runs {
		if r1.Runs[i].MacroExact != r2.Runs[i].MacroExact ||
			r1.Runs[i].MacroSlotRecall != r2.Runs[i].MacroSlotRecall {
			t.Errorf("第 %s 次运行不确定: %.6f/%.6f vs %.6f/%.6f",
				r1.Runs[i].Key, r1.Runs[i].MacroExact, r1.Runs[i].MacroSlotRecall,
				r2.Runs[i].MacroExact, r2.Runs[i].MacroSlotRecall)
		}
	}
}

// TestSpotDump 是人工抽查用的个案追踪：EVAL_SPOT=1 时打印代表性样本在
// 四个键下的作答与证据，供报告中的真实人工复核记录核对。
func TestSpotDump(t *testing.T) {
	if os.Getenv("EVAL_SPOT") == "" {
		t.Skip("设置 EVAL_SPOT=1 以输出个案追踪")
	}
	cfg := testCfg()
	samples, err := Generate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	m, err := SealDataset(samples, cfg.Seed, ts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AuditSealed(samples, m, cfg, ts); err != nil {
		t.Fatal(err)
	}
	pages := globalKB()
	for _, key := range ExperimentKeys {
		sp, _ := GroupedSplit(samples, key, cfg)
		train := pickSamples(samples, sp.TrainIdx)
		test := pickSamples(samples, sp.TestIdx)
		ans := NewAnswerer(pages, cfg)
		ans.BuildUserMemory(train)
		t.Logf("==== KEY=%s test=%d train=%d crossUsers=%d ====", key, sp.TestN, sp.TrainN, sp.CrossSideUsers)
		picked := 0
		okPicked, failPicked := 0, 0
		for _, s := range test {
			if s.Intent != "account_order" {
				continue
			}
			ar := ans.Answer(s)
			want := false
			if ar.Resolved["order_id"] != "" && okPicked < 2 {
				want, okPicked = true, okPicked+1
			} else if ar.Resolved["order_id"] == "" && failPicked < 2 {
				want, failPicked = true, failPicked+1
			}
			if !want {
				continue
			}
			t.Logf("[%s] sample=%s user=%s intent=%s session=%s conv=%s scenario=%s",
				key, s.ID, s.UserID, s.Intent, s.SessionID, s.ConversationID, s.Scenario)
			t.Logf("  Q: %s", s.Query)
			t.Logf("  GOLD: %s", s.Reference)
			t.Logf("  SYS : %s", ar.Text)
			t.Logf("  RESOLVED: %+v EVIDENCE=%v", ar.Resolved, ar.EvidenceIDs)
			picked++
			if picked >= 4 {
				break
			}
		}
	}
}
