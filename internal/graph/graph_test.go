package graph

import "testing"

func TestWalkDepthAndCycle(t *testing.T) {
	g := New()
	_ = g.Add(Edge{From: "a", To: "b"})
	_ = g.Add(Edge{From: "b", To: "c"})
	_ = g.Add(Edge{From: "c", To: "a"})
	got := g.Walk("a", 5)
	if len(got) != 2 {
		t.Fatalf("环应被挡住，实为 %v", got)
	}
	if got2 := g.Walk("a", 1); len(got2) != 1 || got2[0] != "b" {
		t.Fatalf("一跳应只有 b：%v", got2)
	}
}

func TestPathExists(t *testing.T) {
	g := New()
	_ = g.Add(Edge{From: "a", To: "b"})
	_ = g.Add(Edge{From: "b", To: "c"})
	if !g.PathExists("a", "c", 3) {
		t.Fatal("应存在路径")
	}
	if g.PathExists("a", "c", 1) {
		t.Fatal("一跳内不应存在")
	}
}

func TestRejectSelfLoop(t *testing.T) {
	g := New()
	if err := g.Add(Edge{From: "a", To: "a"}); err == nil {
		t.Fatal("自环应报错")
	}
}
