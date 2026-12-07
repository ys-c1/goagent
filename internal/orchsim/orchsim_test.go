package orchsim

import (
	"testing"

	"goagent/internal/model"
	"goagent/internal/tools"
)

// TestStaleCounts 核对两版调度下的旧值条数：
// 字典序 7/25 = 28.0%，按属性重排后 0 条。
func TestStaleCounts(t *testing.T) {
	r := NewRegistry()
	data := Dataset()

	lex := RunAll(r, data, tools.ScheduleLexicographic)
	if lex.Reads != 25 {
		t.Fatalf("字典序读总数应为 25，实为 %d", lex.Reads)
	}
	if lex.StaleReads != 7 {
		t.Fatalf("字典序旧值应为 7 条，实为 %d", lex.StaleReads)
	}
	if got := lex.StaleRatio(); got != 0.28 {
		t.Fatalf("旧值占比应为 0.28，实为 %.4f", got)
	}

	byMode := RunAll(r, data, tools.ScheduleByMode)
	if byMode.Reads != 25 {
		t.Fatalf("属性序读总数应为 25，实为 %d", byMode.Reads)
	}
	if byMode.StaleReads != 0 {
		t.Fatalf("属性序重排后旧值应为 0，实为 %d", byMode.StaleReads)
	}
}

// TestPerBatchStale 逐批核对字典序旧值归属，防止总数“凑对”但分布错误。
func TestPerBatchStale(t *testing.T) {
	r := NewRegistry()
	want := map[string]int{
		"B1": 2, "B2": 2, "B3": 3, "B4": 0, "B5": 0,
		"B6": 0, "B7": 0, "B8": 0, "B9": 0, "B10": 0,
	}
	for _, b := range Dataset() {
		rep := Run(r, b, tools.ScheduleLexicographic)
		if rep.StaleReads != want[b.Name] {
			t.Fatalf("批次 %s 旧值应为 %d，实为 %d", b.Name, want[b.Name], rep.StaleReads)
		}
		// 属性序下每批都必须归零。
		if got := Run(r, b, tools.ScheduleByMode).StaleReads; got != 0 {
			t.Fatalf("批次 %s 属性序旧值应为 0，实为 %d", b.Name, got)
		}
	}
}

// TestReadBeforeWriteByMode 验证属性序下，同一次编排内每个读都排在同实体写之前。
func TestReadBeforeWriteByMode(t *testing.T) {
	r := NewRegistry()
	for _, b := range Dataset() {
		order := r.Order(b.Calls, tools.ScheduleByMode)
		seenWrite := map[string]bool{}
		for _, p := range order {
			tl, _ := r.Get(b.Calls[p].Tool)
			if tl.Mode == tools.ModeRead && seenWrite[tl.Entity] {
				t.Fatalf("批次 %s 的读 %s 落在同实体写之后", b.Name, tl.Name)
			}
			if tl.Mode == tools.ModeWrite {
				seenWrite[tl.Entity] = true
			}
		}
	}
}

// TestMandatoryReadSet 排出“必须前置的读工具集合”：
// 凡在数据集中与写工具同批成对出现的读工具，都必须前置。
func TestMandatoryReadSet(t *testing.T) {
	r := NewRegistry()
	readWithWrite := map[string]bool{}
	allReads := map[string]bool{}
	for _, b := range Dataset() {
		entRead := map[string]bool{}
		entWrite := map[string]bool{}
		for _, c := range b.Calls {
			tl, _ := r.Get(c.Tool)
			if tl.Mode == tools.ModeRead {
				entRead[tl.Entity] = true
				allReads[tl.Name] = true
			} else {
				entWrite[tl.Entity] = true
			}
		}
		for _, c := range b.Calls {
			tl, _ := r.Get(c.Tool)
			if tl.Mode == tools.ModeRead && entRead[tl.Entity] && entWrite[tl.Entity] {
				readWithWrite[tl.Name] = true
			}
		}
	}
	want := map[string]bool{
		GetAccount: true, ViewBilling: true, GetOrder: true,
		LoadProfile: true, QueryQuota: true,
	}
	if len(readWithWrite) != len(want) {
		t.Fatalf("必须前置的读工具应有 %d 个，实为 %d：%v", len(want), len(readWithWrite), readWithWrite)
	}
	for k := range want {
		if !readWithWrite[k] {
			t.Fatalf("读工具 %s 应在必须前置集合中", k)
		}
	}
	if len(allReads) != 5 {
		t.Fatalf("读工具总数应为 5，实为 %d", len(allReads))
	}
}

// TestValidatePairsRejectsSplit 同实体读写拆到跨轮次必须被拒绝；同批成对则通过。
func TestValidatePairsRejectsSplit(t *testing.T) {
	r := NewRegistry()
	good := []model.Call{
		{Tool: ViewBilling}, {Tool: SetBilling},
	}
	if err := r.ValidatePairs(good); err != nil {
		t.Fatalf("同批成对应通过：%v", err)
	}
	// 纯读实体（本批无写）合法：读到的是批次快照。
	if err := r.ValidatePairs([]model.Call{{Tool: GetOrder}}); err != nil {
		t.Fatalf("纯读批次应通过：%v", err)
	}
	// billing 的写被拆到两批：第一批读+写，第二批又写——一致性单元跨轮次，拒绝。
	batch1 := []model.Call{{Tool: ViewBilling}, {Tool: SetBilling}, {Tool: QueryQuota}, {Tool: PutQuota}}
	batch2 := []model.Call{{Tool: SetBilling}}
	if err := r.ValidatePairs(batch1, batch2); err == nil {
		t.Fatal("跨轮次拆开的同实体写应被拒绝")
	}
	// 同实体在多批只读（不写）不违反一致性，应通过。
	ro1 := []model.Call{{Tool: ViewBilling}}
	ro2 := []model.Call{{Tool: ViewBilling}, {Tool: GetAccount}}
	if err := r.ValidatePairs(ro1, ro2); err != nil {
		t.Fatalf("跨批只读应通过：%v", err)
	}
	// 同批只有写没有配对读，必须拒绝。
	if err := r.ValidatePairs([]model.Call{{Tool: CreateOrder}}); err == nil {
		t.Fatal("写缺少配对读应被拒绝")
	}
}

// TestDatasetPairsValid 整个固定数据集都必须通过配对与跨轮次校验。
func TestDatasetPairsValid(t *testing.T) {
	r := NewRegistry()
	batches := make([][]model.Call, 0, len(Dataset()))
	for _, b := range Dataset() {
		batches = append(batches, b.Calls)
	}
	if err := r.ValidatePairs(batches...); err != nil {
		t.Fatalf("数据集配对校验应通过：%v", err)
	}
}

// TestReadFailureBlocksWrites 读工具失败必须中断后续步骤，队列里的写全部拦下。
func TestReadFailureBlocksWrites(t *testing.T) {
	// B1 属性序：所有读在前（get_account、view_billing），写 set_billing 在最后。
	// 让 view_billing 失败，set_billing 必须被拦，且失败前没有任何写执行。
	b := Dataset()[0]
	rep := RunWithReadFailure(b, ViewBilling)
	if rep.Err == nil {
		t.Fatal("读失败应返回错误")
	}
	if len(rep.ExecutedWrites) != 0 {
		t.Fatalf("读失败前不应有写执行，实为 %v", rep.ExecutedWrites)
	}
	blocked := map[string]bool{}
	for _, w := range rep.BlockedWrites {
		blocked[w] = true
	}
	if !blocked[SetBilling] {
		t.Fatalf("写步骤 %s 应被拦截，实际 blocked=%v", SetBilling, rep.BlockedWrites)
	}
}
