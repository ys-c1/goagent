package tools

import (
	"context"
	"fmt"
	"strings"

	"goagent/internal/authz"
	"goagent/internal/model"
)

// SecureTool 是携带调用者上下文的工具：Run 必须从 ctx 取得 Principal，
// 并把身份显式传入数据层。与旧 Tool.Fn(arg) 不同，身份不可能由参数伪造。
type SecureTool struct {
	Name    string
	Confirm bool
	Run     func(ctx context.Context, arg string) (string, error)
}

// SecureRegistry 是所有 Agent 工具调用的强制入口。它在边界做两件旧注册表
// 不做的事：
//  1. 校验 ctx 中存在已认证 Principal（工具必须携带调用者身份）；
//  2. 按角色下发的 Policy 做工具级授权（默认拒绝），并写审计。
//
// 字段级裁剪与租户过滤仍在各工具/服务端数据层完成（纵深防御），
// 注册表不依赖工具的自觉。
type SecureRegistry struct {
	tools map[string]SecureTool
	order []string
	pol   *authz.Policy
	audit *authz.AuditLog
}

// NewSecureRegistry 建安全注册表。pol/audit 可为 nil（仅用于不做策略判定的
// 纯机制测试；生产装配必须传入策略与审计）。
func NewSecureRegistry(pol *authz.Policy, audit *authz.AuditLog) *SecureRegistry {
	return &SecureRegistry{tools: map[string]SecureTool{}, pol: pol, audit: audit}
}

// Register 注册安全工具。
func (r *SecureRegistry) Register(t SecureTool) error {
	if t.Name == "" || t.Run == nil {
		return fmt.Errorf("%w: 安全工具定义不完整", model.ErrBadOption)
	}
	if _, ok := r.tools[t.Name]; ok {
		return fmt.Errorf("%w: 安全工具重复 %s", model.ErrBadOption, t.Name)
	}
	r.tools[t.Name] = t
	r.order = append(r.order, t.Name)
	return nil
}

// Names 按注册顺序返回工具名。
func (r *SecureRegistry) Names() []string { return append([]string(nil), r.order...) }

func (r *SecureRegistry) log(p authz.Principal, stage, decision, tool, reason string, rows, fields int) {
	if r.audit != nil {
		r.audit.LogPrincipal(p, stage, decision, tool, reason, rows, fields)
	}
}

// Call 执行单次工具调用。身份/授权失败以 model.Result.Err 返回（不 panic），
// 与旧 Orchestrate 的逐调用错误语义一致。
func (r *SecureRegistry) Call(ctx context.Context, c model.Call) model.Result {
	t, ok := r.tools[c.Tool]
	if !ok {
		return model.Result{Tool: c.Tool, Err: fmt.Errorf("未注册工具 %s", c.Tool)}
	}
	p, err := authz.PrincipalFromContext(ctx)
	if err != nil {
		r.log(authz.Principal{}, "gate", authz.DecisionDeny, c.Tool, "missing_principal: "+err.Error(), 0, 0)
		return model.Result{Tool: c.Tool, Err: err}
	}
	if r.pol != nil {
		g, ok := r.pol.Authorize(p.Role, c.Tool)
		if !ok || !g.Allow {
			reason := "角色 " + p.Role + " 未被授予工具 " + c.Tool
			if ok && !g.Allow {
				reason = "角色 " + p.Role + " 被策略显式拒绝工具 " + c.Tool
			}
			r.log(p, "gate", authz.DecisionDeny, c.Tool, reason, 0, 0)
			return model.Result{Tool: c.Tool, Err: authz.Deny(p, c.Tool, reason)}
		}
	}
	r.log(p, "gate", authz.DecisionAllow, c.Tool, "工具级授权通过", 0, 0)

	res, err := t.Run(ctx, c.Arg)
	return model.Result{Tool: c.Tool, Out: strings.TrimSpace(res), Err: err}
}

// Orchestrate 顺序执行调用；步数超限报错；Confirm 工具在 confirm 返回 false 时
// 记为 skipped 而不执行（与旧 Registry.Orchestrate 语义对齐）。
func (r *SecureRegistry) Orchestrate(ctx context.Context, calls []model.Call, maxSteps int, confirm func(name string) bool) ([]model.Result, error) {
	if len(calls) > maxSteps {
		return nil, fmt.Errorf("%w: %d > %d", model.ErrMaxSteps, len(calls), maxSteps)
	}
	out := make([]model.Result, 0, len(calls))
	for _, c := range calls {
		t, ok := r.tools[c.Tool]
		if !ok {
			out = append(out, model.Result{Tool: c.Tool, Err: fmt.Errorf("未注册工具 %s", c.Tool)})
			continue
		}
		if t.Confirm && confirm != nil && !confirm(t.Name) {
			out = append(out, model.Result{Tool: c.Tool, Out: "skipped"})
			continue
		}
		out = append(out, r.Call(ctx, c))
	}
	return out, nil
}
