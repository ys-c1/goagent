package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"goagent/internal/retrieve"
	"goagent/internal/timeidx"
	"goagent/internal/timelab"
)

func main() {
	cfg := timelab.DefaultConfig()
	out := flag.String("out", "", "输出目录（写 JSON）")
	seed := flag.Int64("seed", cfg.Seed, "主种子")
	flagSeed := seed
	months := flag.Int("months", cfg.Months, "覆盖月数")
	questions := flag.Int("questions", cfg.Questions, "问句数")
	pool := flag.Int("pool", cfg.PostPool, "事后过滤候选池")
	topk := flag.Int("topk", cfg.TopK, "最终引用条数")
	next := flag.Int("next", cfg.NextMonthPct, "未来问句占比%")
	implicit := flag.Int("implicit", cfg.ImplicitPct, "隐式问句占比%")
	vague := flag.Int("vague", cfg.VaguePct, "模糊问句占比%")
	change := flag.Int("change", cfg.ChangePct, "跨月变化问句占比%")
	flag.Parse()
	cfg.Seed, cfg.Months, cfg.Questions, cfg.PostPool, cfg.TopK = *seed, *months, *questions, *pool, *topk
	cfg.NextMonthPct, cfg.ImplicitPct, cfg.VaguePct, cfg.ChangePct = *next, *implicit, *vague, *change

	c := timelab.BuildCorpus(cfg)
	whole := retrieve.NewIndex(c.Chunks)
	ti, err := timeidx.Build(c.Chunks)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	base := timelab.Evaluate(c, &timelab.NoTime{Index: whole, Cfg: cfg})
	post := timelab.Evaluate(c, &timelab.PostFilter{Index: whole, Cfg: cfg})
	idx := timelab.Evaluate(c, &timelab.IndexFilter{Index: ti, Cfg: cfg})
	post10 := timelab.Evaluate(c, &timelab.PostFilter{Index: whole, Cfg: cfg, Pool: 10})
	sizes := timelab.Sizes(c)
	reb := timelab.Rebuild(c)
	rebSweep := timelab.RebuildPerMonth(c)
	proj := timelab.ProjectAt(c, 10000000)
	gran := timelab.Granularities(c)
	mix := mixSweep(*flagSeed, cfg)
	st, _ := timeidx.NewStore(c.Chunks)
	monthsSorted := timelab.Months(c)
	for _, m := range monthsSorted {
		if _, err := st.RebuildMonths([]int{m}, timelab.ChunksOfMonth(c, m)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	fmt.Printf("seed=%d months=%d docs=%d chunks=%d questions=%d topK=%d pool=%d shards=%d\n",
		cfg.Seed, cfg.Months, len(c.Docs), len(c.Chunks), len(c.Questions), cfg.TopK, cfg.PostPool, ti.Shards())
	for _, m := range []timelab.Metrics{base, post, post10, idx} {
		fmt.Printf("%-12s ans=%6.2f%% (%3d/%3d) prec=%6.2f%% overflow=%6.2f%% (%4d/%4d) top1out=%6.2f%% cov=%6.2f%% empty=%2d scanned=%d\n",
			m.Name, m.Acc*100, m.Answer, m.Questions, m.Precision*100, m.OverflowRatio*100, m.Overflow, m.Returned,
			m.Top1Ratio*100, m.CovRate*100, m.Empty, m.Scanned)
	}
	for _, m := range []timelab.Metrics{base, post, idx} {
		fmt.Printf("  %-12s pos1=%d/%d (%.2f%%) pos2=%d/%d (%.2f%%) pos3=%d/%d (%.2f%%)\n", m.Name,
			m.PerSlotOverflow[0], m.PerSlotReturned[0], pct(m.PerSlotOverflow[0], m.PerSlotReturned[0]),
			m.PerSlotOverflow[1], m.PerSlotReturned[1], pct(m.PerSlotOverflow[1], m.PerSlotReturned[1]),
			m.PerSlotOverflow[2], m.PerSlotReturned[2], pct(m.PerSlotOverflow[2], m.PerSlotReturned[2]))
	}
	for _, m := range []timelab.Metrics{base, post, idx} {
		var parts []string
		for _, k := range []timelab.QuestionKind{timelab.KindExplicit, timelab.KindVague, timelab.KindImplicit, timelab.KindFuture, timelab.KindChange} {
			km := m.ByKind[k]
			parts = append(parts, fmt.Sprintf("%s n=%d acc=%.2f%% prec=%.2f%% of=%d/%d",
				k, km.Questions, km.Acc*100, km.Precision*100, km.Overflow, km.Returned))
		}
		fmt.Printf("  %-12s %s\n", m.Name, strings.Join(parts, " | "))
	}
	fmt.Printf("size baseline=%d withTime=%d (%+d, %.2f%%) sharded/sharedVocab=%d (%+d, %.2f%%) sharded/localVocab=%d (%+d, %.2f%%) publishedField=%dB\n",
		sizes.Baseline, sizes.WithTime, sizes.Delta, sizes.DeltaRatio*100,
		sizes.Sharded, sizes.ShardDelta, sizes.ShardRatio*100,
		sizes.ShardedLocal, sizes.LocalDelta, sizes.LocalRatio*100, sizes.PublishedBytes)
	fmt.Printf("rebuild full: blocks=%d bytes=%d | sharded: blocks=%d bytes=%d (max month), shards=%d\n",
		reb.FullScanLocks, reb.FullBytes, reb.ShardedLocks, reb.ShardedBytes, reb.ShardCount)
	fmt.Printf("24-month roll: locks=%d rewritten=%dB (full=%dB, %.2f%% of one full rewrite) changedStatsRows=%d\n",
		st.Locks(), st.RewrittenBytes(), reb.FullBytes, float64(st.RewrittenBytes())/float64(reb.FullBytes)*100, st.StatsRows())
	fmt.Printf("rebuild per-month: month blocks/bytes ... min=%.2f%% max=%.2f%% of full bytes\n",
		*minPct(rebSweep)*100, *maxPct(rebSweep)*100)
	fmt.Println("granularity | shards | maxBlocks | maxBytes | % of full")
	fmt.Println("mix sweep | implicit% | pos1 overflow | block overflow | no-time acc")
	for _, m := range mix {
		fmt.Printf("           | %8d%% | %11.2f%% | %12.2f%% | %.2f%%\n", m.ImplicitPct, m.Top1Ratio*100, m.BlockRatio*100, m.Accuracy*100)
	}
	for _, g := range gran {
		fmt.Printf("%-12s | %6d | %9d | %8d | %.2f%%\n", g.Label, g.Shards, g.MaxBlocks, g.MaxBytes, g.Fraction*100)
	}
	example(c, whole, ti)

	fmt.Printf("project 1e7 blocks: baseline=%.1fMB withTime=%.1fMB (+%.1fMB) sharded=%.1fMB | single-month rewrite=%.1fMB = %.2f%% of full\n",
		float64(proj.BaselineBytes)/1e6, float64(proj.WithTimeBytes)/1e6, float64(proj.PublishedBytes)/1e6,
		float64(proj.ShardedBytes)/1e6, float64(proj.ShardRebuildBytes)/1e6, proj.ShardFraction*100)

	if *out != "" {
		if err := write(*out, cfg, c, ti, []timelab.Metrics{base, post, post10, idx}, sizes, reb, rebSweep, st, mix); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

// example 打印一条"上月"问句在三条管线下的引用，展示混入旧值的样子。
func example(c *timelab.Corpus, whole *retrieve.Index, ti *timeidx.Index) {
	var q timelab.Question
	found := false
	for _, cand := range c.Questions {
		if cand.Kind == timelab.KindImplicit {
			q, found = cand, true
			break
		}
	}
	if !found {
		return
	}
	from, to := q.Range.From, q.Range.To
	fmt.Printf("example q=%q range=[%s,%s) want=%s\n", q.Text, day(from), day(to), q.Want)
	for _, p := range []timelab.Pipeline{
		&timelab.NoTime{Index: whole, Cfg: c.Cfg},
		&timelab.PostFilter{Index: whole, Cfg: c.Cfg},
		&timelab.IndexFilter{Index: ti, Cfg: c.Cfg},
	} {
		hits := p.Search(q)
		fmt.Printf("  %-12s", p.Name())
		for _, h := range hits {
			fmt.Printf(" %s@%s", h.Chunk.ID, day(h.Chunk.Published))
		}
		fmt.Println()
	}
}

func day(ts int64) string {
	return time.Unix(ts, 0).UTC().Format("2006-01-02")
}

// mixSweep 扫描隐式问句占比，给出"首位越界占比"的区间，
// 便于与现场口径（三成九）对账：现场语料里"上月"类问句占比更高。
type MixRow struct {
	NextPct     int     `json:"next_pct"`
	ImplicitPct int     `json:"implicit_pct"`
	VaguePct    int     `json:"vague_pct"`
	ChangePct   int     `json:"change_pct"`
	ExplicitPct int     `json:"explicit_pct"`
	Top1Ratio   float64 `json:"top1_ratio"`
	BlockRatio  float64 `json:"block_overflow_ratio"`
	Accuracy    float64 `json:"accuracy"`
}

func mixSweep(seed int64, base timelab.Config) []MixRow {
	var out []MixRow
	// 固定 next=10、vague=20、change=20（与主表同构），只扫隐式问句占比；
	// explicit 是余量，随隐式占比上升而收缩。
	for _, im := range []int{20, 22, 24, 26, 28, 32} {
		cfg := base
		cfg.Seed, cfg.NextMonthPct, cfg.ImplicitPct = seed, 10, im
		cfg.VaguePct, cfg.ChangePct = 20, 20
		c := timelab.BuildCorpus(cfg)
		whole := retrieve.NewIndex(c.Chunks)
		no := timelab.Evaluate(c, &timelab.NoTime{Index: whole, Cfg: cfg})
		out = append(out, MixRow{NextPct: 10, ImplicitPct: im, VaguePct: cfg.VaguePct, ChangePct: cfg.ChangePct,
			ExplicitPct: 100 - 10 - im - 20 - 20,
			Top1Ratio:   no.Top1Ratio, BlockRatio: no.OverflowRatio, Accuracy: no.Acc})
	}
	return out
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b) * 100
}

func minPct(rs []timelab.PerMonth) *float64 {
	lo := 1.0
	for _, r := range rs {
		if r.Fraction < lo {
			lo = r.Fraction
		}
	}
	return &lo
}
func maxPct(rs []timelab.PerMonth) *float64 {
	hi := 0.0
	for _, r := range rs {
		if r.Fraction > hi {
			hi = r.Fraction
		}
	}
	return &hi
}

func write(dir string, cfg timelab.Config, c *timelab.Corpus, ti *timeidx.Index, ms []timelab.Metrics, s timelab.SizeReport, r timelab.RebuildReport, sweep []timelab.PerMonth, st *timeidx.Store, mix []MixRow) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	type out struct {
		Config        timelab.Config        `json:"config"`
		Months        []int                 `json:"months"`
		Metrics       []timelab.Metrics     `json:"metrics"`
		Sizes         timelab.SizeReport    `json:"sizes"`
		Rebuild       timelab.RebuildReport `json:"rebuild"`
		Sweep         []timelab.PerMonth    `json:"sweep"`
		RollLocks     int                   `json:"roll_locks"`
		RollRewritten int64                 `json:"roll_rewritten_bytes"`
		RollRows      int                   `json:"roll_stats_rows"`
		Project1e7    timelab.Projected     `json:"project_1e7"`
		Granularity   []timelab.Granularity `json:"granularity"`
		MixSweep      []MixRow              `json:"mix_sweep"`
	}
	o := out{cfg, ti.Months(), ms, s, r, sweep, st.Locks(), st.RewrittenBytes(), st.StatsRows(), timelab.ProjectAt(c, 10000000), timelab.Granularities(c), mix}
	b, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "summary.json"), b, 0o644); err != nil {
		return err
	}
	// 逐问句明细：三管线（含窄池事后过滤）的命中块与越界块，供独立复算。
	var rows []map[string]any
	whole := retrieve.NewIndex(c.Chunks)
	pipes := []timelab.Pipeline{
		&timelab.NoTime{Index: whole, Cfg: cfg},
		&timelab.PostFilter{Index: whole, Cfg: cfg},
		&timelab.PostFilter{Index: whole, Cfg: cfg, Pool: 10},
		&timelab.IndexFilter{Index: ti, Cfg: cfg},
	}
	for qi, q := range c.Questions {
		for _, p := range pipes {
			hits := p.Search(q)
			ids := make([]string, 0, len(hits))
			pos := make([]int, 0, len(hits))
			oor := 0
			var pubs []int64
			for _, h := range hits {
				ids = append(ids, h.Chunk.ID)
				pubs = append(pubs, h.Chunk.Published)
				if !q.Range.Contains(h.Chunk.Published) {
					oor++
					pos = append(pos, 1)
				} else {
					pos = append(pos, 0)
				}
			}
			hit := timelab.Correct(c, q, hits)
			rows = append(rows, map[string]any{
				"q": qi, "pipeline": p.Name() + poolTag(p), "kind": q.Kind, "question": q.Text,
				"from": q.Range.From, "to": q.Range.To, "want": q.Want,
				"hit": hit, "out_of_range": oor, "returned": len(hits), "ids": ids, "positions": pos, "published": pubs,
			})
		}
	}
	b, err = json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "per_question.json"), b, 0o644)
}

func poolTag(p timelab.Pipeline) string {
	if pf, ok := p.(*timelab.PostFilter); ok && pf.Pool > 0 {
		return fmt.Sprintf("-pool%d", pf.Pool)
	}
	return ""
}

func contains(s, sub string) bool {
	if sub == "" {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

var _ = sort.Ints
