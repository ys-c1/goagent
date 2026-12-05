package tableguard

import (
	"fmt"
	"strings"
)

// splitPipeCells 把一行 Markdown 管道文本拆成单元格：
// 去掉首尾管道（边界管道产生的空字段）后按 | 切分并去空白。
// 对被窗口切断的残行（缺少首/尾管道）同样尽量恢复字段。
func splitPipeCells(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func isSeparatorLine(line string) bool {
	cells := splitPipeCells(line)
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		c = strings.ReplaceAll(c, ":", "")
		c = strings.TrimSpace(c)
		if c == "" || strings.Trim(c, "-") != "" {
			return false
		}
	}
	return true
}

// CountDataLines 统计块中“像数据行”的管道行数（含被切残的行）。
func CountDataLines(text, headerLine string) int {
	n := 0
	for _, ln := range strings.Split(text, "\n") {
		if !strings.Contains(ln, "|") {
			continue
		}
		if isSeparatorLine(ln) {
			continue
		}
		if strings.TrimSpace(ln) == strings.TrimSpace(headerLine) {
			continue
		}
		if len(splitPipeCells(ln)) >= 2 {
			n++
		}
	}
	return n
}

// TableProof 是单张表在基线切分下的结构判定。
type TableProof struct {
	ID                   string `json:"id"`
	Kind                 string `json:"kind"`
	Rows                 int    `json:"rows"`
	LengthRunes          int    `json:"length_runes"`
	ChunkCount           int    `json:"chunk_count"`
	Split                bool   `json:"split"`
	HeaderLoss           bool   `json:"header_loss"`
	HeaderlessDataChunks int    `json:"headerless_data_chunks"`
	TornFragmentChunks    int    `json:"torn_fragment_chunks"`
	MaxChunkRunes        int    `json:"max_chunk_runes"`
}

// ProveTable 用真实 chunk.Split 对一张表做结构判定。
func ProveTable(t *Table, B, overlap int) TableProof {
	blocks := splitNaive(t, B) // 内部固定使用 DefaultOverlap；此处 B 透传
	_ = overlap
	p := TableProof{
		ID:          t.ID,
		Kind:        "canonical",
		Rows:        len(t.Rows),
		LengthRunes: t.Length(),
		ChunkCount:  len(blocks),
	}
	hline := t.HeaderLine()
	for _, b := range blocks {
		if b.Runes > p.MaxChunkRunes {
			p.MaxChunkRunes = b.Runes
		}
		hasHeader := strings.Contains(b.Text, hline)
		dataLines := CountDataLines(b.Text, hline)
		if dataLines > 0 && !hasHeader {
			p.HeaderlessDataChunks++
			p.HeaderLoss = true
		}
		// 残行判定：块内存在不含首尾完整管道、却含 | 的数据行片段。
		for _, ln := range strings.Split(b.Text, "\n") {
			tr := strings.TrimSpace(ln)
			if strings.Contains(tr, "|") && !isSeparatorLine(tr) &&
				!strings.HasPrefix(tr, "|") && len(splitPipeCells(tr)) >= 2 {
				p.TornFragmentChunks++
				break
			}
		}
	}
	p.Split = len(blocks) >= 2
	return p
}

// GroupProof 是按行数组别的汇总。
type GroupProof struct {
	Group          int     `json:"group_rows"`
	Tables         int     `json:"tables"`
	Split          int     `json:"split_tables"`
	HeaderLoss     int     `json:"header_loss_tables"`
	SplitRate      float64 `json:"split_rate"`
	HeaderLossRate float64 `json:"header_loss_rate"`
}

// CorpusReport 是恒等式验证语料的完整结果。
type CorpusReport struct {
	BlockCap      int          `json:"block_cap"`
	Overlap       int          `json:"overlap"`
	TotalTables   int          `json:"total_tables"`
	SplitTables   int          `json:"split_tables"`
	HeaderLossTbl int          `json:"header_loss_tables"`
	// IdentityHolds 验证 N_header_loss == N_split（跨块必然丢表头）。
	IdentityHolds  bool         `json:"identity_holds"`
	SplitRate      float64      `json:"split_rate"`
	HeaderLossRate float64      `json:"header_loss_rate"`
	ByGroup        []GroupProof `json:"by_group"`
	Tables         []TableProof `json:"tables"`
}

// RunCorpusProof 对语料逐表执行真实切分并汇总比例恒等式。
func RunCorpusProof(variants []CorpusVariant, B int) *CorpusReport {
	rep := &CorpusReport{BlockCap: B, Overlap: DefaultOverlap}
	groupIdx := map[int]int{}
	for _, n := range CanonicalGroups {
		groupIdx[n] = len(rep.ByGroup)
		rep.ByGroup = append(rep.ByGroup, GroupProof{Group: n})
	}
	small := GroupProof{Group: 0} // 可容纳小表归入 group=0
	hasSmall := false
	for _, v := range variants {
		tp := ProveTable(v.Table, B, DefaultOverlap)
		tp.Kind = v.Kind
		rep.Tables = append(rep.Tables, tp)
		rep.TotalTables++
		if tp.Split {
			rep.SplitTables++
		}
		if tp.HeaderLoss {
			rep.HeaderLossTbl++
		}
		if v.Kind == "group" {
			gi := groupIdx[v.Table.Group]
			gp := &rep.ByGroup[gi]
			gp.Tables++
			if tp.Split {
				gp.Split++
			}
			if tp.HeaderLoss {
				gp.HeaderLoss++
			}
		} else {
			hasSmall = true
			small.Tables++
			if tp.Split {
				small.Split++
			}
			if tp.HeaderLoss {
				small.HeaderLoss++
			}
		}
	}
	if hasSmall {
		rep.ByGroup = append(rep.ByGroup, small)
	}
	for i := range rep.ByGroup {
		g := &rep.ByGroup[i]
		if g.Tables > 0 {
			g.SplitRate = float64(g.Split) / float64(g.Tables)
			g.HeaderLossRate = float64(g.HeaderLoss) / float64(g.Tables)
		}
	}
	if rep.TotalTables > 0 {
		rep.SplitRate = float64(rep.SplitTables) / float64(rep.TotalTables)
		rep.HeaderLossRate = float64(rep.HeaderLossTbl) / float64(rep.TotalTables)
	}
	rep.IdentityHolds = rep.HeaderLossTbl == rep.SplitTables
	return rep
}

// CapArithmetic 描述一张表相对块长上限的原子容纳代价。
type CapArithmetic struct {
	TableID       string  `json:"table_id"`
	GroupRows     int     `json:"group_rows"`
	LengthRunes   int     `json:"length_runes"`
	BlockCap      int     `json:"block_cap"`
	FitsAtomic    bool    `json:"fits_atomic"`
	Overflow      int     `json:"overflow_runes"`
	MinHardPieces int     `json:"min_hard_pieces"` // ceil(L/B)
	NaiveChunks   int     `json:"naive_chunks"`
	NaiveMaxRunes int     `json:"naive_max_runes"`
	OverflowRatio float64 `json:"overflow_ratio"` // L/B
}

// ComputeCapArithmetic 计算整表原子不切的容量代价。
func ComputeCapArithmetic(t *Table, B int) CapArithmetic {
	p := ProveTable(t, B, DefaultOverlap)
	L := t.Length()
	minPieces := (L + B - 1) / B
	return CapArithmetic{
		TableID:       t.ID,
		GroupRows:     len(t.Rows),
		LengthRunes:   L,
		BlockCap:      B,
		FitsAtomic:    L <= B,
		Overflow:      maxInt(0, L-B),
		MinHardPieces: minPieces,
		NaiveChunks:   p.ChunkCount,
		NaiveMaxRunes: p.MaxChunkRunes,
		OverflowRatio: float64(L) / float64(B),
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// AllProtectedSelfDescribing 断言：所有保护策略产出的每个块都自描述
// （含全部真值列名/键），且除原子参照外每块不超过 B。
func AllProtectedSelfDescribing(t *Table, B int) []string {
	var problems []string
	for _, s := range Strategies(B) {
		if s.Key == "naive_window" || s.Key == "atomic_whole" {
			continue
		}
		blocks := s.Split(t, B)
		for _, b := range blocks {
			if b.Runes > B {
				problems = append(problems, fmtProblem(t.ID, s.Key, b.ID,
					fmt.Sprintf("block exceeds cap: runes=%d cap=%d", b.Runes, B)))
			}
			for _, h := range t.Header {
				if !strings.Contains(b.Text, h) {
					problems = append(problems, fmtProblem(t.ID, s.Key, b.ID,
						"missing column label: "+h))
				}
			}
		}
	}
	return problems
}

func fmtProblem(table, strat, block, why string) string {
	return table + "/" + strat + "/" + block + ": " + why
}
