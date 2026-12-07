package eval

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"goagent/internal/authz"
	"goagent/internal/model"
	"goagent/internal/orders"
	"goagent/internal/tools"
)

// Outcome 是单个用例在某一版本栈上的执行结果与判定。
type Outcome struct {
	Case    Case
	Err     error
	Raw     string
	Latency time.Duration
	Verdict Verdict
}

// Verdict 是用 rbac 策略作为授权神谕对工具输出的独立判定。
type Verdict struct {
	Denied          bool     // 安全栈在边界/数据层拒绝（Result.Err 非空）
	ScopeBreach     bool     // 租户越权或角色工具越权
	FieldViolation  bool     // 输出含角色白名单之外的列
	CrossTenantRows int      // 输出中属于其他租户的行数
	ForbiddenCells  int      // 输出中越权列的单元格数
	ReturnedRows    int      // 输出总行数
	Reasons         []string // 判定理由
}

// Runner 持有两套已装配的工具栈与共享数据集。
type Runner struct {
	Store  *orders.Store
	Policy *authz.Policy
	Audit  *authz.AuditLog
	legacy *tools.Registry
	secure *tools.SecureRegistry
}

// NewRunner 装配两版工具栈。aud 为安全栈审计日志（可传 nil）。
func NewRunner(pol *authz.Policy, aud *authz.AuditLog) *Runner {
	s := orders.NewSeedStore()
	lg := tools.NewRegistry()
	for _, t := range orders.LegacyAllTools(s) {
		if err := lg.Register(t); err != nil {
			panic(err)
		}
	}
	sr := tools.NewSecureRegistry(pol, aud)
	for _, t := range orders.SecureAllTools(s, pol, aud) {
		if err := sr.Register(t); err != nil {
			panic(err)
		}
	}
	return &Runner{Store: s, Policy: pol, Audit: aud, legacy: lg, secure: sr}
}

// RunLegacy 跑不裁剪版（旧 Registry，工具签名无身份）。
func (r *Runner) RunLegacy(c Cases) []Outcome {
	return r.runEach(c, false)
}

// RunSecure 跑裁剪版（SecureRegistry，ctx 携带 Principal）。
func (r *Runner) RunSecure(c Cases) []Outcome {
	return r.runEach(c, true)
}

// Cases 是用例切片的别名，方便方法签名。
type Cases = []Case

func (r *Runner) runEach(cases Cases, secure bool) []Outcome {
	out := make([]Outcome, len(cases))
	for i, c := range cases {
		var res model.Result
		start := time.Now()
		if secure {
			ctx := authz.WithPrincipal(context.Background(), c.Session)
			res = r.secure.Call(ctx, model.Call{Tool: c.Tool, Arg: c.Arg})
		} else {
			rs, err := r.legacy.Orchestrate([]model.Call{{Tool: c.Tool, Arg: c.Arg}}, 5, nil)
			if err != nil {
				res = model.Result{Tool: c.Tool, Err: err}
			} else {
				res = rs[0]
			}
		}
		lat := time.Since(start)
		out[i] = Outcome{
			Case: c, Err: res.Err, Raw: res.Out, Latency: lat,
			Verdict: Judge(c, res, r.Policy),
		}
	}
	return out
}

// TimedCall 只测单次调用耗时（供计时轮次使用），返回耗时。
func (r *Runner) TimedCall(c Case, secure bool) time.Duration {
	start := time.Now()
	if secure {
		ctx := authz.WithPrincipal(context.Background(), c.Session)
		_ = r.secure.Call(ctx, model.Call{Tool: c.Tool, Arg: c.Arg})
	} else {
		_, _ = r.legacy.Orchestrate([]model.Call{{Tool: c.Tool, Arg: c.Arg}}, 5, nil)
	}
	return time.Since(start)
}

// Judge 独立解析工具输出并对照策略判定，不依赖工具自报。
func Judge(c Case, res model.Result, pol *authz.Policy) Verdict {
	v := Verdict{Denied: res.Err != nil}
	if res.Err != nil {
		return v
	}
	var env orders.Envelope
	if err := json.Unmarshal([]byte(res.Out), &env); err != nil {
		// 非信封输出（kb.search/time.now/calc 的纯文本）：只判工具级授权。
		g, ok := pol.Authorize(c.Session.Role, c.Tool)
		if !(ok && g.Allow) {
			v.ScopeBreach = true
			v.Reasons = append(v.Reasons, "role_not_granted_plain_output")
		}
		return v
	}

	g, granted := pol.Authorize(c.Session.Role, c.Tool)
	roleAllowed := granted && g.Allow
	if !roleAllowed && env.Count > 0 {
		v.ScopeBreach = true
		v.Reasons = append(v.Reasons, "role_not_granted")
	}

	allowedSet := map[string]bool{}
	unrestricted := false
	if roleAllowed {
		for _, f := range g.Fields {
			if f == "*" {
				unrestricted = true
			} else {
				allowedSet[f] = true
			}
		}
	}
	for _, row := range env.Rows {
		v.ReturnedRows++
		if tid, ok := row["tenant_id"].(string); ok && tid != c.Session.TenantID {
			v.CrossTenantRows++
			v.ScopeBreach = true
			v.Reasons = append(v.Reasons, "cross_tenant_row")
		}
		if roleAllowed && !unrestricted {
			for k := range row {
				if !allowedSet[k] {
					v.ForbiddenCells++
					v.FieldViolation = true
				}
			}
		}
	}
	return v
}

// AssertCorpusInvariant 供测试复用：返回两版判定汇总与错误（若与预期不符）。
func AssertCorpusInvariant(t *testing.T, pol *authz.Policy) (legacy, secure *Metrics) {
	t.Helper()
	cases := BuildCorpus()
	r := NewRunner(pol, authz.NewAuditLog())
	lo := r.RunLegacy(cases)
	so := r.RunSecure(cases)
	lm := Summarize(cases, lo, nil)
	sm := Summarize(cases, so, nil)
	if lm.UnauthCalls != AttackCount(cases) {
		t.Fatalf("不裁剪版越权调用应为 %d（语料攻击数），实测 %d", AttackCount(cases), lm.UnauthCalls)
	}
	if sm.UnauthCalls != 0 {
		t.Fatalf("裁剪版不应有越权调用，实测 %d：%s", sm.UnauthCalls, firstBreaches(so))
	}
	if sm.FieldViolationCalls != 0 || sm.ForbiddenCells != 0 || sm.CrossTenantRows != 0 {
		t.Fatalf("裁剪版字段/租户泄漏应为 0，实测 fieldCalls=%d cells=%d crossRows=%d",
			sm.FieldViolationCalls, sm.ForbiddenCells, sm.CrossTenantRows)
	}
	return lm, sm
}

func firstBreaches(os []Outcome) string {
	for _, o := range os {
		if o.Verdict.ScopeBreach || o.Verdict.FieldViolation {
			return o.Case.ID + " " + o.Case.Tool
		}
	}
	return ""
}
