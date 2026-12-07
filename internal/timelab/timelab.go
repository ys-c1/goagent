// Package timelab 用确定性语料对比三种时间过滤管线：
// 无时间基线（索引无时间字段、全量召回）、事后过滤（全量召回再按库外时间清洗）、
// 索引层过滤（时间分片先裁片再打分），并度量召回精度、越界召回占比、覆盖、
// 索引体积与重建锁粒度。
package timelab

import (
	"fmt"
	"math/rand"
	"time"

	"goagent/internal/chunk"
	"goagent/internal/model"
	"goagent/internal/retrieve"
	"goagent/internal/timeidx"
)

// Config 是实验参数。
type Config struct {
	Seed       int64 // 主种子
	Months     int   // 语料覆盖月数
	DocsPerMon int   // 每月文档数
	ChunkSize  int   // 窗口字符数
	Overlap    int   // 重叠字符数
	TopK       int   // 最终召回条数
	PostPool   int   // 事后过滤候选池
	Questions  int   // 问句数
	// NextMonthPct: 问“下个月/下一年”的占比。这些问句的时间区间落在语料结束之后，
	// 正确管线应当召回为空（答案尚不存在），空召回应算对，而不是算漏。
	NextMonthPct int
	ImplicitPct  int // 隐式问句占比（"上个月"不在问句里点名月份）
	VaguePct     int // 模糊问句占比（"去年/上半年"，问句里没有可解析的精确时间）
	// ChangePct: 跨月变化问句占比。问的是"从 A 到 B 怎么变"，答案本身要求
	// 两个时间端的块同时在场；取单一月片会丢一半证据，TopK 也放不下。
	ChangePct int
}

// DefaultConfig 返回默认参数。种子固定，输出可复现。
func DefaultConfig() Config {
	return Config{Seed: 20261208, Months: 24, DocsPerMon: 50, ChunkSize: 120, Overlap: 24,
		TopK: 3, PostPool: 200, Questions: 400, NextMonthPct: 10, ImplicitPct: 26, VaguePct: 20, ChangePct: 20}
}

// Topic 是一条月度主数据：某月之后切换取值，旧值只属于旧月份。
type Topic struct {
	Key    string
	Class  string // setting / limit / retention
	OldVal string
	NewVal string
	Switch int // 第几个月份（0 基）切换到新值
}

// Corpus 是实验语料与问句集。
type Corpus struct {
	Cfg       Config
	Docs      []model.Doc
	Chunks    []model.Chunk
	Topics    []Topic
	Questions []Question
	monthFrom int64
}

// monthStartAt 返回第 i 个月月初的 Unix 秒。
func monthStartAt(from int64, i int) int64 {
	t := time.Unix(from, 0).UTC().AddDate(0, i, 0)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).Unix()
}

// BuildCorpus 构造语料：每月固定篇数，前若干篇是主题文档（写当月生效值），
// 其余是业务记录。主题值在中段切换，切换前的旧值在历史月份里持续存在。
func BuildCorpus(cfg Config) *Corpus {
	rng := rand.New(rand.NewSource(cfg.Seed))
	from, _ := timeidx.MonthBounds(202501)
	c := &Corpus{Cfg: cfg, monthFrom: from}
	for i := 0; i < 8; i++ {
		c.Topics = append(c.Topics, Topic{
			Key:    fmt.Sprintf("svc-%02d", i+1),
			Class:  []string{"setting", "limit", "retention"}[i%3],
			OldVal: fmt.Sprintf("v%02d-old", i+1),
			NewVal: fmt.Sprintf("v%02d-new", i+1),
			Switch: 10 + i,
		})
	}
	for mi := 0; mi < cfg.Months; mi++ {
		month := timeidx.MonthKey(monthStartAt(from, mi))
		lo := monthStartAt(from, mi)
		hi := monthStartAt(from, mi+1)
		for di := 0; di < cfg.DocsPerMon; di++ {
			ts := lo + 3600 + int64(rng.Int63n(hi-lo-7200))
			id := fmt.Sprintf("m%d-d%02d", month, di)
			var body string
			if di < len(c.Topics) {
				t := &c.Topics[di]
				val := t.OldVal
				if mi >= t.Switch {
					val = t.NewVal
				}
				body = fmt.Sprintf("%s 的%s在 %s 生效，取值 %s。", t.Key, classWord(t.Class), monthWord(month), val)
			} else {
				body = fmt.Sprintf("%s 月度巡检第 %02d 条：检查网关重试、限流阈值与日志轮转。", monthWord(month), di)
			}
			c.Docs = append(c.Docs, model.Doc{ID: id, Text: body, Published: ts})
		}
	}
	cs, err := chunk.SplitAll(c.Docs, cfg.ChunkSize, cfg.Overlap)
	if err != nil {
		panic(err)
	}
	c.Chunks = cs
	c.Questions = buildQuestions(c, cfg)
	return c
}

func classWord(cl string) string {
	switch cl {
	case "setting":
		return "配置项"
	case "limit":
		return "配额上限"
	default:
		return "保留期"
	}
}

func monthWord(month int) string {
	return fmt.Sprintf("%d-%02d", month/100, month%100)
}

// Question 是一道带时间意图的问句。
type Question struct {
	Text  string
	Range model.TimeRange
	Topic int
	Want  string       // 区间结束时刻的生效值
	Kind  QuestionKind // 时间意图的写法
}

// QuestionKind 区分三类时间意图。问句文本里是否写得下时间范围，
// 决定了“靠问句解析出范围”这条路径能不能用。
type QuestionKind string

const (
	KindExplicit QuestionKind = "explicit" // 问句点名月份，可解析出日级范围
	KindVague    QuestionKind = "vague"    // 问句只说“去年/上半年”，只能解析到粗范围
	KindImplicit QuestionKind = "implicit" // 问句说“上个月”，需外部当前日期
	KindFuture   QuestionKind = "future"   // 问“下个月”，正确结果是不存在
	KindChange   QuestionKind = "change"   // 问跨月变化，答案需要区间两端
)

func buildQuestions(c *Corpus, cfg Config) []Question {
	rng := rand.New(rand.NewSource(cfg.Seed + 1))
	months := Months(c)
	var qs []Question
	for i := 0; i < cfg.Questions; i++ {
		ti := rng.Intn(len(c.Topics))
		t := c.Topics[ti]
		q := Question{Topic: ti}
		switch r := rng.Intn(100); {
		case r < cfg.NextMonthPct: // 问下个月：区间在未来，正确召回为空
			last := cfg.Months
			q.Range = model.TimeRange{From: monthStartAt(c.monthFrom, last), To: monthStartAt(c.monthFrom, last+1)}
			q.Text = fmt.Sprintf("%s 下个月的%s是多少？", t.Key, classWord(t.Class))
			q.Kind = KindFuture
		case r < cfg.NextMonthPct+cfg.ImplicitPct: // "上个月"相对某个当前日期，问句不点名月份
			cur := cfg.Months - 8 + rng.Intn(8) // 当前日期落在最近 8 个月
			if cur < 1 {
				cur = 1
			}
			q.Range = model.TimeRange{From: monthStartAt(c.monthFrom, cur-1), To: monthStartAt(c.monthFrom, cur)}
			q.Text = fmt.Sprintf("%s 上个月的%s是多少？", t.Key, classWord(t.Class))
			q.Kind = KindImplicit
		case r < cfg.NextMonthPct+cfg.ImplicitPct+cfg.VaguePct: // 模糊时间：只给年份或上半/下半年的粗范围
			// 语料只覆盖一年（24 个月=跨两个日历年），“去年/上半年”落到语料中的
			// 真实月区间：上半年取前一年 1–6 月，去年取前一年全年。
			var year int
			_ = year
			var q0, q1 int // 月份序号 [q0,q1)
			if rng.Intn(2) == 0 {
				q0, q1 = 0, 6 // 第一年上半年
				q.Text = fmt.Sprintf("%s 前一年上半年的%s是多少？", t.Key, classWord(t.Class))
			} else {
				q0, q1 = 0, 12 // 第一年全年
				q.Text = fmt.Sprintf("%s 前一年的%s是多少？", t.Key, classWord(t.Class))
			}
			q.Range = model.TimeRange{From: monthStartAt(c.monthFrom, q0), To: monthStartAt(c.monthFrom, q1)}
			if rng.Intn(2) == 0 {
				q.Text = fmt.Sprintf("%s 去年的%s是多少？", t.Key, classWord(t.Class))
			} else {
				q.Text = fmt.Sprintf("%s 上半年的%s是多少？", t.Key, classWord(t.Class))
			}
			q.Kind = KindVague
		case r < cfg.NextMonthPct+cfg.ImplicitPct+cfg.VaguePct+cfg.ChangePct: // 跨月变化
			w := 3 + rng.Intn(4)
			a := rng.Intn(cfg.Months - w)
			q.Range = model.TimeRange{From: monthStartAt(c.monthFrom, a), To: monthStartAt(c.monthFrom, a+w)}
			q.Text = fmt.Sprintf("%s 的%s在 %s 到 %s 之间如何变化？", t.Key, classWord(t.Class),
				monthWord(months[a]), monthWord(months[a+w-1]))
			q.Kind = KindChange
		default: // 点名月份，问句可解析出日级范围
			mi := rng.Intn(cfg.Months-1) + 1
			q.Range = model.TimeRange{From: monthStartAt(c.monthFrom, mi-1), To: monthStartAt(c.monthFrom, mi)}
			q.Text = fmt.Sprintf("%s 的%s在 %s 的生效值是多少？", t.Key, classWord(t.Class), monthWord(months[mi-1]))
			q.Kind = KindExplicit
		}
		if q.Kind == KindFuture {
			q.Want = "" // 未来区间没有正确取值；命中应记为空召回
		} else {
			q.Want = wantAt(t, c, q.Range)
		}
		qs = append(qs, q)
	}
	return qs
}

// wantAt 返回区间结束时刻的生效值。
func wantAt(t Topic, c *Corpus, r model.TimeRange) string {
	last := -1
	for mi := 0; mi < c.Cfg.Months; mi++ {
		if monthStartAt(c.monthFrom, mi) < r.To {
			last = mi
		}
	}
	if last >= t.Switch {
		return t.NewVal
	}
	return t.OldVal
}

// Months 返回语料覆盖的月份键。
func Months(c *Corpus) []int {
	out := make([]int, 0, c.Cfg.Months)
	for mi := 0; mi < c.Cfg.Months; mi++ {
		out = append(out, timeidx.MonthKey(monthStartAt(c.monthFrom, mi)))
	}
	return out
}

// Pipeline 是一条检索管线。
type Pipeline interface {
	Name() string
	Search(q Question) []model.Hit
}

// NoTime 是基线：索引没有时间字段，只能全量召回。
type NoTime struct {
	Index *retrieve.Index
	Cfg   Config
}

func (p *NoTime) Name() string { return "no-time" }
func (p *NoTime) Search(q Question) []model.Hit {
	return p.Index.Search(q.Text, p.Cfg.TopK)
}

// PostFilter 是事后过滤：时间只存在于库外文档元数据，索引不参与过滤，
// 必须先放大召回，再按元数据丢掉越界结果。
type PostFilter struct {
	Index *retrieve.Index
	Cfg   Config
	Pool  int // 0 表示用 Cfg.PostPool
}

func (p *PostFilter) Name() string { return "post-filter" }
func (p *PostFilter) Search(q Question) []model.Hit {
	pool := p.Pool
	if pool <= 0 {
		pool = p.Cfg.PostPool
	}
	hits := p.Index.Search(q.Text, pool)
	kept := make([]model.Hit, 0, p.Cfg.TopK)
	for _, h := range hits {
		if q.Range.Contains(h.Chunk.Published) {
			kept = append(kept, h)
			if len(kept) == p.Cfg.TopK {
				break
			}
		}
	}
	// 池不够大时，为了凑满 k 条，有的实现会把越界结果"补"回引用里。
	// 这里不补：事后过滤的语义是宁可少引用，这就是它覆盖率的代价。
	return kept
}

// IndexFilter 是索引层过滤：时间分片先裁片，再在片内/边界片打分。
type IndexFilter struct {
	Index *timeidx.Index
	Cfg   Config
}

func (p *IndexFilter) Name() string { return "index-filter" }
func (p *IndexFilter) Search(q Question) []model.Hit {
	return p.Index.Search(q.Text, p.Cfg.TopK, q.Range)
}

// Metrics 是一组口径下的指标。
type Metrics struct {
	Name      string
	Questions int
	// Answer: 前 k 内出现期望值的问句数
	Answer   int
	Acc      float64
	Returned int
	// InRange: 前 k 内落在时间区间的块数；Precision = InRange/Returned
	InRange   int
	Precision float64
	// Overflow: 前 k 内越界块数；OverflowRatio = 1 - Precision
	Overflow      int
	OverflowRatio float64
	// Coverage: 前 k 内至少有一条落在时间区间的问句数
	Coverage int
	CovRate  float64
	// Answered 是"首位引用越界占比"的分母（有引用的问句数）。
	Answered    int
	AnsweredOOR int
	Empty       int
	Scanned     int64
	// Top1Overflow: 首位引用落在区间外的问句数；Top1Ratio = Top1Overflow/Answered。
	// 现场口径（"越界召回占比"）通常按引用位置统计；块级口径见 OverflowRatio。
	Top1Overflow int
	Top1Ratio    float64
	// PerSlotOverflow[p]: 第 p 条引用越界的次数；PerSlotReturned[p]: 该位置总引用次数。
	// 现场"越界召回占比三成九"按引用位置口径，与 k 有关；这里逐位置给出。
	PerSlotOverflow [8]int
	PerSlotReturned [8]int
	// 现场口径的"越界召回占比"是引用位置层面的，对应下面的 OverflowRatio
	// （越界块/前 k 内全部块），不是问句层面。
	// ByKind 按问句的时间写法分组，便于与现场口径（只统计"问上月"）对账。
	ByKind map[QuestionKind]KindMetrics
}

// KindMetrics 是单个问句子组的指标。
type KindMetrics struct {
	Questions int     `json:"questions"`
	Answer    int     `json:"answer"`
	Acc       float64 `json:"acc"`
	Returned  int     `json:"returned"`
	InRange   int     `json:"in_range"`
	Precision float64 `json:"precision"`
	Overflow  int     `json:"overflow"`
}

// Evaluate 在全部问句上跑一条管线。
func Evaluate(c *Corpus, p Pipeline) Metrics {
	m := Metrics{Name: p.Name(), Questions: len(c.Questions), ByKind: map[QuestionKind]KindMetrics{}}
	correct := func(q Question, hits []model.Hit) bool { return Correct(c, q, hits) }
	_ = correct
	for _, q := range c.Questions {
		hits := p.Search(q)
		if len(hits) == 0 {
			m.Empty++
		} else if !q.Range.Contains(hits[0].Chunk.Published) {
			m.Top1Overflow++
		}
		anyIn := false
		for pos, h := range hits {
			m.Returned++
			if pos < len(m.PerSlotReturned) {
				m.PerSlotReturned[pos]++
			}
			if q.Range.Contains(h.Chunk.Published) {
				m.InRange++
				anyIn = true
			} else {
				m.Overflow++
				if pos < len(m.PerSlotOverflow) {
					m.PerSlotOverflow[pos]++
				}
			}
		}
		if len(hits) > 0 {
			m.Answered += len(hits)
			if !q.Range.Contains(hits[0].Chunk.Published) {
				m.AnsweredOOR++
			}
		}
		if anyIn {
			m.Coverage++
		}
		km := m.ByKind[q.Kind]
		km.Questions++
		km.Returned += len(hits)
		for _, h := range hits {
			if q.Range.Contains(h.Chunk.Published) {
				km.InRange++
			} else {
				km.Overflow++
			}
		}
		if correct(q, hits) {
			km.Answer++
			m.Answer++
		}
		m.ByKind[q.Kind] = km
		if sc, ok := p.(interface {
			Scan(c *Corpus, q Question) int64
		}); ok {
			m.Scanned += sc.Scan(c, q)
		}
	}
	if m.Questions > 0 {
		m.Acc = float64(m.Answer) / float64(m.Questions)
		m.CovRate = float64(m.Coverage) / float64(m.Questions)
	}
	if m.Returned > 0 {
		m.Precision = float64(m.InRange) / float64(m.Returned)
		m.OverflowRatio = float64(m.Overflow) / float64(m.Returned)
	}
	if answered := m.Questions - m.Empty; answered > 0 {
		m.Top1Ratio = float64(m.Top1Overflow) / float64(answered)
	}
	for k, km := range m.ByKind {
		if km.Questions > 0 {
			km.Acc = float64(km.Answer) / float64(km.Questions)
		}
		if km.Returned > 0 {
			km.Precision = float64(km.InRange) / float64(km.Returned)
		}
		m.ByKind[k] = km
	}
	return m
}

// switchTime 返回主题切换月份的起点。
func switchTime(c *Corpus, t Topic) int64 { return monthStartAt(c.monthFrom, t.Switch) }

// Correct 判断召回结果是否满足问句的时间意图：
// 未来问句要求空召回；跨月变化问句要求区间两端的新旧值都出现；
// 其余问句要求区间内出现期望值。
func Correct(c *Corpus, q Question, hits []model.Hit) bool {
	if q.Kind == KindFuture {
		return len(hits) == 0
	}
	oldv := c.Topics[q.Topic].OldVal
	newv := c.Topics[q.Topic].NewVal
	edge := switchTime(c, c.Topics[q.Topic])
	needOld := q.Range.From < edge
	needNew := q.Range.To > edge
	if q.Kind != KindChange {
		needOld, needNew = q.Want == oldv, q.Want == newv
	}
	gotOld, gotNew := !needOld, !needNew
	anyIn := false
	for _, h := range hits {
		if !q.Range.Contains(h.Chunk.Published) {
			continue
		}
		anyIn = true
		if needOld && h.Chunk.Published < edge && containsValue(h.Chunk.Text, oldv) {
			gotOld = true
		}
		if needNew && h.Chunk.Published >= edge && containsValue(h.Chunk.Text, newv) {
			gotNew = true
		}
	}
	return anyIn && gotOld && gotNew
}

func containsValue(text, want string) bool {
	return len(want) > 0 && indexOf(text, want) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// Scan 返回该管线处理该问句时参与打分的块数。
func (p *NoTime) Scan(c *Corpus, q Question) int64     { return int64(p.Index.Len()) }
func (p *PostFilter) Scan(c *Corpus, q Question) int64 { return int64(p.Index.Len()) }
func (p *IndexFilter) Scan(c *Corpus, q Question) int64 {
	var n int64
	for _, m := range p.Index.SelectShards(q.Range) {
		n += int64(p.Index.ChunksInShard(m))
	}
	return n
}

// SizeReport 是索引体积对比（字节，不含原始文本）。
type SizeReport struct {
	Chunks       int
	Baseline     int64
	WithTime     int64
	Sharded      int64 // 全局共享词表 + 月分片
	ShardedLocal int64 // 每片独立词表
	// PublishedBytes 是时间字段本身新增的字节（每块 8B），字段级增量。
	PublishedBytes int64 `json:"published_field_bytes"`
	Delta          int64
	DeltaRatio     float64
	ShardDelta     int64
	ShardRatio     float64
	LocalDelta     int64
	LocalRatio     float64
}

// Sizes 计算三种布局的体积。
func Sizes(c *Corpus) SizeReport {
	whole := retrieve.NewIndex(c.Chunks)
	ti, err := timeidx.Build(c.Chunks)
	if err != nil {
		panic(err)
	}
	r := SizeReport{Chunks: len(c.Chunks), Baseline: int64(whole.EncodedSize(false)),
		WithTime: int64(whole.EncodedSize(true)), Sharded: ti.EncodedSize(), ShardedLocal: ti.EncodedSizeLocalDict()}
	r.PublishedBytes = int64(8 * len(c.Chunks))
	r.Delta = r.WithTime - r.Baseline
	r.DeltaRatio = float64(r.Delta) / float64(r.Baseline)
	r.ShardDelta = r.Sharded - r.Baseline
	r.ShardRatio = float64(r.ShardDelta) / float64(r.Baseline)
	r.LocalDelta = r.ShardedLocal - r.Baseline
	r.LocalRatio = float64(r.LocalDelta) / float64(r.Baseline)
	return r
}

// RebuildReport 是重建锁粒度对比：全量重建一次 vs 按月分片重建。
type RebuildReport struct {
	Months        int
	TotalBlocks   int
	PerMonth      int
	FullScanLocks int
	ShardedLocks  int
	FullBytes     int64
	ShardedBytes  int64
	ShardCount    int
}

// Rebuild 模拟"历史文档逐月补时间字段"：逐月重建当月片，其余片不受影响。
func Rebuild(c *Corpus) RebuildReport {
	whole := retrieve.NewIndex(c.Chunks)
	total := int64(whole.EncodedSize(true))
	shards := timeidx.BuildOrPanic(c.Chunks)
	r := RebuildReport{Months: len(Months(c)), TotalBlocks: len(c.Chunks),
		FullScanLocks: len(c.Chunks), FullBytes: total, ShardCount: shards.Shards()}
	var maxBytes int64
	var maxBlocks int
	for _, m := range shards.Months() {
		n := shards.ShardBytes(m)
		if n > maxBytes {
			maxBytes = n
			maxBlocks = shards.ChunksInShard(m)
		}
	}
	r.ShardedBytes = maxBytes
	r.ShardedLocks = maxBlocks
	r.PerMonth = maxBlocks
	st, err := timeidx.NewStore(c.Chunks)
	if err != nil {
		panic(err)
	}
	month := Months(c)[3]
	other := Months(c)[0]
	before := st.Version(other)
	if _, err := st.RebuildMonths([]int{month}, chunksOfMonth(c, month)); err != nil {
		panic(err)
	}
	if st.Version(other) != before {
		panic("重建越界：非目标月份被改写")
	}
	if got := len(chunksOfMonth(c, month)); got > 0 && r.ShardedLocks > got+1 {
		panic("锁量口径错误")
	}
	return r
}

func chunksOfMonth(c *Corpus, month int) []model.Chunk {
	var out []model.Chunk
	for _, ch := range c.Chunks {
		if timeidx.MonthKey(ch.Published) == month {
			out = append(out, ch)
		}
	}
	return out
}

// PerMonth 是单个月份的重建规模。
type PerMonth struct {
	Month    int     `json:"month"`
	Blocks   int     `json:"blocks"`
	Bytes    int64   `json:"bytes"`
	Fraction float64 `json:"fraction"` // Bytes / 全库索引字节
}

// RebuildPerMonth 逐月给出补字段需要重写的数据量，用于核对"分片重建最大单月占比"。
func RebuildPerMonth(c *Corpus) []PerMonth {
	ix := timeidx.BuildOrPanic(c.Chunks)
	whole := ix.WholeSize()
	out := make([]PerMonth, 0, len(ix.Months()))
	for _, m := range ix.Months() {
		b := ix.ShardBytes(m)
		out = append(out, PerMonth{Month: m, Blocks: ix.ChunksInShard(m), Bytes: b, Fraction: float64(b) / float64(whole)})
	}
	return out
}

// ChunksOfMonth 返回某月的块。
func ChunksOfMonth(c *Corpus, month int) []model.Chunk { return chunksOfMonth(c, month) }

// Projected 是把实测"每块字节"外推到目标块数的线性口径（用于跨规模核对）。
type Projected struct {
	Blocks            int
	Months            int
	BaselineBytes     int64
	WithTimeBytes     int64
	ShardedBytes      int64
	PublishedBytes    int64
	FullRebuildBytes  int64
	ShardRebuildBytes int64
	ShardFraction     float64
}

// ProjectAt 把实测的"每块字节"外推到目标块数（比例外推，不含固定词表项）。
func ProjectAt(c *Corpus, blocks int) Projected {
	s := Sizes(c)
	n := len(c.Chunks)
	months := len(Months(c))
	if blocks < n {
		blocks = n
	}
	ratio := float64(blocks) / float64(n)
	r := func(v int64) int64 { return int64(float64(v) * ratio) }
	p := Projected{
		Blocks: blocks, Months: months,
		BaselineBytes: r(s.Baseline), WithTimeBytes: r(s.WithTime), ShardedBytes: r(s.Sharded),
		PublishedBytes: r(s.PublishedBytes), FullRebuildBytes: r(s.WithTime), ShardRebuildBytes: r(s.Sharded) / int64(months),
	}
	// 每月块数随块量放大，单月片的块记录与倒排按比例增长；片头不变。
	if p.WithTimeBytes > 0 {
		p.ShardFraction = float64(p.ShardRebuildBytes) / float64(p.FullRebuildBytes)
	}
	return p
}

// Granularity 是一种分片粒度的代价。
type Granularity struct {
	Label     string  `json:"label"`
	Shards    int     `json:"shards"`
	MaxBlocks int     `json:"max_blocks"`
	MaxBytes  int64   `json:"max_bytes"`
	Fraction  float64 `json:"fraction"` // 单次重建 / 全库索引字节
}

// Granularities 按月、季、半年、年四种分片粒度核对单次重建锁住的块量与字节。
func Granularities(c *Corpus) []Granularity {
	ix := timeidx.BuildOrPanic(c.Chunks)
	whole := ix.WholeSize()
	var out []Granularity
	for _, g := range []struct {
		label  string
		months int
	}{{"month", 1}, {"quarter", 3}, {"half-year", 6}, {"year", 12}} {
		buckets := map[int]int64{}
		counts := map[int]int{}
		for _, m := range ix.Months() {
			k := m/100*100 + ((m%100)-1)/g.months*g.months + 1
			buckets[k] += ix.ShardBytes(m)
			counts[k] += ix.ChunksInShard(m)
		}
		var maxB int64
		var maxN int
		for k := range buckets {
			if buckets[k] > maxB {
				maxB = buckets[k]
			}
			if counts[k] > maxN {
				maxN = counts[k]
			}
		}
		out = append(out, Granularity{Label: g.label, Shards: len(buckets), MaxBlocks: maxN,
			MaxBytes: maxB, Fraction: float64(maxB) / float64(whole)})
	}
	return out
}
