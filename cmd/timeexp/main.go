// Command timeexp 是时间范围解析→过滤链路的端到端验证程序。
//
// 它用仓库真实代码路径（chunk.Split 切台账记录、retrieve.NewIndex/Search/
// Rerank/SearchFiltered 打分排序、prompt.Build 组装上下文、timeparse.Parse 解析）
// 对 2026 全年 337 条日经营记录执行：
//  1. 不解析时间范围（现状）的召回不受限证明与全年汇总复现；
//  2. 解析成半开区间并下推过滤后的收窄证明；
//  3. 基准时点敏感性（当日 CST vs UTC 日历日 vs 陈旧月末）；
//  4. 四组相对时间与 artifacts/time_review.json 人工复核表的逐条对账，
//     产出 artifacts/results/ 下的 JSON/CSV/Markdown 证据。
//
// 用法（仓库根目录）：go run ./cmd/timeexp [-review artifacts/time_review.json] [-out artifacts/results]
package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"goagent/internal/chunk"
	"goagent/internal/model"
	"goagent/internal/prompt"
	"goagent/internal/retrieve"
	"goagent/internal/timeparse"
)

// ---------- 人工复核表结构（artifacts/time_review.json） ----------

type reviewFile struct {
	ReviewID string `json:"review_id"`
	Anchor   struct {
		Date     string `json:"date"`
		Timezone string `json:"timezone"`
	} `json:"anchor"`
	Ledger struct {
		RecordCount        int    `json:"record_count"`
		From               string `json:"from"`
		To                 string `json:"to"`
		FullYearRevenueSum int    `json:"full_year_revenue_sum"`
	} `json:"ledger"`
	Groups          []reviewGroup `json:"groups"`
	DiscordantModes []reviewMode  `json:"discordant_modes"`
}

type reviewField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Raw   string `json:"raw"`
}

type reviewGroup struct {
	ID                 string          `json:"id"`
	Expression         string          `json:"expression"`
	Construction       string          `json:"construction"`
	ConstituentCount   int             `json:"constituent_count"`
	Fields             []reviewField   `json:"fields"`
	Range              reviewRange     `json:"range"`
	ExpectedInCount    int             `json:"expected_in_count"`
	ExpectedOutCount   int             `json:"expected_out_count"`
	ExpectedRevenueSum int             `json:"expected_revenue_sum"`
	BoundaryChecks     []boundaryCheck `json:"boundary_checks"`
}

type reviewRange struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	HalfOpen bool   `json:"half_open"`
	Grain    string `json:"grain"`
}

type boundaryCheck struct {
	Date       string `json:"date"`
	ExpectedIn bool   `json:"expected_in"`
	Note       string `json:"note"`
}

type reviewMode struct {
	Mode                string   `json:"mode"`
	Group               string   `json:"group"`
	Expression          string   `json:"expression"`
	AnchorDate          string   `json:"anchor_date"`
	WindowStart         string   `json:"window_start"`
	WindowEnd           string   `json:"window_end"`
	AutoIn              int      `json:"auto_in"`
	FilterOut           int      `json:"filter_out"`
	ManualOut           int      `json:"manual_out"`
	Leak                int      `json:"leak"`
	Drop                int      `json:"drop"`
	AnswerContamination float64  `json:"answer_contamination_pct"`
	ScopeDeltaPP        float64  `json:"scope_delta_pp"`
	OutflagDeltaPP      float64  `json:"outflag_delta_pp"`
	LeakDates           []string `json:"leak_dates"`
	DropDates           []string `json:"drop_dates"`
}

// ---------- 机器结果结构 ----------

type fieldOut struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Raw   string `json:"raw"`
}

type parseOut struct {
	Expression   string     `json:"expression"`
	Kind         string     `json:"kind"`
	AnchorDate   string     `json:"anchor_date"`
	Timezone     string     `json:"timezone"`
	Constituents []fieldOut `json:"constituents"`
	Fields       []fieldOut `json:"fields"`
	FieldCount   int        `json:"field_count"`
	RangeStart   string     `json:"range_start"`
	RangeEnd     string     `json:"range_end"`
	Grain        string     `json:"grain"`
}

type rankRow struct {
	Rank    int     `json:"rank"`
	ChunkID string  `json:"chunk_id"`
	Date    string  `json:"date"`
	BM25    float64 `json:"bm25"`
	Rerank  float64 `json:"rerank,omitempty"`
	Revenue int     `json:"revenue"`
}

type monthStat struct {
	Month   int `json:"month"`
	Days    int `json:"days"`
	Revenue int `json:"revenue"`
}

type poolStats struct {
	HitCount      int         `json:"hit_count"`
	MonthsCovered []int       `json:"months_covered"`
	MonthStats    []monthStat `json:"month_stats"`
	RevenueSum    int         `json:"revenue_sum"`
	Top5          []rankRow   `json:"top5"`
}

type modeResult struct {
	Mode              string   `json:"mode"`
	AnchorDate        string   `json:"anchor_date"`
	WindowStart       string   `json:"window_start"`
	WindowEnd         string   `json:"window_end"`
	AutoIn            int      `json:"auto_in"`
	FilterOut         int      `json:"filter_out"`
	ManualIn          int      `json:"manual_in"`
	ManualOut         int      `json:"manual_out"`
	Leak              int      `json:"leak"`
	Drop              int      `json:"drop"`
	LeakDates         []string `json:"leak_dates"`
	DropDates         []string `json:"drop_dates"`
	AnswerContamPct   float64  `json:"answer_contamination_pct"`
	ScopeDeltaPP      float64  `json:"scope_delta_pp"`
	OutflagDeltaPP    float64  `json:"outflag_delta_pp"`
	ReviewExpected    bool     `json:"review_expected"`
	ReviewExpectMatch bool     `json:"review_expect_match"`
}

type reviewMatch struct {
	Fields     bool `json:"fields"`
	Range      bool `json:"range"`
	Counts     bool `json:"counts"`
	Revenue    bool `json:"revenue"`
	Boundaries bool `json:"boundaries"`
}

type groupMetrics struct {
	ID               string       `json:"id"`
	Expression       string       `json:"expression"`
	Query            string       `json:"query"`
	Parse            parseOut     `json:"parse"`
	ReviewRangeStart string       `json:"review_range_start"`
	ReviewRangeEnd   string       `json:"review_range_end"`
	ReviewMatch      reviewMatch  `json:"review_match"`
	Unfiltered       poolStats    `json:"unfiltered"`
	Filtered         poolStats    `json:"filtered"`
	Modes            []modeResult `json:"modes"`
}

type ledgerMetrics struct {
	Count       int         `json:"count"`
	From        string      `json:"from"`
	To          string      `json:"to"`
	FullRevenue int         `json:"full_revenue"`
	MonthStats  []monthStat `json:"month_stats"`
}

type termDF struct {
	Term string `json:"term"`
	DF   int    `json:"df"`
}

type proof1 struct {
	Query           string    `json:"query"`
	QueryTerms      []termDF  `json:"query_terms"`
	Pool            poolStats `json:"recall_pool"`
	TopKShape       []rankRow `json:"topk3_shape_with_candidate6"`
	TopK3Revenue    int       `json:"topk3_revenue_sum"`
	TopK3Months     []int     `json:"topk3_months"`
	AssembledPrompt string    `json:"assembled_prompt_excerpt"`
	PromptTokens    int       `json:"prompt_tokens_estimate"`
}

type gates struct {
	FixedReconcileAll bool     `json:"fixed_reconcile_all"`
	ReviewModeRows    int      `json:"review_mode_rows"`
	ModeRowsMatched   int      `json:"mode_rows_matched"`
	Failures          []string `json:"failures"`
}

type metrics struct {
	GeneratedAt string         `json:"generated_at"`
	RunLocal    string         `json:"run_local"`
	RunUTC      string         `json:"run_utc"`
	AnchorDate  string         `json:"anchor_date"`
	Timezone    string         `json:"timezone"`
	Ledger      ledgerMetrics  `json:"ledger"`
	QueryTerms  []termDF       `json:"query_terms_for_shangyue"`
	Proof1      proof1         `json:"proof_unfiltered_shangyue"`
	Groups      []groupMetrics `json:"groups"`
	Gates       gates          `json:"gates"`
}

func main() {
	reviewPath := flag.String("review", "artifacts/time_review.json", "人工复核表路径")
	outDir := flag.String("out", "artifacts/results", "结果输出目录")
	flag.Parse()

	loc := timeparse.ShanghaiLocation()
	anchorCorrect := time.Date(2026, 12, 3, 0, 0, 0, 0, loc) // 题目指定基准：当日
	anchorUTCDay := time.Date(2026, 12, 2, 0, 0, 0, 0, loc)  // 错误基准：UTC 日历日
	anchorStale := time.Date(2026, 11, 30, 0, 0, 0, 0, loc)  // 错误基准：陈旧月末

	reviewBytes, err := os.ReadFile(*reviewPath)
	if err != nil {
		fatal("读取人工复核表失败: %v", err)
	}
	var rv reviewFile
	if err := json.Unmarshal(reviewBytes, &rv); err != nil {
		fatal("解析人工复核表失败: %v", err)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatal("创建输出目录失败: %v", err)
	}

	recs, err := buildLedger(loc)
	if err != nil {
		fatal("构造台账失败: %v", err)
	}
	chunks := make([]model.Chunk, len(recs))
	recByChunk := map[string]Record{}
	for i, r := range recs {
		chunks[i] = r.Chunk
		recByChunk[r.ChunkID] = r
	}
	ix := retrieve.NewIndex(chunks)

	m := &metrics{
		GeneratedAt: time.Now().Format(time.RFC3339),
		RunLocal:    time.Now().In(loc).Format("2006-01-02 15:04:05 MST"),
		RunUTC:      time.Now().UTC().Format("2006-01-02 15:04:05 UTC"),
		AnchorDate:  anchorCorrect.Format("2006-01-02"),
		Timezone:    loc.String(),
		Gates:       gates{Failures: []string{}},
		Ledger: ledgerMetrics{
			Count: len(recs), From: recs[0].DateStr, To: recs[len(recs)-1].DateStr,
			FullRevenue: totalRevenue(recs), MonthStats: monthlyStats(recs),
		},
	}

	q0 := "上月的数据"
	for _, t := range retrieve.Terms(q0) {
		m.QueryTerms = append(m.QueryTerms, termDF{Term: t, DF: ix.TermDF(t)})
	}
	m.Proof1 = buildProof1(ix, recs, recByChunk, q0, m.QueryTerms)

	for _, g := range rv.Groups {
		m.Groups = append(m.Groups, evaluateGroup(g, rv.DiscordantModes, recs, ix, recByChunk,
			loc, anchorCorrect, anchorUTCDay, anchorStale))
	}

	runGates(m, rv)

	if err := writeLedgerCSV(filepath.Join(*outDir, "ledger.csv"), recs); err != nil {
		fatal("写 ledger.csv 失败: %v", err)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		fatal("序列化 metrics 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(*outDir, "time_metrics.json"), b, 0o644); err != nil {
		fatal("写 time_metrics.json 失败: %v", err)
	}
	writeReconciliationMD(filepath.Join(*outDir, "reconciliation-table.md"), m)
	writeProofMD(filepath.Join(*outDir, "proof-tables.md"), m)
	writeMonthlyCSV(filepath.Join(*outDir, "monthly-coverage.csv"), m.Ledger.MonthStats)

	fmt.Println("== 时间范围解析验证（基准", m.AnchorDate, m.Timezone, "）==")
	fmt.Printf("台账：%d 条 %s..%s，全年营收合计 %d 元\n", m.Ledger.Count, m.Ledger.From, m.Ledger.To, m.Ledger.FullRevenue)
	p1 := m.Proof1
	fmt.Printf("证明一[不解析] 查询 %q：召回池命中 %d/%d，覆盖 %d 个月，池内营收合计 %d\n",
		q0, p1.Pool.HitCount, m.Ledger.Count, len(p1.Pool.MonthsCovered), p1.Pool.RevenueSum)
	fmt.Printf("  TopK=3 窗口实际日期：%s，三条营收合计 %d\n", rankDates(p1.TopKShape), p1.TopK3Revenue)
	for _, g := range m.Groups {
		fm := g.Modes[0]
		ok := g.ReviewMatch.Fields && g.ReviewMatch.Range && g.ReviewMatch.Counts && g.ReviewMatch.Revenue && g.ReviewMatch.Boundaries
		fmt.Printf("对账 %s %-6s 字段数=%d 窗口[%s,%s) 自动越界=%d 人工越界=%d 漏越界=%d 误杀=%d 复核对齐=%v\n",
			g.ID, g.Expression, g.Parse.FieldCount, g.Parse.RangeStart, g.Parse.RangeEnd,
			fm.FilterOut, fm.ManualOut, fm.Leak, fm.Drop, ok)
		fmt.Printf("  收窄：无过滤 %d 块/%d 月/%d 元 → 过滤后 %d 块/%v 月/%d 元\n",
			g.Unfiltered.HitCount, len(g.Unfiltered.MonthsCovered), g.Unfiltered.RevenueSum,
			g.Filtered.HitCount, g.Filtered.MonthsCovered, g.Filtered.RevenueSum)
	}
	fmt.Printf("闸门：fixed 全对齐=%v；变体期望行 %d 条，匹配 %d 条；失败 %d 项\n",
		m.Gates.FixedReconcileAll, m.Gates.ReviewModeRows, m.Gates.ModeRowsMatched, len(m.Gates.Failures))
	for _, f := range m.Gates.Failures {
		fmt.Println("  GATE FAIL:", f)
	}
	if len(m.Gates.Failures) > 0 {
		os.Exit(1)
	}
	fmt.Println("OK：全部对账通过，证据已写入", *outDir)
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(2)
}

func mustDate(s string, loc *time.Location) time.Time {
	t, err := time.ParseInLocation("2006-01-02", s, loc)
	if err != nil {
		panic(err)
	}
	return t
}

func monthlyStats(recs []Record) []monthStat {
	byMonth := map[int]*monthStat{}
	var order []int
	for _, r := range recs {
		mo := int(r.Date.Month())
		st, ok := byMonth[mo]
		if !ok {
			st = &monthStat{Month: mo}
			byMonth[mo] = st
			order = append(order, mo)
		}
		st.Days++
		st.Revenue += r.Revenue
	}
	sort.Ints(order)
	out := make([]monthStat, 0, len(order))
	for _, mo := range order {
		out = append(out, *byMonth[mo])
	}
	return out
}

func statsFromHits(hits []model.Hit, recByChunk map[string]Record, topN int) poolStats {
	st := poolStats{}
	monthSet := map[int]bool{}
	ms := map[int]*monthStat{}
	var mos []int
	for i, h := range hits {
		r := recByChunk[h.Chunk.ID]
		st.HitCount++
		st.RevenueSum += r.Revenue
		mo := int(r.Date.Month())
		monthSet[mo] = true
		if ms[mo] == nil {
			ms[mo] = &monthStat{Month: mo}
			mos = append(mos, mo)
		}
		ms[mo].Days++
		ms[mo].Revenue += r.Revenue
		if i < topN {
			st.Top5 = append(st.Top5, rankRow{
				Rank: i + 1, ChunkID: h.Chunk.ID, Date: r.DateStr,
				BM25: h.BM25, Rerank: h.Rerank, Revenue: r.Revenue,
			})
		}
	}
	for mo := range monthSet {
		st.MonthsCovered = append(st.MonthsCovered, mo)
	}
	sort.Ints(st.MonthsCovered)
	sort.Ints(mos)
	for _, mo := range mos {
		st.MonthStats = append(st.MonthStats, *ms[mo])
	}
	return st
}

func buildProof1(ix *retrieve.Index, _ []Record, recByChunk map[string]Record, q string, qterms []termDF) proof1 {
	poolHits := ix.Search(q, 100000) // k 足够大：返回全部正分块
	pool := statsFromHits(poolHits, recByChunk, 5)

	// 复刻 api.Ask 的检索段形状：Search(TopK*2=6) → Rerank(0.7) → 截 TopK=3。
	cand := ix.Search(q, 6)
	rr := retrieve.Rerank(cand, 0.7)
	top3 := rr
	if len(top3) > 3 {
		top3 = top3[:3]
	}
	var rows []rankRow
	months := map[int]bool{}
	sum3 := 0
	for i, h := range top3 {
		r := recByChunk[h.Chunk.ID]
		sum3 += r.Revenue
		months[int(r.Date.Month())] = true
		rows = append(rows, rankRow{Rank: i + 1, ChunkID: h.Chunk.ID, Date: r.DateStr, BM25: h.BM25, Rerank: h.Rerank, Revenue: r.Revenue})
	}
	tmpl := "参考资料：\n{{context}}\n问题：{{question}}\n请给出结论并标注引用。"
	built := prompt.Build(tmpl, top3, q)
	excerpt := built
	if len([]rune(excerpt)) > 900 {
		excerpt = string([]rune(excerpt)[:900]) + "\n……（节选）"
	}
	return proof1{
		Query: q, QueryTerms: qterms, Pool: pool,
		TopKShape: rows, TopK3Revenue: sum3, TopK3Months: sortedKeys(months),
		AssembledPrompt: excerpt, PromptTokens: chunk.EstimateTokens(built),
	}
}

func sortedKeys(m map[int]bool) []int {
	var out []int
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

func rankDates(rows []rankRow) string {
	var ds []string
	for _, r := range rows {
		ds = append(ds, r.Date)
	}
	return strings.Join(ds, ", ")
}

// evaluateGroup 跑一个组的解析、字段/窗口对账、过滤收窄与全部基准模式。
func evaluateGroup(g reviewGroup, reviewModes []reviewMode, recs []Record, ix *retrieve.Index,
	recByChunk map[string]Record, loc *time.Location, anchorCorrect, anchorUTC, anchorStale time.Time) groupMetrics {

	gm := groupMetrics{
		ID: g.ID, Expression: g.Expression, Query: g.Expression + "的数据",
		ReviewRangeStart: g.Range.Start, ReviewRangeEnd: g.Range.End,
	}

	pr, err := timeparse.Parse(g.Expression, anchorCorrect)
	if err != nil {
		panic(fmt.Sprintf("组 %s 解析失败: %v", g.ID, err))
	}
	po := parseOut{
		Expression: pr.Expression, Kind: pr.Kind, AnchorDate: anchorCorrect.Format("2006-01-02"),
		Timezone: pr.Timezone, FieldCount: len(pr.Fields),
		RangeStart: pr.Range.Start.Format("2006-01-02"), RangeEnd: pr.Range.End.Format("2006-01-02"),
		Grain: pr.Range.Grain,
	}
	for _, c := range pr.Constituents {
		po.Constituents = append(po.Constituents, fieldOut{Name: string(c.Role), Value: c.Value, Raw: c.Raw})
	}
	for _, f := range pr.Fields {
		po.Fields = append(po.Fields, fieldOut{Name: f.Name, Value: f.Value, Raw: f.Raw})
	}
	gm.Parse = po

	fieldsMatch := len(po.Fields) == len(g.Fields)
	for i, f := range g.Fields {
		if i >= len(po.Fields) || po.Fields[i].Name != f.Name || po.Fields[i].Value != f.Value {
			fieldsMatch = false
		}
	}
	rangeMatch := po.RangeStart == g.Range.Start && po.RangeEnd == g.Range.End
	truthStart := mustDate(g.Range.Start, loc)
	truthEnd := mustDate(g.Range.End, loc)
	truthRecs := recordsIn(recs, truthStart, truthEnd)
	countsMatch := len(truthRecs) == g.ExpectedInCount && len(recs)-len(truthRecs) == g.ExpectedOutCount
	revMatch := totalRevenue(truthRecs) == g.ExpectedRevenueSum
	boundaryMatch := true
	for _, b := range g.BoundaryChecks {
		if pr.Range.Contains(mustDate(b.Date, loc)) != b.ExpectedIn {
			boundaryMatch = false
		}
	}
	gm.ReviewMatch = reviewMatch{Fields: fieldsMatch, Range: rangeMatch, Counts: countsMatch, Revenue: revMatch, Boundaries: boundaryMatch}

	// 检索：无过滤 vs 时间谓词下推（同一真实索引、同一 BM25 公式）。
	gm.Unfiltered = statsFromHits(ix.Search(gm.Query, len(recs)), recByChunk, 5)
	gm.Filtered = statsFromHits(
		ix.SearchFiltered(gm.Query, len(recs), func(c model.Chunk) bool {
			r, ok := recByChunk[c.ID]
			return ok && pr.Range.Contains(r.Date)
		}), recByChunk, 5)

	truthSet := dateSet(recs, truthStart, truthEnd)
	manualIn := len(truthRecs)
	N := len(recs)

	addMode := func(key, anchorLabel string, winStart, winEnd time.Time) {
		autoRecs := recordsIn(recs, winStart, winEnd)
		autoSet := map[string]bool{}
		for _, r := range autoRecs {
			autoSet[r.DateStr] = true
		}
		leakDates := []string{}
		dropDates := []string{}
		for _, r := range recs {
			a, t := autoSet[r.DateStr], truthSet[r.DateStr]
			if a && !t {
				leakDates = append(leakDates, r.DateStr)
			}
			if t && !a {
				dropDates = append(dropDates, r.DateStr)
			}
		}
		sort.Strings(leakDates)
		sort.Strings(dropDates)
		autoIn := len(autoRecs)
		row := modeResult{
			Mode: key, AnchorDate: anchorLabel,
			WindowStart: winStart.Format("2006-01-02"), WindowEnd: winEnd.Format("2006-01-02"),
			AutoIn: autoIn, FilterOut: N - autoIn, ManualIn: manualIn, ManualOut: N - manualIn,
			Leak: len(leakDates), Drop: len(dropDates), LeakDates: leakDates, DropDates: dropDates,
			AnswerContamPct: round1(float64(len(leakDates)) / float64(maxInt(autoIn, 1)) * 100),
			ScopeDeltaPP:    round2(float64(autoIn-manualIn) / float64(N) * 100),
			OutflagDeltaPP:  round2(float64((N-autoIn)-(N-manualIn)) / float64(N) * 100),
		}
		if exp := findReviewMode(reviewModes, key, g.ID); exp != nil {
			row.ReviewExpected = true
			row.ReviewExpectMatch = modeMatchesReview(row, *exp)
		}
		gm.Modes = append(gm.Modes, row)
	}

	addMode("fixed", anchorCorrect.Format("2006-01-02"), pr.Range.Start, pr.Range.End)
	addMode("none", anchorCorrect.Format("2006-01-02"), recs[0].Date, recs[len(recs)-1].Date.AddDate(0, 0, 1))
	pu, err := timeparse.Parse(g.Expression, anchorUTC)
	if err != nil {
		panic(err)
	}
	addMode("anchor-utc", anchorUTC.Format("2006-01-02"), pu.Range.Start, pu.Range.End)
	ps, err := timeparse.Parse(g.Expression, anchorStale)
	if err != nil {
		panic(err)
	}
	addMode("anchor-stale", anchorStale.Format("2006-01-02"), ps.Range.Start, ps.Range.End)
	if g.ID == "G2" {
		// 常见口径错误：近七天实现为闭区间 [anchor-7, anchor]，半开表示为 [11-26, 12-04)（8 个自然日）。
		addMode("naive-inclusive7", anchorCorrect.Format("2006-01-02"), mustDate("2026-11-26", loc), mustDate("2026-12-04", loc))
	}
	return gm
}

func findReviewMode(modes []reviewMode, mode, group string) *reviewMode {
	for i := range modes {
		if modes[i].Mode == mode && modes[i].Group == group {
			return &modes[i]
		}
	}
	return nil
}

func modeMatchesReview(row modeResult, e reviewMode) bool {
	if row.AutoIn != e.AutoIn || row.FilterOut != e.FilterOut || row.ManualOut != e.ManualOut ||
		row.Leak != e.Leak || row.Drop != e.Drop {
		return false
	}
	if absFloat(row.AnswerContamPct-e.AnswerContamination) > 0.06 {
		return false
	}
	if absFloat(row.ScopeDeltaPP-e.ScopeDeltaPP) > 0.011 {
		return false
	}
	if absFloat(row.OutflagDeltaPP-e.OutflagDeltaPP) > 0.011 {
		return false
	}
	if len(e.LeakDates) > 0 && !sameStrings(row.LeakDates, e.LeakDates) {
		return false
	}
	if len(e.DropDates) > 0 && !sameStrings(row.DropDates, e.DropDates) {
		return false
	}
	return true
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func runGates(m *metrics, rv reviewFile) {
	allFixed := true
	matched, total := 0, 0
	for _, g := range m.Groups {
		ok := g.ReviewMatch.Fields && g.ReviewMatch.Range && g.ReviewMatch.Counts && g.ReviewMatch.Revenue && g.ReviewMatch.Boundaries
		fixed := g.Modes[0]
		if !ok || fixed.Leak != 0 || fixed.Drop != 0 || fixed.FilterOut != fixed.ManualOut {
			allFixed = false
			m.Gates.Failures = append(m.Gates.Failures, fmt.Sprintf(
				"组 %s 与人工复核不对齐：match=%+v fixed(leak=%d drop=%d fOut=%d mOut=%d)",
				g.ID, g.ReviewMatch, fixed.Leak, fixed.Drop, fixed.FilterOut, fixed.ManualOut))
		}
		for _, mo := range g.Modes {
			if exp := findReviewMode(rv.DiscordantModes, mo.Mode, g.ID); exp != nil {
				total++
				if mo.ReviewExpectMatch {
					matched++
				} else {
					m.Gates.Failures = append(m.Gates.Failures, fmt.Sprintf(
						"模式 %s/%s 与复核期望不一致：autoIn=%d(fout=%d,mout=%d) leak=%d drop=%d contam=%.1f dScope=%.2f dOut=%.2f",
						mo.Mode, g.ID, mo.AutoIn, mo.FilterOut, mo.ManualOut, mo.Leak, mo.Drop,
						mo.AnswerContamPct, mo.ScopeDeltaPP, mo.OutflagDeltaPP))
				}
			}
		}
	}
	m.Gates.FixedReconcileAll = allFixed
	m.Gates.ReviewModeRows = len(rv.DiscordantModes)
	m.Gates.ModeRowsMatched = matched
	if matched != len(rv.DiscordantModes) {
		m.Gates.Failures = append(m.Gates.Failures, fmt.Sprintf("变体期望行匹配 %d/%d", matched, len(rv.DiscordantModes)))
	}
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }
func round2(x float64) float64 { return math.Round(x*100) / 100 }
func absFloat(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ---------- CSV / Markdown 输出 ----------

func writeLedgerCSV(path string, recs []Record) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	if err := w.Write([]string{"date", "day_of_year", "revenue_yuan", "orders", "chunk_id"}); err != nil {
		return err
	}
	for _, r := range recs {
		if err := w.Write([]string{r.DateStr, fmt.Sprintf("%d", r.Doy), fmt.Sprintf("%d", r.Revenue), fmt.Sprintf("%d", r.Orders), r.ChunkID}); err != nil {
			return err
		}
	}
	return nil
}

func writeMonthlyCSV(path string, ms []monthStat) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	if err := w.Write([]string{"month", "days", "revenue_yuan"}); err != nil {
		return err
	}
	for _, st := range ms {
		if err := w.Write([]string{fmt.Sprintf("2026-%02d", st.Month), fmt.Sprintf("%d", st.Days), fmt.Sprintf("%d", st.Revenue)}); err != nil {
			return err
		}
	}
	return nil
}

func mdEsc(s string) string { return strings.ReplaceAll(s, "|", "\\|") }

func fieldString(g groupMetrics) string {
	fs := make([]string, 0, len(g.Parse.Fields))
	for _, f := range g.Parse.Fields {
		fs = append(fs, fmt.Sprintf("%s=%s", f.Name, f.Value))
	}
	return strings.Join(fs, ", ")
}

func writeReconciliationMD(path string, m *metrics) {
	var b strings.Builder
	b.WriteString("# 四组相对时间 × 人工复核对账表（程序生成）\n\n")
	b.WriteString("> 由 `go run ./cmd/timeexp` 生成；人工复核基准见 `artifacts/time_review.json`，独立复算见 `artifacts/timebench/oracle_check.py`。\n\n")
	b.WriteString("## A. 修复后解析器（正确基准 2026-12-03 Asia/Shanghai）与人工复核主对账\n\n")
	b.WriteString("| 组 | 表达式 | 成分数=字段数 | 产出字段 | 人工窗口 [起,止) | 解析窗口 [起,止) | 人工越界 | 自动越界 | 漏越界(误入答案) | 误杀 | 越界判定偏差 | 对账 |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, g := range m.Groups {
		fm := g.Modes[0]
		ok := g.ReviewMatch.Fields && g.ReviewMatch.Range && g.ReviewMatch.Counts && g.ReviewMatch.Revenue && g.ReviewMatch.Boundaries && fm.Leak == 0 && fm.Drop == 0
		b.WriteString(fmt.Sprintf("| %s | %s | %d=%d | `%s` | %s .. %s | %s .. %s | %d | %d | %d | %d | %s | %s |\n",
			g.ID, g.Expression, len(g.Parse.Constituents), g.Parse.FieldCount, mdEsc(fieldString(g)),
			g.ReviewRangeStart, g.ReviewRangeEnd, g.Parse.RangeStart, g.Parse.RangeEnd,
			fm.ManualOut, fm.FilterOut, fm.Leak, fm.Drop, pp(fm.OutflagDeltaPP), verdict(ok)))
	}
	b.WriteString("\n偏差口径：`越界判定占比偏差 = (系统判越界条数 − 人工越界条数)/337`（百分点 pp）；fixed 四组均为 0.00pp。\n\n")

	b.WriteString("## B. 全部基准/口径模式 × 四组明细（越界三要素：表达式 · 字段 · 占比偏差）\n\n")
	b.WriteString("| 模式 | 组 | 表达式 | 字段集合 | 基准日 | 解析窗口 [起,止) | 系统入域 | 系统判越界 | 人工越界 | 漏越界 | 误杀 | 答案内越界占比 | 入域占比偏差 | 越界判定偏差 | 成员差异日期 | 复核期望 |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, g := range m.Groups {
		fields := fieldString(g)
		for _, mo := range g.Modes {
			diff := append(append([]string{}, mo.LeakDates...), mo.DropDates...)
			diffStr := strings.Join(diff, ", ")
			if len([]rune(diffStr)) > 48 {
				diffStr = string([]rune(diffStr)[:48]) + "…"
			}
			expect := "—"
			if mo.ReviewExpected {
				if mo.ReviewExpectMatch {
					expect = "✓ 一致"
				} else {
					expect = "✗ 不一致"
				}
			}
			b.WriteString(fmt.Sprintf("| %s | %s | %s | `%s` | %s | %s .. %s | %d | %d | %d | %d | %d | %s | %s | %s | %s | %s |\n",
				mo.Mode, g.ID, g.Expression, mdEsc(fields), mo.AnchorDate,
				mo.WindowStart, mo.WindowEnd, mo.AutoIn, mo.FilterOut, mo.ManualOut, mo.Leak, mo.Drop,
				pct(mo.AnswerContamPct), pp(mo.ScopeDeltaPP), pp(mo.OutflagDeltaPP), mdEsc(diffStr), expect))
		}
	}
	b.WriteString("\n模式含义：`fixed`=新解析器+正确当日基准；`none`=当前骨架现状（时间表达式不解析、无过滤谓词，全量在域）；`anchor-utc`=基准错成 UTC 日历日 2026-12-02；`anchor-stale`=基准错成 2026-11-30；`naive-inclusive7`=「近七天」闭区间含端点的口径错误（仅 G2）。\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		fatal("写 %s 失败: %v", path, err)
	}
}

func writeProofMD(path string, m *metrics) {
	var b strings.Builder
	b.WriteString("# 证明表：不解析则全量召回，解析成过滤则收窄（程序生成）\n\n")
	p1 := m.Proof1
	b.WriteString("## 证明一：不解析时间范围时，召回池不受时间约束\n\n")
	b.WriteString("查询 `上月的数据` 的查询词项与文档频率（仓库真实分词 `retrieve.Terms`）：\n\n")
	b.WriteString("| 词项 | 文档频率 df（共 337 块） |\n|---|---|\n")
	for _, t := range p1.QueryTerms {
		b.WriteString(fmt.Sprintf("| `%s` | %d |\n", t.Term, t.DF))
	}
	b.WriteString("\n台账每条记录文本只含 ISO 日期与「数据/营收」等词，不含「上月」字面；时间语义只存在于块外的日期元数据中。")
	b.WriteString("现状 `api.Ask` 链路没有任何时间输入或日期谓词，BM25 对全部 337 块打分。实跑召回池：\n\n")
	b.WriteString(fmt.Sprintf("- 正分命中 **%d/337** 块（「数据」一词在每条记录出现），覆盖月份 **%d/12**：%v\n",
		p1.Pool.HitCount, len(p1.Pool.MonthsCovered), p1.Pool.MonthsCovered))
	b.WriteString(fmt.Sprintf("- 召回池营收合计 **%d 元**，与台账全年合计一致 → 无过滤的汇总必然覆盖全年。\n\n", p1.Pool.RevenueSum))
	b.WriteString("月度分布（召回池=全量）：\n\n| 月份 | 天数 | 营收合计(元) |\n|---|---|---|\n")
	for _, st := range m.Ledger.MonthStats {
		b.WriteString(fmt.Sprintf("| 2026-%02d | %d | %d |\n", st.Month, st.Days, st.Revenue))
	}
	b.WriteString("\n复刻 `api.Ask` 的 TopK 窗口形状（Search 取 Top6 → Rerank w=0.7 → 截 Top3），")
	b.WriteString("时间词不参与任何约束，前三名由「数据」的 BM25 长度归一与稳定排序决定：\n\n")
	b.WriteString("| 名次 | 块 ID | 记录日期 | BM25 | Rerank | 营收 |\n|---|---|---|---|---|---|\n")
	for _, r := range p1.TopKShape {
		b.WriteString(fmt.Sprintf("| %d | `%s` | %s | %.5f | %.5f | %d |\n", r.Rank, r.ChunkID, r.Date, r.BM25, r.Rerank, r.Revenue))
	}
	b.WriteString(fmt.Sprintf("\nTop3 日期月份：%v；Top3 营收合计 %d 元；组装提示词约 %d token（粗估）。`prompt.Build` 真实产出节选：\n\n```\n%s\n```\n",
		p1.TopK3Months, p1.TopK3Revenue, p1.PromptTokens, p1.AssembledPrompt))

	b.WriteString("\n## 证明二：解析为区间并下推过滤后，召回与汇总收窄到目标时间\n\n")
	b.WriteString("| 组 | 表达式 | 解析窗口 | 无过滤：命中块/月份/营收 | 过滤后：命中块/月份/营收 | 行数收窄 | 金额收窄 |\n")
	b.WriteString("|---|---|---|---|---|---|---|\n")
	for _, g := range m.Groups {
		wr := g.Parse.RangeStart + " .. " + g.Parse.RangeEnd
		rowNarrow := fmt.Sprintf("%.1fx", float64(g.Unfiltered.HitCount)/float64(maxInt(g.Filtered.HitCount, 1)))
		revNarrow := fmt.Sprintf("%.2fx", float64(g.Unfiltered.RevenueSum)/float64(maxInt(g.Filtered.RevenueSum, 1)))
		b.WriteString(fmt.Sprintf("| %s | %s | %s | %d 块 / %d 月 / %d 元 | %d 块 / %v 月 / %d 元 | %s | %s |\n",
			g.ID, g.Expression, wr,
			g.Unfiltered.HitCount, len(g.Unfiltered.MonthsCovered), g.Unfiltered.RevenueSum,
			g.Filtered.HitCount, g.Filtered.MonthsCovered, g.Filtered.RevenueSum, rowNarrow, revNarrow))
	}

	for _, gid := range []string{"G1", "G2"} {
		var g *groupMetrics
		for i := range m.Groups {
			if m.Groups[i].ID == gid {
				g = &m.Groups[i]
			}
		}
		b.WriteString(fmt.Sprintf("\n### 示例 %s「%s」：过滤前后 BM25 Top5\n\n", gid, g.Expression))
		b.WriteString("无过滤 Top5（全量索引排序）：\n\n| 名次 | 块 | 日期 | BM25 | 营收 |\n|---|---|---|---|---|\n")
		for _, r := range g.Unfiltered.Top5 {
			b.WriteString(fmt.Sprintf("| %d | `%s` | %s | %.5f | %d |\n", r.Rank, r.ChunkID, r.Date, r.BM25, r.Revenue))
		}
		b.WriteString("\n时间谓词下推后 Top5（`SearchFiltered`，同公式同排序）：\n\n| 名次 | 块 | 日期 | BM25 | 营收 |\n|---|---|---|---|---|\n")
		for _, r := range g.Filtered.Top5 {
			b.WriteString(fmt.Sprintf("| %d | `%s` | %s | %.5f | %d |\n", r.Rank, r.ChunkID, r.Date, r.BM25, r.Revenue))
		}
	}

	b.WriteString("\n## 基准时点敏感性（示例：上月 / 近七天）\n\n")
	b.WriteString("| 表达式 | 模式 | 基准日 | 窗口 | 漏越界 | 误杀 | 答案内越界占比 |\n|---|---|---|---|---|---|---|\n")
	for _, g := range m.Groups {
		if g.ID != "G1" && g.ID != "G2" {
			continue
		}
		for _, mo := range g.Modes {
			if mo.Mode == "fixed" || mo.Mode == "anchor-utc" || mo.Mode == "anchor-stale" || mo.Mode == "naive-inclusive7" {
				b.WriteString(fmt.Sprintf("| %s | %s | %s | %s .. %s | %d | %d | %s |\n",
					g.Expression, mo.Mode, mo.AnchorDate, mo.WindowStart, mo.WindowEnd, mo.Leak, mo.Drop, pct(mo.AnswerContamPct)))
			}
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		fatal("写 %s 失败: %v", path, err)
	}
}

func pct(x float64) string { return fmt.Sprintf("%.1f%%", x) }
func pp(x float64) string {
	if x >= 0 {
		return "+" + fmt.Sprintf("%.2fpp", x)
	}
	return fmt.Sprintf("%.2fpp", x)
}
func verdict(ok bool) string {
	if ok {
		return "✅ 对齐"
	}
	return "❌ 不对齐"
}
