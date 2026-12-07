package timelab

import (
	"testing"

	"goagent/internal/retrieve"
	"goagent/internal/timeidx"
)

func TestDeterministic(t *testing.T) {
	c1 := BuildCorpus(DefaultConfig())
	c2 := BuildCorpus(DefaultConfig())
	if len(c1.Chunks) != len(c2.Chunks) || len(c1.Questions) != len(c2.Questions) {
		t.Fatalf("两次构造不一致：%d/%d", len(c1.Chunks), len(c2.Chunks))
	}
	for i := range c1.Chunks {
		if c1.Chunks[i].Published != c2.Chunks[i].Published || c1.Chunks[i].Text != c2.Chunks[i].Text {
			t.Fatalf("块 %d 不一致", i)
		}
	}
}

func TestEveryChunkHasTime(t *testing.T) {
	c := BuildCorpus(DefaultConfig())
	for _, ch := range c.Chunks {
		if ch.Published == 0 {
			t.Fatalf("块 %s 缺时间", ch.ID)
		}
	}
}

func TestQuestionRangesCoverCorpus(t *testing.T) {
	c := BuildCorpus(DefaultConfig())
	for _, q := range c.Questions {
		if q.Range.Empty() || q.Range.From >= q.Range.To {
			t.Fatalf("问句区间非法：%+v", q)
		}
		if q.Want == "" && q.Kind != KindFuture {
			t.Fatalf("问句缺期望值：%+v", q)
		}
	}
}

func TestNoTimeOverflowPostFilterClean(t *testing.T) {
	cfg := DefaultConfig()
	c := BuildCorpus(cfg)
	whole := retrieve.NewIndex(c.Chunks)
	base := Evaluate(c, &NoTime{Index: whole, Cfg: cfg})
	post := Evaluate(c, &PostFilter{Index: whole, Cfg: cfg})
	if base.Overflow == 0 {
		t.Fatal("无时间基线应出现越界召回")
	}
	if post.Overflow != 0 {
		t.Fatalf("事后过滤（大池）不应有越界：%d", post.Overflow)
	}
	if base.Top1Overflow == 0 {
		t.Fatal("无时间基线应有首位越界引用")
	}
	if base.Acc >= post.Acc {
		t.Fatalf("无时间基线精度不应高于事后过滤：%.4f vs %.4f", base.Acc, post.Acc)
	}
	if base.Top1Ratio <= 0.30 {
		t.Fatalf("基线首位越界占比过低，实验口径失效：%.4f", base.Top1Ratio)
	}
}

func TestNarrowPoolStarvesCoverage(t *testing.T) {
	cfg := DefaultConfig()
	c := BuildCorpus(cfg)
	whole := retrieve.NewIndex(c.Chunks)
	narrow := Evaluate(c, &PostFilter{Index: whole, Cfg: cfg, Pool: 10})
	wide := Evaluate(c, &PostFilter{Index: whole, Cfg: cfg})
	if narrow.Empty == 0 {
		t.Fatal("窄池事后过滤应出现空召回")
	}
	if narrow.Coverage >= wide.Coverage {
		t.Fatalf("窄池覆盖率不应不低于宽池：%d vs %d", narrow.Coverage, wide.Coverage)
	}
}

func TestIndexFilterMatchesPostFilterInRange(t *testing.T) {
	cfg := DefaultConfig()
	c := BuildCorpus(cfg)
	whole := retrieve.NewIndex(c.Chunks)
	ti, err := timeidx.Build(c.Chunks)
	if err != nil {
		t.Fatal(err)
	}
	post := Evaluate(c, &PostFilter{Index: whole, Cfg: cfg})
	idx := Evaluate(c, &IndexFilter{Index: ti, Cfg: cfg})
	if post.Overflow != 0 || idx.Overflow != 0 {
		t.Fatalf("两条过滤管线都不应有越界：%d %d", post.Overflow, idx.Overflow)
	}
	if idx.InRange != post.InRange {
		t.Fatalf("区间内结果数应一致：%d vs %d", idx.InRange, post.InRange)
	}
	if idx.Scanned >= post.Scanned {
		t.Fatalf("索引层过滤参与打分的块数应少于全量：%d vs %d", idx.Scanned, post.Scanned)
	}
}

func TestSizesAndRebuild(t *testing.T) {
	c := BuildCorpus(DefaultConfig())
	s := Sizes(c)
	if s.WithTime <= s.Baseline {
		t.Fatal("带时间字段索引应更大")
	}
	if s.PublishedBytes != int64(8*len(c.Chunks)) {
		t.Fatalf("字段增量应为每块 8B：%d", s.PublishedBytes)
	}
	// 时间目录与分片头之外，带时间的大索引应恰好等于 baseline+字段增量。
	if s.Delta != s.PublishedBytes {
		t.Fatalf("大索引增量应只来自字段：delta=%d", s.Delta)
	}
	r := Rebuild(c)
	if r.ShardedLocks >= r.FullScanLocks {
		t.Fatalf("分片锁量应小于全量：%d vs %d", r.ShardedLocks, r.FullScanLocks)
	}
	if r.ShardedBytes >= r.FullBytes {
		t.Fatalf("分片重写字节应小于全量：%d vs %d", r.ShardedBytes, r.FullBytes)
	}
}
