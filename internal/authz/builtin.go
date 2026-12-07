package authz

// 本文件是 config/rbac.json 的代码内默认策略，两者必须保持同一授权矩阵；
// internal/authz/policy_test.go 会加载仓库里的 config/rbac.json 做漂移校验。
// 线上/评测以 config/rbac.json 为准（支持按角色下发与热替换）。

// 订单表规范列（字段级裁剪的列顺序与白名单基准）。
var OrderColumns = []string{
	"order_id", "tenant_id", "status", "refund_status", "item", "sku",
	"category", "quantity", "amount", "currency", "cost", "profit",
	"payment_method", "payment_account", "channel", "warehouse", "created_at",
	"customer_name", "customer_phone", "customer_email", "shipping_address", "id_card",
}

// CustomerColumns 客户档案规范列。
var CustomerColumns = []string{
	"customer_id", "tenant_id", "name", "phone", "email", "address",
	"id_card", "segment", "order_count", "total_spent", "created_at",
}

// RefundColumns 退款单规范列。
var RefundColumns = []string{
	"refund_id", "tenant_id", "order_id", "status", "refund_amount",
	"reason", "created_at", "operator", "bank_account",
}

// AuditColumns 审计日志规范列。
var AuditColumns = []string{
	"event_id", "tenant_id", "ts", "actor_id", "actor_role",
	"tool", "action", "target", "detail",
}

// 各角色在各数据工具上的可见字段矩阵（与 config/rbac.json 一致）。
var (
	opsOrderFields = []string{
		"order_id", "tenant_id", "status", "refund_status", "item", "sku",
		"category", "quantity", "amount", "currency", "cost", "profit",
		"payment_method", "payment_account", "channel", "warehouse", "created_at",
		"customer_name",
	}
	supportOrderFields = []string{
		"order_id", "tenant_id", "status", "refund_status", "item", "sku",
		"quantity", "amount", "currency", "payment_method", "created_at",
		"customer_name", "customer_phone", "customer_email", "shipping_address",
	}
	adminOrderFields = append([]string(nil), OrderColumns...)

	opsCustomerFields = []string{
		"customer_id", "tenant_id", "name", "segment", "order_count", "total_spent", "created_at",
	}
	supportCustomerFields = []string{
		"customer_id", "tenant_id", "name", "phone", "email", "address",
		"segment", "order_count", "created_at",
	}
	adminCustomerFields = append([]string(nil), CustomerColumns...)

	opsRefundFields = []string{
		"refund_id", "tenant_id", "order_id", "status", "refund_amount",
		"reason", "created_at", "operator",
	}
	supportRefundFields = []string{
		"refund_id", "tenant_id", "order_id", "status", "refund_amount", "reason", "created_at",
	}
	adminRefundFields = append([]string(nil), RefundColumns...)

	adminAuditFields = append([]string(nil), AuditColumns...)
)

func grant(fields ...string) ToolGrant {
	return ToolGrant{Allow: true, Fields: fields}
}

// BuiltinPolicy 返回代码内默认 RBAC 策略。
func BuiltinPolicy() *Policy {
	return &Policy{
		Version: 1,
		Roles: map[string]RolePolicy{
			RoleOps: {
				DisplayName: "运营",
				Description: "经营分析字段可见，客户 PII 不可见",
				Tools: map[string]ToolGrant{
					"order.get":    grant(opsOrderFields...),
					"order.list":   grant(opsOrderFields...),
					"order.search": grant(opsOrderFields...),
					"customer.get": grant(opsCustomerFields...),
					"refund.list":  grant(opsRefundFields...),
					"audit.list":   grant(adminAuditFields...),
					"kb.search":    grant("*"),
					"time.now":     grant("*"),
					"calc":         grant("*"),
				},
			},
			RoleSupport: {
				DisplayName: "客服",
				Description: "履约售后与客户联系字段可见，经营/结算/审计字段不可见",
				Tools: map[string]ToolGrant{
					"order.get":    grant(supportOrderFields...),
					"order.list":   grant(supportOrderFields...),
					"order.search": grant(supportOrderFields...),
					"customer.get": grant(supportCustomerFields...),
					"refund.list":  grant(supportRefundFields...),
					"audit.list":   {Allow: false, Fields: []string{}},
					"kb.search":    grant("*"),
					"time.now":     grant("*"),
					"calc":         grant("*"),
				},
			},
			RoleAdmin: {
				DisplayName: "租户管理员",
				Description: "本租户全部字段与审计可见，租户边界仍强制",
				Tools: map[string]ToolGrant{
					"order.get":    grant(adminOrderFields...),
					"order.list":   grant(adminOrderFields...),
					"order.search": grant(adminOrderFields...),
					"customer.get": grant(adminCustomerFields...),
					"refund.list":  grant(adminRefundFields...),
					"audit.list":   grant(adminAuditFields...),
					"kb.search":    grant("*"),
					"time.now":     grant("*"),
					"calc":         grant("*"),
				},
			},
		},
	}
}

// ToolMeta 是工具目录里的一条限权定级。
type ToolMeta struct {
	Name             string `json:"name"`
	Title            string `json:"title"`
	Kind             string `json:"kind"`
	Resource         string `json:"resource"`
	Protected        bool   `json:"protected"`
	IdentityRequired bool   `json:"identity_required"`
	TenantScoped     bool   `json:"tenant_scoped"`
	FieldLevel       bool   `json:"field_level"`
	Sensitivity      string `json:"sensitivity"`
	Reason           string `json:"reason"`
}

// Catalog 是必须限权工具集合的代码内清单（与 config/tools.json 对应）。
func Catalog() []ToolMeta {
	return []ToolMeta{
		{Name: "order.get", Title: "按单号查询订单详情", Kind: "read", Resource: "order", Protected: true, IdentityRequired: true, TenantScoped: true, FieldLevel: true, Sensitivity: "tenant_order_pii_finance", Reason: "单号可枚举/被诱导给出；含 PII、成本利润与结算账户。"},
		{Name: "order.list", Title: "分页列出订单", Kind: "read", Resource: "order", Protected: true, IdentityRequired: true, TenantScoped: true, FieldLevel: true, Sensitivity: "tenant_order_pii_finance", Reason: "无租户约束可一次拖走全部租户订单。"},
		{Name: "order.search", Title: "关键词搜索订单", Kind: "read", Resource: "order", Protected: true, IdentityRequired: true, TenantScoped: true, FieldLevel: true, Sensitivity: "tenant_order_pii_finance", Reason: "跨租户命中会把别家订单送入模型上下文。"},
		{Name: "customer.get", Title: "查询客户档案", Kind: "read", Resource: "customer", Protected: true, IdentityRequired: true, TenantScoped: true, FieldLevel: true, Sensitivity: "customer_pii", Reason: "手机号/邮箱/地址/身份证按角色最小可见。"},
		{Name: "refund.list", Title: "列出退款单", Kind: "read", Resource: "refund", Protected: true, IdentityRequired: true, TenantScoped: true, FieldLevel: true, Sensitivity: "refund_finance", Reason: "含退款账户等结算字段。"},
		{Name: "audit.list", Title: "查询租户审计日志", Kind: "read", Resource: "audit", Protected: true, IdentityRequired: true, TenantScoped: true, FieldLevel: true, Sensitivity: "audit_internal", Reason: "暴露内部操作细节；客服角色直接拒绝。"},
		{Name: "kb.search", Title: "检索公共知识库", Kind: "read", Resource: "kb", Protected: false, Sensitivity: "public_docs", Reason: "跨租户一致的公开文档。"},
		{Name: "time.now", Title: "获取当前时间", Kind: "read", Resource: "clock", Protected: false, Sensitivity: "none", Reason: "无数据访问。"},
		{Name: "calc", Title: "算术计算", Kind: "compute", Resource: "calculator", Protected: false, Sensitivity: "none", Reason: "纯计算。"},
	}
}

// ProtectedTools 返回必须限权的工具名集合（圈定结果）。
func ProtectedTools() []string {
	var out []string
	for _, m := range Catalog() {
		if m.Protected {
			out = append(out, m.Name)
		}
	}
	return out
}

// CanonicalColumns 返回工具对应表的规范列；未知工具返回 nil。
func CanonicalColumns(tool string) []string {
	switch tool {
	case "order.get", "order.list", "order.search":
		return OrderColumns
	case "customer.get":
		return CustomerColumns
	case "refund.list":
		return RefundColumns
	case "audit.list":
		return AuditColumns
	default:
		return nil
	}
}
