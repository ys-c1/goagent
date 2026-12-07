package graph

import (
	"testing"

	"goagent/internal/alias"
)

func testResolver(t *testing.T) *alias.Resolver {
	t.Helper()
	r, err := alias.New(
		&alias.Table{Lang: alias.LangZH, Entries: []alias.Entry{
			{ID: "ent.idem", Canonical: "幂等键", Aliases: []string{"幂等 Key"}},
			{ID: "ent.retry", Canonical: "重试", Aliases: []string{"重试机制"}},
		}},
		&alias.Table{Lang: alias.LangEN, Entries: []alias.Entry{
			{ID: "ent.idem", Canonical: "Idempotency-Key"},
			{ID: "ent.retry", Canonical: "Retry", Aliases: []string{"retry policy"}},
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestBuildLiteralKeepsThreeNodes 不归一化时三种写法就是三个独立节点。
func TestBuildLiteralKeepsThreeNodes(t *testing.T) {
	links := []LinkInput{
		{ID: "a", FromLang: "zh", From: "幂等键", Rel: "校验", ToLang: "zh", To: "重复请求"},
		{ID: "b", FromLang: "zh", From: "幂等 Key", Rel: "校验", ToLang: "zh", To: "重复请求"},
		{ID: "c", FromLang: "en", From: "Idempotency-Key", Rel: "校验", ToLang: "zh", To: "重复请求"},
	}
	g, err := BuildLiteral(links)
	if err != nil {
		t.Fatal(err)
	}
	if g.NodeCount() != 4 { // 三个写法 + 重复请求
		t.Fatalf("字面图应有 4 个节点，实为 %d: %v", g.NodeCount(), g.Nodes())
	}
	for _, n := range []string{"幂等键", "幂等 Key", "Idempotency-Key"} {
		if !containsNode(g.Nodes(), n) {
			t.Fatalf("字面图应保留分裂节点 %q", n)
		}
	}
}

// TestBuildNormalizedMergesThreeWritings 归一闸门把三种写法收进同一规范节点，
// 三条同构链去重为一条规范边。
func TestBuildNormalizedMergesThreeWritings(t *testing.T) {
	r := testResolver(t)
	links := []LinkInput{
		{ID: "a", FromLang: "zh", From: "幂等键", Rel: "校验", ToLang: "zh", To: "重复请求"},
		{ID: "b", FromLang: "zh", From: "幂等 Key", Rel: "校验", ToLang: "zh", To: "重复请求"},
		{ID: "c", FromLang: "en", From: "Idempotency-Key", Rel: "校验", ToLang: "zh", To: "重复请求"},
	}
	g, rep, err := BuildNormalized(links, r)
	if err != nil {
		t.Fatal(err)
	}
	if g.NodeCount() != 2 { // ent.idem + 重复请求
		t.Fatalf("归一后应只剩 2 个节点，实为 %d: %v", g.NodeCount(), g.Nodes())
	}
	if !g.HasEdge("ent.idem", "重复请求", "校验") {
		t.Fatal("归一规范边应存在")
	}
	if g.EdgeCount() != 1 {
		t.Fatalf("三条变体链应去重为 1 条边，实为 %d", g.EdgeCount())
	}
	if rep.DedupEdges != 2 {
		t.Fatalf("应去重 2 条，报告为 %d", rep.DedupEdges)
	}
	if rep.ForwardHits != 1 || rep.ReverseFallbackHits != 2 {
		t.Fatalf("端点路径统计错：正查=%d 反查=%d", rep.ForwardHits, rep.ReverseFallbackHits)
	}
	for _, raw := range []string{"幂等键", "幂等 Key", "Idempotency-Key"} {
		if containsNode(g.Nodes(), raw) {
			t.Fatalf("原始写法标签不应再作为节点：%q", raw)
		}
	}
}

// TestReverseFallbackAblationKeepsSplit 关闭反查兜底后，规范写法各自以字面量
// 入图，旗舰实体仍然分裂——证明兜底是必要环节。
func TestReverseFallbackAblationKeepsSplit(t *testing.T) {
	r := testResolver(t)
	links := []LinkInput{
		{ID: "a", FromLang: "zh", From: "幂等键", Rel: "校验", ToLang: "zh", To: "重复请求"},
		{ID: "b", FromLang: "zh", From: "幂等 Key", Rel: "校验", ToLang: "zh", To: "重复请求"},
		{ID: "c", FromLang: "en", From: "Idempotency-Key", Rel: "校验", ToLang: "zh", To: "重复请求"},
	}
	g, _, err := BuildNormalized(links, r, WithReverseFallback(false))
	if err != nil {
		t.Fatal(err)
	}
	// 幂等 Key -> ent.idem（正查）；两个规范写法未走兜底，分别落字面键。
	if g.NodeCount() != 4 {
		t.Fatalf("仅正查时三写法不应汇合，节点数应为 4，实为 %d: %v", g.NodeCount(), g.Nodes())
	}
	if !containsNode(g.Nodes(), "ent.idem") {
		t.Fatal("别名正查应产生规范 ID 节点")
	}
}

// TestCollapseSameEntityAliasLink 两端归一到同一实体的链接折叠，不触发自环报错。
func TestCollapseSameEntityAliasLink(t *testing.T) {
	r := testResolver(t)
	links := []LinkInput{
		{ID: "x", FromLang: "en", From: "retry policy", Rel: "关联", ToLang: "zh", To: "重试"},
		{ID: "y", FromLang: "zh", From: "重试", Rel: "触发", ToLang: "zh", To: "队列"},
	}
	g, rep, err := BuildNormalized(links, r)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.CollapsedIDs) != 1 || rep.CollapsedIDs[0] != "x" {
		t.Fatalf("Lx 应被折叠为同实体别名链接: %v", rep.CollapsedIDs)
	}
	if g.EdgeCount() != 1 || !g.HasEdge("ent.retry", "队列", "触发") {
		t.Fatalf("折叠后应只剩 y 的规范边，edges=%d", g.EdgeCount())
	}
}

func TestWeakComponents(t *testing.T) {
	g := New()
	_ = g.Add(Edge{From: "a", To: "b"})
	_ = g.Add(Edge{From: "b", To: "c"})
	_ = g.Add(Edge{From: "x", To: "y"})
	comps := g.WeakComponents()
	if len(comps) != 2 {
		t.Fatalf("应有 2 个弱连通分量，实为 %d: %+v", len(comps), comps)
	}
	if comps[0].Size != 3 || comps[1].Size != 2 {
		t.Fatalf("分量规模应为 3,2，实为 %d,%d", comps[0].Size, comps[1].Size)
	}
	if !g.HasEdge("a", "b", "") {
		t.Fatal("Add 时未指定 Rel，HasEdge 按空关系应命中")
	}
	if g.HasEdge("a", "b", "nope") {
		t.Fatal("关系不匹配时 HasEdge 应为 false")
	}
}

func containsNode(nodes []string, want string) bool {
	for _, n := range nodes {
		if n == want {
			return true
		}
	}
	return false
}
