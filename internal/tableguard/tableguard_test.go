package tableguard

import (
	"testing"
)

// TestCanonicalSixReproducesIncident 验证题述事故可被真实切分器复现：
// 6 行规范表在 120/24 下恰好两块，后块含数据行但无表头。
func TestCanonicalSixReproducesIncident(t *testing.T) {
	g6 := NewCanonicalTable(6)
	if got := g6.Length(); got > 200 {
		t.Fatalf("g6 length = %d, want compact enough for 2 chunks (<=192-ish)", got)
	}
	p := ProveTable(g6, BlockCap, DefaultOverlap)
	if p.ChunkCount != 2 {
		t.Fatalf("g6 chunks = %d, want 2 (L=%d)", p.ChunkCount, p.LengthRunes)
	}
	if !p.HeaderLoss {
		t.Fatalf("g6 should lose header in trailing chunk: %+v", p)
	}
	if p.HeaderlessDataChunks != 1 {
		t.Fatalf("headerless data chunks = %d, want 1", p.HeaderlessDataChunks)
	}
	blocks := splitNaive(g6, BlockCap)
	if len(blocks) != 2 {
		t.Fatalf("splitNaive blocks = %d", len(blocks))
	}
	if blocks[0].HasHeader != true || blocks[1].HasHeader != false {
		t.Fatalf("header flags: block0=%v block1=%v", blocks[0].HasHeader, blocks[1].HasHeader)
	}
}

// TestCorpusIdentity 验证丢表头比例恒等式：
// 跨块表数 S == 丢表头表数 H，故 H/T == S/T。
func TestCorpusIdentity(t *testing.T) {
	rep := RunCorpusProof(NewProofCorpus(), BlockCap)
	if rep.TotalTables != 48 {
		t.Fatalf("corpus size = %d, want 48", rep.TotalTables)
	}
	if !rep.IdentityHolds {
		t.Fatalf("identity broken: split=%d loss=%d", rep.SplitTables, rep.HeaderLossTbl)
	}
	if rep.SplitTables != rep.HeaderLossTbl {
		t.Fatalf("N_split=%d != N_header_loss=%d", rep.SplitTables, rep.HeaderLossTbl)
	}
	wantRate := float64(rep.SplitTables) / float64(rep.TotalTables)
	if rep.SplitRate != wantRate || rep.HeaderLossRate != wantRate {
		t.Fatalf("rates mismatch: split=%.4f loss=%.4f want=%.4f", rep.SplitRate, rep.HeaderLossRate, wantRate)
	}
	// 四个行数组组的 40 张变体表全部跨块且全部丢表头；8 张小表整块容纳。
	for _, g := range rep.ByGroup {
		if g.Group == 0 {
			if g.Tables != 8 || g.Split != 0 {
				t.Fatalf("fit group: %+v", g)
			}
			continue
		}
		if g.Tables != 10 || g.Split != 10 || g.HeaderLoss != 10 {
			t.Fatalf("group %d proof: %+v", g.Group, g)
		}
	}
}

// TestAtomicPreservesStructureButBustsCap 验证原子整块保全结构，
// 而 6/50 行表都顶破 120 上限（代价存在，长表必须再切）。
func TestAtomicPreservesStructureButBustsCap(t *testing.T) {
	for _, n := range CanonicalGroups {
		tb := NewCanonicalTable(n)
		cap := ComputeCapArithmetic(tb, BlockCap)
		if cap.FitsAtomic {
			t.Fatalf("group %d L=%d should exceed cap %d", n, cap.LengthRunes, BlockCap)
		}
		if cap.Overflow <= 0 || cap.MinHardPieces < 2 {
			t.Fatalf("group %d cap arithmetic wrong: %+v", n, cap)
		}
		atomic := splitAtomic(tb, BlockCap)
		if len(atomic) != 1 || !atomic[0].HasHeader {
			t.Fatalf("atomic must be single header-bearing block for group %d", n)
		}
		guess := OfflineGuessChunk(atomic[0].Text)
		for i, h := range tb.Header {
			if !AnswerMatchesTruth(guess[i], h) {
				t.Fatalf("atomic group %d guess[%d]=%q truth=%q guess=%v", n, i, guess[i], h, guess)
			}
		}
	}
	fit := SmallFitWitness()
	if !ComputeCapArithmetic(fit, BlockCap).FitsAtomic {
		t.Fatalf("fit witness L=%d should fit", fit.Length())
	}
}

// TestProtectedStrategiesSelfDescribing 断言四种降级手法的每个块
// 都自带全部列名且不超过块长上限；手法数等于替代表示数。
func TestProtectedStrategiesSelfDescribing(t *testing.T) {
	if got := DegradationCount(); got != len(AvailableRepresentations()) || got != 4 {
		t.Fatalf("degradation count = %d, representations = %d", got, len(AvailableRepresentations()))
	}
	if len(Strategies(BlockCap)) != 6 { // 基线 + 原子 + 4 手法
		t.Fatalf("strategy count = %d, want 6", len(Strategies(BlockCap)))
	}
	for _, n := range CanonicalGroups {
		tb := NewCanonicalTable(n)
		if problems := AllProtectedSelfDescribing(tb, BlockCap); len(problems) > 0 {
			t.Fatalf("group %d invariant problems: %v", n, problems)
		}
		for _, key := range []string{"t1_md_repeat", "t2_csv_repeat", "t3_kv_records", "t4_jsonl_records"} {
			blocks := BlocksFor(tb, key, BlockCap)
			if len(blocks) == 0 {
				t.Fatalf("%s produced no blocks for group %d", key, n)
			}
			for i, b := range blocks {
				guess := OfflineGuessChunk(b.Text)
				for j, h := range tb.Header {
					if j >= len(guess) || !AnswerMatchesTruth(guess[j], h) {
						t.Fatalf("%s g%d block%d offline guess %v not matching %v", key, n, i, guess, tb.Header)
					}
				}
			}
		}
	}
}

// TestAnswerMatching 覆盖同义归一与数值列互换仍判错。
func TestAnswerMatching(t *testing.T) {
	cases := []struct {
		ans, truth string
		want       bool
	}{
		{"库存", "库存", true},
		{"库存量", "库存", true},
		{"价格", "单价", true},
		{"status", "状态", true},
		{"单价", "库存", false}, // 两个数值列互换
		{"库存", "单价", false},
		{"", "状态", false},
		{"金额", "单价", false}, // 非同义，人工复核保留判错
		{" 编号 ", "编号", true},
	}
	for _, c := range cases {
		if got := AnswerMatchesTruth(c.ans, c.truth); got != c.want {
			t.Errorf("AnswerMatchesTruth(%q,%q)=%v want %v", c.ans, c.truth, got, c.want)
		}
	}
}
