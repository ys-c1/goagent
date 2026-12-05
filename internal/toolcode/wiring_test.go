package toolcode_test

import (
	"errors"
	"testing"

	"goagent/internal/model"
	"goagent/internal/toolcode"
	"goagent/internal/tools"
)

// TestOrchestrate202BinaryChannelVsSemanticVerdict 走真实的 tools.Registry.Orchestrate
// 链路：工具以 *toolcode.CodeError{Code:202} 表达异步受理。骨架的 Result.Err 非 nil
// 就是零/非零二分所依赖的“失败通道”；toolcode.Catalog.JudgeResult 必须把它改判为
// accepted/poll，而 429 改判为 retryable/retry。
func TestOrchestrate202BinaryChannelVsSemanticVerdict(t *testing.T) {
	r := tools.NewRegistry()
	if err := r.Register(tools.Tool{
		Name: "export_report",
		Fn: func(arg string) (string, error) {
			// 真实异步工具：受理成功，但用携带码值的错误类型返回 202。
			return "", &toolcode.CodeError{Tool: "export_report", Code: 202, Message: "export job queued: job-7"}
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(tools.Tool{
		Name: "kb_search",
		Fn: func(arg string) (string, error) {
			return "", &toolcode.CodeError{Tool: "kb_search", Code: 429, Message: "rate limited"}
		},
	}); err != nil {
		t.Fatal(err)
	}

	results, err := r.Orchestrate([]model.Call{
		{Tool: "export_report", Arg: "{range:7d}"},
		{Tool: "kb_search", Arg: "幂等键"},
	}, 4, nil)
	if err != nil {
		t.Fatalf("Orchestrate 不应返回编排级错误: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("结果数 = %d，期望 2", len(results))
	}

	// 现状通道：两个结果的 Err 都非 nil —— 只看 Err!=nil / 码非零的模型会把两者都当失败。
	for i, res := range results {
		if res.Err == nil {
			t.Fatalf("results[%d] 应携带 CodeError", i)
		}
		var ce *toolcode.CodeError
		if !errors.As(res.Err, &ce) {
			t.Fatalf("results[%d] 错误链应含 *CodeError，实际 %T", i, res.Err)
		}
	}

	cat := toolcode.DefaultCatalog()

	v202 := cat.JudgeResult(results[0])
	if v202.Class != toolcode.ClassAccepted || v202.Action != toolcode.ActionPoll {
		t.Errorf("202 语义判定 = %s/%s，期望 accepted/poll", v202.Class, v202.Action)
	}
	if v202.Code != 202 {
		t.Errorf("Verdict.Code = %d，期望 202", v202.Code)
	}
	if cat.RetryableCodes()[v202.Code] {
		t.Error("202 不得进入可重试集合")
	}

	v429 := cat.JudgeResult(results[1])
	if v429.Class != toolcode.ClassRetryable || v429.Action != toolcode.ActionRetry {
		t.Errorf("429 语义判定 = %s/%s，期望 retryable/retry", v429.Class, v429.Action)
	}
	if !cat.RetryableCodes()[v429.Code] {
		t.Error("429 必须在可重试集合 R 中")
	}
}

// TestJudgePlainErrorFailClosed 普通无码错误不得被猜测成某个语义类。
func TestJudgePlainErrorFailClosed(t *testing.T) {
	cat := toolcode.DefaultCatalog()
	v := cat.JudgeResult(model.Result{Tool: "kb_search", Err: errors.New("connection reset")})
	if v.Class != toolcode.ClassUnknown || v.Action != toolcode.ActionEscalate {
		t.Errorf("无码错误应 unknown/escalate，实际 %s/%s", v.Class, v.Action)
	}
}

// TestJudgeSuccessResultIsCodeZero 无错误结果按码 0 判为 ok/complete。
func TestJudgeSuccessResultIsCodeZero(t *testing.T) {
	cat := toolcode.DefaultCatalog()
	v := cat.JudgeResult(model.Result{Tool: "kb_search", Out: "hits=3", Err: nil})
	if v.Class != toolcode.ClassOK || v.Action != toolcode.ActionComplete || v.Code != 0 {
		t.Errorf("成功结果判定 = %s/%s code=%d，期望 ok/complete/0", v.Class, v.Action, v.Code)
	}
}
