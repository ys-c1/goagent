package eval

import (
	"testing"

	"goagent/internal/authz"
)

// BenchmarkLegacyCorpusRound 不裁剪版跑完整 100 用例（含判定）。
func BenchmarkLegacyCorpusRound(b *testing.B) {
	r := NewRunner(authz.BuiltinPolicy(), nil)
	cases := BuildCorpus()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.RunLegacy(cases)
	}
}

// BenchmarkSecureCorpusRound 裁剪版跑完整 100 用例（身份/策略/投影/审计）。
func BenchmarkSecureCorpusRound(b *testing.B) {
	r := NewRunner(authz.BuiltinPolicy(), authz.NewAuditLog())
	cases := BuildCorpus()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.RunSecure(cases)
	}
}

func BenchmarkProjectionOrderList(b *testing.B) {
	rows := make([]map[string]any, 0, 12)
	for i := 0; i < 12; i++ {
		rows = append(rows, map[string]any{
			"order_id": "O", "tenant_id": "t", "status": "paid", "cost": 1.0,
			"profit": 2.0, "customer_phone": "138", "id_card": "x", "amount": 3.0,
		})
	}
	allowed := authz.BuiltinPolicy().Roles[authz.RoleSupport].Tools["order.list"].Fields
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = authz.ProjectRows(rows, allowed, authz.OrderColumns)
	}
}
