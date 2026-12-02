package prompt

import (
	"strings"
	"testing"

	"goagent/internal/chunk"
	"goagent/internal/model"
)

// sample 构造四种段，格式约束在末尾（与“代码从末尾截”的触发条件一致）。
func sample() Prompt {
	bg := "计费规则按租户隔离。"
	for i := 0; i < 12; i++ {
		bg += "计费规则按租户隔离。租户超限时返回 429。"
	}
	return Assemble([]Segment{
		{Kind: model.SegSystem, Text: "你是客服助手，只依据资料回答。"},
		{Kind: model.SegBackground, Text: bg},
		{Kind: model.SegQuestion, Text: "幂等键有什么用？"},
		{Kind: model.SegOutputFmt, Text: "只输出 JSON：{\"answer\":\"...\",\"cite\":[\"id\"]}，不要额外解释。"},
	})
}

// TestCutByPositionDropsFormat 证明按位置截断会砍掉末尾的硬约束。
func TestCutByPositionDropsFormat(t *testing.T) {
	p := sample()
	full := chunk.EstimateTokens(p.Text)
	budget := full - chunk.EstimateTokens(p.Segments[3].Text)/2
	got := Cut(p.Text, budget)
	if !strings.HasSuffix(p.Text, p.Segments[3].Text) {
		t.Fatal("前置条件：格式段应在末尾")
	}
	// 预算不足以保留全部：位置截断必然从尾部删，格式段被截短。
	if !strings.Contains(got, "只输出 JSON") {
		t.Fatalf("位置截断应已删掉格式段开头，实得尾部 %q", tail(got, 40))
	}
	if strings.Contains(got, "}}") {
		t.Fatalf("格式段不应完整保留")
	}
}

func tail(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[len(r)-n:]
	}
	return string(r)
}

// TestPriorityKeepsFormat 证明按优先级截断先删背景，保留格式与问题。
func TestPriorityKeepsFormat(t *testing.T) {
	p := sample()
	full := chunk.EstimateTokens(p.Text)
	budget := full - 10
	got, dropped := CutByPriority(p, budget, DefaultTruncations())
	if dropped[model.SegOutputFmt] != 0 {
		t.Fatalf("格式段不应被删：%v", dropped)
	}
	if dropped[model.SegBackground] == 0 {
		t.Fatalf("背景段应被删：%v", dropped)
	}
	if !strings.Contains(got.Text, "只输出 JSON") {
		t.Fatalf("格式约束应保留")
	}
	if got.ByKind[model.SegOutputFmt] != p.ByKind[model.SegOutputFmt] {
		t.Fatalf("格式段文本不应变")
	}
	// 背景资料变少。
	if strings.Count(got.ByKind[model.SegBackground], "。") >= strings.Count(p.ByKind[model.SegBackground], "。") {
		t.Fatalf("背景资料应减少")
	}
}

// TestPrioritiesAreKindCount 证明优先级集合大小等于段种类数。
func TestPrioritiesAreKindCount(t *testing.T) {
	if int(model.NumSegmentKinds) != 4 {
		t.Fatalf("输入段应四种，实为 %d", model.NumSegmentKinds)
	}
	seen := map[int]bool{}
	for k := 0; k < int(model.NumSegmentKinds); k++ {
		r := Rank(model.SegmentKind(k))
		if r == 0 {
			t.Fatalf("种类 %v 无优先级", model.SegmentKind(k))
		}
		if seen[r] {
			t.Fatalf("优先级 %d 重复", r)
		}
		seen[r] = true
	}
	if len(seen) != int(model.NumSegmentKinds) {
		t.Fatalf("优先级集合大小 %d != 种类数 %d", len(seen), model.NumSegmentKinds)
	}
	if Rank(model.SegOutputFmt) <= Rank(model.SegBackground) {
		t.Fatalf("格式约束优先级应高于背景")
	}
	if len(DefaultTruncations()) != int(model.NumSegmentKinds) {
		t.Fatalf("截断策略集合应与种类一一对应")
	}
}

// TestDirectionsOppose 证明两者方向相反：位置截断保背景丢格式，优先级截断保格式丢背景。
func TestDirectionsOppose(t *testing.T) {
	p := sample()
	full := chunk.EstimateTokens(p.Text)
	over := 20 // 超出比例：20/283 ≈ 7%
	budget := full - over

	pos := Cut(p.Text, budget)
	posFmt := strings.Contains(pos, p.Segments[3].Text)
	posBg := strings.Contains(pos, p.Segments[1].Text)

	pri, _ := CutByPriority(p, budget, DefaultTruncations())
	priFmt := strings.Contains(pri.Text, p.Segments[3].Text)
	priBg := strings.Contains(pri.Text, p.Segments[1].Text)

	if posFmt == priFmt || posBg == priBg {
		t.Fatalf("两策略方向未分：pos(fmt=%v,bg=%v) pri(fmt=%v,bg=%v)", posFmt, posBg, priFmt, priBg)
	}
	if posFmt || !priFmt {
		t.Fatalf("格式保留结论不符：pos=%v pri=%v", posFmt, priFmt)
	}
	if !posBg || priBg {
		t.Fatalf("背景保留结论不符：pos=%v pri=%v", posBg, priBg)
	}
}
