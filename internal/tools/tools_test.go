package tools

import (
	"errors"
	"testing"

	"goagent/internal/model"
)

func newTestRegistry(t *testing.T) *Registry {
	t.Helper()
	r := NewRegistry()
	mk := func(name string, mode Mode, ent string, fn func(string) (string, error)) {
		if err := r.Register(Tool{Name: name, Mode: mode, Entity: ent, Fn: fn}); err != nil {
			t.Fatalf("注册 %s 失败：%v", name, err)
		}
	}
	ok := func(string) (string, error) { return "ok", nil }
	mk("get_a", ModeRead, "a", ok)
	mk("set_a", ModeWrite, "a", ok)
	mk("get_b", ModeRead, "b", ok)
	mk("set_b", ModeWrite, "b", ok)
	return r
}

func TestRegisterRequiresModeAndEntity(t *testing.T) {
	r := NewRegistry()
	ok := func(string) (string, error) { return "ok", nil }
	if err := r.Register(Tool{Name: "x", Fn: ok}); err == nil {
		t.Fatal("未声明读写属性应拒绝")
	}
	if err := r.Register(Tool{Name: "x", Mode: ModeRead, Fn: ok}); err == nil {
		t.Fatal("未声明实体应拒绝")
	}
	if err := r.Register(Tool{Name: "x", Mode: ModeRead, Entity: "a", Fn: ok}); err != nil {
		t.Fatalf("完整定义应通过：%v", err)
	}
	if err := r.Register(Tool{Name: "x", Mode: ModeRead, Entity: "a", Fn: ok}); err == nil {
		t.Fatal("重复注册应拒绝")
	}
}

func TestOrderLexicographicVsByMode(t *testing.T) {
	r := newTestRegistry(t)
	calls := []model.Call{
		{Tool: "set_a"}, {Tool: "get_b"}, {Tool: "get_a"}, {Tool: "set_b"},
	}
	lex := r.OrderedCalls(calls, ScheduleLexicographic)
	gotLex := []string{lex[0].Tool, lex[1].Tool, lex[2].Tool, lex[3].Tool}
	wantLex := []string{"get_a", "get_b", "set_a", "set_b"}
	for i := range wantLex {
		if gotLex[i] != wantLex[i] {
			t.Fatalf("字典序应为 %v，实为 %v", wantLex, gotLex)
		}
	}

	byMode := r.OrderedCalls(calls, ScheduleByMode)
	gotMode := []string{byMode[0].Tool, byMode[1].Tool, byMode[2].Tool, byMode[3].Tool}
	// 稳定分区：两个读保持原相对顺序（get_b 在 get_a 前），两个写同理（set_a 在 set_b 前）。
	wantMode := []string{"get_b", "get_a", "set_a", "set_b"}
	for i := range wantMode {
		if gotMode[i] != wantMode[i] {
			t.Fatalf("属性序应为 %v，实为 %v", wantMode, gotMode)
		}
	}
}

func TestOrchestrateReadFailureBlocksQueuedWrites(t *testing.T) {
	r := NewRegistry()
	boom := errors.New("读炸了")
	_ = r.Register(Tool{Name: "get_a", Mode: ModeRead, Entity: "a", Fn: func(string) (string, error) { return "", boom }})
	_ = r.Register(Tool{Name: "set_a", Mode: ModeWrite, Entity: "a", Fn: func(string) (string, error) { return "written", nil }})
	_ = r.Register(Tool{Name: "set_b", Mode: ModeWrite, Entity: "b", Fn: func(string) (string, error) { return "written", nil }})
	_ = r.Register(Tool{Name: "get_b", Mode: ModeRead, Entity: "b", Fn: func(string) (string, error) { return "ok", nil }})

	calls := []model.Call{{Tool: "get_a"}, {Tool: "set_a"}, {Tool: "get_b"}, {Tool: "set_b"}}
	out, err := r.Orchestrate(calls, len(calls), ScheduleByMode, nil)
	if err == nil || !errors.Is(err, model.ErrReadFailed) {
		t.Fatalf("应返回 ErrReadFailed，实为 %v", err)
	}
	// 属性序：get_a 先失败，其后所有步骤（含两个写）必须被拦。
	if !out[1].Blocked || out[1].Tool != "set_a" {
		t.Fatalf("set_a 应被拦截：%+v", out[1])
	}
	if !out[3].Blocked || out[3].Tool != "set_b" {
		t.Fatalf("set_b 应被拦截：%+v", out[3])
	}
	if out[1].Out == "written" || out[3].Out == "written" {
		t.Fatal("被拦的写不应真正执行")
	}
}

func TestOrchestrateMaxSteps(t *testing.T) {
	r := newTestRegistry(t)
	calls := []model.Call{{Tool: "get_a"}, {Tool: "set_a"}, {Tool: "get_b"}}
	if _, err := r.Orchestrate(calls, 2, ScheduleByMode, nil); err == nil {
		t.Fatal("超 maxSteps 应报错")
	}
}

func TestValidatePairsWriteNeedsRead(t *testing.T) {
	r := newTestRegistry(t)
	if err := r.ValidatePairs([]model.Call{{Tool: "get_a"}}); err != nil {
		t.Fatalf("纯读应通过：%v", err)
	}
	if err := r.ValidatePairs([]model.Call{{Tool: "set_a"}}); err == nil {
		t.Fatal("写缺配对读应拒绝")
	}
	// 同一实体写跨两批 → 拒绝；跨批只读 → 通过。
	if err := r.ValidatePairs(
		[]model.Call{{Tool: "get_a"}, {Tool: "set_a"}},
		[]model.Call{{Tool: "set_a"}},
	); err == nil {
		t.Fatal("同实体写跨批应拒绝")
	}
	if err := r.ValidatePairs(
		[]model.Call{{Tool: "get_b"}},
		[]model.Call{{Tool: "get_b"}},
	); err != nil {
		t.Fatalf("跨批只读过：%v", err)
	}
}
