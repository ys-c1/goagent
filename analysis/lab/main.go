// Command lab 是停用词分析的实验台：
// 全部评分调用仓库生产代码 internal/retrieve（同一套 Terms 分词与 BM25-lite 公式），
// 停用词表与 8 条规则来自 internal/stopword（200 词单一事实源）。
//
// 用法（仓库根目录）：
//
//	go run ./analysis/lab -data=analysis/data -out=analysis/results
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"goagent/internal/chunk"
	"goagent/internal/model"
	"goagent/internal/retrieve"
	"goagent/internal/stopword"
)

// ---------- 数据结构 ----------

type CorpusDoc struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Module string `json:"module"`
	Text   string `json:"text"`
}

type CorpusFile struct {
	ChunkSize int         `json:"chunkSize"`
	Overlap   int         `json:"overlap"`
	Docs      []CorpusDoc `json:"docs"`
}

type QueryDef struct {
	ID     string   `json:"id"`
	Group  string   `json:"group"`
	Type   string   `json:"type"`
	Family string   `json:"family,omitempty"`
	Text   string   `json:"text"`
	Intent []string `json:"intent,omitempty"`
}

type QueryFile struct {
	TopK     int        `json:"topK"`
	Examples []QueryDef `json:"examples"`
	Eval     []QueryDef `json:"eval"`
	Exp1     []QueryDef `json:"exp1"`
}

type Ann struct {
	GoldDocs []string `json:"gold_docs"`
	Note     string   `json:"note"`
}

type AnnFile struct {
	Annotator string         `json:"annotator"`
	Method    string         `json:"method"`
	Labels    map[string]Ann `json:"labels"`
}

type HitOut struct {
	Rank         int     `json:"rank"`
	ChunkID      string  `json:"chunk_id"`
	DocID        string  `json:"doc_id"`
	Title        string  `json:"title"`
	Score        float64 `json:"score"`
	QShareNarrow float64 `json:"qshare_narrow"`
	QShareMorph  float64 `json:"qshare_morph"`
	Relevant     bool    `json:"relevant"`
}

type RunResult struct {
	ConfigID      string   `json:"config"`
	Mode          string   `json:"mode"`
	Masked        string   `json:"masked,omitempty"`
	Terms         []string `json:"terms"`
	Hits          []HitOut `json:"hits"`
	False10       int      `json:"false10"`
	False3        int      `json:"false3"`
	Returned10    int      `json:"returned10"`
	Recall10      float64  `json:"recall10"`
	MRR10         float64  `json:"mrr10"`
	GoldRank      int      `json:"gold_rank"`
	GoldBestScore float64  `json:"gold_best_score"`
	FQ10          int      `json:"fq10"` // 不相关且疑问项得分占比>=0.5 的条数（机器归因误召）
	QDom10        int      `json:"qdom10"`
}

type QueryRun struct {
	ID          string                `json:"id"`
	Group       string                `json:"group"`
	Type        string                `json:"type"`
	Text        string                `json:"text"`
	Gold        []string              `json:"gold"`
	QWordRatio  float64               `json:"q_word_ratio"`
	QMorphRatio float64               `json:"q_morph_ratio"`
	Configs     map[string]*RunResult `json:"configs"`
}

type Exp1Variant struct {
	ID            string         `json:"id"`
	Family        string         `json:"family"`
	Text          string         `json:"text"`
	Intent        []string       `json:"intent"`
	QWordRatio    float64        `json:"q_word_ratio"`
	QMorphRatio   float64        `json:"q_morph_ratio"`
	QShareAgg10   float64        `json:"qshare_agg10"`
	OverlapQAt10  float64        `json:"overlap_q_only_at10"`
	OverlapCAt10  float64        `json:"overlap_content_only_at10"`
	SpearmanFullQ *float64       `json:"spearman_full_qonly"`
	GoldRankFull  int            `json:"gold_rank_full"`
	GoldRankQ     int            `json:"gold_rank_qonly"`
	GoldRankC     int            `json:"gold_rank_contentonly"`
	TopFull       []IDTitleScore `json:"top_full"`
	TopQOnly      []IDTitleScore `json:"top_qonly"`
	TopContent    []IDTitleScore `json:"top_content_only"`
}

type IDTitleScore struct {
	ChunkID string  `json:"chunk_id"`
	DocID   string  `json:"doc_id"`
	Title   string  `json:"title"`
	Score   float64 `json:"score"`
}

type E1Dive struct {
	Query   string           `json:"query"`
	Gold    []string         `json:"gold"`
	Full    []HitOut         `json:"full_top10"`
	QOnly   []IDTitleScore   `json:"qonly_top10"`
	Content []IDTitleScore   `json:"contentonly_top10"`
	Contrib []TermContribOut `json:"contributions"`
}

type TermContribOut struct {
	Term  string  `json:"term"`
	TF    int     `json:"tf"`
	IDF   float64 `json:"idf"`
	Score float64 `json:"score"`
	IsQ   bool    `json:"is_q_morph"`
}

// ---------- 疑问语素 / 疑问头词 ----------

var qMorphemes = map[rune]bool{
	'怎': true, '么': true, '如': true, '何': true, '啥': true, '什': true,
	'哪': true, '谁': true, '几': true, '多': true, '久': true, '吗': true,
	'呢': true, '吧': true, '啊': true, '呀': true, '哇': true, '哦': true,
	'噢': true, '喔': true, '哈': true, '嘛': true, '呗': true, '啦': true,
	'喽': true, '啰': true, '欸': true, '哎': true, '唉': true, '咦': true,
	'嘿': true, '哼': true, '呸': true, '嗯': true, '呃': true, '咋': true,
}

// qHeadWords 是计算「疑问词占比」用的最小疑问成分词典（不含「怎么配置」
// 这类动宾句式组合，避免把动作词字数计入疑问成分）。
var qHeadWords = []string{
	"怎么", "怎样", "怎么样", "如何", "咋", "咋办", "怎么办", "怎么着",
	"为什么", "为何", "为啥", "何以", "何故", "凭什么",
	"什么", "啥", "何谓", "何为", "什么样", "什么是", "什么叫",
	"哪", "哪些", "哪个", "哪种", "哪款", "哪儿", "哪里", "哪边", "何处",
	"谁", "哪位", "在哪", "在哪里",
	"多少", "几", "几个", "几号", "几时", "什么时候", "何时", "多久",
	"多长时间", "几次", "几点", "哪天",
	"是不是", "是否", "能不能", "能否", "可不可以", "可否", "有没有",
	"有无", "会不会", "要不要", "行不行", "对不对", "好不好", "是吗",
	"好吗", "对吗", "行吗", "可以吗", "能吗", "是吧", "对吧",
	"吗", "呢", "吧", "啊", "呀", "哇", "哦", "噢", "喔", "哈", "嘛",
	"呗", "啦", "喽", "嗯", "呃", "哎", "唉", "咦", "嘿", "哎呀", "啊呀",
	"请问",
}

func isQMorphTerm(t string) bool {
	for _, r := range t {
		if qMorphemes[r] {
			return true
		}
	}
	return false
}

// qSurfaceSet 是词表中 Class 1-7 词条经生产分词器展开后的全部词项表面
// （如「是不是」→ 是不/不是，「为什么」→ 为什/什么），
// 用于把三字节疑问句式在二元索引中的残留表面项识别为疑问项。
var qSurfaceSet = map[string]bool{}

// termIsQ 判定一个切分词项是否承载疑问/语气成分：
// 命中词表表面展开，或含疑问/语气语素（覆盖跨词边界二元项，如 么用/用啊）。
func termIsQ(t string) bool {
	return qSurfaceSet[t] || isQMorphTerm(t)
}

func hanCount(s string) int {
	n := 0
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			n++
		}
	}
	return n
}

// qWordRatio 用疑问头词词典做最长匹配，统计疑问成分覆盖的汉字占比。
func qWordRatio(text string, qhead map[string]bool, maxLen int) float64 {
	total := hanCount(text)
	if total == 0 {
		return 0
	}
	runes := []rune(text)
	covered := 0
	for i := 0; i < len(runes); {
		if !unicode.Is(unicode.Han, runes[i]) {
			i++
			continue
		}
		best := ""
		for L := maxLen; L >= 1; L-- {
			if i+L > len(runes) {
				continue
			}
			piece := string(runes[i : i+L])
			if qhead[piece] {
				best = piece
				break
			}
		}
		if best != "" {
			covered += len([]rune(best))
			i += len([]rune(best))
		} else {
			i++
		}
	}
	return float64(covered) / float64(total)
}

func qMorphRatio(text string) float64 {
	total := hanCount(text)
	if total == 0 {
		return 0
	}
	q := 0
	for _, r := range text {
		if unicode.Is(unicode.Han, r) && qMorphemes[r] {
			q++
		}
	}
	return float64(q) / float64(total)
}

// maskByWords 用词典最长匹配分词，只删除命中 stops 的整词；
// 非汉字字符原样保留。词典含领域内容词时，单字停用词不会切断实词。
func maskByWords(s string, stops, dict map[string]bool, maxDictLen int) string {
	var b strings.Builder
	runes := []rune(s)
	for i := 0; i < len(runes); {
		r := runes[i]
		if !unicode.Is(unicode.Han, r) {
			b.WriteRune(r)
			i++
			continue
		}
		best := ""
		for L := maxDictLen; L >= 1; L-- {
			if i+L > len(runes) {
				continue
			}
			piece := string(runes[i : i+L])
			if dict[piece] {
				best = piece
				break
			}
		}
		if best != "" {
			if !stops[best] {
				b.WriteString(best)
			}
			i += len([]rune(best))
		} else {
			b.WriteRune(r)
			i++
		}
	}
	return b.String()
}

// ---------- 排名/统计小工具 ----------

func rankOfGold(order []model.Hit, gold map[string]bool) int {
	for i, h := range order {
		if gold[h.Chunk.DocID] {
			return i + 1
		}
	}
	return 999
}

func overlapIDs(a, b []model.Hit, k int) float64 {
	ma := map[string]bool{}
	for i, h := range a {
		if i >= k {
			break
		}
		ma[h.Chunk.ID] = true
	}
	n := 0
	for i, h := range b {
		if i >= k {
			break
		}
		if ma[h.Chunk.ID] {
			n++
		}
	}
	return float64(n) / float64(k)
}

func averageRanks(v []float64) []float64 {
	idx := make([]int, len(v))
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(a, b int) bool { return v[idx[a]] < v[idx[b]] })
	ranks := make([]float64, len(v))
	for s := 0; s < len(idx); {
		e := s + 1
		for e < len(idx) && v[idx[e]] == v[idx[s]] {
			e++
		}
		avg := float64(s+1+e) / 2.0 // 平均名次（1 基）
		for k := s; k < e; k++ {
			ranks[idx[k]] = avg
		}
		s = e
	}
	return ranks
}

func pearson(a, b []float64) float64 {
	n := len(a)
	if n < 2 {
		return math.NaN()
	}
	var ma, mb float64
	for i := range a {
		ma += a[i]
		mb += b[i]
	}
	ma /= float64(n)
	mb /= float64(n)
	var num, da, db float64
	for i := range a {
		x, y := a[i]-ma, b[i]-mb
		num += x * y
		da += x * x
		db += y * y
	}
	if da == 0 || db == 0 {
		return math.NaN()
	}
	return num / math.Sqrt(da*db)
}

func spearman(x, y []float64) float64 {
	return pearson(averageRanks(x), averageRanks(y))
}

// ---------- 主流程 ----------

func main() {
	dataDir := flag.String("data", "analysis/data", "数据目录")
	outDir := flag.String("out", "analysis/results", "结果输出目录")
	flag.Parse()

	if err := run(*dataDir, *outDir); err != nil {
		fmt.Fprintln(os.Stderr, "lab failed:", err)
		os.Exit(1)
	}
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func run(dataDir, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	// 1. 词表产物（单一事实源 internal/stopword）。
	if err := dumpStopwordArtifacts(dataDir); err != nil {
		return err
	}
	counts := stopword.ClassCount()
	fmt.Printf("词表: %d 词 / %d 词类规则; 各类计数 %v; 旧虚词表 %d 词\n",
		len(stopword.Words), len(stopword.Classes), counts, len(stopword.BaseWords))

	// 2. 语料切分 + 建索引（生产代码）。
	var cf CorpusFile
	if err := readJSON(filepath.Join(dataDir, "corpus.json"), &cf); err != nil {
		return err
	}
	titleOf := map[string]string{}
	moduleOf := map[string]string{}
	var chunks []model.Chunk
	for _, d := range cf.Docs {
		titleOf[d.ID] = d.Title
		moduleOf[d.ID] = d.Module
		cs, err := chunk.Split(model.Doc{ID: d.ID, Text: d.Text}, cf.ChunkSize, cf.Overlap)
		if err != nil {
			return fmt.Errorf("chunk %s: %w", d.ID, err)
		}
		chunks = append(chunks, cs...)
	}
	ix := retrieve.NewIndex(chunks)
	fmt.Printf("语料: %d 篇文档 -> %d 个块 (chunkSize=%d overlap=%d)\n",
		len(cf.Docs), len(chunks), cf.ChunkSize, cf.Overlap)

	chunkDump := make([]map[string]string, 0, len(chunks))
	for _, c := range chunks {
		chunkDump = append(chunkDump, map[string]string{
			"id": c.ID, "doc_id": c.DocID, "title": titleOf[c.DocID],
			"module": moduleOf[c.DocID], "text": c.Text,
		})
	}
	if err := writeJSON(filepath.Join(outDir, "chunks.json"), chunkDump); err != nil {
		return err
	}

	// 3. 问句与人工标注。
	var qf QueryFile
	if err := readJSON(filepath.Join(dataDir, "queries.json"), &qf); err != nil {
		return err
	}
	var af AnnFile
	if err := readJSON(filepath.Join(dataDir, "annotations.json"), &af); err != nil {
		return err
	}
	lex := loadLexicon(filepath.Join(dataDir, "content_lexicon.txt"))
	fmt.Printf("内容词典: %d 词; 标注人: %s\n", len(lex), af.Annotator)

	fullSet := stopword.Set()
	baseSet := stopword.BaseSet()
	qSet := stopword.QuestionSet()
	for _, w := range stopword.Words {
		if w.Class <= 7 {
			for _, t := range retrieve.Terms(w.Text) {
				qSurfaceSet[t] = true
			}
		}
	}
	qHead := map[string]bool{}
	maxQHeadLen := 0
	for _, w := range qHeadWords {
		qHead[w] = true
		if n := len([]rune(w)); n > maxQHeadLen {
			maxQHeadLen = n
		}
	}
	dictFull := mergeSet(fullSet, lex)
	dictBase := mergeSet(baseSet, lex)
	maxDictLen := maxLen(dictFull)

	topK := qf.TopK
	if topK <= 0 {
		topK = 10
	}

	// 4. 配置。
	configs := []struct {
		ID   string
		Mode string
	}{
		{"M0-raw", "raw"},
		{"M1-legacy-seg", "segment-base"},
		{"M2-rules-seg", "segment-full"},
		{"M1-legacy-termfilter", "termfilter-base"},
		{"M2-rules-termfilter", "termfilter-full"},
	}

	allQueries := append(append([]QueryDef{}, qf.Examples...), qf.Eval...)
	queryRuns := make([]*QueryRun, 0, len(allQueries))
	var e1Dive *E1Dive

	for _, qd := range allQueries {
		ann, ok := af.Labels[qd.ID]
		if !ok {
			return fmt.Errorf("缺少人工标注: %s", qd.ID)
		}
		gold := map[string]bool{}
		for _, g := range ann.GoldDocs {
			gold[g] = true
		}
		qr := &QueryRun{
			ID: qd.ID, Group: qd.Group, Type: qd.Type, Text: qd.Text,
			Gold:        ann.GoldDocs,
			QWordRatio:  qWordRatio(qd.Text, qHead, maxQHeadLen),
			QMorphRatio: qMorphRatio(qd.Text),
			Configs:     map[string]*RunResult{},
		}

		for _, cfg := range configs {
			var qterms []string
			var masked string
			switch cfg.Mode {
			case "raw":
				qterms = retrieve.Terms(qd.Text)
			case "segment-base":
				masked = maskByWords(qd.Text, baseSet, dictBase, maxDictLen)
				qterms = retrieve.Terms(masked)
			case "segment-full":
				masked = maskByWords(qd.Text, fullSet, dictFull, maxDictLen)
				qterms = retrieve.Terms(masked)
			case "termfilter-base":
				qterms = stopword.FilterTerms(retrieve.Terms(qd.Text), baseSet)
			case "termfilter-full":
				qterms = stopword.FilterTerms(retrieve.Terms(qd.Text), fullSet)
			}
			rr := scoreRun(ix, qterms, qd.Text, masked, cfg.ID, cfg.Mode, topK, gold, titleOf, qSet)
			qr.Configs[cfg.ID] = rr

			if qd.ID == "E1" && cfg.ID == "M0-raw" {
				e1Dive = buildE1Dive(ix, qd.Text, ann.GoldDocs, titleOf)
			}
		}
		queryRuns = append(queryRuns, qr)

		// 控制台速览。
		m0 := qr.Configs["M0-raw"]
		m2 := qr.Configs["M2-rules-seg"]
		fmt.Printf("%-7s %-5s qw=%.2f qm=%.2f | M0 false=%2d mrr=%.2f gr=%-4d | M2 false=%2d mrr=%.2f gr=%-4d mask=%q\n",
			qr.ID, qr.Group, qr.QWordRatio, qr.QMorphRatio,
			m0.False10, m0.MRR10, m0.GoldRank, m2.False10, m2.MRR10, m2.GoldRank, m2.Masked)
	}

	if err := writeJSON(filepath.Join(outDir, "runs.json"), map[string]any{
		"topK":    topK,
		"configs": configs,
		"queries": queryRuns,
	}); err != nil {
		return err
	}
	if e1Dive != nil {
		if err := writeJSON(filepath.Join(outDir, "e1_dive.json"), e1Dive); err != nil {
			return err
		}
	}

	// 5. Exp1 占比梯度实验。
	variants := make([]Exp1Variant, 0, len(qf.Exp1))
	for _, v := range qf.Exp1 {
		ev := runExp1Variant(ix, v, titleOf, qHead, maxQHeadLen)
		variants = append(variants, ev)
	}
	if err := writeJSON(filepath.Join(outDir, "exp1.json"), map[string]any{"variants": variants}); err != nil {
		return err
	}
	fmt.Println("\nExp1 占比梯度:")
	for _, v := range variants {
		sp := "  null"
		if v.SpearmanFullQ != nil {
			sp = fmt.Sprintf("%.3f", *v.SpearmanFullQ)
		}
		fmt.Printf("%-4s qw=%.2f qm=%.2f qshare=%.2f ovQ=%.2f ovC=%.2f rhoFQ=%s gr full/q/c=%d/%d/%d %s\n",
			v.ID, v.QWordRatio, v.QMorphRatio, v.QShareAgg10, v.OverlapQAt10, v.OverlapCAt10,
			sp, v.GoldRankFull, v.GoldRankQ, v.GoldRankC, v.Text)
	}
	fmt.Println("\n完成。结果写入", outDir)
	return nil
}

func loadLexicon(path string) map[string]bool {
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	m := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m[line] = true
	}
	return m
}

func mergeSet(a, b map[string]bool) map[string]bool {
	m := make(map[string]bool, len(a)+len(b))
	for k := range a {
		m[k] = true
	}
	for k := range b {
		m[k] = true
	}
	return m
}

func maxLen(m map[string]bool) int {
	n := 0
	for w := range m {
		if l := len([]rune(w)); l > n {
			n = l
		}
	}
	return n
}

func dumpStopwordArtifacts(dataDir string) error {
	// stopwords200.txt：恰好 200 行，每行一个词（类顺序）。
	var sb strings.Builder
	for _, w := range stopword.Words {
		sb.WriteString(w.Text)
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dataDir, "stopwords200.txt"), []byte(sb.String()), 0o644); err != nil {
		return err
	}
	type classOut struct {
		ID     int      `json:"id"`
		Name   string   `json:"name"`
		Rule   string   `json:"rule"`
		Legacy bool     `json:"legacy"`
		Count  int      `json:"count"`
		Words  []string `json:"words"`
	}
	counts := stopword.ClassCount()
	out := struct {
		Total     int        `json:"total"`
		RuleCount int        `json:"rule_count"`
		Classes   []classOut `json:"classes"`
	}{Total: len(stopword.Words), RuleCount: len(stopword.Classes)}
	for i, c := range stopword.Classes {
		co := classOut{ID: c.ID, Name: c.Name, Rule: c.Rule, Legacy: c.Legacy, Count: counts[i]}
		for _, w := range stopword.Words {
			if w.Class == c.ID {
				co.Words = append(co.Words, w.Text)
			}
		}
		out.Classes = append(out.Classes, co)
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, "stopwords_rules.json"), append(b, '\n'), 0o644)
}

// scoreRun 执行一种配置的检索并计算人工标注比对指标。
func scoreRun(ix *retrieve.Index, qterms []string, rawText, masked, cfgID, mode string,
	topK int, gold map[string]bool, titleOf map[string]string, qSet map[string]bool) *RunResult {
	sc := ix.Score(qterms)
	all := retrieve.TopK(sc, len(sc)) // 全量正分排序，用于 gold rank / best score
	top := all
	if len(top) > topK {
		top = top[:topK]
	}
	byID := map[string]retrieve.ScoredChunk{}
	for _, s := range sc {
		byID[s.Chunk.ID] = s
	}

	rr := &RunResult{ConfigID: cfgID, Mode: mode, Masked: masked, Terms: qterms, Hits: []HitOut{}}
	firstRel := 0
	for i, h := range top {
		s := byID[h.Chunk.ID]
		var qn, qm, tot float64
		for _, tc := range s.Terms {
			tot += tc.Score
			if qSet[tc.Term] {
				qn += tc.Score
			}
			if termIsQ(tc.Term) {
				qm += tc.Score
			}
		}
		rel := gold[h.Chunk.DocID]
		hh := HitOut{
			Rank: i + 1, ChunkID: h.Chunk.ID, DocID: h.Chunk.DocID,
			Title: titleOf[h.Chunk.DocID], Score: h.BM25, Relevant: rel,
		}
		if tot > 0 {
			hh.QShareNarrow = qn / tot
			hh.QShareMorph = qm / tot
		}
		rr.Hits = append(rr.Hits, hh)
		if !rel {
			rr.False10++
			if i < 3 {
				rr.False3++
			}
			if hh.QShareMorph >= 0.5 {
				rr.FQ10++
			}
		}
		if hh.QShareMorph >= 0.5 {
			rr.QDom10++
		}
		if rel && firstRel == 0 {
			firstRel = i + 1
		}
	}
	rr.Returned10 = len(top)
	// Recall@10（文档级 gold）。
	hitDocs := map[string]bool{}
	for _, h := range top {
		hitDocs[h.Chunk.DocID] = true
	}
	goldN := len(gold)
	gotGold := 0
	bestGold := 0.0
	for g := range gold {
		if hitDocs[g] {
			gotGold++
		}
	}
	if goldN > 0 {
		rr.Recall10 = float64(gotGold) / float64(goldN)
	}
	if firstRel > 0 {
		rr.MRR10 = 1.0 / float64(firstRel)
	}
	rr.GoldRank = rankOfGold(all, gold)
	for _, h := range all {
		if gold[h.Chunk.DocID] && h.BM25 > bestGold {
			bestGold = h.BM25
		}
	}
	rr.GoldBestScore = bestGold
	return rr
}

func toIDTitle(sc []model.Hit, k int, titleOf map[string]string) []IDTitleScore {
	out := []IDTitleScore{}
	for i, h := range sc {
		if i >= k {
			break
		}
		out = append(out, IDTitleScore{ChunkID: h.Chunk.ID, DocID: h.Chunk.DocID,
			Title: titleOf[h.Chunk.DocID], Score: h.BM25})
	}
	return out
}

func buildE1Dive(ix *retrieve.Index, text string, goldDocs []string, titleOf map[string]string) *E1Dive {
	gold := map[string]bool{}
	for _, g := range goldDocs {
		gold[g] = true
	}
	qterms := retrieve.Terms(text)
	sc := ix.Score(qterms)
	all := retrieve.TopK(sc, len(sc))
	top10 := all
	if len(top10) > 10 {
		top10 = top10[:10]
	}
	byID := map[string]retrieve.ScoredChunk{}
	for _, s := range sc {
		byID[s.Chunk.ID] = s
	}
	full := []HitOut{}
	for i, h := range top10 {
		s := byID[h.Chunk.ID]
		var qm, tot float64
		for _, tc := range s.Terms {
			tot += tc.Score
			if termIsQ(tc.Term) {
				qm += tc.Score
			}
		}
		hh := HitOut{Rank: i + 1, ChunkID: h.Chunk.ID, DocID: h.Chunk.DocID,
			Title: titleOf[h.Chunk.DocID], Score: h.BM25, Relevant: gold[h.Chunk.DocID]}
		if tot > 0 {
			hh.QShareMorph = qm / tot
		}
		full = append(full, hh)
	}
	// 逐词贡献（取排名第一的块做代表，同时给全部词项汇总）。
	agg := map[string]*TermContribOut{}
	for _, s := range sc {
		if s.Chunk.ID != top10[0].Chunk.ID {
			continue
		}
		for _, tc := range s.Terms {
			a := agg[tc.Term]
			if a == nil {
				a = &TermContribOut{Term: tc.Term, TF: tc.TF, IDF: tc.IDF, IsQ: termIsQ(tc.Term)}
				agg[tc.Term] = a
			}
			a.Score += tc.Score
		}
	}
	contrib := []TermContribOut{}
	for _, a := range agg {
		contrib = append(contrib, *a)
	}
	sort.Slice(contrib, func(i, j int) bool { return contrib[i].Score > contrib[j].Score })

	qOnlyTerms, cOnlyTerms := splitQTerms(qterms)
	topQ := retrieve.TopK(ix.Score(qOnlyTerms), len(sc))
	topC := retrieve.TopK(ix.Score(cOnlyTerms), len(sc))
	return &E1Dive{
		Query: text, Gold: goldDocs, Full: full,
		QOnly:   toIDTitle(topQ, 10, titleOf),
		Content: toIDTitle(topC, 10, titleOf),
		Contrib: contrib,
	}
}

func splitQTerms(qterms []string) (q, c []string) {
	for _, t := range qterms {
		if termIsQ(t) {
			q = append(q, t)
		} else {
			c = append(c, t)
		}
	}
	return
}

func runExp1Variant(ix *retrieve.Index, v QueryDef, titleOf map[string]string,
	qHead map[string]bool, maxQHeadLen int) Exp1Variant {
	qterms := retrieve.Terms(v.Text)
	scFull := ix.Score(qterms)
	fullOrder := retrieve.TopK(scFull, len(scFull))

	qT, cT := splitQTerms(qterms)
	scQ := ix.Score(qT)
	scC := ix.Score(cT)
	qOrder := retrieve.TopK(scQ, len(scQ))
	cOrder := retrieve.TopK(scC, len(scC))

	intent := map[string]bool{}
	for _, g := range v.Intent {
		intent[g] = true
	}

	// top10 聚合的疑问得分占比。
	byIDFull := map[string]retrieve.ScoredChunk{}
	for _, s := range scFull {
		byIDFull[s.Chunk.ID] = s
	}
	var qSum, totSum float64
	for i, h := range fullOrder {
		if i >= 10 {
			break
		}
		for _, tc := range byIDFull[h.Chunk.ID].Terms {
			totSum += tc.Score
			if termIsQ(tc.Term) {
				qSum += tc.Score
			}
		}
	}
	qShare := 0.0
	if totSum > 0 {
		qShare = qSum / totSum
	}

	var rho *float64
	if len(qT) > 0 {
		vecQ := make([]float64, len(scFull))
		for i := range scQ {
			vecQ[i] = scQ[i].Score
		}
		r := spearman(scoreVec(scFull), vecQ)
		if !math.IsNaN(r) {
			rho = &r
		}
	}

	return Exp1Variant{
		ID: v.ID, Family: v.Family, Text: v.Text, Intent: v.Intent,
		QWordRatio:    qWordRatio(v.Text, qHead, maxQHeadLen),
		QMorphRatio:   qMorphRatio(v.Text),
		QShareAgg10:   qShare,
		OverlapQAt10:  overlapIDs(fullOrder, qOrder, 10),
		OverlapCAt10:  overlapIDs(fullOrder, cOrder, 10),
		SpearmanFullQ: rho,
		GoldRankFull:  rankOfGold(fullOrder, intent),
		GoldRankQ:     rankOfGold(qOrder, intent),
		GoldRankC:     rankOfGold(cOrder, intent),
		TopFull:       toIDTitle(fullOrder, 10, titleOf),
		TopQOnly:      toIDTitle(qOrder, 10, titleOf),
		TopContent:    toIDTitle(cOrder, 10, titleOf),
	}
}

func scoreVec(sc []retrieve.ScoredChunk) []float64 {
	v := make([]float64, len(sc))
	for i, s := range sc {
		v[i] = s.Score
	}
	return v
}
