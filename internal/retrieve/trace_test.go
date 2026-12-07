package retrieve

import (
	"fmt"
	"math"
	"testing"

	"goagent/internal/model"
)

func buildIndex(n int) *Index {
	cs := make([]model.Chunk, 0, n)
	for i := 0; i < n; i++ {
		cs = append(cs, model.Chunk{
			ID:    fmt.Sprintf("c%d", i),
			DocID: fmt.Sprintf("d%d", i/10),
			Text:  fmt.Sprintf("计费按租户隔离 超限返回 429 重试必须带幂等键 序号%d 批次%d", i, i%7),
		})
	}
	return NewIndex(cs)
}

func TestTraceReplay(t *testing.T) {
	ix := buildIndex(50)
	hits, traces := ix.SearchTraced("幂等键 重试", 6)
	hits, traces = RerankTraced(hits, traces, 0.7, 3)
	if len(hits) != len(traces) {
		t.Fatalf("hits 与 traces 应一一对应：%d vs %d", len(hits), len(traces))
	}
	tr := QueryTrace{
		QueryID: "q-1", Query: "幂等键 重试", QTerms: terms("幂等键 重试"),
		K1: 1.2, B: 0.75, AvgLen: ix.avgLen, WBM25: 0.7, TopK: 3, Hits: traces,
	}
	if !Replay(tr) {
		t.Fatal("凭留痕回放应与记录分数一致")
	}
	for i, h := range hits {
		if math.Abs(h.BM25-traces[i].BM25) > 1e-9 || h.Rerank != traces[i].Rerank {
			t.Fatalf("留痕与结果不一致：%+v vs %+v", h, traces[i])
		}
		if len(traces[i].Terms) == 0 {
			t.Fatalf("块 %s 缺逐词明细，无法解释召回", traces[i].ChunkID)
		}
	}
	kept := 0
	for _, ht := range traces {
		if ht.Kept {
			kept++
		}
	}
	if kept != 3 {
		t.Fatalf("TopK=3 应恰有 3 条 Kept，实为 %d", kept)
	}
}

func TestTraceMatchesPlainSearch(t *testing.T) {
	ix := buildIndex(50)
	plain := Rerank(ix.Search("超限 429", 6), 0.7)
	hits, traces := ix.SearchTraced("超限 429", 6)
	hits, _ = RerankTraced(hits, traces, 0.7, 3)
	if len(plain) != len(hits) {
		t.Fatalf("留痕版与原版条数不同：%d vs %d", len(hits), len(plain))
	}
	for i := range plain {
		if plain[i].Chunk.ID != hits[i].Chunk.ID || math.Abs(plain[i].Rerank-hits[i].Rerank) > 1e-9 {
			t.Fatalf("留痕改变排序：第 %d 条 %s vs %s", i, plain[i].Chunk.ID, hits[i].Chunk.ID)
		}
	}
}

func BenchmarkSearch(b *testing.B) {
	ix := buildIndex(2000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ix.Search("幂等键 重试 超限", 6)
	}
}

func BenchmarkSearchTraced(b *testing.B) {
	ix := buildIndex(2000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ix.SearchTraced("幂等键 重试 超限", 6)
	}
}
