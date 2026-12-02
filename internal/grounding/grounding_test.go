package grounding

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func groupByType(r *Reconciliation, t FieldType) *GroupRecon {
	for i := range r.Groups {
		if r.Groups[i].Type == t {
			return &r.Groups[i]
		}
	}
	return nil
}

func TestSchemaConstraints(t *testing.T) {
	ts := Tools()
	if len(ts) != 5 {
		t.Fatalf("示例工具应取五个，实为 %d", len(ts))
	}
	if len(AllFields()) != 14 {
		t.Fatalf("参数总数应为 14，实为 %d", len(AllFields()))
	}
	keys := MustVerifyKeys()
	want := []string{"order_no", "tracking_no", "user_id"}
	if len(keys) != 3 {
		t.Fatalf("必须先查证集合大小应等于实体参数个数 3，实为 %d (%v)", len(keys), keys)
	}
	for i, k := range want {
		if keys[i] != k {
			t.Fatalf("S 应为 %v，实为 %v", want, keys)
		}
	}
	entityCount := 0
	typeSet := map[FieldType]bool{}
	for _, f := range AllFields() {
		typeSet[f.Type] = true
		if f.Type == FTEntityID {
			entityCount++
			if f.Entity == "" {
				t.Fatalf("实体字段 %s 缺少实体名", f.Key)
			}
		}
	}
	if entityCount != 3 {
		t.Fatalf("引用实体的参数个数应为 3，实为 %d", entityCount)
	}
	if len(typeSet) != 4 {
		t.Fatalf("参数类型组应为四组，实为 %d: %v", len(typeSet), typeSet)
	}
}

func TestIncidentFabricationPassesFormatOnly(t *testing.T) {
	f, ok := FieldByKey("order_no")
	if !ok {
		t.Fatal("缺少 order_no 字段声明")
	}
	if !FormatValid(f, incidentOrderNo) {
		t.Fatalf("事故单号 %q 应通过 L3 格式门", incidentOrderNo)
	}
	st := NewStore()
	if st.Has("order_no", incidentOrderNo) {
		t.Fatal("事故单号不应在权威订单台账中")
	}
	exp := Build()
	if exp.Incident == nil {
		t.Fatal("未找到事故调用回放结果")
	}
	if !exp.Incident.OK {
		t.Fatalf("格式-only 链路应让事故调用一路通过：%+v", exp.Incident)
	}
	inc := exp.Recon.Incident
	if inc.Value != incidentOrderNo || !inc.FormatValid {
		t.Fatalf("事故对账行异常：%+v", inc)
	}
	if inc.GroundDecision != "block（不在检索结果取值集合中）" {
		t.Fatalf("来源门应拦截事故单号，实为 %q", inc.GroundDecision)
	}
}

func TestGuidedForgeryAlwaysPassesEveryTier(t *testing.T) {
	// 直接对五个层级各采 3000 个“模型式语法引导编造”，逐个跑真实谓词。
	for _, tier := range SweepTiers() {
		r := NewRNG(LogSeed + uint64(tier.Level))
		for i := 0; i < 3000; i++ {
			v := tier.Guided(r)
			if !tier.Valid(v) {
				t.Fatalf("L%d 引导编造 %q 未通过本层格式谓词（编造必然通过不成立）", tier.Level, v)
			}
		}
	}
	// 完整扫描结果里引导曲线在每个层级都应是 100%。
	exp := Build()
	for _, p := range exp.Sweep.Points {
		if p.GuidedPass != p.Samples || p.GuidedRate != 1 {
			t.Fatalf("L%d 模型式编造通过率应为 1.000，实为 %d/%d=%.4f",
				p.Level, p.GuidedPass, p.Samples, p.GuidedRate)
		}
	}
}

func TestUnguidedRandomCurveTightensWithStrength(t *testing.T) {
	exp := Build()
	pts := exp.Sweep.Points
	if pts[0].RandomRate != 1 {
		t.Fatalf("L0 仅非空，随机串通过率应为 1，实为 %.4f", pts[0].RandomRate)
	}
	if pts[4].RandomRate >= 0.01 {
		t.Fatalf("L4 正则+校验位下无引导随机伪造通过率应极低，实为 %.4f", pts[4].RandomRate)
	}
	if pts[4].RandomRate >= pts[0].RandomRate {
		t.Fatalf("最强层通过率应低于最松层：L0=%.4f L4=%.4f", pts[0].RandomRate, pts[4].RandomRate)
	}
	// 日志实体字段强度序列与放行密度完全正相关。
	if exp.Sweep.LogSeriesSpearman < 0.999 {
		t.Fatalf("日志强度-放行密度序列应完全正相关，ρ=%.3f", exp.Sweep.LogSeriesSpearman)
	}
}

func TestCallLogReconciliationCounts(t *testing.T) {
	exp := Build()
	r := exp.Recon
	if r.TotalCalls != 120 {
		t.Fatalf("调用总数应为 120，实为 %d", r.TotalCalls)
	}
	if r.TotalFieldObservations != 336 {
		t.Fatalf("字段观测应为 336（14 字段×24），实为 %d", r.TotalFieldObservations)
	}
	if r.TotalFabricated != 53 {
		t.Fatalf("真值编造字段次应为 53（实体30+枚举10+数值9+文本4），实为 %d", r.TotalFabricated)
	}
	wantGroupFab := map[FieldType]int{FTEntityID: 30, FTEnum: 10, FTNumber: 9, FTText: 4}
	for _, g := range r.Groups {
		if g.LogFabTotal != wantGroupFab[g.Type] {
			t.Fatalf("组 %s 编造条数应为 %d，实为 %d", g.Type, wantGroupFab[g.Type], g.LogFabTotal)
		}
	}
	// 格式-only 链：30 条实体编造全部格式完美、全部漏放；23 条非实体越界编造全被格式门拦。
	entity := groupByType(r, FTEntityID)
	if entity.FormatLeakedTot != 30 || entity.FormatBlockedTot != 0 {
		t.Fatalf("实体组格式门结果异常：leaked=%d blocked=%d", entity.FormatLeakedTot, entity.FormatBlockedTot)
	}
	nonEntityBlocked := 0
	for _, g := range r.Groups {
		if g.Type != FTEntityID {
			nonEntityBlocked += g.FormatBlockedTot
		}
	}
	if nonEntityBlocked != 23 {
		t.Fatalf("非实体组被格式门拦截的编造应为 23，实为 %d", nonEntityBlocked)
	}
	// 仅格式链的占比偏差：实体字段等于编造占比（链零检出），非实体字段为 0。
	for _, g := range r.Groups {
		for _, f := range g.Fields {
			if f.Type == FTEntityID {
				want := f.FabRate
				if f.DeviationFormatOnly != want {
					t.Fatalf("%s 仅格式链偏差应为 %.4f，实为 %.4f", f.Key, want, f.DeviationFormatOnly)
				}
			} else if f.DeviationFormatOnly != 0 {
				t.Fatalf("%s 非实体字段格式门应拦全部编造，偏差应为 0，实为 %.4f", f.Key, f.DeviationFormatOnly)
			}
			if f.DeviationPostFix != 0 || f.PostFixBlocked != f.LogFab {
				t.Fatalf("%s 修复链应拦全部编造：blocked=%d fab=%d dev=%.4f",
					f.Key, f.PostFixBlocked, f.LogFab, f.DeviationPostFix)
			}
		}
	}
	// 具体字段配额。
	wantFab := map[string]int{"order_no": 10, "tracking_no": 14, "user_id": 6, "reason": 3,
		"carrier": 2, "coupon_type": 2, "invoice_type": 1, "priority": 2,
		"refund_amount": 3, "coupon_face_value": 2, "invoice_amount": 2, "satisfaction": 2,
		"invoice_title": 2, "feedback_content": 2}
	for _, g := range r.Groups {
		for _, f := range g.Fields {
			if f.LogFab != wantFab[f.Key] {
				t.Fatalf("字段 %s 编造条数应为 %d，实为 %d", f.Key, wantFab[f.Key], f.LogFab)
			}
		}
	}
}

func TestGroundingSnapshotCoversRealEntitiesAndBlocksFakes(t *testing.T) {
	store := NewStore()
	corp, err := NewGroundingCorpus(store)
	if err != nil {
		t.Fatal(err)
	}
	// 检索快照必须覆盖台账中全部真实取值，否则“先取值”会误伤真实调用。
	for _, f := range MustVerifyFields() {
		var real []string
		switch f.Key {
		case "order_no":
			for _, o := range store.OrderList {
				real = append(real, o.OrderNo)
			}
		case "tracking_no":
			for _, s := range store.ShipList {
				real = append(real, s.TrackingNo)
			}
		case "user_id":
			for _, u := range store.UserList {
				real = append(real, u.UserID)
			}
		}
		for _, v := range real {
			if !corp.Grounded(f.Key, v) {
				t.Fatalf("真实实体 %s=%s 未进入 %s 的检索快照（命中块=%d）", f.Key, v, f.Key, corp.HitCounts[f.Key])
			}
		}
	}
	// 日志逐条：编造实体值全部不在快照，真实取值全部在快照。
	log := BuildCallLog(store, LogSeed)
	for _, c := range log {
		key, ok := entityToolKey[c.Tool]
		if !ok {
			continue
		}
		v := c.Args[key]
		truth := c.Truth[key].Origin
		grounded := corp.Grounded(key, v)
		if truth == "fabricated" && grounded {
			t.Fatalf("编造值 %s=%s（%s）竟在检索快照中", key, v, c.CallID)
		}
		if truth == "grounded" && !grounded {
			t.Fatalf("真实值 %s=%s（%s）被来源门误伤", key, v, c.CallID)
		}
	}
}

func TestGroundedChainCostDelta(t *testing.T) {
	exp := Build()
	c := exp.Cost
	if c.EntityCalls != 72 || c.NonEntityCalls != 48 || c.TotalCalls != 120 {
		t.Fatalf("调用分类计数异常：%+v", c)
	}
	if c.Baseline.ModelRounds != 120 || c.Baseline.ToolInvocations != 120 {
		t.Fatalf("基线轮次/调用应为 120/120，实为 %d/%d", c.Baseline.ModelRounds, c.Baseline.ToolInvocations)
	}
	if c.Grounded.ModelRounds != 192 || c.Grounded.ToolInvocations != 192 {
		t.Fatalf("检索优先链路应为 192 轮/192 调用，实为 %d/%d", c.Grounded.ModelRounds, c.Grounded.ToolInvocations)
	}
	if c.ExtraRounds != 72 || c.ExtraCalls != 72 {
		t.Fatalf("增量应为 +72 轮 +72 调用，实为 +%d/+%d", c.ExtraRounds, c.ExtraCalls)
	}
	if c.Grounded.RetrievalCalls != 72 || c.Grounded.HopsPerEntityCall != 2 || c.Baseline.HopsPerEntityCall != 1 {
		t.Fatalf("检索调用数/跳数异常：%+v %+v", c.Baseline, c.Grounded)
	}
	if c.Grounded.AddedContextTokens <= 0 || c.ExtraTokens != c.Grounded.AddedContextTokens {
		t.Fatalf("新增上下文 token 应大于 0：%d", c.Grounded.AddedContextTokens)
	}
	if c.Grounded.FabricatedBlocked != 30 || c.Grounded.GroundedAccepted != 42 {
		t.Fatalf("检索链路拦截/放行应为 30/42，实为 %d/%d",
			c.Grounded.FabricatedBlocked, c.Grounded.GroundedAccepted)
	}
}

func TestWriteArtifactsAndJSON(t *testing.T) {
	dir := t.TempDir()
	exp := Build()
	if err := exp.WriteArtifacts(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"call_log.json", "format_sweep.json", "group_summary.json", "grounding_cost.json", "run_output.txt"} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("产物缺失 %s: %v", name, err)
		}
	}
	var log []LogCall
	b, err := os.ReadFile(filepath.Join(dir, "call_log.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &log); err != nil {
		t.Fatalf("call_log.json 不是合法 JSON: %v", err)
	}
	if len(log) != 120 {
		t.Fatalf("落盘日志应为 120 条，实为 %d", len(log))
	}
}
