package contract

import "testing"

// 改名字段占比 = 3/6 = 0.5；必填集合大小等于参与计算字段数。
func TestRenameRatioAndRequiredSet(t *testing.T) {
	if got := RenameRatio(); got != 0.5 {
		t.Fatalf("改名字段占比应为 0.5，实为 %.4f", got)
	}
	set := RequiredSet()
	if len(set) != len(ComputedFields) {
		t.Fatalf("必填集合大小 %d 应等于计算字段数 %d", len(set), len(ComputedFields))
	}
	for _, k := range set {
		if k == NonComputedKey {
			t.Fatal("非计算字段 trace_id 不应进入契约必填集合")
		}
	}
}

// 宽松解析：缺字段被当零值，无错误，错误被静默隐藏。
func TestLenientHidesMissingAsZero(t *testing.T) {
	rec := BuildRecords()[0]
	raw := rec.Emit(ToolV1) // 老工具吐老键名，三个改名后的契约键缺失
	got := ParseLenient(raw)
	if len(got.Missing) != 3 {
		t.Fatalf("应有 3 个契约字段缺失，实为 %d", len(got.Missing))
	}
	for _, k := range got.Missing {
		if got.Values[k] != 0 {
			t.Fatalf("缺失字段 %s 应被补零", k)
		}
	}
	// 对账差非零证明零值已污染计算，但全程没有任何 error。
	if diff := Settle(got.Values).ReconcileDiff; diff == 0 {
		t.Fatal("静默零值应导致对账差非零")
	}
}

// 强制契约校验：v1 老工具版本在解析期直接报错、完全不可用。
func TestStrictRejectsOldToolVersion(t *testing.T) {
	for _, rec := range BuildRecords() {
		if _, err := ParseStrict(rec.Emit(ToolV1)); err == nil {
			t.Fatalf("调用 %s 的老版本载荷应在解析期报错", rec.CallID)
		}
		if _, err := ParseStrict(rec.Emit(ToolV2)); err != nil {
			t.Fatalf("新版本载荷应通过契约校验: %v", err)
		}
	}
}

// 四组实验与调用日志对账：宽松组隐藏率 = 改名字段占比；严格组零静默、全量解析报错。
func TestFourGroupsAgainstCallLog(t *testing.T) {
	recs := BuildRecords()
	var log []LogEntry
	g1 := RunGroup(recs, ToolV1, ModeLenient, &log)
	g2 := RunGroup(recs, ToolV1, ModeStrict, &log)
	g3 := RunGroup(recs, ToolV2, ModeLenient, &log)
	g4 := RunGroup(recs, ToolV2, ModeStrict, &log)

	// G1：日志里 60 字段次缺失，全部被隐藏，隐藏率 1.0（占全部字段读取则为 60/120=0.5=改名占比）。
	if g1.TruthMissing != 60 || g1.SilentFields != 60 || g1.ParseErrors != 0 {
		t.Fatalf("G1 统计异常: %+v", g1)
	}
	if g1.HiddenRate != 1.0 {
		t.Fatalf("G1 对缺失字段的隐藏率应为 1.0，实为 %.4f", g1.HiddenRate)
	}
	if got := float64(g1.SilentFields) / float64(g1.Calls*len(ComputedFields)); got != RenameRatio() {
		t.Fatalf("按字段读取计的隐藏率 %.4f 应等于改名字段占比 %.4f", got, RenameRatio())
	}
	if g1.WrongTotals != N {
		t.Fatalf("G1 全部 %d 次结算都应被零值污染", N)
	}
	// G2：严格模式把 60 字段次缺失全部转成解析期报错，零静默。
	if g2.ParseErrors != N || g2.SilentFields != 0 || g2.WrongTotals != 0 {
		t.Fatalf("G2 统计异常: %+v", g2)
	}
	// G3/G4：新工具契约齐备，无缺失、无报错、无静默。
	for _, g := range []GroupResult{g3, g4} {
		if g.TruthMissing != 0 || g.ParseErrors != 0 || g.SilentFields != 0 || g.WrongTotals != 0 {
			t.Fatalf("%s/%s 统计异常: %+v", g.Version, g.Mode, g)
		}
	}
	// 日志条数 = 4 组 × N。
	if len(log) != 4*N {
		t.Fatalf("调用日志应有 %d 条，实为 %d", 4*N, len(log))
	}
}
