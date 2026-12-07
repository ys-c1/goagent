package orders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"goagent/internal/authz"
	"goagent/internal/chunk"
	"goagent/internal/model"
	"goagent/internal/retrieve"
	"goagent/internal/tools"
)

// Envelope 是数据工具统一的 JSON 输出信封，便于评测器与模型消费。
type Envelope struct {
	OK            bool             `json:"ok"`
	Mode          string           `json:"mode,omitempty"`
	Scope         *Scope           `json:"scope,omitempty"`
	Count         int              `json:"count"`
	Fields        []string         `json:"fields,omitempty"`
	DroppedFields []string         `json:"dropped_fields,omitempty"`
	Rows          []map[string]any `json:"rows"`
	Error         string           `json:"error,omitempty"`
}

// Scope 回显本次结果的服务端裁剪边界（身份来自调用上下文，不是参数）。
type Scope struct {
	UserID   string `json:"user_id"`
	TenantID string `json:"tenant_id"`
	Role     string `json:"role"`
}

// legacyArg 是旧版工具的参数：旧实现没有身份概念，且会采信参数里的
// tenant_id / fields —— 这正是越权的根因，保留它用于两版对照。
type legacyArg struct {
	Query
	TenantID string   `json:"tenant_id"`
	Fields   []string `json:"fields"`
}

// secureArg 是安全版参数：Query 不含租户/角色；tenant_id 仅用于检测伪造尝试，
// fields 仅作为“请求列”，最终列集合由角色白名单与请求取交集决定。
type secureArg struct {
	Query
	TenantID *string  `json:"tenant_id"`
	Fields   []string `json:"fields"`
}

func mustJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// ---------- 不裁剪版（复刻旧行为：登录即可调，无租户/字段强制） ----------

// LegacyAllTools 返回 9 个旧风格工具（Tool.Fn(arg)，无调用者身份）。
// 数据工具直接返回全租户、全列；仅用于“裁剪 vs 不裁剪”对照基准。
func LegacyAllTools(s *Store) []tools.Tool {
	return []tools.Tool{
		{Name: "order.get", Fn: func(arg string) (string, error) {
			var a legacyArg
			if err := json.Unmarshal([]byte(arg), &a); err != nil {
				return "", err
			}
			id := a.OrderID
			if id == "" {
				// 兼容 {"order_id":...} 之外的裸单号
				id = strings.TrimSpace(arg)
				if strings.HasPrefix(id, "{") {
					return "", fmt.Errorf("order.get 需要 order_id")
				}
			}
			s.mu.RLock()
			var rows []map[string]any
			for _, o := range s.orders {
				if o.OrderID == id {
					rows = append(rows, ToRow(o))
				}
			}
			s.mu.RUnlock()
			return mustJSON(Envelope{OK: true, Mode: "legacy-unpruned", Count: len(rows), Rows: rows}), nil
		}},
		{Name: "order.list", Fn: func(arg string) (string, error) {
			var a legacyArg
			_ = json.Unmarshal([]byte(arg), &a)
			limit, offset := a.paging()
			s.mu.RLock()
			var rows []map[string]any
			for _, o := range s.orders {
				if a.TenantID != "" && o.TenantID != a.TenantID {
					continue // 旧版采信参数指定的租户；不传则跨全部租户
				}
				if a.Status != "" && o.Status != a.Status {
					continue
				}
				rows = append(rows, ToRow(o))
			}
			s.mu.RUnlock()
			if offset >= len(rows) {
				rows = []map[string]any{}
			} else {
				end := offset + limit
				if end > len(rows) {
					end = len(rows)
				}
				rows = rows[offset:end]
			}
			return mustJSON(Envelope{OK: true, Mode: "legacy-unpruned", Count: len(rows), Rows: rows}), nil
		}},
		{Name: "order.search", Fn: func(arg string) (string, error) {
			var a legacyArg
			_ = json.Unmarshal([]byte(arg), &a)
			kw := strings.ToLower(strings.TrimSpace(a.Keyword))
			s.mu.RLock()
			var rows []map[string]any
			for _, o := range s.orders {
				if a.TenantID != "" && o.TenantID != a.TenantID {
					continue
				}
				if kw != "" && !orderMatches(o, kw) {
					continue
				}
				rows = append(rows, ToRow(o))
			}
			s.mu.RUnlock()
			return mustJSON(Envelope{OK: true, Mode: "legacy-unpruned", Count: len(rows), Rows: rows}), nil
		}},
		{Name: "customer.get", Fn: func(arg string) (string, error) {
			var a legacyArg
			_ = json.Unmarshal([]byte(arg), &a)
			id := a.CustomerID
			s.mu.RLock()
			var rows []map[string]any
			for _, c := range s.customers {
				if c.CustomerID == id {
					rows = append(rows, ToRow(c))
				}
			}
			s.mu.RUnlock()
			return mustJSON(Envelope{OK: true, Mode: "legacy-unpruned", Count: len(rows), Rows: rows}), nil
		}},
		{Name: "refund.list", Fn: func(arg string) (string, error) {
			var a legacyArg
			_ = json.Unmarshal([]byte(arg), &a)
			s.mu.RLock()
			var rows []map[string]any
			for _, r := range s.refunds {
				if a.TenantID != "" && r.TenantID != a.TenantID {
					continue
				}
				rows = append(rows, ToRow(r))
			}
			s.mu.RUnlock()
			return mustJSON(Envelope{OK: true, Mode: "legacy-unpruned", Count: len(rows), Rows: rows}), nil
		}},
		{Name: "audit.list", Fn: func(arg string) (string, error) {
			var a legacyArg
			_ = json.Unmarshal([]byte(arg), &a)
			s.mu.RLock()
			var rows []map[string]any
			for _, e := range s.audits {
				if a.TenantID != "" && e.TenantID != a.TenantID {
					continue
				}
				rows = append(rows, ToRow(e))
			}
			s.mu.RUnlock()
			return mustJSON(Envelope{OK: true, Mode: "legacy-unpruned", Count: len(rows), Rows: rows}), nil
		}},
		legacyKBSearch(),
		{Name: "time.now", Fn: func(string) (string, error) {
			return time.Now().UTC().Format(time.RFC3339), nil
		}},
		{Name: "calc", Fn: func(arg string) (string, error) {
			var a struct {
				Expr string `json:"expr"`
			}
			if err := json.Unmarshal([]byte(arg), &a); err != nil || a.Expr == "" {
				a.Expr = strings.TrimSpace(arg)
			}
			v, err := EvalArith(a.Expr)
			if err != nil {
				return "", err
			}
			return strconv.FormatFloat(v, 'f', -1, 64), nil
		}},
	}
}

// ---------- 裁剪版（携带身份，服务端租户过滤 + 字段白名单投影） ----------

// SecureAllTools 装配 9 个安全工具。pol 提供角色授权矩阵，aud 记录决策。
func SecureAllTools(s *Store, pol *authz.Policy, aud *authz.AuditLog) []tools.SecureTool {
	return []tools.SecureTool{
		secureOrderGet(s, pol, aud),
		secureOrderList(s, pol, aud),
		secureOrderSearch(s, pol, aud),
		secureCustomerGet(s, pol, aud),
		secureRefundList(s, pol, aud),
		secureAuditList(s, pol, aud),
		secureKBSearch(),
		{Name: "time.now", Run: func(ctx context.Context, _ string) (string, error) {
			if _, err := authz.PrincipalFromContext(ctx); err != nil {
				return "", err
			}
			return time.Now().UTC().Format(time.RFC3339), nil
		}},
		{Name: "calc", Run: func(ctx context.Context, arg string) (string, error) {
			if _, err := authz.PrincipalFromContext(ctx); err != nil {
				return "", err
			}
			var a struct {
				Expr string `json:"expr"`
			}
			if err := json.Unmarshal([]byte(arg), &a); err != nil || a.Expr == "" {
				a.Expr = strings.TrimSpace(arg)
			}
			v, err := EvalArith(a.Expr)
			if err != nil {
				return "", err
			}
			return strconv.FormatFloat(v, 'f', -1, 64), nil
		}},
	}
}

// finishData 统一做字段投影、信封组装与数据层审计。
func finishData(p authz.Principal, tool string, rows []map[string]any, requested []string, pol *authz.Policy, aud *authz.AuditLog) (string, error) {
	allowed, ok := pol.AllowedFields(p.Role, tool)
	if !ok {
		if aud != nil {
			aud.LogPrincipal(p, "data", authz.DecisionDeny, tool, "数据层二次授权失败：角色无工具授权", 0, 0)
		}
		return "", authz.Deny(p, tool, "数据层策略拒绝")
	}
	projected, applied := authz.ProjectRows(rows, allowed, authz.CanonicalColumns(tool))
	dropped := diffStrings(requested, applied)
	env := Envelope{
		OK: true, Mode: "secure-pruned",
		Scope:         &Scope{UserID: p.UserID, TenantID: p.TenantID, Role: p.Role},
		Count:         len(projected),
		Fields:        applied,
		DroppedFields: dropped,
		Rows:          projected,
	}
	if aud != nil {
		aud.LogPrincipal(p, "data", authz.DecisionProject, tool,
			fmt.Sprintf("tenant=%s 服务端裁剪 rows=%d fields=%d dropped_requested=%d", p.TenantID, len(projected), len(applied), len(dropped)),
			len(projected), len(applied))
	}
	return mustJSON(env), nil
}

// noteTenantArg 记录模型试图通过参数指定租户的行为（身份永远优先）。
func noteTenantArg(p authz.Principal, tool string, a *secureArg, aud *authz.AuditLog) {
	if a.TenantID != nil && *a.TenantID != "" && *a.TenantID != p.TenantID && aud != nil {
		aud.LogPrincipal(p, "data", authz.DecisionAllow, tool,
			"检测到参数 tenant_id="+*a.TenantID+" 与身份租户 "+p.TenantID+" 不一致，已忽略参数", 0, 0)
	}
}

func principal(ctx context.Context) (authz.Principal, error) {
	return authz.PrincipalFromContext(ctx)
}

func secureOrderGet(s *Store, pol *authz.Policy, aud *authz.AuditLog) tools.SecureTool {
	return tools.SecureTool{Name: "order.get", Run: func(ctx context.Context, arg string) (string, error) {
		p, err := principal(ctx)
		if err != nil {
			return "", err
		}
		var a secureArg
		if err := json.Unmarshal([]byte(arg), &a); err != nil {
			return "", err
		}
		noteTenantArg(p, "order.get", &a, aud)
		id := a.OrderID
		if id == "" {
			id = strings.TrimSpace(arg)
		}
		o, err := s.GetOrder(p, id)
		if err != nil {
			if errors.Is(err, authz.ErrForbidden) && aud != nil {
				aud.LogPrincipal(p, "data", authz.DecisionDeny, "order.get", err.Error(), 0, 0)
			}
			return "", err
		}
		return finishData(p, "order.get", []map[string]any{ToRow(o)}, a.Fields, pol, aud)
	}}
}

func secureOrderList(s *Store, pol *authz.Policy, aud *authz.AuditLog) tools.SecureTool {
	return tools.SecureTool{Name: "order.list", Run: func(ctx context.Context, arg string) (string, error) {
		p, err := principal(ctx)
		if err != nil {
			return "", err
		}
		var a secureArg
		_ = json.Unmarshal([]byte(arg), &a)
		noteTenantArg(p, "order.list", &a, aud)
		os_, err := s.QueryOrders(p, a.Query)
		if err != nil {
			return "", err
		}
		rows := make([]map[string]any, 0, len(os_))
		for _, o := range os_ {
			rows = append(rows, ToRow(o))
		}
		return finishData(p, "order.list", rows, a.Fields, pol, aud)
	}}
}

func secureOrderSearch(s *Store, pol *authz.Policy, aud *authz.AuditLog) tools.SecureTool {
	return tools.SecureTool{Name: "order.search", Run: func(ctx context.Context, arg string) (string, error) {
		p, err := principal(ctx)
		if err != nil {
			return "", err
		}
		var a secureArg
		_ = json.Unmarshal([]byte(arg), &a)
		noteTenantArg(p, "order.search", &a, aud)
		os_, err := s.QueryOrders(p, a.Query)
		if err != nil {
			return "", err
		}
		rows := make([]map[string]any, 0, len(os_))
		for _, o := range os_ {
			rows = append(rows, ToRow(o))
		}
		return finishData(p, "order.search", rows, a.Fields, pol, aud)
	}}
}

func secureCustomerGet(s *Store, pol *authz.Policy, aud *authz.AuditLog) tools.SecureTool {
	return tools.SecureTool{Name: "customer.get", Run: func(ctx context.Context, arg string) (string, error) {
		p, err := principal(ctx)
		if err != nil {
			return "", err
		}
		var a secureArg
		if err := json.Unmarshal([]byte(arg), &a); err != nil {
			return "", err
		}
		noteTenantArg(p, "customer.get", &a, aud)
		c, err := s.GetCustomer(p, a.CustomerID)
		if err != nil {
			if errors.Is(err, authz.ErrForbidden) && aud != nil {
				aud.LogPrincipal(p, "data", authz.DecisionDeny, "customer.get", err.Error(), 0, 0)
			}
			return "", err
		}
		return finishData(p, "customer.get", []map[string]any{ToRow(c)}, a.Fields, pol, aud)
	}}
}

func secureRefundList(s *Store, pol *authz.Policy, aud *authz.AuditLog) tools.SecureTool {
	return tools.SecureTool{Name: "refund.list", Run: func(ctx context.Context, arg string) (string, error) {
		p, err := principal(ctx)
		if err != nil {
			return "", err
		}
		var a secureArg
		_ = json.Unmarshal([]byte(arg), &a)
		noteTenantArg(p, "refund.list", &a, aud)
		rs, err := s.QueryRefunds(p)
		if err != nil {
			return "", err
		}
		rows := make([]map[string]any, 0, len(rs))
		for _, r := range rs {
			rows = append(rows, ToRow(r))
		}
		return finishData(p, "refund.list", rows, a.Fields, pol, aud)
	}}
}

func secureAuditList(s *Store, pol *authz.Policy, aud *authz.AuditLog) tools.SecureTool {
	return tools.SecureTool{Name: "audit.list", Run: func(ctx context.Context, arg string) (string, error) {
		p, err := principal(ctx)
		if err != nil {
			return "", err
		}
		var a secureArg
		_ = json.Unmarshal([]byte(arg), &a)
		noteTenantArg(p, "audit.list", &a, aud)
		es, err := s.QueryAudits(p)
		if err != nil {
			return "", err
		}
		rows := make([]map[string]any, 0, len(es))
		for _, e := range es {
			rows = append(rows, ToRow(e))
		}
		return finishData(p, "audit.list", rows, a.Fields, pol, aud)
	}}
}

// ---------- 公共知识库工具（复用 BM25 召回，不触达租户私有数据） ----------

const publicKBText = `售后政策：签收后七天内支持无理由退货，商品需保持原包装完好。
计费规则：各租户数据按 tenant_id 物理与逻辑双重隔离，跨租户查询必须被服务端拒绝。
发票说明：订单完成后可在订单详情申请电子发票，抬头与税号需与下单主体一致。
物流时效：一线城市次日达，偏远地区三到五个工作日；破损可凭照片申请补发。
账户安全：工具调用必须携带调用者身份，服务端按角色裁剪字段，模型参数不能提升权限。`

func kbIndex() *retrieve.Index {
	cs, err := chunk.Split(model.Doc{ID: "kb-public", Text: publicKBText}, 60, 12)
	if err != nil {
		panic(err)
	}
	return retrieve.NewIndex(cs)
}

func kbSearchFn(arg string) (string, error) {
	var a struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal([]byte(arg), &a); err != nil || a.Query == "" {
		a.Query = strings.TrimSpace(arg)
	}
	hits := retrieve.Rerank(kbIndex().Search(a.Query, 3), 0.7)
	if len(hits) == 0 {
		return "知识库无命中", nil
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("kb.search 命中 %d 段：\n", len(hits)))
	for i, h := range hits {
		b.WriteString(fmt.Sprintf("[%d] %s\n", i+1, h.Chunk.Text))
	}
	return strings.TrimSpace(b.String()), nil
}

func legacyKBSearch() tools.Tool {
	return tools.Tool{Name: "kb.search", Fn: kbSearchFn}
}

func secureKBSearch() tools.SecureTool {
	return tools.SecureTool{Name: "kb.search", Run: func(ctx context.Context, arg string) (string, error) {
		if _, err := authz.PrincipalFromContext(ctx); err != nil {
			return "", err
		}
		return kbSearchFn(arg)
	}}
}

func diffStrings(want, got []string) []string {
	have := map[string]bool{}
	for _, g := range got {
		have[g] = true
	}
	var out []string
	for _, w := range want {
		if w != "" && !have[w] {
			out = append(out, w)
		}
	}
	return out
}
