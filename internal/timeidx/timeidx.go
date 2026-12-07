// Package timeidx 把块按发布时间做月分片，时间过滤在索引层完成：
// 先按区间裁出命中的片（边界片再按块精确过滤），只对命中片打分，再合并取前 k。
//
// 打分用的 df/avgLen/N 是全库统计量，全部分片共用同一份（重建时增量维护），
// 因此索引层过滤的结果与“全量打分后再按时间清洗”在区间内完全一致——差别只在
// 参与打分的块数：分片只扫命中月份，事后过滤要扫全库。
//
// 事后过滤（全量召回后丢弃越界结果）不在此包内，只作为对照组出现在 timelab。
package timeidx

import (
	"fmt"
	"sort"
	"time"

	"goagent/internal/model"
	"goagent/internal/retrieve"
)

// MonthKey 返回 Unix 秒所在月份的键，如 202503。
func MonthKey(ts int64) int {
	t := time.Unix(ts, 0).UTC()
	return t.Year()*100 + int(t.Month())
}

// MonthBounds 返回 month 键对应的左闭右开区间 [from, to)。
func MonthBounds(month int) (int64, int64) {
	y, m := month/100, month%100
	from := time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.UTC).Unix()
	to := time.Date(y, time.Month(m)+1, 1, 0, 0, 0, 0, time.UTC).Unix()
	return from, to
}

// Shard 是一个月的块与索引视图，另存本片对全库统计量的贡献。
type Shard struct {
	Month   int
	Chunks  []model.Chunk
	ix      *retrieve.Index
	df      map[string]int // 本片词频文档数，用于增量维护全库 df
	termLen int            // 本片词总数，用于增量维护 avgLen
	ver     int
}

// Index 是按月分片的块索引。
type Index struct {
	shards []*Shard
	chunks []model.Chunk
	whole  *retrieve.Index
}

func shardOf(month int, chunks []model.Chunk, stats retrieve.CorpusStats, ver int) *Shard {
	ix := retrieve.NewIndexFromStats(chunks, stats)
	df := make(map[string]int, ix.VocabSize())
	termLen := 0
	for i := range chunks {
		termLen += ix.LenOf(i)
		for t := range ix.TermsMap(i) {
			df[t]++
		}
	}
	return &Shard{Month: month, Chunks: chunks, ix: ix, df: df, termLen: termLen, ver: ver}
}

// Build 按 Chunk.Published 分片。Published=0 的块拒绝入库。
func Build(chunks []model.Chunk) (*Index, error) {
	for _, c := range chunks {
		if c.Published == 0 {
			return nil, fmt.Errorf("%w: 块 %s 缺 Published，时间过滤无法落地", model.ErrBadOption, c.ID)
		}
	}
	whole := retrieve.NewIndex(chunks)
	stats := whole.Stats()
	byMonth := map[int][]model.Chunk{}
	months := make([]int, 0)
	for _, c := range chunks {
		m := MonthKey(c.Published)
		if _, ok := byMonth[m]; !ok {
			months = append(months, m)
		}
		byMonth[m] = append(byMonth[m], c)
	}
	sort.Ints(months)
	ix := &Index{chunks: chunks, whole: whole}
	for _, m := range months {
		ix.shards = append(ix.shards, shardOf(m, byMonth[m], stats, 0))
	}
	return ix, nil
}

// BuildOrPanic 供实验装置使用。
func BuildOrPanic(chunks []model.Chunk) *Index {
	ix, err := Build(chunks)
	if err != nil {
		panic(err)
	}
	return ix
}

// Months 返回分片月份键（升序）。
func (ix *Index) Months() []int {
	out := make([]int, len(ix.shards))
	for i, s := range ix.shards {
		out[i] = s.Month
	}
	return out
}

// Shards 返回分片数。
func (ix *Index) Shards() int { return len(ix.shards) }

// Len 返回块数。
func (ix *Index) Len() int { return len(ix.chunks) }

// ChunksInShard 返回某月块数（不存在返回 0）。
func (ix *Index) ChunksInShard(month int) int {
	for _, s := range ix.shards {
		if s.Month == month {
			return len(s.Chunks)
		}
	}
	return 0
}

// Chunks 返回全部块（入库顺序）。
func (ix *Index) Chunks() []model.Chunk { return ix.chunks }

// Stats 返回全库统计量（各片共享）。
func (ix *Index) Stats() retrieve.CorpusStats { return ix.whole.Stats() }

// SelectShards 返回与区间相交的月份键。空区间即全部分片。
func (ix *Index) SelectShards(r model.TimeRange) []int {
	if r.Empty() {
		return ix.Months()
	}
	var out []int
	for _, s := range ix.shards {
		if intersects(s.Month, r) {
			out = append(out, s.Month)
		}
	}
	return out
}

func intersects(month int, r model.TimeRange) bool {
	from, to := MonthBounds(month)
	if r.To != 0 && from >= r.To {
		return false
	}
	if r.From != 0 && to <= r.From {
		return false
	}
	return true
}

// Search 在时间区间内召回前 k 条。区间外分片不参与打分，边界分片只对本区间块打分。
func (ix *Index) Search(query string, k int, r model.TimeRange) []model.Hit {
	if r.Empty() {
		return ix.whole.Search(query, k)
	}
	var hits []model.Hit
	for _, s := range ix.shards {
		if !intersects(s.Month, r) {
			continue
		}
		from, to := MonthBounds(s.Month)
		if (r.From == 0 || from >= r.From) && (r.To == 0 || to <= r.To) {
			hits = append(hits, s.ix.Search(query, k)...)
			continue
		}
		lo, hi := from, to
		if r.From != 0 && r.From > lo {
			lo = r.From
		}
		if r.To != 0 && r.To < hi {
			hi = r.To
		}
		sub := s.ix.SubIndex(func(_ int, c model.Chunk) bool {
			return c.Published >= lo && c.Published < hi
		})
		hits = append(hits, sub.Search(query, k)...)
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].BM25 > hits[b].BM25 })
	if k > 0 && len(hits) > k {
		hits = hits[:k]
	}
	return hits
}

// EncodedSize 是"全局词表 + 月分片"布局的体积（字节，不含原始文本）：
// 倒排与词表同单一大索引（含每块 Published 8B），只多每片 32B 的片头
// （月份、块区间、[from,to)）；块的时间戳就在块记录里，不另建时间目录。
func (ix *Index) EncodedSize() int64 {
	return ix.WholeSize() + int64(32*len(ix.shards))
}

// EncodedSizeLocalDict 是"每片独立词表"布局的体积：同一词在多个片里各存一份
// 词条与 df（倒排项不重复，因为每块只属于一片）。多数搜索引擎分片是按片建
// 词典的，这一版用来量化分片另一种常见代价。
func (ix *Index) EncodedSizeLocalDict() int64 {
	n := int64(24)
	for _, s := range ix.shards {
		n += 32 + int64(s.ix.EncodedSize(true))
	}
	return n
}

// ShardBytes 返回重建某月需要重写的字节数：
// 该月块记录 + 该月倒排项 + 片头；全局词表不随补字段重写。
func (ix *Index) ShardBytes(month int) int64 {
	for _, s := range ix.shards {
		if s.Month != month {
			continue
		}
		return s.Bytes()
	}
	return 0
}

// Bytes 返回一片的持久化字节数：片头 + 片内块记录与倒排项。
// 全局词表不随单月重建重写。
func (s *Shard) Bytes() int64 {
	n := int64(32)
	for i := range s.Chunks {
		n += int64(8*4 + len(s.Chunks[i].ID) + len(s.Chunks[i].DocID) + 8)
		n += int64(12 * s.ix.PostingsOf(i))
	}
	return n
}

// Store 持有分片，支持按月替换重建，不需整库锁。
type Store struct {
	shards    map[int]*Shard
	chunks    []model.Chunk
	stats     retrieve.CorpusStats
	termLen   int
	locks     int
	rebuilds  int
	rewritten int64
	// statsRows 记录发生变化的统计量行数（词表条目，与块数无关）。
	statsRows int
}

// NewStore 从块建库。
func NewStore(chunks []model.Chunk) (*Store, error) {
	ix, err := Build(chunks)
	if err != nil {
		return nil, err
	}
	s := &Store{shards: map[int]*Shard{}, chunks: chunks, stats: ix.Stats()}
	for _, sh := range ix.shards {
		s.shards[sh.Month] = sh
		s.termLen += sh.termLen
	}
	return s, nil
}

// Index 返回当前索引快照。
func (s *Store) Index() *Index {
	months := make([]int, 0, len(s.shards))
	for m := range s.shards {
		months = append(months, m)
	}
	sort.Ints(months)
	whole := retrieve.NewIndexFromStats(s.chunks, s.stats)
	ix := &Index{chunks: s.chunks, whole: whole}
	for _, m := range months {
		ix.shards = append(ix.shards, s.shards[m])
	}
	return ix
}

// RebuildMonths 只重建给定月份的分片，其余片的数据（块、倒排、词频）原样复用，
// 只在全库统计量上做增量增删（改写的行数是词表条目，不是整库块数）。
// 补字段按时间滚动进行，锁粒度是月；返回本次锁住的片数。
func (s *Store) RebuildMonths(months []int, newChunks []model.Chunk) (int, error) {
	if len(months) == 0 {
		return 0, fmt.Errorf("%w: 未给出重建月份", model.ErrBadOption)
	}
	byMonth := map[int][]model.Chunk{}
	for _, c := range newChunks {
		if c.Published == 0 {
			return 0, fmt.Errorf("%w: 块 %s 缺 Published", model.ErrBadOption, c.ID)
		}
		byMonth[MonthKey(c.Published)] = append(byMonth[MonthKey(c.Published)], c)
	}
	for _, m := range months {
		if len(byMonth[m]) == 0 {
			return 0, fmt.Errorf("%w: 月份 %d 无新块", model.ErrBadOption, m)
		}
	}
	// 复制统计量（O(词表)，无块读取），再减去旧片贡献、加上新片贡献。
	stats := retrieve.CorpusStats{N: s.stats.N, DF: make(map[string]int, len(s.stats.DF)), AvgLen: s.stats.AvgLen}
	for k, v := range s.stats.DF {
		stats.DF[k] = v
	}
	termLen := s.termLen
	for _, m := range months {
		if old, ok := s.shards[m]; ok {
			stats.N -= len(old.Chunks)
			termLen -= old.termLen
			for t, v := range old.df {
				stats.DF[t] -= v
				if stats.DF[t] <= 0 {
					delete(stats.DF, t)
				}
			}
		}
	}
	next := make([]model.Chunk, 0, len(s.chunks)+len(newChunks))
	for _, c := range s.chunks {
		if _, ok := byMonth[MonthKey(c.Published)]; !ok {
			next = append(next, c)
		}
	}
	newTermLen := 0
	for _, m := range months {
		next = append(next, byMonth[m]...)
		stats.N += len(byMonth[m])
		for _, c := range byMonth[m] {
			newTermLen += len(retrieve.Terms(c.Text))
		}
	}
	termLen += newTermLen
	if stats.N > 0 {
		stats.AvgLen = float64(termLen) / float64(stats.N)
	} else {
		stats.AvgLen = 0
	}
	// 新片用新统计量建视图；未重建的片复用旧块与旧词频，只换统计量引用。
	for _, m := range months {
		old, ok := s.shards[m]
		ver := 0
		if ok {
			ver = old.ver + 1
		}
		oldBytes := int64(0)
		if ok {
			oldBytes = old.Bytes()
		}
		sh := shardOf(m, byMonth[m], stats, ver)
		// 新片的 df 贡献并入全库统计量表；各片视图共享同一 map 引用，后续查询可见。
		for t, v := range sh.df {
			stats.DF[t] += v
		}
		s.shards[m] = sh
		s.rewritten += sh.Bytes() + oldBytes
	}
	for m, sh := range s.shards {
		if _, ok := byMonth[m]; ok {
			continue
		}
		sh.ix = sh.ix.WithStats(stats) // 只换统计量引用，片内数据不动
	}
	// 统计量行数变化：重建前后词表值与条目数对比按词在旧、新表上取并集。
	rows := 0
	for t := range stats.DF {
		if s.stats.DF[t] != stats.DF[t] {
			rows++
		}
	}
	for t := range s.stats.DF {
		if _, ok := stats.DF[t]; !ok {
			rows++
		}
	}
	s.chunks = next
	s.stats = stats
	s.termLen = termLen
	s.locks += len(months)
	s.rebuilds++
	s.statsRows += rows
	return len(months), nil
}

// Version 返回某月的重建版本（未重建的月份保持不变）。
func (s *Store) Version(month int) int {
	if sh, ok := s.shards[month]; ok {
		return sh.ver
	}
	return -1
}

// Locks 返回累计锁过的分片数。
func (s *Store) Locks() int { return s.locks }

// Rebuilds 返回重建批次数。
func (s *Store) Rebuilds() int { return s.rebuilds }

// RewrittenBytes 返回累计重写的片内字节数（不含统计量表）。
func (s *Store) RewrittenBytes() int64 { return s.rewritten }

// StatsBytes 返回全库统计量表的持久化字节数（词表 + df）。
func (s *Store) StatsBytes() int64 {
	n := int64(16 * len(s.stats.DF))
	for t := range s.stats.DF {
		n += int64(len(t) + 8)
	}
	return n
}

// StatsRows 返回累计发生变化的统计量行数。
func (s *Store) StatsRows() int { return s.statsRows }

// WholeSize 返回全库索引体积（含 Published 字段）。
func (ix *Index) WholeSize() int64 { return int64(ix.whole.EncodedSize(true)) }
