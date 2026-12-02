package retrieve

import (
	"math"
	"testing"

	"goagent/internal/model"
)

func TestScoreDecompositionMatchesSearch(t *testing.T) {
	chunks := []model.Chunk{
		{ID: "d0#0", DocID: "d0", Text: "怎么导出报表。报表导出指南：选择时间范围后点击导出。"},
		{ID: "d1#0", DocID: "d1", Text: "如何重置密码。登录页点击忘记密码，通过邮箱验证码重置。"},
		{ID: "d2#0", DocID: "d2", Text: "报表支持 CSV 与 Excel 格式，导出任务完成后可下载。"},
	}
	ix := NewIndex(chunks)
	q := "怎么导出报表"
	hits := ix.Search(q, 3)
	sc := ix.Score(Terms(q))

	if len(hits) == 0 {
		t.Fatal("应有命中")
	}
	// Search 与 TopK(Score) 同序同分。
	top := TopK(sc, 3)
	if len(top) != len(hits) {
		t.Fatalf("TopK 条数 %d 与 Search %d 不一致", len(top), len(hits))
	}
	for i, h := range hits {
		if h.Chunk.ID != top[i].Chunk.ID || math.Abs(h.BM25-top[i].BM25) > 1e-12 {
			t.Fatalf("第 %d 条 Search/Score 排序或分数不一致", i)
		}
	}
	// 每个块的总分等于逐词贡献之和。
	byID := map[string]ScoredChunk{}
	for _, s := range sc {
		byID[s.Chunk.ID] = s
	}
	for _, h := range hits {
		s := byID[h.Chunk.ID]
		var sum float64
		for _, tc := range s.Terms {
			sum += tc.Score
		}
		if math.Abs(sum-h.BM25) > 1e-12 {
			t.Fatalf("块 %s 贡献和 %.12f != 总分 %.12f", h.Chunk.ID, sum, h.BM25)
		}
	}
	// 原始问句里「怎么」是二元词项且确实参与了打分。
	found := false
	for _, tc := range byID["d0#0"].Terms {
		if tc.Term == "怎么" && tc.Score > 0 {
			found = true
		}
	}
	if !found {
		t.Fatal("「怎么」应作为词项参与 d0#0 打分")
	}
}

func TestTermsBigramBehavior(t *testing.T) {
	got := Terms("这个功能怎么用啊")
	want := []string{"这个", "个功", "功能", "能怎", "怎么", "么用", "用啊"}
	if len(got) != len(want) {
		t.Fatalf("分词结果 %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("分词结果 %v，期望 %v", got, want)
		}
	}
}
