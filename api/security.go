package api

import (
	"goagent/internal/authz"
	"goagent/internal/tools"
)

// 安全权限能力的对外别名，方便在 api 入口统一装配。
type (
	// Principal 是必须由认证入口注入的调用者身份（租户/角色/用户）。
	Principal = authz.Principal
	// Policy 是按角色下发的工具授权与字段白名单策略。
	Policy = authz.Policy
	// AuditLog 是授权决策审计日志。
	AuditLog = authz.AuditLog
	// SecureRegistry 是强制携带身份与策略闸门的工具注册表。
	SecureRegistry = tools.SecureRegistry
	// SecureTool 是身份感知的工具定义。
	SecureTool = tools.SecureTool
)

// DefaultRBACPolicy 返回内置角色字段矩阵（与 config/rbac.json 同构）。
var DefaultRBACPolicy = authz.BuiltinPolicy

// LoadRBACPolicy 从 JSON 文件加载按角色下发的策略。
var LoadRBACPolicy = authz.LoadPolicyFile

// NewPrincipal 构造并校验调用者身份。
func NewPrincipal(userID, tenantID, role string) (Principal, error) {
	p := authz.Principal{UserID: userID, TenantID: tenantID, Role: role}
	if !p.Valid() {
		return Principal{}, authz.ErrNoPrincipal
	}
	return p, nil
}

// NewSecureRegistry 建安全工具注册表。
var NewSecureRegistry = tools.NewSecureRegistry

// ProtectedToolSet 返回必须限权的工具名集合。
var ProtectedToolSet = authz.ProtectedTools
