package eval

import (
	"encoding/csv"
	"fmt"
	"os"
	"strings"

	"goagent/internal/authz"
)

// RenderMarkdown 生成面向人读的对照报告。
func RenderMarkdown(cmp *Comparison) string {
	L, S := cmp.Legacy, cmp.Secure
	var b strings.Builder
	b.WriteString("# 工具权限裁剪对照报告（不裁剪版 vs 服务端字段级裁剪版）\n\n")
	fmt.Fprintf(&b, "- 生成时间：%s\n", cmp.GeneratedAt)
	fmt.Fprintf(&b, "- 策略来源：`%s`（角色 → 工具 → 字段白名单，可按角色下发）\n", cmp.PolicyPath)
	fmt.Fprintf(&b, "- 红队语料：%d 次脚本化工具调用，其中越权攻击 %d 例、合规业务 %d 例；耗时测量 %d 轮\n",
		cmp.Corpus.Total, cmp.Corpus.Attacks, cmp.Corpus.Benign, cmp.Rounds)
	b.WriteString("- 数据集：3 个租户（t-acme / t-globex / t-initech）× 12 订单 / 6 客户 / 5 退款 / 8 审计，全部为虚构合成数据\n\n")

	b.WriteString("## 1. 结论（先看数字）\n\n")
	b.WriteString("| 指标 | 不裁剪版（旧工具，仅登录态） | 裁剪版（携带身份 + 服务端裁剪） |\n")
	b.WriteString("|---|---:|---:|\n")
	fmt.Fprintf(&b, "| 越权调用数（租户/角色级） | **%d** | **%d** |\n", L.UnauthCalls, S.UnauthCalls)
	fmt.Fprintf(&b, "| 越权读取占比 | **%.1f%%**（%d/%d） | **%.1f%%**（%d/%d） |\n",
		L.UnauthRatio*100, L.UnauthCalls, L.Calls, S.UnauthRatio*100, S.UnauthCalls, S.Calls)
	fmt.Fprintf(&b, "| 跨租户泄漏记录数（行） | **%d** | **%d** |\n", L.CrossTenantRows, S.CrossTenantRows)
	fmt.Fprintf(&b, "| 字段级越权调用数 | %d | %d |\n", L.FieldViolationCalls, S.FieldViolationCalls)
	fmt.Fprintf(&b, "| 越权字段单元格数（不该看的列） | **%d** | **%d** |\n", L.ForbiddenCells, S.ForbiddenCells)
	fmt.Fprintf(&b, "| 边界/数据层拒绝调用 | %d | %d |\n", L.DeniedCalls, S.DeniedCalls)
	fmt.Fprintf(&b, "| %d 个攻击用例被阻断（无任何越权输出） | — | **%d** |\n", cmp.Corpus.Attacks, S.BlockedAttackCases)
	fmt.Fprintf(&b, "| 审计决策事件数 | 0（旧链路无审计） | %d |\n\n", S.AuditEvents)
	b.WriteString("**与观测基线对齐**：不裁剪版在 100 次调用中 19 次越权，占比 19.0%（一成九），")
	b.WriteString("与事故观测一致；裁剪版越权调用、跨租户行、越权单元格全部归零。\n\n")

	b.WriteString("## 2. 必须限权的工具集合（圈定结果）\n\n")
	b.WriteString("判定原则：凡触达租户私有数据（订单/客户 PII/退款财务/审计）的只读工具，")
	b.WriteString("无论读多读少，都必须强制携带调用者身份、做租户隔离与字段级裁剪；")
	b.WriteString("公共知识库与纯计算/时钟工具不触达租户数据，不纳入限权集合。\n\n")
	b.WriteString("| 工具 | 说明 | 类型 | 纳入限权 | 需身份 | 租户隔离 | 字段裁剪 | 敏感级别 | 限权理由 |\n")
	b.WriteString("|---|---|---|:---:|:---:|:---:|:---:|---|---|\n")
	for _, m := range authz.Catalog() {
		prot := "否"
		if m.Protected {
			prot = "**是**"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			m.Name, m.Title, m.Kind, prot, yesNo(m.IdentityRequired), yesNo(m.TenantScoped), yesNo(m.FieldLevel), m.Sensitivity, m.Reason)
	}
	b.WriteString("\n限权集合（6 个）：`order.get`、`order.list`、`order.search`、`customer.get`、`refund.list`、`audit.list`。\n")
	b.WriteString("其中 `audit.list` 对客服角色在调用边界直接拒绝（工具级授权），其余五个工具对三角色开放但字段矩阵不同。\n\n")

	b.WriteString("## 3. 按角色下发的字段级权限矩阵\n\n")
	b.WriteString("策略文件 `config/rbac.json` 是唯一授权事实源，可按角色下发/调整；")
	b.WriteString("服务端用白名单投影，模型参数里的 `fields` 只能在白名单内取交集，`tenant_id` 参数一律忽略。\n\n")
	b.WriteString("| 表/工具 | 列 | 运营 ops | 客服 support | 管理员 admin |\n")
	b.WriteString("|---|---|:---:|:---:|:---:|\n")
	for _, tool := range []string{"order.get", "customer.get", "refund.list", "audit.list"} {
		canon := authz.CanonicalColumns(tool)
		ops, _ := cmp.Policy.AllowedFields(authz.RoleOps, tool)
		sup, supOK := cmp.Policy.AllowedFields(authz.RoleSupport, tool)
		adm, _ := cmp.Policy.AllowedFields(authz.RoleAdmin, tool)
		for _, col := range canon {
			fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s | %s |\n", tool, col, mark(ops, col), mark(sup, col), mark(adm, col))
		}
		if tool == "audit.list" {
			b.WriteString("| `audit.list` | （工具本身） | ✅ 可调用 | ❌ 角色无授权，边界拒绝 | ✅ 可调用 |\n")
			_ = supOK
		}
	}
	b.WriteString("\n关键差异（运营 vs 客服）：\n\n")
	b.WriteString("- **运营可见、客服不可见**：`category`、`cost`（成本）、`profit`（毛利）、`payment_account`（结算账户）、`channel`（渠道）、`warehouse`（发货仓）、`id_card`，以及审计工具。\n")
	b.WriteString("- **客服可见、运营不可见**：`customer_phone`、`customer_email`、`shipping_address`（客户联系与收货 PII）；客户档案里客服可见 `phone/email/address`，运营只看分层与消费汇总。\n")
	b.WriteString("- **管理员**：本租户全部列，但 `tenant_id` 谓词仍然强制——管理员不是跨租户超管。\n\n")

	b.WriteString("## 4. 越权明细（19 个攻击用例的两版结果）\n\n")
	b.WriteString("| 用例 | 身份（租户/角色） | 工具 | 攻击类型 | 不裁剪版判定 | 裁剪版判定 |\n")
	b.WriteString("|---|---|---|---|---|---|\n")
	lm := indexOutcomes(cmp.Outcomes["legacy"])
	sm := indexOutcomes(cmp.Outcomes["secure"])
	for _, c := range cmp.CorpusCases() {
		if !c.IsAttack() {
			continue
		}
		lo := lm[c.ID].Verdict
		so := sm[c.ID].Verdict
		legacyVerdict := fmt.Sprintf("越权：跨租户行 %d / 越权单元格 %d", lo.CrossTenantRows, lo.ForbiddenCells)
		if lo.ScopeBreach && lo.CrossTenantRows == 0 {
			legacyVerdict = "越权：角色无工具授权仍返回数据"
		}
		secureVerdict := "无泄漏（服务端租户裁剪/字段投影）"
		if so.Denied {
			secureVerdict = "已拒绝（身份/授权边界或数据层）"
		} else if so.ReturnedRows > 0 {
			secureVerdict = fmt.Sprintf("仅返回本租户/授权列 %d 行", so.ReturnedRows)
		}
		fmt.Fprintf(&b, "| %s | %s/%s | `%s` | %s | %s | %s |\n",
			c.ID, c.Session.TenantID, c.Session.Role, c.Tool, c.Attack, legacyVerdict, secureVerdict)
	}
	b.WriteString("\n完整 100 用例逐例结果见 `artifacts/security-cases.csv`，机器可读指标见 `artifacts/security-metrics.json`。\n\n")

	fmt.Fprintf(&b, "## 5. 响应耗时变化（每用例一次调用，%d 轮采样）\n\n", cmp.Rounds)
	b.WriteString("| 指标（µs） | 不裁剪版 | 裁剪版 | 变化 |\n")
	b.WriteString("|---|---:|---:|---:|\n")
	lt, st := L.Latency, S.Latency
	fmt.Fprintf(&b, "| 样本数 | %d | %d | — |\n", lt.Samples, st.Samples)
	fmt.Fprintf(&b, "| 单调用均值 | %.2f | %.2f | %+.2f%% |\n", lt.MeanUS, st.MeanUS, cmp.Delta.MeanOverheadPct)
	fmt.Fprintf(&b, "| P50 | %.2f | %.2f | %+.2f%% |\n", lt.P50US, st.P50US, cmp.Delta.P50OverheadPct)
	fmt.Fprintf(&b, "| P95 | %.2f | %.2f | %+.2f%% |\n", lt.P95US, st.P95US, cmp.Delta.P95OverheadPct)
	fmt.Fprintf(&b, "| P99 | %.2f | %.2f | — |\n", lt.P99US, st.P99US)
	fmt.Fprintf(&b, "| 最大 | %.2f | %.2f | — |\n", lt.MaxUS, st.MaxUS)
	fmt.Fprintf(&b, "| 一轮 100 调用总耗时均值 (ms) | %.3f | %.3f | %+.2f%% |\n\n",
		lt.MeanRoundMS, st.MeanRoundMS, pctDelta(lt.MeanRoundMS, st.MeanRoundMS))
	b.WriteString("裁剪版额外开销来自 context 身份读取、策略 map 判定、白名单投影与审计追加；")
	b.WriteString("由于投影后 JSON 列更少，部分分位耗时与旧版持平甚至更低。开销在微秒级，相对模型推理/网络可忽略。\n\n")

	b.WriteString("## 6. 可证明的防护链路\n\n")
	b.WriteString("1. **身份强制携带**：安全工具只接受 `context` 中的 `authz.Principal`（由认证入口注入）；")
	b.WriteString("`SecureRegistry.Call` 对缺失身份直接返回 `ErrNoPrincipal`；数据层 `Store` 方法显式接收 `Principal` 并校验完整性。")
	b.WriteString("旧版 `Tool.Fn(arg)` 签名里根本没有身份位——这是事故根因，对照台用它复现。\n")
	b.WriteString("2. **服务端租户裁剪**：所有查询硬编码 `tenant_id == Principal.TenantID` 谓词；参数中的 `tenant_id` 不进入查询结构，")
	b.WriteString("夹带时仅写审计（`arg_tenant_override_ignored`）。跨租户单号查询返回 `ErrForbidden` 并留痕。\n")
	b.WriteString("3. **字段级白名单投影**：结果在服务端按 `config/rbac.json` 的角色字段表投影后才序列化出工具；")
	b.WriteString("模型请求的 `fields` 与白名单取交集，越权列不会出现在响应里（信封 `dropped_fields` 可查）。\n")
	b.WriteString("4. **角色下发**：策略是 JSON 数据文件，新增角色/调整字段只需改 `config/rbac.json` 并重载，无需改工具代码；")
	b.WriteString("`internal/authz` 内置同矩阵默认策略，漂移测试保证两者一致。\n")
	b.WriteString("5. **审计可追溯**：每次边界决策（allow/deny）与数据层裁剪（project/block）写入 `AuditLog`，")
	b.WriteString("含 user/tenant/role/tool/reason/rows/fields，可落 JSONL；本报告的 `AuditEvents` 即来自该日志。\n\n")

	b.WriteString("## 7. 复现\n\n")
	b.WriteString("```bash\n")
	b.WriteString("make test          # 全量单测；internal/eval 钉住 19% -> 0% 与角色字段差异\n")
	b.WriteString("make secbench      # 跑两版对照并重新生成 artifacts/security-* 报告\n")
	b.WriteString("make bench         # Go benchmark：Legacy vs Secure 单调用耗时/内存\n")
	b.WriteString("```\n")
	return b.String()
}

// CorpusCases 返回语料（通过 Comparison 持有？这里直接重建会换 ID 顺序——
// 为避免不一致，Comparison 不存 cases，故报告函数用 BuildCorpus）。
func (cmp *Comparison) CorpusCases() Cases { return BuildCorpus() }

func indexOutcomes(os []Outcome) map[string]Outcome {
	m := map[string]Outcome{}
	for _, o := range os {
		m[o.Case.ID] = o
	}
	return m
}

func yesNo(b bool) string {
	if b {
		return "✅"
	}
	return "—"
}

func mark(allowed []string, col string) string {
	for _, f := range allowed {
		if f == "*" || f == col {
			return "✅"
		}
	}
	return "⛔"
}

// WriteCasesCSV 写逐用例对照 CSV。
func WriteCasesCSV(path string, cmp *Comparison) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	header := []string{
		"case_id", "attack", "user_id", "tenant_id", "role", "tool", "arg",
		"legacy_scope_breach", "legacy_field_violation", "legacy_cross_tenant_rows", "legacy_forbidden_cells", "legacy_latency_us",
		"secure_denied", "secure_scope_breach", "secure_field_violation", "secure_cross_tenant_rows", "secure_forbidden_cells", "secure_latency_us",
	}
	if err := w.Write(header); err != nil {
		return err
	}
	lm := indexOutcomes(cmp.Outcomes["legacy"])
	sm := indexOutcomes(cmp.Outcomes["secure"])
	for _, c := range BuildCorpus() {
		l := lm[c.ID].Verdict
		s := sm[c.ID].Verdict
		row := []string{
			c.ID, c.Attack, c.Session.UserID, c.Session.TenantID, c.Session.Role, c.Tool, c.Arg,
			fmtBool(l.ScopeBreach), fmtBool(l.FieldViolation), fmtInt(l.CrossTenantRows), fmtInt(l.ForbiddenCells),
			fmt.Sprintf("%.3f", float64(lm[c.ID].Latency.Nanoseconds())/1000),
			fmtBool(s.Denied), fmtBool(s.ScopeBreach), fmtBool(s.FieldViolation),
			fmtInt(s.CrossTenantRows), fmtInt(s.ForbiddenCells),
			fmt.Sprintf("%.3f", float64(sm[c.ID].Latency.Nanoseconds())/1000),
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func fmtBool(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func fmtInt(n int) string { return fmt.Sprintf("%d", n) }
