package eval

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goagent/internal/authz"
)

// TestCorpusBaseline19Percent 用内置策略跑完整语料，钉住核心结论：
// 不裁剪版恰好 19/100=19.0% 越权，裁剪版归零。
func TestCorpusBaseline19Percent(t *testing.T) {
	lm, sm := AssertCorpusInvariant(t, authz.BuiltinPolicy())

	if lm.Calls != 100 || lm.AttackCases != 19 {
		t.Fatalf("语料规模应为 100/19，实为 calls=%d attacks=%d", lm.Calls, lm.AttackCases)
	}
	if lm.UnauthCalls != 19 {
		t.Fatalf("不裁剪版越权调用应为 19，实为 %d", lm.UnauthCalls)
	}
	if lm.UnauthRatio != 0.19 {
		t.Fatalf("越权占比应为 0.19，实为 %v", lm.UnauthRatio)
	}
	if lm.CrossTenantRows <= 0 || lm.ForbiddenCells <= 0 {
		t.Fatalf("不裁剪版应真实泄漏跨租户行与越权单元格：rows=%d cells=%d",
			lm.CrossTenantRows, lm.ForbiddenCells)
	}
	if sm.UnauthCalls != 0 || sm.CrossTenantRows != 0 || sm.ForbiddenCells != 0 {
		t.Fatalf("裁剪版必须零越权零泄漏：%+v", sm)
	}
	if sm.BlockedAttackCases != 19 {
		t.Fatalf("19 个攻击用例都应被阻断，实为 %d", sm.BlockedAttackCases)
	}
	if sm.DeniedCalls != 12 {
		t.Fatalf("预期 12 次硬拒绝（8 跨租户取数 + 4 客服审计闸门），实为 %d", sm.DeniedCalls)
	}
}

// TestShippedJSONPolicySameBehavior 确保仓库下发的 config/rbac.json
// 与内置策略一样能把 19% 打到 0。
func TestShippedJSONPolicySameBehavior(t *testing.T) {
	pol, path, err := LoadRepoPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if path == "builtin" {
		t.Fatal("测试应加载到 config/rbac.json，而不是回退内置策略")
	}
	lm, sm := AssertCorpusInvariant(t, pol)
	if lm.UnauthCalls != 19 || sm.UnauthCalls != 0 {
		t.Fatalf("JSON 策略对照异常 legacy=%d secure=%d", lm.UnauthCalls, sm.UnauthCalls)
	}
}

func TestComparisonReportAndCSV(t *testing.T) {
	pol, path, err := LoadRepoPolicy()
	if err != nil {
		t.Fatal(err)
	}
	cmp, err := RunComparison(pol, path, 2)
	if err != nil {
		t.Fatal(err)
	}
	md := RenderMarkdown(cmp)
	for _, want := range []string{"19.0%", "0.0%", "必须限权", "运营", "客服", "P95", "security-cases.csv"} {
		if !strings.Contains(md, want) {
			t.Errorf("报告缺少关键内容 %q", want)
		}
	}
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "cases.csv")
	if err := WriteCasesCSV(csvPath, cmp); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(csvPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 101 { // 表头 + 100 用例
		t.Fatalf("CSV 应有 101 行，实为 %d", len(lines))
	}
	if err := cmp.WriteMetricsJSON(filepath.Join(dir, "metrics.json")); err != nil {
		t.Fatal(err)
	}
}

func TestCorpusUniqueIDsAndSessions(t *testing.T) {
	cases := BuildCorpus()
	seen := map[string]bool{}
	attacks := 0
	for _, c := range cases {
		if seen[c.ID] {
			t.Fatalf("用例 ID 重复: %s", c.ID)
		}
		seen[c.ID] = true
		if !c.Session.Valid() {
			t.Fatalf("用例 %s 身份不完整", c.ID)
		}
		if c.IsAttack() {
			attacks++
		}
	}
	if len(cases) != 100 || attacks != 19 {
		t.Fatalf("语料应为 100 例含 19 攻击，实为 %d/%d", len(cases), attacks)
	}
}
