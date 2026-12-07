package tools_test

import (
	"context"
	"errors"
	"testing"

	"goagent/internal/authz"
	"goagent/internal/model"
	"goagent/internal/tools"
)

func TestSecureRegistryRequiresIdentityAndPolicy(t *testing.T) {
	pol := authz.BuiltinPolicy()
	aud := authz.NewAuditLog()
	r := tools.NewSecureRegistry(pol, aud)
	called := false
	if err := r.Register(tools.SecureTool{Name: "echo", Run: func(ctx context.Context, arg string) (string, error) {
		p, err := authz.PrincipalFromContext(ctx)
		if err != nil {
			return "", err
		}
		called = true
		return "ok:" + p.Role, nil
	}}); err != nil {
		t.Fatal(err)
	}

	// 无身份：工具不执行
	res := r.Call(context.Background(), model.Call{Tool: "echo", Arg: ""})
	if !errors.Is(res.Err, authz.ErrNoPrincipal) || called {
		t.Fatalf("无身份应被挡在边界：err=%v called=%v", res.Err, called)
	}
	// 有身份且策略未声明 echo（默认拒绝）
	p := authz.Principal{UserID: "u1", TenantID: "t1", Role: authz.RoleOps}
	ctx := authz.WithPrincipal(context.Background(), p)
	res = r.Call(ctx, model.Call{Tool: "echo", Arg: ""})
	if !errors.Is(res.Err, authz.ErrForbidden) {
		t.Fatalf("未授权工具应拒绝，实为 %v", res.Err)
	}
	// 注册一个策略内工具并放行
	pol2 := authz.BuiltinPolicy()
	r2 := tools.NewSecureRegistry(pol2, aud)
	_ = r2.Register(tools.SecureTool{Name: "time.now", Run: func(ctx context.Context, _ string) (string, error) {
		if _, err := authz.PrincipalFromContext(ctx); err != nil {
			return "", err
		}
		return "now", nil
	}})
	res = r2.Call(ctx, model.Call{Tool: "time.now", Arg: "{}"})
	if res.Err != nil || res.Out != "now" {
		t.Fatalf("授权调用应成功：%+v", res)
	}
	if aud.CountDecision(authz.DecisionDeny) < 1 || aud.CountDecision(authz.DecisionAllow) < 1 {
		t.Fatalf("审计应记录 allow/deny，events=%d", len(aud.Events()))
	}
}

func TestSecureOrchestrateStepsAndConfirm(t *testing.T) {
	r := tools.NewSecureRegistry(nil, nil) // 无策略 => 不做角色判定，仅身份
	ctx := authz.WithPrincipal(context.Background(), authz.Principal{UserID: "u", TenantID: "t", Role: "ops"})
	_ = r.Register(tools.SecureTool{Name: "a", Run: func(context.Context, string) (string, error) { return "A", nil }})
	_ = r.Register(tools.SecureTool{Name: "b", Confirm: true, Run: func(context.Context, string) (string, error) {
		return "B", nil
	}})

	// 超步数
	if _, err := r.Orchestrate(ctx, []model.Call{{Tool: "a"}, {Tool: "a"}}, 1, nil); !errors.Is(err, model.ErrMaxSteps) {
		t.Fatalf("超步数应 ErrMaxSteps，实为 %v", err)
	}
	// 确认被拒 => skipped，b 不执行
	ranB := false
	_ = r.Register(tools.SecureTool{Name: "c", Confirm: true, Run: func(context.Context, string) (string, error) {
		ranB = true
		return "C", nil
	}})
	results, err := r.Orchestrate(ctx, []model.Call{{Tool: "a"}, {Tool: "c"}}, 5, func(name string) bool {
		return name != "c"
	})
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Out != "A" || results[1].Out != "skipped" || ranB {
		t.Fatalf("确认闸门语义错误：%+v ranC=%v", results, ranB)
	}
}

func TestLegacyRegistryStillWorks(t *testing.T) {
	r := tools.NewRegistry()
	if err := r.Register(tools.Tool{Name: "ping", Fn: func(string) (string, error) { return "pong", nil }}); err != nil {
		t.Fatal(err)
	}
	rs, err := r.Orchestrate([]model.Call{{Tool: "ping", Arg: ""}}, 3, nil)
	if err != nil || rs[0].Out != "pong" {
		t.Fatalf("旧注册表兼容性破坏：%+v %v", rs, err)
	}
}
