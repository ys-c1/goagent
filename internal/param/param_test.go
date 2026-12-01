package param

import (
	"strings"
	"testing"
)

func fptr(x float64) *float64 { return &x }

// 审稿意见原始场景：模型把数量给成字符串，强类型直接解码整次调用失败。
func TestReviewCaseCountAsString(t *testing.T) {
	s := &Schema{Tool: "kb_search", Fields: []Field{
		{Name: "query", Kind: KindString, Mode: ModeStrict},
		{Name: "top_k", Kind: KindInt, Mode: ModeStrict, Min: fptr(1), Max: fptr(20)},
	}}
	raw := `{"query":"幂等键","top_k":"3"}`

	// 全严格（= 现状的强类型解码）：top_k 是字符串 -> 整次失败。
	rep, err := s.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if rep.OK() {
		t.Fatalf("严格模式应拒绝字符串数量，报告: %+v", rep.Outcomes)
	}
	if !strings.Contains(rep.RejectSummary(), "top_k") || !strings.Contains(rep.RejectSummary(), "string") {
		t.Fatalf("拒绝原因应定位到 top_k 的类型问题: %s", rep.RejectSummary())
	}

	// 仅把 top_k 这一个字段切到宽松：字符串 "3" 被精确收回为 int 3，调用成功。
	s.Fields[1].Mode = ModeLenient
	rep2, err := s.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !rep2.OK() {
		t.Fatalf("top_k 宽松后应成功，拒绝: %s", rep2.RejectSummary())
	}
	if got := rep2.Values["top_k"]; got != 3 {
		t.Fatalf("top_k 应为 3(int)，实为 %v(%T)", got, got)
	}
	o := rep2.Outcomes[1]
	if !o.Coerced || o.Lossy || o.Path != "string->int(精确)" {
		t.Fatalf("应为精确字符串整数归一，得到 %+v", o)
	}
	if q := rep2.Values["query"]; q != "幂等键" {
		t.Fatalf("query 应原样保留，实为 %v", q)
	}
}

func TestStrictRejectsNativeFloatLiteralForInt(t *testing.T) {
	f := Field{Name: "n", Kind: KindInt, Mode: ModeStrict}
	o := ParseField(f, `3.0`)
	if o.Accepted {
		t.Fatalf("严格 int 不应接受 3.0 字面量")
	}
}

func TestLenientCoercionPipeline(t *testing.T) {
	cases := []struct {
		name  string
		f     Field
		tok   string
		want  any
		lossy bool
	}{
		{"spaced string int", Field{Name: "n", Kind: KindInt, Mode: ModeLenient}, `"  42 "`, 42, false},
		{"fullwidth int", Field{Name: "n", Kind: KindInt, Mode: ModeLenient}, `"３"`, 3, false},
		{"comma thousands", Field{Name: "n", Kind: KindInt, Mode: ModeLenient}, `"19,900"`, 19900, false},
		{"integral float token", Field{Name: "n", Kind: KindInt, Mode: ModeLenient}, `7.0`, 7, false}, // 整值浮点无损收编
		{"decimal truncation hazard", Field{Name: "n", Kind: KindInt, Mode: ModeLenient}, `"3.9"`, 3, true},
		{"leading suffix", Field{Name: "n", Kind: KindInt, Mode: ModeLenient}, `"5条"`, 5, true},
		{"yuan-as-cents hazard", Field{Name: "amt", Kind: KindInt, Mode: ModeLenient}, `"199.00"`, 199, true},
		{"wan suffix prefix", Field{Name: "amt", Kind: KindInt, Mode: ModeLenient}, `"1.99万"`, 1, true},
		{"bool word", Field{Name: "en", Kind: KindBool, Mode: ModeLenient}, `"是"`, true, false},
		{"bool zero string", Field{Name: "en", Kind: KindBool, Mode: ModeLenient}, `"0"`, false, false},
		{"bool number nonzero", Field{Name: "en", Kind: KindBool, Mode: ModeLenient}, `1`, true, false},
		{"enum casefold", Field{Name: "ch", Kind: KindEnum, Mode: ModeLenient, Enum: []string{"sms", "email"}}, `"EMAIL"`, "email", false},
		{"enum alias", Field{Name: "ch", Kind: KindEnum, Mode: ModeLenient, Enum: []string{"sms", "email"}, Aliases: map[string]string{"短信": "sms", "邮件": "email"}}, `"短信"`, "sms", false},
		{"float string", Field{Name: "x", Kind: KindFloat, Mode: ModeLenient}, `"1.5"`, 1.5, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := ParseField(c.f, c.tok)
			if !o.Accepted {
				t.Fatalf("应接受，却拒绝: %s", o.Reason)
			}
			if o.Value != c.want {
				t.Fatalf("值 = %v(%T)， want %v(%T)", o.Value, o.Value, c.want, c.want)
			}
			if o.Lossy != c.lossy {
				t.Fatalf("Lossy = %v， want %v (path=%s)", o.Lossy, c.lossy, o.Path)
			}
		})
	}
}

func TestLenientStillRejectsUnsafe(t *testing.T) {
	f := Field{Name: "n", Kind: KindInt, Mode: ModeLenient}
	for _, tok := range []string{`"abc"`, `"任务"`, `true`, `["1"]`, `{"a":1}`, `null`} {
		o := ParseField(f, tok)
		if o.Accepted {
			t.Fatalf("宽松模式也应拒绝无法归一的 token %s，得到 %+v", tok, o)
		}
	}
}

func TestRangeEnforcedInBothModes(t *testing.T) {
	for _, m := range []Mode{ModeStrict, ModeLenient} {
		f := Field{Name: "k", Kind: KindInt, Mode: m, Min: fptr(1), Max: fptr(10)}
		if o := ParseField(f, `11`); o.Accepted {
			t.Fatalf("mode=%s 超范围应拒绝", m)
		}
		if o := ParseField(f, `"0"`); o.Accepted {
			t.Fatalf("mode=%s 超范围应拒绝", m)
		}
	}
}

func TestParseRejectsNonObject(t *testing.T) {
	s := &Schema{Tool: "x", Fields: []Field{{Name: "a", Kind: KindString, Mode: ModeStrict}}}
	if _, err := s.Parse(`[1,2,3]`); err == nil {
		t.Fatal("顶层数组应报 JSON 对象错误")
	}
}

func TestParseWithModesOverride(t *testing.T) {
	s := &Schema{Tool: "x", Fields: []Field{{Name: "a", Kind: KindInt, Mode: ModeStrict}}}
	rep, err := s.ParseWithModes(`{"a":"3"}`, map[string]Mode{"a": ModeLenient})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() || rep.Values["a"] != 3 {
		t.Fatalf("覆盖为宽松后应解析成功: %+v", rep)
	}
}
