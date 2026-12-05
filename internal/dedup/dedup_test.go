package dedup

import (
	"fmt"
	"math"
	"testing"

	"goagent/internal/model"
	"goagent/internal/retrieve"
)

// metaByChunk 是一组检索结果携带的元数据表，键为块 ID。
type metaByChunk map[string]Meta

func (m metaByChunk) of(h model.Hit) Meta { return m[h.Chunk.ID] }

// group 是一组按版本数构造的公告文档。
type group struct {
	name     string
	hits     []model.Hit
	meta     metaByChunk
	versions map[int]int // 版本数 -> 来源数（人工标注的来源结构）
	N, G     int         // 文档数、来源数
	Dup      int         // 人工标注重复条数 = Σ(v_i-1) = N-G
}

func (g group) rate() float64 { return float64(g.Dup) / float64(g.N) }

// buildGroup 构造 twoSrc 个来源各 2 版、fiveSrc 个来源各 5 版的文档。
// 同源各版的 doc_id/url 基址/标题相同；正文随版本修订而变；发布时间随版本递增。
// 旧版正文多放查询词，使“按时间排序”与“按相关度排序”在版本层面冲突。
func buildGroup(name string, twoSrc, fiveSrc int) group {
	g := group{name: name, meta: metaByChunk{}, versions: map[int]int{}}
	t := int64(0)
	s := 0
	add := func(src, v, total int) {
		t += 1000
		id := fmt.Sprintf("s%02d#v%d", src, v)
		body := fmt.Sprintf("第%d号公告 第%d版，共%d版。费率由 3.5%% 调整为 %d.0%%。", src, v, total, 4+v)
		if v != total-1 {
			body += "费率 费率 费率。"
		}
		h := model.Hit{
			Chunk:     model.Chunk{ID: id, DocID: fmt.Sprintf("ann-%02d", src), Text: body},
			Published: t,
		}
		g.hits = append(g.hits, h)
		g.meta[id] = Meta{
			DocID:     fmt.Sprintf("ann-%02d", src),
			URL:       fmt.Sprintf("https://news.test/notice/%02d/?utm_source=edition-%d", src, v),
			Title:     fmt.Sprintf("关于第%d号公告", src),
			Text:      body,
			Published: t,
		}
	}
	for i := 0; i < twoSrc; i++ {
		g.versions[2]++
		for v := 0; v < 2; v++ {
			add(s, v, 2)
		}
		s++
	}
	for i := 0; i < fiveSrc; i++ {
		g.versions[5]++
		for v := 0; v < 5; v++ {
			add(s, v, 5)
		}
		s++
	}
	g.N, g.G = len(g.hits), twoSrc+fiveSrc
	g.Dup = g.N - g.G
	return g
}

// fourGroups 是四组各 100 篇文档，版本数取 2 与 5 的四种配比。
func fourGroups() []group {
	return []group{
		buildGroup("全二版", 50, 0),
		buildGroup("全五版", 0, 20),
		buildGroup("二五混合·偏二版", 30, 8),
		buildGroup("二五混合·偏五版", 10, 16),
	}
}

func ids(hs []model.Hit) []string {
	out := make([]string, len(hs))
	for i, h := range hs {
		out[i] = h.Chunk.ID
	}
	return out
}

// TestThreeVersionAnnouncement 复现原始问题：同一公告三版按 BM25 排序，
// 最新版被挤到第三；按时间倒序后最新在前；叠加去重后只留最新一行。
func TestThreeVersionAnnouncement(t *testing.T) {
	cs := []model.Chunk{
		{ID: "ann#v1", DocID: "ann-1", Text: "费率调整第一版：原费率 3.5%。费率 费率 费率。"},
		{ID: "ann#v2", DocID: "ann-1", Text: "费率调整第二版：费率由 3.5% 调整为 4.1%。费率 费率。"},
		{ID: "ann#v3", DocID: "ann-1", Text: "费率调整补充说明：以最新发布为准。"},
	}
	m := metaByChunk{
		"ann#v1": {DocID: "ann-1", Published: 100},
		"ann#v2": {DocID: "ann-1", Published: 200},
		"ann#v3": {DocID: "ann-1", Published: 300},
	}
	ix := retrieve.NewIndex(cs)
	hits := ix.Search("费率", 3)
	if len(hits) != 3 {
		t.Fatalf("应召回三版，实为 %d", len(hits))
	}
	if last := hits[len(hits)-1].Chunk.ID; last != "ann#v3" {
		t.Fatalf("前提不成立：最新版应被 BM25 挤到第三，实为 %s，顺序 %v", last, ids(hits))
	}
	t.Logf("BM25 顺序：%v（最新版在第三）", ids(hits))

	byTime := ByTimeDesc(hits, m.of)
	if byTime[0].Chunk.ID != "ann#v3" {
		t.Fatalf("时间倒序首位=%s want ann#v3", byTime[0].Chunk.ID)
	}
	t.Logf("时间倒序：%v", ids(byTime))

	kept, dropped := OverlapTimeAndDedup(hits, m.of)
	if len(kept) != 1 || kept[0].Chunk.ID != "ann#v3" || dropped != 2 {
		t.Fatalf("去重后应只剩最新版：kept=%v dropped=%d", ids(kept), dropped)
	}
	t.Logf("时倒序+去重：%v，丢弃历史版本 %d 条", ids(kept), dropped)
}

// TestTimeOrderKeepsVersions 证明仅按时间排序不会消重：
// 同源文档必然整组出现，重复条数 = N-G = Σ(v_i-1)，重复率 = (N-G)/N。
// 该比例恰等于“每源首版之外那部分文档”的占比（本测试的“多版本文档占比”定义）。
// 若把“多版本文档占比”理解成“来自多版本来源的全部文档”，它会是 100%，
// 与实际重复率的偏差恒为 G/N（即来源数占文档数之比）。
func TestTimeOrderKeepsVersions(t *testing.T) {
	for _, g := range fourGroups() {
		if g.N != 100 {
			t.Fatalf("%s 文档数=%d want 100", g.name, g.N)
		}
		ordered := ByTimeDesc(g.hits, g.meta.of)
		st := Measure(ordered, g.meta.of)
		if st.N != 100 || st.G != g.G || st.Dup != g.Dup {
			t.Fatalf("%s：N/G/Dup=%d/%d/%d want 100/%d/%d", g.name, st.N, st.G, st.Dup, g.G, g.Dup)
		}
		if got := st.Rate(); got != g.rate() {
			t.Fatalf("%s：重复率=%v want %v", g.name, got, g.rate())
		}
		// 重复率 = 额外版本条数 / N，其中额外版本数按人工标注的版本数算。
		extraDocs := 0
		for v, srcs := range g.versions {
			extraDocs += (v - 1) * srcs
		}
		wantRate := float64(extraDocs) / float64(g.N)
		if st.Rate() != wantRate {
			t.Fatalf("%s：重复率=%v 与额外版本占比=%v 不等", g.name, st.Rate(), wantRate)
		}
		// 对照口径：来自多版本来源的全部文档占比（本组全部来源≥2 版，即 100%）。
		multiSourceDocs := g.N
		naiveShare := float64(multiSourceDocs) / float64(g.N)
		devPP := (naiveShare - st.Rate()) * 100
		if want := float64(g.G) * 100 / float64(g.N); math.Abs(devPP-want) > 1e-9 {
			t.Fatalf("%s：占比偏差=%v 应等于 G/N=%v", g.name, devPP, want)
		}
		t.Logf("%s：版本数=%v N=%d G=%d 标注重复=%d 重复率=%.1f%% 多版本文档占比(额外版本)=%.1f%% "+
			"多版本来源文档占比=%.1f%% 占比偏差=%.1fpp",
			g.name, g.versions, g.N, g.G, g.Dup, st.Rate()*100, wantRate*100, naiveShare*100, devPP)
	}
}

// TestLatestBySourceDedups 证明按来源去重只留最新即可消重，代价是丢弃历史版本。
func TestLatestBySourceDedups(t *testing.T) {
	for _, g := range fourGroups() {
		ordered := ByTimeDesc(g.hits, g.meta.of)
		kept, dropped := OverlapTimeAndDedup(g.hits, g.meta.of)
		if len(kept) != g.G || dropped != g.Dup {
			t.Fatalf("%s：保留=%d 丢弃=%d want %d/%d", g.name, len(kept), dropped, g.G, g.Dup)
		}
		if st := Measure(kept, g.meta.of); st.Dup != 0 {
			t.Fatalf("%s：去重后仍有 %d 条重复", g.name, st.Dup)
		}
		latest := map[string]int64{}
		for _, h := range ordered {
			m := g.meta.of(h)
			if m.Published > latest[SourceKey(m)] {
				latest[SourceKey(m)] = m.Published
			}
		}
		for _, h := range kept {
			m := g.meta.of(h)
			if m.Published != latest[SourceKey(m)] {
				t.Fatalf("%s：保留了非最新版 %s@%d", g.name, h.Chunk.ID, m.Published)
			}
		}
		// 信息代价：被丢弃历史版本占正文总字数的比例。
		keptIDs := map[string]bool{}
		for _, h := range kept {
			keptIDs[h.Chunk.ID] = true
		}
		lossRunes, totalRunes := 0, 0
		for _, h := range g.hits {
			n := len([]rune(h.Chunk.Text))
			totalRunes += n
			if !keptIDs[h.Chunk.ID] {
				lossRunes += n
			}
		}
		t.Logf("%s：去重后 %d 条（消重 %d），保留字数 %.1f%%，丢弃历史版本正文 %.1f%%",
			g.name, len(kept), dropped, float64(totalRunes-lossRunes)/float64(totalRunes)*100, float64(lossRunes)/float64(totalRunes)*100)
	}
}

// TestKeySetSize 证明去重键集合的大小等于可识别的同源标识数，并逐一验证每个键可识别。
func TestKeySetSize(t *testing.T) {
	if len(Key) != 4 {
		t.Fatalf("键集合=%v，大小=%d，应为 4 个可识别标识", Key, len(Key))
	}
	cases := []struct {
		name string
		a, b Meta
		want string
	}{
		{"doc_id", Meta{DocID: "ann-1"}, Meta{DocID: "ann-1"}, "doc_id:ann-1"},
		{"url 去跟踪参数", Meta{URL: "https://x.test/a?utm_source=wx"}, Meta{URL: "https://x.test/a/#top"}, "url:https://x.test/a"},
		{"title 归一化", Meta{Title: "关于  计费"}, Meta{Title: "关于 计费 "}, "title:关于 计费"},
		{"hash 去标点空白", Meta{Text: "计费，按租户。"}, Meta{Text: "计费按租户"}, "hash:计费按租户"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SourceKey(tc.a); got != tc.want {
				t.Fatalf("键=%q want=%q", got, tc.want)
			}
			if SourceKey(tc.a) != SourceKey(tc.b) {
				t.Fatalf("同源文档应得同键：%q vs %q", SourceKey(tc.a), SourceKey(tc.b))
			}
		})
	}
	if got := SourceKey(Meta{}); got != "" {
		t.Fatalf("空元数据应返回空键，实为 %q", got)
	}
}

// TestKeyComparison 把四组文档逐键去重，与人工标注（按版本数得到的重复条数）比对。
// 去重后仍有重复的行必须写出版本数、键、残留条数与占比偏差。
// 占比偏差 := 残留重复率 − 标注重复率（pp），另给出未消占比 := 残留/标注。
func TestKeyComparison(t *testing.T) {
	annotationOK := 0
	for _, g := range fourGroups() {
		ordered := ByTimeDesc(g.hits, g.meta.of)
		for _, key := range Key {
			kept, dropped := DedupByKey(ordered, key, g.meta.of)
			st := Measure(kept, g.meta.of)
			if st.Dup != 0 {
				devPP := (st.Rate() - g.rate()) * 100
				unremoved := float64(st.Dup) / float64(g.Dup) * 100
				t.Logf("仍重复：组=%s 版本数=%v 键=%s 标注=%d 残留=%d 残留率=%.1f%% 标注率=%.1f%% 占比偏差=%+.1fpp 未消占比=%.1f%%",
					g.name, g.versions, key, g.Dup, st.Dup, st.Rate()*100, g.rate()*100, devPP, unremoved)
				continue
			}
			if dropped != g.Dup {
				t.Fatalf("%s/%s：消重=%d 残留=0 但与标注重复=%d 不符", g.name, key, dropped, g.Dup)
			}
			annotationOK++
			t.Logf("已消重：组=%s 版本数=%v 键=%s 标注=%d 残留=0", g.name, g.versions, key, g.Dup)
		}
	}
	t.Logf("共 %d/16 个（组·键）组合达到人工标注重复条数；未达标的组合均为 hash 键", annotationOK)
}

// TestHashBlindToRevisions 精确证明：正文随版本改写时 hash 键识别不出同源，
// 残留重复恰为全部标注重复，占比偏差等于标注重复率（未消占比 100%）。
func TestHashBlindToRevisions(t *testing.T) {
	for _, g := range fourGroups() {
		ordered := ByTimeDesc(g.hits, g.meta.of)
		kept, dropped := DedupByKey(ordered, "hash", g.meta.of)
		st := Measure(kept, g.meta.of)
		if dropped != 0 || st.Dup != g.Dup {
			t.Fatalf("%s：hash 消重=%d 残留=%d want 0/%d", g.name, dropped, st.Dup, g.Dup)
		}
		devPP := (st.Rate() - g.rate()) * 100
		if devPP != 0 {
			t.Fatalf("%s：残留率与标注率偏差=%+.1fpp，应完全等于标注重复率", g.name, devPP)
		}
		t.Logf("hash 失明：组=%s 版本数=%v 键=hash 标注=%d 残留=%d 残留率=%.1f%% 占比偏差=%+.1fpp 未消占比=100.0%%",
			g.name, g.versions, g.Dup, st.Dup, st.Rate()*100, devPP)
	}
}

// TestUnkeyedDocsSurvive 证明无法识别来源的文档被保留，避免误删。
func TestUnkeyedDocsSurvive(t *testing.T) {
	in := []model.Hit{
		{Chunk: model.Chunk{ID: "a", DocID: "ann-1"}, Published: 1},
		{Chunk: model.Chunk{ID: "loose"}, Published: 2},
		{Chunk: model.Chunk{ID: "b", DocID: "ann-1"}, Published: 3},
	}
	m := metaByChunk{
		"a": {DocID: "ann-1", Text: "正文", Published: 1},
		"b": {DocID: "ann-1", Text: "正文", Published: 3},
	}
	kept, dropped := OverlapTimeAndDedup(in, m.of)
	if len(kept) != 2 || dropped != 1 {
		t.Fatalf("kept=%d dropped=%d want 2/1", len(kept), dropped)
	}
	if kept[1].Chunk.ID != "loose" {
		t.Fatalf("无键文档保留后已过 b(3) 与 a(1)，应排在第二，实为 %v", ids(kept))
	}
}
