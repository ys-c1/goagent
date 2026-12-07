package retrieve

import (
	"testing"

	"goagent/internal/model"
)

func buildMulti() *MultiRetriever {
	chunks := []model.Chunk{
		{ID: "x1", DocID: "d", Text: "幂等键保证重试不重复扣费，租户计费按周期对账。"},
		{ID: "x2", DocID: "d", Text: "快照与副本处理存储一致性，扩容时迁移冷数据分片。"},
		{ID: "x3", DocID: "d", Text: "令牌吊销后最小权限策略立即生效，审计留痕。"},
	}
	return NewMulti(chunks)
}

// 三路都应召回相关块且给出各自量纲的原始分。
func TestThreeRoutesRecall(t *testing.T) {
	mr := buildMulti()
	routes := mr.Recall("幂等键重复扣费怎么办", 10)
	for _, r := range RouteOrder {
		if len(routes[r]) == 0 {
			t.Fatalf("路 %s 应有召回", r)
		}
		if routes[r][0].Chunk.ID != "x1" {
			t.Fatalf("路 %s 头条应为 x1，实为 %s", r, routes[r][0].Chunk.ID)
		}
	}
	if routes[RouteBM25][0].BM25 <= 0 {
		t.Fatal("BM25 原始分应为正")
	}
	if kw := routes[RouteKeyword][0].Keyword; kw <= 0 || kw > 1 {
		t.Fatalf("关键词覆盖率越界：%v", kw)
	}
	if cos := routes[RouteTermVec][0].Cosine; cos <= 0 || cos > 1 {
		t.Fatalf("余弦越界：%v", cos)
	}
}

// 每路 topN 截断。
func TestRecallTopN(t *testing.T) {
	mr := buildMulti()
	routes := mr.Recall("计费存储权限", 1)
	for _, r := range RouteOrder {
		if len(routes[r]) > 1 {
			t.Fatalf("路 %s 应被 topN=1 截断，实为 %d", r, len(routes[r]))
		}
	}
}

// 关键词覆盖率：全词命中得 1，且不含查询词的块不召回。
func TestKeywordCoverageOrdering(t *testing.T) {
	mr := buildMulti()
	hits := mr.KeywordSearch("幂等键 扣费 对账", 10)
	if len(hits) != 1 || hits[0].Chunk.ID != "x1" || hits[0].Keyword != 1 {
		t.Fatalf("全词命中块应唯一且覆盖率为 1：%+v", hits)
	}
	// 部分命中：只用一个专属词，相关块仍应排第一且覆盖率低于 1
	partial := mr.KeywordSearch("幂等键 令牌", 10)
	if len(partial) == 0 || partial[0].Chunk.ID != "x1" || partial[0].Keyword >= 1 {
		t.Fatalf("部分命中的覆盖率应在 (0,1)：%+v", partial)
	}
}
