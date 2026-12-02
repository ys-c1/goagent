// Package align 研究「整段答案共用一个引用」与「按句引用」两种引用方式的错位规律。
//
// 术语：
//   - 句子（Sentence）：答案按句末标点切出的一句，带人工标定的金标片段号 Gold。
//   - 整体引用（Whole）：只对问题检索一次，把问题级头号片段作为同一个引用
//     挂到答案的每一句上。引用与句子无关，无法区分各句的依据。
//   - 逐句引用（PerSentence）：对每一句单独检索，引用该句的头号片段。
//   - 按句对齐（PerSentenceAligned）：逐句检索后还要过支撑度门槛，
//     撑不住的句子弃引——没有依据的句子不应该有引用。
//   - 片段（Chunk）：语料被切成的 8 个块，编号 1..8。
//
// 本包不做生成，只做可复算的检索、对齐判定与四组实验；所有数字都能用
// go test ./internal/align 与 go run ./cmd/align-demo 重现。
package align

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"goagent/internal/model"
	"goagent/internal/retrieve"
)

const (
	// ChunkCount 是示例片段数：八块。
	ChunkCount = 8
	// Tau 是「片段支撑句子」的二元组重合度阈值。
	Tau = 0.5
	// GroupNs 是四组句数。示例端点取 3 与 12，中间补 6 与 9。
	GroupNs = "3,6,9,12"
)

// Question 是答案对应的问题，只覆盖第 1 块（计费/超限/429）。
// 答案第 2 句起讲的是预算、幂等、日志等其它块，于是问题级的整体引用
// 会把第 1 块挂到所有句子上——这就是「第二句挂了第一句的引用」。
const Question = "计费超限会返回什么？"

// Corpus 是八块示例语料。每块一个独立事实，词面刻意保持可区分，
// 以便逐句检索能稳定命中各自的块。
var Corpus = []string{
	"计费按租户隔离，超限请求返回 429。",        // 1 计费
	"重试必须带幂等键，否则可能重复扣费。",         // 2 幂等
	"日志保留三十天，审计可按租户检索。",          // 3 日志
	"召回先做 BM25 粗排，再按融合分重排。",      // 4 召回
	"上下文按 token 预算裁剪，超预算的块会被丢弃。", // 5 预算
	"流式响应按 SSE 增量拼接，终止帧不算正文。",    // 6 流式
	"工具调用超过步数上限会立即失败。",           // 7 工具
	"需要确认的工具在人工拒绝时记为 skipped。",   // 8 人工确认
}

// SampleSentences 是答案的十二句示例，每句带人工标定的金标片段号。
// 第 1 句由第 1 块（问题命中块）支撑，第 2~11 句各由别的块支撑，
// 第 12 句没有任何片段支撑（Gold=0），用于验证「无依据必须弃引」。
// 因此问题级整体引用只能覆盖第 1 句，第 2 句起必然错位——
// 这正是「第二句的结论挂了引用，点开却是第一句的依据」的最小现场。
var SampleSentences = []Sentence{
	{No: 1, Gold: 1, Text: "计费超限时返回 429。"},
	{No: 2, Gold: 5, Text: "上下文超预算时整块被丢弃。"},
	{No: 3, Gold: 2, Text: "重试必须带幂等键。"},
	{No: 4, Gold: 2, Text: "缺少幂等键可能重复扣费。"},
	{No: 5, Gold: 3, Text: "日志保留三十天。"},
	{No: 6, Gold: 3, Text: "审计可以按租户检索日志。"},
	{No: 7, Gold: 4, Text: "召回先做 BM25 粗排。"},
	{No: 8, Gold: 4, Text: "再按融合分重排。"},
	{No: 9, Gold: 6, Text: "流式响应按 SSE 增量拼接。"},
	{No: 10, Gold: 6, Text: "终止帧不算正文。"},
	{No: 11, Gold: 7, Text: "工具调用超过步数上限立即失败。"},
	{No: 12, Gold: 0, Text: "超额部分按阶梯价计费。"},
}

// Sentence 是一句答案。Gold 是人工标定的支撑片段号（1..8，0 表示无依据）。
type Sentence struct {
	No   int
	Gold int
	Text string
}

// Chunk 是检索单元：编号与原文。
type Chunk struct {
	No   int
	Text string
}

// CorpusChunks 把 Corpus 编号成块。
func CorpusChunks() []Chunk {
	out := make([]Chunk, len(Corpus))
	for i, t := range Corpus {
		out[i] = Chunk{No: i + 1, Text: t}
	}
	return out
}

// Index 用仓库真实的 retrieve 包建索引，保证检索口径与线上一致。
func Index() *retrieve.Index {
	cs := make([]model.Chunk, len(Corpus))
	for i, t := range Corpus {
		cs[i] = model.Chunk{
			ID:    fmt.Sprintf("c%d", i+1),
			DocID: "c",
			Text:  t,
			Start: 0,
			End:   len([]rune(t)),
		}
	}
	return retrieve.NewIndex(cs)
}

// chunkNo 从块的稳定 ID（c1..c8）取编号。
func chunkNo(id string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(id, "c"))
	if err != nil || n < 1 || n > ChunkCount {
		return 0
	}
	return n
}

// Top 对 query 检索并返回头号片段号与分数；没有命中返回 (0,0)。
func Top(ix *retrieve.Index, query string) (int, float64) {
	hits := ix.Search(query, 1)
	if len(hits) == 0 {
		return 0, 0
	}
	return chunkNo(hits[0].Chunk.ID), hits[0].BM25
}

// Terms 是分词口径：与 internal/retrieve 一致（CJK 二元组、ASCII 连续词）。
func Terms(s string) []string {
	s = strings.ToLower(s)
	var out []string
	var cjk []rune
	var word []rune
	flushCJK := func() {
		if len(cjk) == 1 {
			out = append(out, string(cjk))
		} else {
			for i := 0; i+1 < len(cjk); i++ {
				out = append(out, string(cjk[i:i+2]))
			}
		}
		cjk = cjk[:0]
	}
	flushWord := func() {
		if len(word) >= 2 {
			out = append(out, string(word))
		}
		word = word[:0]
	}
	for _, r := range s {
		switch {
		case r == ' ' || r == '\n' || r == '\t' || r == '，' || r == '。' || r == '；' ||
			r == ',' || r == '.' || r == '？' || r == '！' || r == '：':
			flushCJK()
			flushWord()
		case r > 127:
			flushWord()
			cjk = append(cjk, r)
		default:
			flushCJK()
			word = append(word, r)
		}
	}
	flushCJK()
	flushWord()
	return out
}

// Overlap 是「片段支撑句子」的二元组重合度：
// 句子词项落在片段词项集合里的比例，范围 [0,1]。
func Overlap(sentence, chunk string) float64 {
	st := Terms(sentence)
	if len(st) == 0 {
		return 0
	}
	ct := map[string]bool{}
	for _, t := range Terms(chunk) {
		ct[t] = true
	}
	hit := 0
	for _, t := range st {
		if ct[t] {
			hit++
		}
	}
	return float64(hit) / float64(len(st))
}

// unigramOverlap 是单字口径的支撑度，用于「关键词是否真的在片段里」的复核证据。
// 二元组口径对短句偏严：短句只有 4~7 个二元组，个别虚词对不上就会跌破 τ。
func unigramOverlap(sentence, chunk string) float64 {
	st := unigrams(sentence)
	if len(st) == 0 {
		return 0
	}
	ct := map[string]bool{}
	for _, t := range unigrams(chunk) {
		ct[t] = true
	}
	hit := 0
	for _, t := range st {
		if ct[t] {
			hit++
		}
	}
	return float64(hit) / float64(len(st))
}

func unigrams(s string) []string {
	var out []string
	for _, r := range strings.ToLower(s) {
		if r > 127 && r != '，' && r != '。' && r != '？' && r != '！' && r != '：' && r != '；' {
			out = append(out, string(r))
		}
	}
	return out
}

// Withheld 表示一句因证据不足而不挂引用。
const Withheld = 0

// Cite 是一句的引用记录。
type Cite struct {
	Sentence int     // 句号
	Query    string  // 该次引用实际使用的检索 query
	Chunk    int     // 引用片段号；0 表示未引用
	Score    float64 // 检索分
	Overlap  float64 // 引用片段对该句的支撑度
}

// Result 是一组引用结果。
type Result struct {
	Mode     string // whole / per-sentence
	Cites    []Cite
	Calls    int // 实际检索调用次数
	CandSize int // 每次检索的候选域大小
}

// WholeResult 模拟「整体挂引用」：只对问题检索一次，所有句子共用同一个引用。
func WholeResult(ix *retrieve.Index, question string, sents []Sentence) Result {
	no, score := Top(ix, question)
	r := Result{Mode: "whole", CandSize: ChunkCount, Calls: 1}
	for _, s := range sents {
		ov := 0.0
		if no > 0 {
			ov = Overlap(s.Text, Corpus[no-1])
		}
		r.Cites = append(r.Cites, Cite{Sentence: s.No, Query: question, Chunk: no, Score: score, Overlap: ov})
	}
	return r
}

// PerSentenceResult 模拟「按句检索但无条件引用」：每句单独检索，
// 无论头号片段撑不撑得住该句，都把头号片段挂上去。这是 R2/R3 达标、
// 但缺了 R4 的中间态。
func PerSentenceResult(ix *retrieve.Index, sents []Sentence) Result {
	r := Result{Mode: "per-sentence-raw", CandSize: ChunkCount, Calls: len(sents)}
	for _, s := range sents {
		no, score := Top(ix, s.Text)
		ov := 0.0
		if no > 0 {
			ov = Overlap(s.Text, Corpus[no-1])
		}
		r.Cites = append(r.Cites, Cite{Sentence: s.No, Query: s.Text, Chunk: no, Score: score, Overlap: ov})
	}
	return r
}

// PerSentenceAlignedResult 是完整的按句对齐：每句单独检索（R2），取头号（R3），
// 但只有支撑度 ≥ τ 才允许引用（R4）；撑不住的句子弃引（Chunk=0）。
// 这一步是必要的：没有依据的句子必须没有引用，而不是随便挂一个最像的。
func PerSentenceAlignedResult(ix *retrieve.Index, sents []Sentence) Result {
	r := Result{Mode: "per-sentence-aligned", CandSize: ChunkCount, Calls: len(sents)}
	for _, s := range sents {
		no, score := Top(ix, s.Text)
		ov := 0.0
		if no > 0 {
			ov = Overlap(s.Text, Corpus[no-1])
		}
		cited := no
		if no > 0 && ov < Tau {
			cited = Withheld // 证据不足，弃引
		}
		r.Cites = append(r.Cites, Cite{Sentence: s.No, Query: s.Text, Chunk: cited, Score: score, Overlap: ov})
	}
	return r
}

// GoldSupport 返回答案里由第 j 块支撑的句子数。
func GoldSupport(sents []Sentence, j int) int {
	n := 0
	for _, s := range sents {
		if s.Gold == j {
			n++
		}
	}
	return n
}

// GoldDistinct 返回答案实际涉及的支撑块数。
func GoldDistinct(sents []Sentence) int {
	seen := map[int]bool{}
	for _, s := range sents {
		seen[s.Gold] = true
	}
	return len(seen)
}

// MaxGoldSupport 是任一单块能支撑的最大句数。整体引用最多只能覆盖这么多句，
// 因此错位条数至少为 n − MaxGoldSupport(sents)。
func MaxGoldSupport(sents []Sentence) int {
	m := 0
	for j := 1; j <= ChunkCount; j++ {
		if k := GoldSupport(sents, j); k > m {
			m = k
		}
	}
	return m
}

// Misaligned 返回引用与金标不一致的句号，升序。未引用（Chunk=0）也算错位。
func Misaligned(res Result, sents []Sentence) []int {
	gold := make(map[int]int, len(sents))
	for _, s := range sents {
		gold[s.No] = s.Gold
	}
	out := []int{}
	for _, c := range res.Cites {
		if c.Chunk != gold[c.Sentence] {
			out = append(out, c.Sentence)
		}
	}
	sort.Ints(out)
	return out
}

// MisalignedCount 是错位条数。
func MisalignedCount(res Result, sents []Sentence) int { return len(Misaligned(res, sents)) }

// Rate 把条数折算成比例。
func Rate(mis, n int) float64 {
	if n == 0 {
		return 0
	}
	return float64(mis) / float64(n)
}

// Suffix 返回样例的前 n 句（n ≤ 12）。
func Suffix(n int) []Sentence {
	if n > len(SampleSentences) {
		n = len(SampleSentences)
	}
	return append([]Sentence(nil), SampleSentences[:n]...)
}

// Rule 是一条「句→片段」对应规则。
type Rule struct {
	ID        string
	Name      string
	Statement string
}

// Rules 是引用对齐所依据的六条句—片段对应规则。
var Rules = []Rule{
	{"R1", "切分", "答案先按句切分并编号，引用以句为最小单位。"},
	{"R2", "检索单元", "每句以自身原文为 query 独立检索，不共用问题级结果。"},
	{"R3", "选择", "在该句的候选片段里取 BM25 头号片段。"},
	{"R4", "支撑", "头号片段与该句的二元组重合度须 ≥ τ，否则该句不得引用。"},
	{"R5", "绑定", "每句恰有一条引用记录，句号为键。"},
	{"R6", "回查", "引用记录写稳定块号；按句原文重检索必须复现同一块号。"},
}

// Condition 是规则对应的可判定条件，与 Rules 一一对应。
type Condition struct {
	ID    string
	Rule  string
	Check string
}

// Conditions 返回引用对齐的条件集合，条件数等于对应规则数。
func Conditions() []Condition {
	return []Condition{
		{"C1", "R1", "每句在结果里恰好出现一次，句号连续覆盖 1..n。"},
		{"C2", "R2", "每条引用记录的 query 等于该句原文，且检索调用数等于句数。"},
		{"C3", "R3", "每句引用的片段是该句自身检索的 BM25 头号。"},
		{"C4", "R4", "每句引用片段对该句的支撑度 ≥ τ。"},
		{"C5", "R5", "每句恰有一条引用记录，不多不少。"},
		{"C6", "R6", "按句原文重检索，得到同一块号且在 1..8 内（引用可独立复现）。"},
	}
}

// CheckResult 是单个条件的判定结果。
type CheckResult struct {
	Condition string
	Rule      string
	OK        bool
	Failed    []int // 未满足该条件的句号
}

// Check 用检索器逐条判定条件集合。
func Check(ix *retrieve.Index, res Result, sents []Sentence) []CheckResult {
	conds := Conditions()
	out := make([]CheckResult, 0, len(conds))
	perCit := map[int]int{}
	text := map[int]string{}
	for _, c := range res.Cites {
		perCit[c.Sentence]++
	}
	for _, s := range sents {
		text[s.No] = s.Text
	}
	for _, cond := range conds {
		cr := CheckResult{Condition: cond.ID, Rule: cond.Rule, OK: true}
		switch cond.ID {
		case "C1", "C5":
			for _, s := range sents {
				if perCit[s.No] != 1 {
					cr.Failed = append(cr.Failed, s.No)
				}
			}
		case "C2":
			if res.Calls != len(sents) {
				for _, s := range sents {
					cr.Failed = append(cr.Failed, s.No)
				}
			}
			for _, c := range res.Cites {
				if c.Query != text[c.Sentence] {
					cr.Failed = append(cr.Failed, c.Sentence)
				}
			}
		case "C3":
			for _, c := range res.Cites {
				if c.Chunk == 0 {
					continue // 弃引的句子没有「头号」可查
				}
				if top, _ := Top(ix, text[c.Sentence]); top != c.Chunk {
					cr.Failed = append(cr.Failed, c.Sentence)
				}
			}
		case "C4":
			for _, c := range res.Cites {
				if c.Chunk > 0 {
					if c.Overlap < Tau {
						cr.Failed = append(cr.Failed, c.Sentence)
					}
					continue
				}
				// 弃引必须有理：头号候选不存在，或存在但撑不住。
				top, _ := Top(ix, text[c.Sentence])
				if top > 0 && Overlap(text[c.Sentence], Corpus[top-1]) >= Tau {
					cr.Failed = append(cr.Failed, c.Sentence)
				}
			}
		case "C6":
			for _, c := range res.Cites {
				if c.Chunk == 0 {
					continue // 弃引无需回查
				}
				top, _ := Top(ix, text[c.Sentence])
				if top != c.Chunk || c.Chunk < 1 || c.Chunk > ChunkCount {
					cr.Failed = append(cr.Failed, c.Sentence)
				}
			}
		}
		if len(cr.Failed) > 0 {
			cr.OK = false
			cr.Failed = dedupSorted(cr.Failed)
		}
		out = append(out, cr)
	}
	return out
}

func dedupSorted(xs []int) []int {
	sort.Ints(xs)
	out := xs[:0]
	for i, v := range xs {
		if i == 0 || v != xs[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// FailedConditionIDs 返回未满足的条件 ID 列表；全满足时返回空切片（而非 nil）。
func FailedConditionIDs(checks []CheckResult) []string {
	out := []string{}
	for _, c := range checks {
		if !c.OK {
			out = append(out, c.Condition)
		}
	}
	return out
}

// CheckAlignment 判断结果是否满足全部条件。
func CheckAlignment(ix *retrieve.Index, res Result, sents []Sentence) bool {
	for _, c := range Check(ix, res, sents) {
		if !c.OK {
			return false
		}
	}
	return true
}

// Review 是一条人工复核记录：引用块号、期望块号、证据摘录与判定。
type Review struct {
	Sentence  int
	Text      string
	Cited     int
	Gold      int
	CitedText string
	GoldText  string
	Verdict   string  // 支持 / 错位，按引用片段里的证据词判定
	Missing   string  // 引用片段里缺少的句子主题词
	BigramOv  float64 // 引用片段对句子的二元组重合度
	UnigramOv float64 // 引用片段对句子的单字重合度
	Agrees    bool    // 证据判定与金标判定是否一致
}

// ReviewSentence 对一条引用做人工复核：看引用片段里是否出现了该句的全部主题词，
// 不直接看金标块号——这样复核结论与自动判定相互独立。
func ReviewSentence(c Cite, s Sentence) Review {
	goldText := ""
	if s.Gold >= 1 && s.Gold <= ChunkCount {
		goldText = Corpus[s.Gold-1]
	}
	citedText := ""
	if c.Chunk >= 1 && c.Chunk <= ChunkCount {
		citedText = Corpus[c.Chunk-1]
	}
	missing := missingKeywords(citedText, s.Text)
	var verdict string
	switch {
	case c.Chunk == 0 && s.Gold == 0:
		verdict = "正确弃引"
	case c.Chunk == 0:
		verdict = "漏引"
	case s.Gold == 0:
		verdict = "错位"
	case missing == "":
		verdict = "支持"
	default:
		verdict = "错位"
	}
	return Review{
		Sentence: s.No, Text: s.Text, Cited: c.Chunk, Gold: s.Gold,
		CitedText: citedText, GoldText: goldText, Verdict: verdict, Missing: missing,
		BigramOv:  c.Overlap,
		UnigramOv: unigramOverlap(s.Text, citedText),
		Agrees:    (verdict == "支持" || verdict == "正确弃引") == (c.Chunk == s.Gold),
	}
}

// missingKeywords 返回引用的片段里缺失、但句子里的实词（词表见 Keywords），
// 人工复核据此判断「引用支持的是另一句」。最多列 3 个。
func missingKeywords(citedText, sentence string) string {
	var miss []string
	for _, k := range Keywords(sentence) {
		if !strings.Contains(citedText, k) {
			miss = append(miss, k)
		}
	}
	sort.Strings(miss)
	if len(miss) > 3 {
		miss = miss[:3]
	}
	return strings.Join(miss, "/")
}

// KeywordPool 是复核用的领域词表（人名、指标名、字段名这类「一句一主题」的词）。
var KeywordPool = []string{
	"幂等键", "重复扣费", "日志", "审计", "检索", "BM25", "融合分", "重排",
	"预算", "token", "丢弃", "流式", "SSE", "增量", "终止帧", "工具",
	"步数", "人工", "skipped", "429", "租户", "隔离", "超限", "阶梯价",
}

// Keywords 返回句子里出现的领域词，按在句中出现的先后。
func Keywords(sentence string) []string {
	type hit struct {
		pos int
		kw  string
	}
	var hits []hit
	for _, k := range KeywordPool {
		if i := strings.Index(sentence, k); i >= 0 {
			hits = append(hits, hit{i, k})
		}
	}
	sort.Slice(hits, func(a, b int) bool { return hits[a].pos < hits[b].pos })
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.kw)
	}
	return out
}

// SpotSample 返回抽检的句号：固定取 1、⌈n/3⌉、⌈2n/3⌉、n 去重后的集合。
// 这是分层抽样：固定覆盖首句（对齐句）、中间句与末句，样本量 ≤ 4。
func SpotSample(sents []Sentence) []int {
	n := len(sents)
	idx := map[int]bool{1: true, (n + 2) / 3: true, (2*n + 2) / 3: true, n: true}
	var out []int
	for _, s := range sents {
		if idx[s.No] {
			out = append(out, s.No)
		}
	}
	sort.Ints(out)
	return out
}

// SpotReview 对抽检句逐一复核，返回复核记录与抽检中的错位数。
func SpotReview(res Result, sents []Sentence, sample []int) ([]Review, int) {
	want := map[int]bool{}
	for _, no := range sample {
		want[no] = true
	}
	cite := map[int]Cite{}
	for _, c := range res.Cites {
		cite[c.Sentence] = c
	}
	var out []Review
	mis := 0
	for _, s := range sents {
		if !want[s.No] {
			continue
		}
		rv := ReviewSentence(cite[s.No], s)
		if rv.Verdict == "错位" {
			mis++
		}
		out = append(out, rv)
	}
	return out, mis
}

// JoinInts 把句号列表排成「3、7」的形式。
func JoinInts(xs []int) string {
	var b strings.Builder
	for i, v := range xs {
		if i > 0 {
			b.WriteString("、")
		}
		fmt.Fprintf(&b, "%d", v)
	}
	return b.String()
}
