package authz

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller 失败")
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("找不到模块根")
		}
		dir = parent
	}
}

func TestLoadShippedPolicyAndDrift(t *testing.T) {
	path := filepath.Join(repoRoot(t), "config", "rbac.json")
	loaded, err := LoadPolicyFile(path)
	if err != nil {
		t.Fatalf("加载 config/rbac.json: %v", err)
	}
	builtin := BuiltinPolicy()
	if !reflect.DeepEqual(loaded.Roles, builtin.Roles) {
		for role := range builtin.Roles {
			if !reflect.DeepEqual(loaded.Roles[role].Tools, builtin.Roles[role].Tools) {
				t.Errorf("角色 %s 的工具矩阵与内置策略漂移\nJSON: %+v\n内置: %+v",
					role, loaded.Roles[role].Tools, builtin.Roles[role].Tools)
			}
		}
	}
}

func TestRoleFieldDifferences(t *testing.T) {
	p := BuiltinPolicy()
	opsOrder, ok := p.AllowedFields(RoleOps, "order.get")
	if !ok {
		t.Fatal("ops 应有 order.get 授权")
	}
	supOrder, ok := p.AllowedFields(RoleSupport, "order.get")
	if !ok {
		t.Fatal("support 应有 order.get 授权")
	}
	has := func(fs []string, col string) bool {
		for _, f := range fs {
			if f == col {
				return true
			}
		}
		return false
	}
	// 运营独享经营/结算字段
	for _, col := range []string{"cost", "profit", "payment_account", "channel", "warehouse", "category"} {
		if !has(opsOrder, col) {
			t.Errorf("运营应可见 %s", col)
		}
		if has(supOrder, col) {
			t.Errorf("客服不应可见 %s", col)
		}
	}
	// 客服独享客户 PII 字段
	for _, col := range []string{"customer_phone", "customer_email", "shipping_address"} {
		if has(opsOrder, col) {
			t.Errorf("运营不应可见 %s", col)
		}
		if !has(supOrder, col) {
			t.Errorf("客服应可见 %s", col)
		}
	}
	// 身份证仅管理员
	admOrder, _ := p.AllowedFields(RoleAdmin, "order.get")
	if !has(admOrder, "id_card") || has(opsOrder, "id_card") || has(supOrder, "id_card") {
		t.Fatal("id_card 应仅管理员可见")
	}
	// 客服被显式拒绝审计工具
	if p.CanCall(RoleSupport, "audit.list") {
		t.Fatal("客服不应能调用 audit.list")
	}
	if !p.CanCall(RoleOps, "audit.list") || !p.CanCall(RoleAdmin, "audit.list") {
		t.Fatal("运营/管理员应能调用 audit.list")
	}
	// 默认拒绝：未知角色/工具
	if p.CanCall("stranger", "order.get") {
		t.Fatal("未知角色应默认拒绝")
	}
	if p.CanCall(RoleOps, "unknown.tool") {
		t.Fatal("未知工具应默认拒绝")
	}
}

func TestProjectRowsWhitelistAndOrder(t *testing.T) {
	rows := []map[string]any{
		{"order_id": "O1", "tenant_id": "t1", "cost": 1.0, "customer_phone": "138"},
		{"order_id": "O2", "tenant_id": "t1", "cost": 2.0, "customer_phone": "139"},
	}
	allowed := []string{"order_id", "tenant_id", "customer_phone"}
	out, fields := ProjectRows(rows, allowed, OrderColumns)
	if len(out) != 2 {
		t.Fatalf("应保留 2 行，实为 %d", len(out))
	}
	if fields[0] != "order_id" || fields[1] != "tenant_id" || fields[2] != "customer_phone" {
		t.Fatalf("列应按规范顺序，实为 %v", fields)
	}
	for _, r := range out {
		if _, ok := r["cost"]; ok {
			t.Fatal("cost 必须被投影掉")
		}
		if r["order_id"] != "O1" && r["order_id"] != "O2" {
			t.Fatalf("保留值错误: %v", r)
		}
	}
	// 源行不被修改
	if _, ok := rows[0]["cost"]; !ok {
		t.Fatal("投影不得修改输入行")
	}
}

func TestPrincipalContext(t *testing.T) {
	ctx := context.Background()
	if _, err := PrincipalFromContext(ctx); err == nil {
		t.Fatal("无身份 context 应返回 ErrNoPrincipal")
	}
	p := Principal{UserID: "u1", TenantID: "t1", Role: RoleSupport}
	if !p.Valid() {
		t.Fatal("完整身份应有效")
	}
	got, err := PrincipalFromContext(WithPrincipal(ctx, p))
	if err != nil || got != p {
		t.Fatalf("身份传播失败: %+v %v", got, err)
	}
	bad := Principal{UserID: "u1"}
	if _, err := PrincipalFromContext(WithPrincipal(ctx, bad)); err == nil {
		t.Fatal("不完整身份应拒绝")
	}
	if !errors.Is(Deny(p, "x", "why"), ErrForbidden) {
		t.Fatal("Deny 应包装 ErrForbidden")
	}
}
