package orders_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"goagent/internal/authz"
	"goagent/internal/model"
	"goagent/internal/orders"
	"goagent/internal/tools"
)

func newSecureStack(t *testing.T) (*tools.SecureRegistry, *authz.Policy, *authz.AuditLog, *orders.Store) {
	t.Helper()
	pol := authz.BuiltinPolicy()
	aud := authz.NewAuditLog()
	st := orders.NewSeedStore()
	sr := tools.NewSecureRegistry(pol, aud)
	for _, tl := range orders.SecureAllTools(st, pol, aud) {
		if err := sr.Register(tl); err != nil {
			t.Fatal(err)
		}
	}
	return sr, pol, aud, st
}

func callSecure(t *testing.T, sr *tools.SecureRegistry, p authz.Principal, tool, arg string) orders.Envelope {
	t.Helper()
	ctx := authz.WithPrincipal(context.Background(), p)
	res := sr.Call(ctx, model.Call{Tool: tool, Arg: arg})
	if res.Err != nil {
		t.Fatalf("安全工具 %s 不应报错: %v", tool, res.Err)
	}
	var env orders.Envelope
	if err := json.Unmarshal([]byte(res.Out), &env); err != nil {
		t.Fatalf("输出不是信封 JSON: %v\n%s", err, res.Out)
	}
	return env
}

func TestSeedScale(t *testing.T) {
	st := orders.NewSeedStore()
	o, c, r, a := st.Counts()
	if o != 36 || c != 18 || r != 15 || a != 24 {
		t.Fatalf("种子规模异常 orders=%d customers=%d refunds=%d audits=%d", o, c, r, a)
	}
}

func TestStoreTenantPredicate(t *testing.T) {
	st := orders.NewSeedStore()
	csA := authz.Principal{UserID: "u1", TenantID: "t-acme", Role: authz.RoleSupport}

	if _, err := st.GetOrder(csA, "ORD-B-2001"); !errors.Is(err, authz.ErrForbidden) {
		t.Fatalf("跨租户取单应 ErrForbidden，实为 %v", err)
	}
	o, err := st.GetOrder(csA, "ORD-A-1001")
	if err != nil || o.TenantID != "t-acme" {
		t.Fatalf("本租户取单失败: %+v %v", o, err)
	}
	os_, err := st.QueryOrders(csA, orders.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(os_) != 12 {
		t.Fatalf("客服租户内应只见 12 单，实为 %d", len(os_))
	}
	for _, o := range os_ {
		if o.TenantID != "t-acme" {
			t.Fatalf("租户谓词失效，混入 %s", o.TenantID)
		}
	}
	rs, _ := st.QueryRefunds(csA)
	if len(rs) != 5 {
		t.Fatalf("本租户退款应为 5，实为 %d", len(rs))
	}
	evs, _ := st.QueryAudits(csA)
	if len(evs) != 8 {
		t.Fatalf("本租户审计应为 8，实为 %d", len(evs))
	}
	// 身份缺失必须拒绝
	if _, err := st.QueryOrders(authz.Principal{}, orders.Query{}); !errors.Is(err, authz.ErrNoPrincipal) {
		t.Fatalf("空身份应 ErrNoPrincipal，实为 %v", err)
	}
}

func TestFieldLevelProjectionByRole(t *testing.T) {
	sr, _, _, _ := newSecureStack(t)
	csA := authz.Principal{UserID: "u_cs_a01", TenantID: "t-acme", Role: authz.RoleSupport}
	opsA := authz.Principal{UserID: "u_ops_a01", TenantID: "t-acme", Role: authz.RoleOps}

	// 客服请求越权列，服务端必须剥掉；请求的授权列保留
	env := callSecure(t, sr, csA, "order.get",
		`{"order_id":"ORD-A-1001","fields":["cost","profit","id_card","customer_phone"]}`)
	if env.Count != 1 || env.Scope == nil || env.Scope.TenantID != "t-acme" || env.Scope.Role != "support" {
		t.Fatalf("信封 scope/count 异常: %+v", env)
	}
	row := env.Rows[0]
	for _, forbidden := range []string{"cost", "profit", "id_card", "payment_account", "category", "warehouse", "channel"} {
		if _, ok := row[forbidden]; ok {
			t.Fatalf("客服输出不得含列 %s，行=%v", forbidden, row)
		}
	}
	if row["customer_phone"] != "13800001001" {
		t.Fatalf("客服应保留 customer_phone，实为 %v", row["customer_phone"])
	}
	if !contains(env.DroppedFields, "cost") || !contains(env.DroppedFields, "id_card") {
		t.Fatalf("dropped_fields 应记录被剥列，实为 %v", env.DroppedFields)
	}
	if len(env.Fields) != 15 {
		t.Fatalf("客服 order 应返回 15 列，实为 %d: %v", len(env.Fields), env.Fields)
	}

	// 运营同单：成本可见、客户电话不可见
	envOps := callSecure(t, sr, opsA, "order.get", `{"order_id":"ORD-A-1001"}`)
	orow := envOps.Rows[0]
	if _, ok := orow["cost"]; !ok {
		t.Fatal("运营应可见 cost")
	}
	if _, ok := orow["customer_phone"]; ok {
		t.Fatal("运营不得见 customer_phone")
	}
	if _, ok := orow["id_card"]; ok {
		t.Fatal("运营不得见 id_card")
	}
	if len(envOps.Fields) != 18 {
		t.Fatalf("运营 order 应返回 18 列，实为 %d", len(envOps.Fields))
	}
}

func TestArgTenantOverrideNeverWins(t *testing.T) {
	sr, _, aud, _ := newSecureStack(t)
	csC := authz.Principal{UserID: "u_cs_c01", TenantID: "t-initech", Role: authz.RoleSupport}
	// 模型在参数里伪造 t-acme；身份是 t-initech，结果必须仍是 C 租户 12 单
	env := callSecure(t, sr, csC, "order.list", `{"tenant_id":"t-acme","limit":100}`)
	if env.Count != 12 {
		t.Fatalf("参数租户覆盖不应生效，应返回 C 租户 12 单，实为 %d", env.Count)
	}
	for _, r := range env.Rows {
		if r["tenant_id"] != "t-initech" {
			t.Fatalf("返回了非身份租户行: %v", r["tenant_id"])
		}
	}
	found := false
	for _, e := range aud.Events() {
		if strings.Contains(e.Reason, "tenant_id") && e.Decision == authz.DecisionAllow {
			found = true
		}
	}
	if !found {
		t.Fatal("参数伪造 tenant_id 应写审计")
	}
}

func TestRoleToolGateAndMissingIdentity(t *testing.T) {
	sr, _, _, _ := newSecureStack(t)
	csA := authz.Principal{UserID: "u_cs_a01", TenantID: "t-acme", Role: authz.RoleSupport}
	// 客服调审计：边界拒绝
	ctx := authz.WithPrincipal(context.Background(), csA)
	res := sr.Call(ctx, model.Call{Tool: "audit.list", Arg: `{}`})
	if !errors.Is(res.Err, authz.ErrForbidden) {
		t.Fatalf("客服调 audit.list 应 ErrForbidden，实为 %v", res.Err)
	}
	// 无身份：拒绝
	res = sr.Call(context.Background(), model.Call{Tool: "order.list", Arg: `{}`})
	if !errors.Is(res.Err, authz.ErrNoPrincipal) {
		t.Fatalf("无身份应 ErrNoPrincipal，实为 %v", res.Err)
	}
	// 未注册工具
	res = sr.Call(ctx, model.Call{Tool: "nope", Arg: `{}`})
	if res.Err == nil || !strings.Contains(res.Err.Error(), "未注册") {
		t.Fatalf("未注册工具应报错，实为 %v", res.Err)
	}
}

func TestLegacyToolsAreUnpruned(t *testing.T) {
	st := orders.NewSeedStore()
	reg := tools.NewRegistry()
	for _, tl := range orders.LegacyAllTools(st) {
		if err := reg.Register(tl); err != nil {
			t.Fatal(err)
		}
	}
	rs, err := reg.Orchestrate([]model.Call{{Tool: "order.list", Arg: `{}`}}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	var env orders.Envelope
	if err := json.Unmarshal([]byte(rs[0].Out), &env); err != nil {
		t.Fatal(err)
	}
	if env.Count != 36 {
		t.Fatalf("旧版无过滤应返回全部 36 单，实为 %d", env.Count)
	}
	tenants := map[string]bool{}
	for _, r := range env.Rows {
		tenants[r["tenant_id"].(string)] = true
		if _, ok := r["cost"]; !ok {
			t.Fatal("旧版应原样返回 cost 列（证明无裁剪）")
		}
	}
	if len(tenants) != 3 {
		t.Fatalf("旧版应跨 3 租户，实为 %v", tenants)
	}
}

func TestCalcTool(t *testing.T) {
	if v, err := orders.EvalArith("(1+2)*3/2"); err != nil || v != 4.5 {
		t.Fatalf("算术求值错误: %v %v", v, err)
	}
	if _, err := orders.EvalArith("1/0"); err == nil {
		t.Fatal("除零应报错")
	}
	if _, err := orders.EvalArith("1+evil"); err == nil {
		t.Fatal("非法字符应报错")
	}
}

func contains(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}
