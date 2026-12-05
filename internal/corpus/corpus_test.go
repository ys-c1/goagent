package corpus

import (
	"testing"

	"goagent/internal/intent"
)

func TestBuildScale(t *testing.T) {
	c := Build(20261206)
	if got := c.DocCount(); got != 80 {
		t.Fatalf("文档数应为 80，实为 %d", got)
	}
	if len(c.Chunks) != 320 {
		t.Fatalf("块数应为 80*4=320，实为 %d", len(c.Chunks))
	}
	if len(c.Queries) != 240 {
		t.Fatalf("问题数应为 4*5*4*3=240，实为 %d", len(c.Queries))
	}
	// 每篇文档恰好 4 个类型块。
	perDoc := map[string]map[intent.Intent]bool{}
	for _, ch := range c.Chunks {
		if perDoc[ch.DocID] == nil {
			perDoc[ch.DocID] = map[intent.Intent]bool{}
		}
		perDoc[ch.DocID][ch.Type] = true
	}
	for doc, types := range perDoc {
		if len(types) != intent.Count {
			t.Fatalf("文档 %s 类型块数=%d，应=%d", doc, len(types), intent.Count)
		}
	}
	// 五个同质度档的共享句配比必须互不相同且单调。
	if len(Tiers) != 5 {
		t.Fatalf("同质度档应 5 个，实为 %d", len(Tiers))
	}
	for i := 1; i < len(Tiers); i++ {
		if Tiers[i].H <= Tiers[i-1].H {
			t.Fatalf("同质度档需单调递增：%v", Tiers)
		}
	}
}

func TestBuildReproducible(t *testing.T) {
	a := Build(7)
	b := Build(7)
	if a.Chunks[0].Text != b.Chunks[0].Text || a.Chunks[319].Text != b.Chunks[319].Text {
		t.Fatal("同种子应生成完全一致的语料")
	}
}
