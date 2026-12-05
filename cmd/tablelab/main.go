// Command tablelab 是表格切分保护实验的可复现驱动：
//
//	go run ./cmd/tablelab gen-tables <dataDir>   生成四组规范表与全部策略块 dump
//	go run ./cmd/tablelab corpus <corpus.json>   运行丢表头比例恒等式语料证明
//	go run ./cmd/tablelab cases <cases.jsonl>   导出模型列识别评测用例（含离线猜测）
//	go run ./cmd/tablelab score <cases> <verdicts> <outDir> [--adjudicate <json>]
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"goagent/internal/tableguard"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "gen-tables":
		err = cmdGenTables(os.Args[2:])
	case "corpus":
		err = cmdCorpus(os.Args[2:])
	case "cases":
		err = cmdCases(os.Args[2:])
	case "score":
		err = cmdScore(os.Args[2:])
	case "check":
		err = cmdCheck()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tablelab:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  tablelab gen-tables <dataDir>
  tablelab corpus <outJson>
  tablelab cases <outJsonl>
  tablelab score <casesJsonl> <verdictsJsonl> <outDir> [--adjudicate <adjudicationJson>]
  tablelab check`)
}

func allTables() []*tableguard.Table {
	ts := make([]*tableguard.Table, 0, len(tableguard.CanonicalGroups)+1)
	for _, n := range tableguard.CanonicalGroups {
		ts = append(ts, tableguard.NewCanonicalTable(n))
	}
	ts = append(ts, tableguard.SmallFitWitness())
	return ts
}

// cmdGenTables 导出表元数据、容量代价与逐策略块文本。
func cmdGenTables(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("gen-tables requires <dataDir>")
	}
	dir := args[0]
	chunkDir := filepath.Join(dir, "chunks")
	if err := os.MkdirAll(chunkDir, 0o755); err != nil {
		return err
	}
	type tableDump struct {
		Table          *tableguard.Table                `json:"table"`
		Markdown       string                           `json:"markdown_compact"`
		MarkdownSpaced string                           `json:"markdown_spaced"`
		LineLengths    []int                            `json:"line_lengths_runes"`
		Cap            tableguard.CapArithmetic         `json:"cap"`
		StrategyBlocks map[string][]tableguard.Block    `json:"strategy_blocks"`
	}
	doc := struct {
		BlockCap  int         `json:"block_cap"`
		Overlap   int         `json:"overlap"`
		RepCount  int         `json:"degradation_technique_count"`
		Representations []string `json:"alternative_representations"`
		Tables    []tableDump  `json:"tables"`
	}{
		BlockCap: tableguard.BlockCap, Overlap: tableguard.DefaultOverlap,
		RepCount: tableguard.DegradationCount(), Representations: tableguard.AvailableRepresentations(),
	}
	for _, t := range allTables() {
		d := tableDump{
			Table: t, Markdown: t.MarkdownCompact(), MarkdownSpaced: t.MarkdownSpaced(),
			LineLengths: lineLengths(t), Cap: tableguard.ComputeCapArithmetic(t, tableguard.BlockCap),
			StrategyBlocks: map[string][]tableguard.Block{},
		}
		for _, s := range tableguard.Strategies(tableguard.BlockCap) {
			blocks := s.Split(t, tableguard.BlockCap)
			d.StrategyBlocks[s.Key] = blocks
			var b strings.Builder
			b.WriteString(fmt.Sprintf("# %s / %s（%s）\n", t.ID, s.Key, s.Name))
			b.WriteString(fmt.Sprintf("representation=%s protected=%v blocks=%d cap=%d\n\n",
				s.Rep, s.Protected, len(blocks), tableguard.BlockCap))
			for i, blk := range blocks {
				b.WriteString(fmt.Sprintf("\n----- BLOCK %d id=%s runes=%d has_header=%v kind=%s rows=%v -----\n",
					i, blk.ID, blk.Runes, blk.HasHeader, blk.Kind, blk.RowSpan))
				b.WriteString(blk.Text)
				if !strings.HasSuffix(blk.Text, "\n") {
					b.WriteString("\n")
				}
			}
			fname := filepath.Join(chunkDir, fmt.Sprintf("%s__%s.txt", t.ID, s.Key))
			if err := os.WriteFile(fname, []byte(b.String()), 0o644); err != nil {
				return err
			}
		}
		doc.Tables = append(doc.Tables, d)
		fmt.Printf("table %-10s rows=%2d L=%4d capFit=%-5v naiveChunks=%d\n",
			t.ID, len(t.Rows), t.Length(), d.Cap.FitsAtomic, d.Cap.NaiveChunks)
	}
	if err := tableguard.WriteJSON(filepath.Join(dir, "tables.json"), doc); err != nil {
		return err
	}
	fmt.Printf("wrote %s/tables.json and %s/*.txt\n", dir, chunkDir)
	return nil
}

func lineLengths(t *tableguard.Table) []int {
	lines := strings.Split(strings.TrimRight(t.MarkdownCompact(), "\n"), "\n")
	out := make([]int, len(lines))
	for i, l := range lines {
		out[i] = tableguard.RuneLen(l)
	}
	return out
}

// cmdCorpus 运行恒等式语料证明。
func cmdCorpus(args []string) error {
	out := "corpus.json"
	if len(args) >= 1 {
		out = args[0]
	}
	rep := tableguard.RunCorpusProof(tableguard.NewProofCorpus(), tableguard.BlockCap)
	if err := tableguard.WriteJSON(out, rep); err != nil {
		return err
	}
	fmt.Printf("corpus: T=%d split=%d headerLoss=%d identity=%v p_split=%.4f p_loss=%.4f\n",
		rep.TotalTables, rep.SplitTables, rep.HeaderLossTbl, rep.IdentityHolds, rep.SplitRate, rep.HeaderLossRate)
	for _, g := range rep.ByGroup {
		fmt.Printf("  group=%2d tables=%2d split=%2d loss=%2d rate=%.3f\n",
			g.Group, g.Tables, g.Split, g.HeaderLoss, g.HeaderLossRate)
	}
	return nil
}

// cmdCases 导出评测用例 JSONL。
func cmdCases(args []string) error {
	out := "cases.jsonl"
	if len(args) >= 1 {
		out = args[0]
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	n := 0
	for _, t := range allTables() {
		witness := t.ID == "tbl-fit4"
		for _, s := range tableguard.Strategies(tableguard.BlockCap) {
			blocks := s.Split(t, tableguard.BlockCap)
			for i, b := range blocks {
				c := tableguard.Case{
					CaseID:         fmt.Sprintf("%s/%s/%d", t.ID, s.Key, i),
					GroupRows:      len(t.Rows),
					TableID:        t.ID,
					StrategyKey:    s.Key,
					StrategyName:   s.Name,
					Representation: s.Rep,
					Protected:      s.Protected,
					Witness:        witness,
					BlockID:        b.ID,
					BlockIndex:     i,
					BlockCount:     len(blocks),
					ChunkText:      b.Text,
					TrueHeaders:    append([]string(nil), t.Header...),
					HeaderPresent:  b.HasHeader,
					OfflineGuess:   tableguard.OfflineGuessChunk(b.Text),
				}
				if err := enc.Encode(c); err != nil {
					return err
				}
				n++
			}
		}
	}
	fmt.Printf("wrote %d cases -> %s\n", n, out)
	return nil
}

// cmdScore 合并模型判定打分并产出矩阵/台账。
func cmdScore(args []string) error {
	// 手动解析，允许 --adjudicate 出现在位置参数之后（flag 包遇位置参数即停）。
	adjPath := ""
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--adjudicate":
			if i+1 >= len(args) {
				return fmt.Errorf("--adjudicate requires a path")
			}
			adjPath = args[i+1]
			i++
		case strings.HasPrefix(a, "--adjudicate="):
			adjPath = strings.TrimPrefix(a, "--adjudicate=")
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) < 3 {
		return fmt.Errorf("score requires <cases> <verdicts> <outDir> [--adjudicate <json>]")
	}
	casesPath, verdictsPath, outDir := pos[0], pos[1], pos[2]
	cases, err := tableguard.LoadCases(casesPath)
	if err != nil {
		return err
	}
	verdicts, err := tableguard.LoadVerdicts(verdictsPath)
	if err != nil {
		return err
	}
	adj, err := tableguard.LoadAdjudication(adjPath)
	if err != nil {
		return err
	}
	scores := tableguard.ScoreAll(cases, verdicts, adj)
	modelName := "unknown"
	for _, v := range verdicts {
		if v.Model != "" {
			modelName = v.Model
			break
		}
	}
	mx := tableguard.BuildMatrix(scores, tableguard.BlockCap, modelName)

	// 离线规则识别器对照（用 Case.OfflineGuess 构造合成判定）。
	offVerdicts := map[string]tableguard.Verdict{}
	for _, c := range cases {
		offVerdicts[c.CaseID] = tableguard.Verdict{CaseID: c.CaseID, OK: true, ParsedColumns: c.OfflineGuess, Model: "offline-type-voter"}
	}
	offScores := tableguard.ScoreAll(cases, offVerdicts, &tableguard.Adjudication{Positions: map[string]tableguard.PositionAdjudication{}})
	offMx := tableguard.BuildMatrix(offScores, tableguard.BlockCap, "offline-type-voter")

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	resultDoc := map[string]any{
		"model_matrix":      mx,
		"offline_matrix":    offMx,
		"adjudicated":       adjPath != "",
		"adjudication_path": adjPath,
		"case_count":        len(cases),
		"verdict_count":     len(verdicts),
	}
	if err := tableguard.WriteJSON(filepath.Join(outDir, "results.json"), resultDoc); err != nil {
		return err
	}
	if err := tableguard.WriteJSON(filepath.Join(outDir, "case_scores.json"), scores); err != nil {
		return err
	}
	if err := tableguard.WriteLedgerCSV(filepath.Join(outDir, "error_ledger.csv"), mx.ErrorRows); err != nil {
		return err
	}
	if err := tableguard.WriteAutoFlagQueue(filepath.Join(outDir, "auto_flags.csv"), scores); err != nil {
		return err
	}
	printMatrix(mx)
	fmt.Printf("\nerror ledger rows (manual confirmed): %d -> %s/error_ledger.csv\n", len(mx.ErrorRows), outDir)
	fmt.Printf("auto-flag queue -> %s/auto_flags.csv\n", outDir)
	return nil
}

func printMatrix(mx *tableguard.Matrix) {
	fmt.Printf("\n%-6s %-18s %5s %6s %8s %8s %8s %8s %8s\n",
		"rows", "strategy", "cases", "cols", "autoErr", "manErr", "autoRate", "manRate", "devPP")
	for _, c := range mx.Cells {
		label := c.StrategyKey
		if c.Witness {
			label = "WITNESS/" + label
		}
		fmt.Printf("%-6d %-18s %5d %6d %8d %8d %7.1f%% %7.1f%% %7.2f\n",
			c.GroupRows, label, c.Cases, c.JudgedColumns, c.AutoWrongCols, c.ManualWrongCols,
			c.AutoErrRate*100, c.ManualErrRate*100, c.DeviationPP)
	}
}

// cmdCheck 运行结构不变量自检（与 go test 同源，便于命令行快速验证）。
func cmdCheck() error {
	bad := 0
	for _, n := range tableguard.CanonicalGroups {
		t := tableguard.NewCanonicalTable(n)
		if problems := tableguard.AllProtectedSelfDescribing(t, tableguard.BlockCap); len(problems) > 0 {
			bad += len(problems)
			for _, p := range problems {
				fmt.Println("INVARIANT FAIL:", p)
			}
		}
	}
	w := tableguard.SmallFitWitness()
	if w.Length() > tableguard.BlockCap {
		fmt.Printf("WITNESS FAIL: fit table L=%d > %d\n", w.Length(), tableguard.BlockCap)
		bad++
	}
	rep := tableguard.RunCorpusProof(tableguard.NewProofCorpus(), tableguard.BlockCap)
	if !rep.IdentityHolds {
		fmt.Printf("IDENTITY FAIL: split=%d loss=%d\n", rep.SplitTables, rep.HeaderLossTbl)
		bad++
	}
	// 6 行规范表必须恰好被基线切成两块且后块无表头。
	g6 := tableguard.NewCanonicalTable(6)
	p6 := tableguard.ProveTable(g6, tableguard.BlockCap, tableguard.DefaultOverlap)
	fmt.Printf("g6: L=%d chunks=%d headerLoss=%v headerlessDataChunks=%d torn=%d\n",
		p6.LengthRunes, p6.ChunkCount, p6.HeaderLoss, p6.HeaderlessDataChunks, p6.TornFragmentChunks)
	if p6.ChunkCount != 2 || !p6.HeaderLoss {
		fmt.Println("G6 INCIDENT REPRO FAIL")
		bad++
	}
	if bad > 0 {
		return fmt.Errorf("%d invariant failures", bad)
	}
	fmt.Println("all tableguard invariants OK")
	return nil
}
