package cite

import "testing"

func TestExtractFiltersUnknownMarkers(t *testing.T) {
	answer := "结论见[kb#1]，流式终止帧是[DONE]，另有[注]，补充见[kb#2]与[kb#1]。"
	refs := Extract(answer, KnownSet([]string{"kb#1", "kb#2"}))
	if len(refs) != 3 {
		t.Fatalf("应解析出 3 个已知引用，实为 %d：%+v", len(refs), refs)
	}
	want := []string{"kb#1", "kb#2", "kb#1"}
	for i, r := range refs {
		if r.BlockID != want[i] {
			t.Fatalf("第 %d 个引用目标=%s， want %s", i, r.BlockID, want[i])
		}
		if r.Order != i {
			t.Fatalf("Order 应按出现顺序连续，got %d want %d", r.Order, i)
		}
	}
	if refs[0].Raw != "[kb#1]" {
		t.Fatalf("Raw 应保留原标记，got %q", refs[0].Raw)
	}
}

func TestCountDistinctAndAudit(t *testing.T) {
	refs := []Ref{
		{Order: 0, BlockID: "A"},
		{Order: 1, BlockID: "B"},
		{Order: 2, BlockID: "A"},
	}
	c := Count(refs)
	if c["A"] != 2 || c["B"] != 1 {
		t.Fatalf("计数错误：%+v", c)
	}
	d := DistinctBlocks(refs)
	if len(d) != 2 || d[0] != "A" || d[1] != "B" {
		t.Fatalf("首次出现顺序的去重块错误：%+v", d)
	}
	dangling := Audit(refs, map[string]bool{"A": true})
	if len(dangling) != 1 || dangling[0].BlockID != "B" {
		t.Fatalf("应只报 B 悬空，实为 %+v", dangling)
	}
}
