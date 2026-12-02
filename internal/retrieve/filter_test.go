package retrieve

import (
	"testing"

	"goagent/internal/model"
)

func dateChunks() []model.Chunk {
	return []model.Chunk{
		{ID: "rec-2026-10-31#0", DocID: "ledger", Text: "2026-10-31 经营数据：当日营收 4000 元，订单 10 笔。"},
		{ID: "rec-2026-11-01#0", DocID: "ledger", Text: "2026-11-01 经营数据：当日营收 4100 元，订单 11 笔。"},
		{ID: "rec-2026-11-15#0", DocID: "ledger", Text: "2026-11-15 经营数据：上月中旬营收 4200 元，订单 12 笔。"},
		{ID: "rec-2026-11-30#0", DocID: "ledger", Text: "2026-11-30 经营数据：当月月末营收 4300 元，订单 13 笔。"},
		{ID: "rec-2026-12-01#0", DocID: "ledger", Text: "2026-12-01 经营数据：十二月首日营收 4400 元，订单 14 笔。"},
		{ID: "rec-2026-12-03#0", DocID: "ledger", Text: "2026-12-03 经营数据：当日营收 4370 元，订单 15 笔。"},
	}
}

// TestSearchFilteredNilEqualsSearch nil 谓词必须与 Search 完全同序。
func TestSearchFilteredNilEqualsSearch(t *testing.T) {
	ix := NewIndex(dateChunks())
	got := ix.SearchFiltered("上月的数据", 3, nil)
	want := ix.Search("上月的数据", 3)
	if len(got) != len(want) {
		t.Fatalf("长度不同：filtered=%d search=%d", len(got), len(want))
	}
	for i := range got {
		if got[i].Chunk.ID != want[i].Chunk.ID || got[i].BM25 != want[i].BM25 {
			t.Fatalf("第 %d 条不一致：%+v vs %+v", i, got[i], want[i])
		}
	}
}

// TestSearchFilteredEquivalentToPostFilter 下推与「全量 Search 后按谓词过滤」同序，
// 证明过滤提前不改变排序语义，只是不让被排除块占用候选位。
func TestSearchFilteredEquivalentToPostFilter(t *testing.T) {
	ix := NewIndex(dateChunks())
	keepNov := func(c model.Chunk) bool {
		// 仅保留 2026-11 的记录（模拟「上月」[2026-11-01,2026-12-01)）。
		for _, d := range []string{"2026-11-01", "2026-11-15", "2026-11-30"} {
			if c.ID == "rec-"+d+"#0" {
				return true
			}
		}
		return false
	}
	push := ix.SearchFiltered("上月的数据", 10, keepNov)
	post := ix.Search("上月的数据", 10)
	var postKept []model.Hit
	for _, h := range post {
		if keepNov(h.Chunk) {
			postKept = append(postKept, h)
		}
	}
	if len(push) != len(postKept) {
		t.Fatalf("下推命中 %d，后置过滤命中 %d", len(push), len(postKept))
	}
	for i := range push {
		if push[i].Chunk.ID != postKept[i].Chunk.ID {
			t.Fatalf("第 %d 条顺序不一致：push=%s post=%s", i, push[i].Chunk.ID, postKept[i].Chunk.ID)
		}
	}
	for _, h := range push {
		if !keepNov(h.Chunk) {
			t.Fatalf("谓词被破坏：泄漏了越界块 %s", h.Chunk.ID)
		}
	}
	wantIDs := map[string]bool{
		"rec-2026-11-01#0": true, "rec-2026-11-15#0": true, "rec-2026-11-30#0": true,
	}
	for _, h := range push {
		if !wantIDs[h.Chunk.ID] {
			t.Fatalf("意外保留 %s", h.Chunk.ID)
		}
	}
}

// TestSearchFilteredNarrowsCandidatePool 时间谓词把全量候选收窄到窗口内。
func TestSearchFilteredNarrowsCandidatePool(t *testing.T) {
	ix := NewIndex(dateChunks())
	all := ix.Search("经营数据", 100)
	if len(all) != 6 {
		t.Fatalf("无过滤应召回全部 6 块，实得 %d", len(all))
	}
	keep7 := func(c model.Chunk) bool {
		// 近七天正确窗口 [2026-11-27, 2026-12-04)：夹具中只有 12-01、12-03。
		return c.ID == "rec-2026-12-01#0" || c.ID == "rec-2026-12-03#0"
	}
	got := ix.SearchFiltered("近七天经营数据", 100, keep7)
	if len(got) != 2 {
		t.Fatalf("近七天过滤后应剩 2 块，实得 %d", len(got))
	}
}
