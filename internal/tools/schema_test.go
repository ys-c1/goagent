package tools

import (
	"strings"
	"testing"

	"goagent/internal/model"
	"goagent/internal/param"
)

func f64(x float64) *float64 { return &x }

func countSchema(mode param.Mode) *param.Schema {
	return &param.Schema{
		Tool: "kb_search",
		Fields: []param.Field{
			{Name: "query", Kind: param.KindString, Mode: param.ModeStrict},
			{Name: "top_k", Kind: param.KindInt, Mode: mode, Min: f64(1), Max: f64(20)},
		},
	}
}

// 端到端复现审稿场景：经 Registry.Orchestrate 调用，字符串数量不再炸掉编排。
func TestRegisterSchemaToleratesStringCount(t *testing.T) {
	r := NewRegistry()
	var got map[string]any
	if err := r.RegisterSchema("kb_search", countSchema(param.ModeLenient), false,
		func(p map[string]any) (string, error) { got = p; return "ok", nil }); err != nil {
		t.Fatal(err)
	}
	calls := []model.Call{{Tool: "kb_search", Arg: `{"query":"计费","top_k":"3"}`}}
	res, err := r.Orchestrate(calls, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Err != nil {
		t.Fatalf("宽松 top_k 应调用成功: %+v", res)
	}
	if got["top_k"] != 3 {
		t.Fatalf("归一化 top_k 应为 3，实为 %v", got["top_k"])
	}
}

func TestRegisterSchemaStrictStillFailsWithFieldReason(t *testing.T) {
	r := NewRegistry()
	called := false
	if err := r.RegisterSchema("kb_search", countSchema(param.ModeStrict), false,
		func(p map[string]any) (string, error) { called = true; return "ok", nil }); err != nil {
		t.Fatal(err)
	}
	calls := []model.Call{{Tool: "kb_search", Arg: `{"query":"计费","top_k":"3"}`}}
	res, err := r.Orchestrate(calls, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("严格模式拒绝时不应执行工具函数")
	}
	if len(res) != 1 || res[0].Err == nil {
		t.Fatalf("应返回字段级错误，结果: %+v", res)
	}
	if !strings.Contains(res[0].Err.Error(), "top_k") {
		t.Fatalf("错误应定位字段: %v", res[0].Err)
	}
}
