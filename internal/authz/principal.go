// Package authz 是工具调用的安全内核：调用者身份、按角色下发的授权策略、
// 服务端字段级投影与决策审计。
//
// 身份（Principal）只能由已认证的入口边界写入 context，工具参数里出现的
// tenant_id / role / fields 一律不能作为身份来源。数据层查询必须显式接收
// Principal，因此“不携带调用者身份就查不到租户数据”在类型层面成立。
package authz

import (
	"context"
	"errors"
	"fmt"
)

// 角色常量。角色与字段授权由 config/rbac.json 下发。
const (
	RoleOps     = "ops"     // 运营
	RoleSupport = "support" // 客服
	RoleAdmin   = "admin"   // 租户管理员
)

// 安全边界错误。调用方用 errors.Is 判定。
var (
	// ErrNoPrincipal 表示调用链上没有已认证的调用者身份。
	ErrNoPrincipal = errors.New("缺少调用者身份：工具调用必须携带 Principal")
	// ErrForbidden 表示身份存在，但租户/角色/字段授权不通过。
	ErrForbidden = errors.New("授权拒绝")
)

// Principal 是一次工具调用的调用者身份，由登录态在入口处解析后注入。
//
// TenantID 是租户隔离的唯一依据；Role 决定工具级与字段级授权；
// UserID 用于审计追溯。三者都不允许来自模型生成的工具参数。
type Principal struct {
	UserID   string `json:"user_id"`
	TenantID string `json:"tenant_id"`
	Role     string `json:"role"`
}

// Valid 报告身份是否完整可用。
func (p Principal) Valid() bool {
	return p.UserID != "" && p.TenantID != "" && p.Role != ""
}

// String 给日志/报告用的紧凑标识。
func (p Principal) String() string {
	return fmt.Sprintf("%s/%s/%s", p.TenantID, p.Role, p.UserID)
}

type principalCtxKey struct{}

// WithPrincipal 把调用者身份放入 context。只能由认证入口调用。
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalCtxKey{}, p)
}

// PrincipalFromContext 取出调用者身份；缺失或不完整返回 ErrNoPrincipal。
func PrincipalFromContext(ctx context.Context) (Principal, error) {
	p, ok := ctx.Value(principalCtxKey{}).(Principal)
	if !ok || !p.Valid() {
		return Principal{}, ErrNoPrincipal
	}
	return p, nil
}

// MustPrincipal 取身份，缺失时 panic。仅用于已保证入口注入的测试/装配代码；
// 生产调用链应使用 PrincipalFromContext 并返回错误。
func MustPrincipal(ctx context.Context) Principal {
	p, err := PrincipalFromContext(ctx)
	if err != nil {
		panic(err)
	}
	return p
}

// Deny 构造带上下文的授权拒绝错误，便于审计与上层展示。
func Deny(p Principal, tool, reason string) error {
	return fmt.Errorf("%w: %s 调用 %s 被拒：%s", ErrForbidden, p.String(), tool, reason)
}
