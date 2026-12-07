package timeidx

import (
	"fmt"
	"testing"

	"goagent/internal/model"
)

func TestBuildRejectsMissingPublished(t *testing.T) {
	_, err := Build([]model.Chunk{{ID: "x", DocID: "d", Text: "abc"}})
	if err == nil {
		t.Fatal("缺 Published 应拒绝入库")
	}
}

func TestMonthKeyAndBounds(t *testing.T) {
	from, to := MonthBounds(202502)
	if to-from != 28*86400 {
		t.Fatalf("2025-02 应为 28 天，实为 %d 秒", to-from)
	}
	if MonthKey(from) != 202502 || MonthKey(to) != 202503 {
		t.Fatalf("边界归属错误：%d %d", MonthKey(from), MonthKey(to))
	}
	from, to = MonthBounds(202412)
	if to-from != 31*86400 {
		t.Fatalf("跨年 12 月天数错：%d", to-from)
	}
}

func TestShardSelection(t *testing.T) {
	base, _ := MonthBounds(202502)
	chunks := []model.Chunk{
		{ID: "a", DocID: "d", Text: "检索", Published: base + 10},
		{ID: "b", DocID: "d", Text: "检索", Published: base + 40*86400},
		{ID: "c", DocID: "d", Text: "检索", Published: base + 70*86400},
	}
	ix, err := Build(chunks)
	if err != nil {
		t.Fatal(err)
	}
	// 2 月 1 日到 3 月 1 日：只应选 2 月片
	r := model.TimeRange{From: base, To: base + 28*86400}
	if got := ix.SelectShards(r); len(got) != 1 || got[0] != 202502 {
		t.Fatalf("选片错误：%v", got)
	}
	// 跨 2–3 月：两片
	if got := ix.SelectShards(model.TimeRange{From: base, To: base + 40*86400}); len(got) != 2 {
		t.Fatalf("跨月应选两片：%v", got)
	}
}

func TestSearchStaysInRange(t *testing.T) {
	base, _ := MonthBounds(202501)
	var chunks []model.Chunk
	for i := 0; i < 6; i++ {
		chunks = append(chunks, model.Chunk{ID: fmt.Sprintf("c%d", i), DocID: "d",
			Text: "计费 配置 检索", Published: base + int64(i*30*86400)})
	}
	ix, err := Build(chunks)
	if err != nil {
		t.Fatal(err)
	}
	r := model.TimeRange{From: base + 30*86400, To: base + 90*86400}
	hits := ix.Search("计费", 3, r)
	if len(hits) == 0 {
		t.Fatal("区间内应有命中")
	}
	for _, h := range hits {
		if !r.Contains(h.Chunk.Published) {
			t.Fatalf("越界命中：%s published=%d", h.Chunk.ID, h.Chunk.Published)
		}
	}
}

func TestSearchMatchesWholeIndexInRange(t *testing.T) {
	// 索引层过滤与全量打分+区间清洗，在区间内的结果集合必须一致。
	base, _ := MonthBounds(202501)
	var chunks []model.Chunk
	for i := 0; i < 12; i++ {
		chunks = append(chunks, model.Chunk{ID: fmt.Sprintf("c%02d", i), DocID: "d",
			Text: fmt.Sprintf("计费 规则 %d 检索", i%3), Published: base + int64(i*20*86400)})
	}
	ix, err := Build(chunks)
	if err != nil {
		t.Fatal(err)
	}
	wholeHits := ix.whole.Search("计费", 12)
	r := model.TimeRange{From: base + 20*86400, To: base + 100*86400}
	want := map[string]bool{}
	for _, h := range wholeHits {
		if r.Contains(h.Chunk.Published) {
			want[h.Chunk.ID] = true
		}
	}
	got := map[string]bool{}
	for _, h := range ix.Search("计费", 12, r) {
		got[h.Chunk.ID] = true
	}
	if len(want) != len(got) {
		t.Fatalf("集合不同：whole=%v shard=%v", want, got)
	}
	for id := range want {
		if !got[id] {
			t.Fatalf("缺块 %s", id)
		}
	}
}

func TestStoreRebuildIsMonthScoped(t *testing.T) {
	base, _ := MonthBounds(202501)
	var chunks []model.Chunk
	for i := 0; i < 6; i++ {
		chunks = append(chunks, model.Chunk{ID: fmt.Sprintf("c%d", i), DocID: "d",
			Text: "检索", Published: base + int64(i*30*86400)})
	}
	st, err := NewStore(chunks)
	if err != nil {
		t.Fatal(err)
	}
	m := MonthKey(base)
	before := st.Version(m + 1)
	next := chunks[:2]
	next[0].ID, next[1].ID = "n0", "n1"
	if _, err := st.RebuildMonths([]int{m}, next); err != nil {
		t.Fatal(err)
	}
	if st.Version(m) != 1 {
		t.Fatalf("目标月份版本应为 1，实为 %d", st.Version(m))
	}
	if st.Version(m+1) != before {
		t.Fatalf("非目标月份版本被改动")
	}
	if st.Locks() != 1 || st.Rebuilds() != 1 {
		t.Fatalf("锁量/批次计数错：%d %d", st.Locks(), st.Rebuilds())
	}
}

func TestRebuildRejectsEmptyMonth(t *testing.T) {
	base, _ := MonthBounds(202501)
	st, err := NewStore([]model.Chunk{{ID: "c", DocID: "d", Text: "检索", Published: base}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RebuildMonths([]int{202406}, nil); err == nil {
		t.Fatal("无新块应报错")
	}
}

func TestRebuildStatsMatchFreshBuild(t *testing.T) {
	base, _ := MonthBounds(202501)
	var chunks []model.Chunk
	for i := 0; i < 9; i++ {
		chunks = append(chunks, model.Chunk{ID: fmt.Sprintf("c%d", i), DocID: "d",
			Text: fmt.Sprintf("计费 规则 %d 检索 日志", i%3), Published: base + int64(i*25*86400)})
	}
	st, err := NewStore(chunks)
	if err != nil {
		t.Fatal(err)
	}
	m := MonthKey(base)
	// 当月新块比旧块多一个词，avgLen/df 都应随之变化。
	fresh := []model.Chunk{
		{ID: "n0", DocID: "d", Text: "计费 规则 检索 日志 回填", Published: base + 86400},
		{ID: "n1", DocID: "d", Text: "计费 配额 日志", Published: base + 86400},
	}
	if _, err := st.RebuildMonths([]int{m}, fresh); err != nil {
		t.Fatal(err)
	}
	// 用 Store 当前块重新 Build，统计量必须与增量维护结果一致。
	var all []model.Chunk
	for _, ch := range st.Index().Chunks() {
		all = append(all, ch)
	}
	rebuild, err := Build(all)
	if err != nil {
		t.Fatal(err)
	}
	got, want := st.Index().Stats(), rebuild.Stats()
	if got.N != want.N {
		t.Fatalf("N 不一致：%d vs %d", got.N, want.N)
	}
	if got.AvgLen != want.AvgLen {
		t.Fatalf("AvgLen 不一致：%v vs %v", got.AvgLen, want.AvgLen)
	}
	if len(got.DF) != len(want.DF) {
		t.Fatalf("DF 词数不一致：%d vs %d", len(got.DF), len(want.DF))
	}
	for k, v := range want.DF {
		if got.DF[k] != v {
			t.Fatalf("DF[%s] 不一致：%d vs %d", k, got.DF[k], v)
		}
	}
}
