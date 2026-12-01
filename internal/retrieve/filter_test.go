package retrieve

import (
	"testing"

	"goagent/internal/model"
)

func filterTestChunks() []model.Chunk {
	return []model.Chunk{
		{ID: "billing#0", DocID: "billing", Text: "计费重试必须携带幂等键，同一个键只扣费一次，超时可以安全重试。"},
		{ID: "ratelimit#0", DocID: "ratelimit", Text: "租户超限返回 429，响应头给出退避秒数，客户端应指数退避。"},
		{ID: "secret#0", DocID: "secret", Text: "内部密件：幂等键生成规则与扣费对账细则，重试请求必须携带幂等键。"},
		{ID: "log#0", DocID: "log", Text: "应用日志保留三十天，审计日志保留三年，到期自动删除。"},
	}
}

// TestSearchFilteredEquivalentToPostFilterOrder 验证下推过滤与
// “全量检索后按同一谓词过滤、再取前 k”的顺序完全一致——
// 差别只在无权块不再占用候选位。
func TestSearchFilteredEquivalentToPostFilterOrder(t *testing.T) {
	cs := filterTestChunks()
	ix := NewIndex(cs)
	q := "幂等键 重试 扣费"
	keep := func(c model.Chunk) bool { return c.DocID != "secret" }

	all := ix.Search(q, len(cs))
	var want []string
	for _, h := range all {
		if keep(h.Chunk) {
			want = append(want, h.Chunk.ID)
			if len(want) == 3 {
				break
			}
		}
	}

	got := ix.SearchFiltered(q, 3, keep)
	if len(got) != len(want) {
		t.Fatalf("下推结果数=%d，后置过滤期望=%d", len(got), len(want))
	}
	for i := range want {
		if got[i].Chunk.ID != want[i] {
			t.Fatalf("第 %d 条不一致：下推=%s 期望=%s", i, got[i].Chunk.ID, want[i])
		}
	}
}

// TestSearchFilteredNeverLeakDenied 谓词拒绝的块不得出现在结果中。
func TestSearchFilteredNeverLeakDenied(t *testing.T) {
	ix := NewIndex(filterTestChunks())
	hits := ix.SearchFiltered("幂等键", 5, func(c model.Chunk) bool {
		return c.DocID == "billing" || c.DocID == "log"
	})
	if len(hits) == 0 {
		t.Fatal("可见块应能命中")
	}
	for _, h := range hits {
		if h.Chunk.DocID == "secret" || h.Chunk.DocID == "ratelimit" {
			t.Fatalf("无权块泄漏到结果：%s", h.Chunk.ID)
		}
	}
}

// TestSearchFilteredNilKeepMatchesSearch nil 谓词应与普通 Search 同序。
func TestSearchFilteredNilKeepMatchesSearch(t *testing.T) {
	ix := NewIndex(filterTestChunks())
	q := "日志 保留"
	want := ix.Search(q, 3)
	got := ix.SearchFiltered(q, 3, nil)
	if len(got) != len(want) {
		t.Fatalf("条数不一致 got=%d want=%d", len(got), len(want))
	}
	for i := range want {
		if got[i].Chunk.ID != want[i].Chunk.ID || got[i].BM25 != want[i].BM25 {
			t.Fatalf("第 %d 条不一致：got=%s/%.4f want=%s/%.4f",
				i, got[i].Chunk.ID, got[i].BM25, want[i].Chunk.ID, want[i].BM25)
		}
	}
}
