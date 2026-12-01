package prompt

import (
	"errors"
	"testing"

	"goagent/internal/cite"
	"goagent/internal/model"
)

// 每块 4 个 ASCII 字符 → EstimateTokens=1，便于精确控制预算。
func tinyBlocks() []Block {
	return []Block{
		{ID: "A", Text: "aaaa", Priority: 3},
		{ID: "B", Text: "bbbb", Priority: 1},
		{ID: "C", Text: "cccc", Priority: 2},
	}
}

func TestTrimCitationAwareBlockGranularityRulesEqualUnits(t *testing.T) {
	blocks := tinyBlocks() // 每块 1 token，预算 2
	refs := []cite.Ref{{Order: 0, BlockID: "C", Raw: "[C]"}}
	res, err := TrimCitationAware(blocks, 2, refs, GranBlock)
	if err != nil {
		t.Fatal(err)
	}
	// 块粒度：1 个被引块 → 1 条规则，规则数 == 引用粒度单元数。
	if res.RuleCount != 1 || len(res.Rules) != 1 {
		t.Fatalf("块粒度规则数应为 1，got %d", res.RuleCount)
	}
	if res.Rules[0].BlockID != "C" || res.Rules[0].Kind != "pin" {
		t.Fatalf("规则内容错误：%+v", res.Rules[0])
	}
	// C 被钉住；剩余 1 token 按优先级填充 A(P3) 而非 B(P1)。
	// Kept 按原始块顺序输出：A 在 C 前。
	if got := idsOf(res.Kept); len(got) != 2 || got[0] != "A" || got[1] != "C" {
		t.Fatalf("保留集应为 [A C]，got %v", got)
	}
	if d := idsOf(res.Dropped); len(d) != 1 || d[0] != "B" {
		t.Fatalf("丢弃集应为 [B]，got %v", d)
	}
	if len(res.Dangling) != 0 {
		t.Fatalf("规则集结果不应有悬空引用：%+v", res.Dangling)
	}
	if res.UsedTokens != 2 {
		t.Fatalf("应用尽 2 token，used=%d", res.UsedTokens)
	}
}

func TestTrimCitationAwareMarkerGranularityRuleCount(t *testing.T) {
	blocks := tinyBlocks()
	refs := []cite.Ref{
		{Order: 0, BlockID: "C", Raw: "[C]"},
		{Order: 1, BlockID: "C", Raw: "[C]"},
		{Order: 2, BlockID: "A", Raw: "[A]"},
	}
	res, err := TrimCitationAware(blocks, 2, refs, GranMarker)
	if err != nil {
		t.Fatal(err)
	}
	// 标记粒度：3 个引用标记 → 3 条规则（即使目标只有 2 个不同块）。
	if res.RuleCount != 3 {
		t.Fatalf("标记粒度规则数应等于标记数 3，got %d", res.RuleCount)
	}
	blockRes, err := TrimCitationAware(blocks, 2, refs, GranBlock)
	if err != nil {
		t.Fatal(err)
	}
	if blockRes.RuleCount != 2 {
		t.Fatalf("块粒度规则数应等于被引块数 2，got %d", blockRes.RuleCount)
	}
	// 两种粒度钉住的块集合相同 → 裁剪结果相同。
	if !sameIDs(idsOf(res.Kept), idsOf(blockRes.Kept)) {
		t.Fatalf("粒度不应改变保留集：marker=%v block=%v", idsOf(res.Kept), idsOf(blockRes.Kept))
	}
}

func TestTrimCitationAwareBudgetGate(t *testing.T) {
	blocks := tinyBlocks() // A、B 各 1 token
	refs := []cite.Ref{
		{Order: 0, BlockID: "A", Raw: "[A]"},
		{Order: 1, BlockID: "B", Raw: "[B]"},
	}
	// 钉住 A+B 需 2 token，预算只有 1 → 必须报 ErrBudget，而不是丢被引块。
	_, err := TrimCitationAware(blocks, 1, refs, GranBlock)
	if !errors.Is(err, model.ErrBudget) {
		t.Fatalf("钉住成本超预算应返回 model.ErrBudget，got %v", err)
	}
}

func TestTrimCitationAwareUnknownTarget(t *testing.T) {
	blocks := tinyBlocks()
	refs := []cite.Ref{{Order: 0, BlockID: "Z", Raw: "[Z]"}}
	_, err := TrimCitationAware(blocks, 3, refs, GranBlock)
	if !errors.Is(err, cite.ErrUnknownBlock) {
		t.Fatalf("未知引用目标应返回 cite.ErrUnknownBlock，got %v", err)
	}
}

func TestTrimPriorityIDsEquivalentToTrim(t *testing.T) {
	blocks := []Block{
		{ID: "x", Text: "一二三四五六七八", Priority: 2}, // 8 CJK → 8
		{ID: "y", Text: "一二三四", Priority: 5},     // 4
		{ID: "z", Text: "一二", Priority: 1},       // 2
	}
	// 预算 10：生产 Trim 按优先级 y(4) → x(8) 装入 4+8=12 超；先 y 用 4，
	// x 需 8：4+8=12>10 跳过；z 需 2：4+2=6 装入。保留 y,z。
	kept, dropped := TrimPriorityIDs(blocks, 10)
	if got := idsOf(kept); !sameIDs(got, []string{"y", "z"}) {
		t.Fatalf("ID 键控优先级裁剪保留集错误：%v", got)
	}
	if got := idsOf(dropped); !sameIDs(got, []string{"x"}) {
		t.Fatalf("丢弃集错误：%v", got)
	}

	ctxs := []Context{
		{Text: blocks[0].Text, Priority: blocks[0].Priority},
		{Text: blocks[1].Text, Priority: blocks[1].Priority},
		{Text: blocks[2].Text, Priority: blocks[2].Priority},
	}
	k, n := Trim(ctxs, 10)
	if n != 1 || len(k) != 2 {
		t.Fatalf("生产 Trim 应丢 1 留 2，got kept=%d dropped=%d", len(k), n)
	}
}

func idsOf(bs []Block) []string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = b.ID
	}
	return out
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]int{}
	for _, x := range a {
		m[x]++
	}
	for _, x := range b {
		m[x]--
		if m[x] < 0 {
			return false
		}
	}
	return true
}
