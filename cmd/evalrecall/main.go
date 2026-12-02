// Command evalrecall 是“无实词查询兜底”实验的可复现驱动。
//
// 它直接复用仓库的 internal/chunk 窗口切分与 internal/retrieve BM25-lite
// （以及 internal/fallback 的路由/澄清策略），对 experiments/data 下的
// 100 篇文档与 125 条情景问句跑：
//
//  1. 原始问句的生产管线（Search -> Rerank(w=0.7) -> TopK）指标；
//  2. 澄清恢复臂（T1 澄清后实词版 / T2 历史拼接 / T3 同义词扩展）；
//  3. 每个问句的均匀随机抽取零假设与组级置换 p 值；
//  4. 兜底路由判定与四种澄清卡片；
//  5. 头条问句“怎么办”的逐词项打分解释。
//
// 输出到 artifacts/eval/：per_query.jsonl、metrics.json、headline_*.json、manifest.json。
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"goagent/internal/chunk"
	"goagent/internal/fallback"
	"goagent/internal/model"
	"goagent/internal/retrieve"
)

// ---------- 数据结构 ----------

type CorpusFile struct {
	Product     string `json:"product"`
	Seed        int64  `json:"seed"`
	ChunkParams struct {
		Size    int `json:"size"`
		Overlap int `json:"overlap"`
	} `json:"chunk_params"`
	Categories []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"categories"`
	Docs []DocJSON `json:"docs"`
}

type DocJSON struct {
	ID      string `json:"id"`
	Cat     string `json:"cat"`
	CatName string `json:"cat_name"`
	Title   string `json:"title"`
	Popular int    `json:"popular"`
	Text    string `json:"text"`
}

type QueriesFile struct {
	Types   []TypeMeta  `json:"types"`
	Queries []QueryJSON `json:"queries"`
}

type TypeMeta struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Strategy *string `json:"strategy"`
	Desc     string  `json:"desc"`
}

type QueryJSON struct {
	QID         string     `json:"qid"`
	Type        string     `json:"type"`
	Utterance   string     `json:"utterance"`
	Scenario    string     `json:"scenario"`
	HistoryUser *string    `json:"history_user"`
	Clarified   string     `json:"clarified"`
	Gold        []string   `json:"gold"`
	Human       HumanLabel `json:"human"`
	Note        string     `json:"note"`
}

type HumanLabel struct {
	Strategy      *string `json:"strategy"`
	LocatableRaw  bool    `json:"locatable_raw"`
	NeedsFallback bool    `json:"needs_fallback"`
	HasGold       bool    `json:"has_gold"`
}

type TopHitOut struct {
	Rank    int     `json:"rank"`
	ChunkID string  `json:"chunk_id"`
	DocID   string  `json:"doc_id"`
	Title   string  `json:"title"`
	BM25    float64 `json:"bm25"`
	Rerank  float64 `json:"rerank"`
	Snippet string  `json:"snippet"`
}

type MetricsOut struct {
	Order           string      `json:"order"`
	CandidateN      int         `json:"candidate_n"`
	CandidateDocIDs []string    `json:"candidate_doc_ids,omitempty"`
	Empty           bool        `json:"empty"`
	Hit             bool        `json:"hit"`
	PAtK            float64     `json:"p_at_k"`
	RDocAtK         float64     `json:"r_doc_at_k"`
	MRR             float64     `json:"mrr"`
	AP              float64     `json:"ap"`
	BestGoldDocRank int         `json:"best_gold_doc_rank"`
	Top             []TopHitOut `json:"top"`
}

type ArmOut struct {
	Arm             string     `json:"arm"`
	Query           string     `json:"query"`
	HasQuery        bool       `json:"has_query"`
	LatencyUS       int64      `json:"latency_us"`
	Rerank          MetricsOut `json:"rerank"`
	BM25            MetricsOut `json:"bm25"`
	S4CandidateHit3 bool       `json:"s4_candidate_hit3,omitempty"`
}

type RandomSummary struct {
	ChanceHitK      float64 `json:"chance_hit_k"`
	MeanEmpty       float64 `json:"mean_empty"`
	MeanPAtK        float64 `json:"mean_p_at_k"`
	MeanMRR         float64 `json:"mean_mrr"`
	MeanBestDocRank float64 `json:"mean_best_doc_rank"`
}

type QueryRecord struct {
	QID                string            `json:"qid"`
	Type               string            `json:"type"`
	Utterance          string            `json:"utterance"`
	Scenario           string            `json:"scenario"`
	HistoryUser        string            `json:"history_user,omitempty"`
	Gold               []string          `json:"gold"`
	HumanStrategy      string            `json:"human_strategy,omitempty"`
	HumanLocatableRaw  bool              `json:"human_locatable_raw"`
	HumanNeedsFallback bool              `json:"human_needs_fallback"`
	Note               string            `json:"note"`
	Route              fallback.Decision `json:"route"`
	Card               fallback.Card     `json:"card"`
	Raw                ArmOut            `json:"raw"`
	Recovery           *ArmOut           `json:"recovery,omitempty"`
	Random             RandomSummary     `json:"random"`
	BM25FullBestRank   int               `json:"bm25_full_best_gold_doc_rank"`
}

type GroupStats struct {
	Type                string                `json:"type"`
	Name                string                `json:"name"`
	N                   int                   `json:"n"`
	Observed            map[string]float64    `json:"observed"`
	RandomMean          map[string]float64    `json:"random_mean"`
	RandomCI95          map[string][2]float64 `json:"random_ci95"`
	PermutationP        map[string]float64    `json:"permutation_p"`
	Recovery            map[string]float64    `json:"recovery,omitempty"`
	RouteCounts         map[string]int        `json:"route_counts"`
	RouteAgreeHuman     int                   `json:"route_agree_human"`
	HumanStrategyCounts map[string]int        `json:"human_strategy_counts"`
	NullSamples         map[string][]float64  `json:"null_samples"`
}

type MetricsFile struct {
	Manifest        map[string]any            `json:"manifest"`
	StrategySet     []fallback.Strategy       `json:"strategy_set"`
	FallbackSize    int                       `json:"fallback_set_size"`
	Groups          map[string]*GroupStats    `json:"groups"`
	RouterConfusion map[string]map[string]int `json:"router_confusion"`
}

// ---------- 内部评测中间结构 ----------

type evalQuery struct {
	q          QueryJSON
	goldSet    map[string]bool
	goldN      int
	goldChunks int
	raw        ArmOut
	rec        *ArmOut
	recArmName string
	decision   fallback.Decision
	card       fallback.Card
	rand       RandomSummary
	fullRank   int
}

// ---------- 指标计算 ----------

func snippet(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func evaluateOrder(order []model.Hit, gold map[string]bool, goldN, k int,
	titles map[string]string, orderName string) MetricsOut {
	m := MetricsOut{Order: orderName, CandidateN: len(order), Top: []TopHitOut{}}
	seenDoc := map[string]bool{}
	docOrder := make([]string, 0, len(order))
	for _, h := range order {
		if seenDoc[h.Chunk.DocID] {
			continue
		}
		seenDoc[h.Chunk.DocID] = true
		docOrder = append(docOrder, h.Chunk.DocID)
	}
	m.CandidateDocIDs = docOrder
	topN := k
	if topN > len(order) {
		topN = len(order)
	}
	relChunks := 0
	goldDocsTopK := map[string]bool{}
	firstRelRank := 0
	for i := 0; i < topN; i++ {
		h := order[i]
		if gold[h.Chunk.DocID] {
			relChunks++
			goldDocsTopK[h.Chunk.DocID] = true
			if firstRelRank == 0 {
				firstRelRank = i + 1
			}
		}
	}
	m.Empty = relChunks == 0
	m.Hit = !m.Empty
	m.PAtK = float64(relChunks) / float64(k)
	if goldN > 0 {
		m.RDocAtK = float64(len(goldDocsTopK)) / float64(goldN)
	}
	if firstRelRank > 0 {
		m.MRR = 1 / float64(firstRelRank)
	}
	if goldN > 0 {
		relSeen, ap := 0, 0.0
		for rank, did := range docOrder {
			if gold[did] {
				relSeen++
				ap += float64(relSeen) / float64(rank+1)
			}
		}
		m.AP = ap / float64(goldN)
		for rank, did := range docOrder {
			if gold[did] {
				m.BestGoldDocRank = rank + 1
				break
			}
		}
	}
	for i := 0; i < min(5, len(order)); i++ {
		h := order[i]
		m.Top = append(m.Top, TopHitOut{
			Rank:    i + 1,
			ChunkID: h.Chunk.ID,
			DocID:   h.Chunk.DocID,
			Title:   titles[h.Chunk.DocID],
			BM25:    round4(h.BM25),
			Rerank:  round4(h.Rerank),
			Snippet: snippet(h.Chunk.Text, 90),
		})
	}
	return m
}

func bestDocRankFull(order []model.Hit, gold map[string]bool) int {
	seen := map[string]bool{}
	rank := 0
	for _, h := range order {
		if seen[h.Chunk.DocID] {
			continue
		}
		seen[h.Chunk.DocID] = true
		rank++
		if gold[h.Chunk.DocID] {
			return rank
		}
	}
	return rank + 1
}

func round4(x float64) float64 { return math.Round(x*1e4) / 1e4 }

// runArm 跑一条查询字符串的完整管线并计时。候选池取全部正分块，
// TopK 指标在 evaluateOrder 内按 k 截断，AP/MRR 使用完整候选序。
func runArm(ix *retrieve.Index, q string, armName string, gold map[string]bool,
	goldN, k, nChunks int, titles map[string]string) ArmOut {
	start := time.Now()
	bmOrder := ix.Search(q, nChunks)
	rrInput := append([]model.Hit(nil), bmOrder...)
	rrOrder := retrieve.Rerank(rrInput, 0.7)
	lat := time.Since(start).Microseconds()
	return ArmOut{
		Arm:       armName,
		Query:     q,
		HasQuery:  q != "",
		LatencyUS: lat,
		Rerank:    evaluateOrder(rrOrder, gold, goldN, k, titles, "rerank_w0.7_topk"),
		BM25:      evaluateOrder(bmOrder, gold, goldN, k, titles, "bm25"),
	}
}

// chanceHitK 是从 N 个块中无放回抽 K 个、至少抽到 1 个 gold 块的解析概率。
func chanceHitK(n, goldChunks, k int) float64 {
	if goldChunks <= 0 {
		return 0
	}
	if k >= n {
		return 1
	}
	miss := 1.0
	for i := 0; i < k; i++ {
		miss *= float64(n-goldChunks-i) / float64(n-i)
	}
	return 1 - miss
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Round(p * float64(len(sorted)-1)))
	return sorted[idx]
}

// randomNullGroup 对一组问句做 R 次随机抽取零假设，返回组级样本分布与逐问均值。
func randomNullGroup(eqs []*evalQuery, chunks []model.Chunk, k, trials int, seed int64) (
	map[string][]float64, []RandomSummary) {
	rng := rand.New(rand.NewSource(seed))
	n := len(chunks)
	acc := make([]RandomSummary, len(eqs))
	samples := map[string][]float64{"empty_rate": {}, "p_at_k": {}, "mrr": {}, "best_rank": {}}
	for t := 0; t < trials; t++ {
		gEmpty, gP, gMRR, gRank := 0.0, 0.0, 0.0, 0.0
		for qi, eq := range eqs {
			gold := eq.goldSet
			perm := rng.Perm(n)
			topN := min(k, n)
			rel, firstRel := 0, 0
			for pos := 0; pos < topN; pos++ {
				c := chunks[perm[pos]]
				if gold[c.DocID] {
					rel++
					if firstRel == 0 {
						firstRel = pos + 1
					}
				}
			}
			empty := rel == 0
			p := float64(rel) / float64(k)
			mrr := 0.0
			if firstRel > 0 {
				mrr = 1 / float64(firstRel)
			}
			// 全排列去重文档秩：第一个 gold 文档在随机文档序中的位置
			seenDoc := map[string]bool{}
			docRank, bestRank := 0, 0
			for _, ci := range perm {
				did := chunks[ci].DocID
				if seenDoc[did] {
					continue
				}
				seenDoc[did] = true
				docRank++
				if gold[did] {
					bestRank = docRank
					break
				}
			}
			acc[qi].ChanceHitK = chanceHitK(n, eq.goldChunks, k)
			acc[qi].MeanEmpty += b2f(empty)
			acc[qi].MeanPAtK += p
			acc[qi].MeanMRR += mrr
			acc[qi].MeanBestDocRank += float64(bestRank)
			gEmpty += b2f(empty)
			gP += p
			gMRR += mrr
			gRank += float64(bestRank)
		}
		gn := float64(len(eqs))
		samples["empty_rate"] = append(samples["empty_rate"], gEmpty/gn)
		samples["p_at_k"] = append(samples["p_at_k"], gP/gn)
		samples["mrr"] = append(samples["mrr"], gMRR/gn)
		samples["best_rank"] = append(samples["best_rank"], gRank/gn)
	}
	for i := range acc {
		acc[i].MeanEmpty /= float64(trials)
		acc[i].MeanPAtK /= float64(trials)
		acc[i].MeanMRR /= float64(trials)
		acc[i].MeanBestDocRank /= float64(trials)
	}
	return samples, acc
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func sha256File(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func main() {
	dataDir := flag.String("data", "experiments/data", "数据集目录")
	outDir := flag.String("out", "artifacts/eval", "输出目录")
	trials := flag.Int("trials", 2000, "随机零假设试验次数")
	seed := flag.Int64("seed", 20261203, "随机种子")
	k := flag.Int("k", 5, "主评测 TopK（块）")
	flag.Parse()

	corpusPath := filepath.Join(*dataDir, "corpus.json")
	queriesPath := filepath.Join(*dataDir, "queries.json")
	var corpus CorpusFile
	if b, err := os.ReadFile(corpusPath); err != nil {
		fmt.Fprintln(os.Stderr, "read corpus:", err)
		os.Exit(1)
	} else if err := json.Unmarshal(b, &corpus); err != nil {
		fmt.Fprintln(os.Stderr, "parse corpus:", err)
		os.Exit(1)
	}
	var qf QueriesFile
	if b, err := os.ReadFile(queriesPath); err != nil {
		fmt.Fprintln(os.Stderr, "read queries:", err)
		os.Exit(1)
	} else if err := json.Unmarshal(b, &qf); err != nil {
		fmt.Fprintln(os.Stderr, "parse queries:", err)
		os.Exit(1)
	}

	// 1) 用仓库的窗口切分把 100 篇文档切成块，再建真实 BM25 索引。
	titles := map[string]string{}
	catPopular := map[string]int{}
	var chunks []model.Chunk
	cs := corpus.ChunkParams
	if cs.Size <= 0 {
		cs.Size, cs.Overlap = 120, 24
	}
	for _, d := range corpus.Docs {
		titles[d.ID] = d.Title
		catPopular[d.Cat] += d.Popular
		full := d.Title + "。" + d.Text
		ds, err := chunk.Split(model.Doc{ID: d.ID, Text: full}, cs.Size, cs.Overlap)
		if err != nil {
			fmt.Fprintln(os.Stderr, "chunk:", err)
			os.Exit(1)
		}
		chunks = append(chunks, ds...)
	}
	ix := retrieve.NewIndex(chunks)

	cats := make([]fallback.CategoryStat, 0, len(corpus.Categories))
	for _, c := range corpus.Categories {
		cats = append(cats, fallback.CategoryStat{ID: c.ID, Name: c.Name, Popular: catPopular[c.ID]})
	}
	docInfos := make([]fallback.CorpusDocInfo, 0, len(corpus.Docs))
	for _, d := range corpus.Docs {
		docInfos = append(docInfos, fallback.CorpusDocInfo{ID: d.ID, Title: d.Title, CatName: d.CatName, Popular: d.Popular})
	}
	typeName := map[string]string{}
	for _, t := range qf.Types {
		typeName[t.ID] = t.Name
	}

	// 2) 逐问句评测。
	groupEQS := map[string][]*evalQuery{}
	var records []QueryRecord
	for _, q := range qf.Queries {
		goldSet := map[string]bool{}
		for _, g := range q.Gold {
			goldSet[g] = true
		}
		hist := ""
		if q.HistoryUser != nil {
			hist = *q.HistoryUser
		}
		raw := runArm(ix, q.Utterance, "raw_utterance", goldSet, len(q.Gold), *k, len(chunks), titles)

		goldChunks := 0
		for _, c := range chunks {
			if goldSet[c.DocID] {
				goldChunks++
			}
		}
		eq := &evalQuery{q: q, goldSet: goldSet, goldN: len(q.Gold), goldChunks: goldChunks, raw: raw}

		// 澄清恢复臂。
		var recQ, recArm string
		switch q.Type {
		case "T1":
			recQ, recArm = q.Clarified, "S1_clarified_content_utterance"
		case "T2":
			recQ, recArm = hist+"。"+q.Utterance, "S3_history_plus_utterance"
		case "T3":
			recQ, recArm = fallback.ExpandSynonyms(q.Utterance), "S4_synonym_expansion"
		}
		if recQ != "" {
			rec := runArm(ix, recQ, recArm, goldSet, len(q.Gold), *k, len(chunks), titles)
			if q.Type == "T3" {
				cand := ix.Search(recQ, 8)
				seen := map[string]bool{}
				top3 := 0
				for _, h := range cand {
					if seen[h.Chunk.DocID] {
						continue
					}
					seen[h.Chunk.DocID] = true
					top3++
					if top3 <= 3 && goldSet[h.Chunk.DocID] {
						rec.S4CandidateHit3 = true
					}
					if top3 >= 3 {
						break
					}
				}
			}
			eq.rec = &rec
			eq.recArmName = recArm
		}

		eq.decision = fallback.Route(q.Utterance, hist, ix)
		eq.card = fallback.BuildCard(eq.decision, q.Utterance, hist, ix, cats, docInfos)
		full := ix.RankAll(q.Utterance)
		if len(q.Gold) > 0 {
			eq.fullRank = bestDocRankFull(full, goldSet)
		}

		groupEQS[q.Type] = append(groupEQS[q.Type], eq)
	}

	// 3) 组级随机零假设 + 汇总。
	groups := map[string]*GroupStats{}
	confusion := map[string]map[string]int{}
	order := []string{"T1", "T2", "T3", "T4", "C0"}
	for gi, gt := range order {
		eqs := groupEQS[gt]
		if len(eqs) == 0 {
			continue
		}
		samples, randAcc := randomNullGroup(eqs, chunks, *k, *trials, *seed+int64(gi*1000+7))
		gs := &GroupStats{
			Type: gt, Name: typeName[gt], N: len(eqs),
			Observed:            map[string]float64{},
			RandomMean:          map[string]float64{},
			RandomCI95:          map[string][2]float64{},
			PermutationP:        map[string]float64{},
			RouteCounts:         map[string]int{},
			HumanStrategyCounts: map[string]int{},
			NullSamples:         samples,
		}
		// 观测均值（生产 rerank 主口径 + BM25 全秩）。
		var obsEmpty, obsP, obsRD, obsMRR, obsAP, obsRank, obsBM25Rank float64
		var recEmpty, recP, recMRR, recAP, recRank float64
		nRec := 0
		routeAgree := 0
		for i, eq := range eqs {
			eq.rand = randAcc[i]
			records = append(records, buildRecord(eq, eq.rand))
			r := eq.raw.Rerank
			obsEmpty += b2f(r.Empty)
			obsP += r.PAtK
			obsRD += r.RDocAtK
			obsMRR += r.MRR
			obsAP += r.AP
			if r.BestGoldDocRank > 0 {
				obsRank += float64(r.BestGoldDocRank)
			}
			obsBM25Rank += float64(eq.fullRank)
			gs.RouteCounts[string(eq.decision.Strategy)]++
			hs := ""
			if eq.q.Human.Strategy != nil {
				hs = *eq.q.Human.Strategy
				gs.HumanStrategyCounts[hs]++
				if string(eq.decision.Strategy) == hs {
					routeAgree++
				}
				if confusion[hs] == nil {
					confusion[hs] = map[string]int{}
				}
				confusion[hs][string(eq.decision.Strategy)]++
			}
			if eq.rec != nil {
				nRec++
				rr := eq.rec.Rerank
				recEmpty += b2f(rr.Empty)
				recP += rr.PAtK
				recMRR += rr.MRR
				recAP += rr.AP
				if rr.BestGoldDocRank > 0 {
					recRank += float64(rr.BestGoldDocRank)
				}
			}
		}
		n := float64(len(eqs))
		gs.Observed["empty_count"] = obsEmpty
		gs.Observed["empty_rate"] = obsEmpty / n
		gs.Observed["p_at_k_mean"] = obsP / n
		gs.Observed["r_doc_at_k_mean"] = obsRD / n
		gs.Observed["mrr_mean"] = obsMRR / n
		gs.Observed["ap_mean"] = obsAP / n
		gs.Observed["best_gold_doc_rank_mean"] = obsRank / n
		gs.Observed["bm25_full_best_rank_mean"] = obsBM25Rank / n

		for _, key := range []string{"empty_rate", "p_at_k", "mrr", "best_rank"} {
			v := mean(samples[key])
			gs.RandomMean[key] = v
			sorted := append([]float64(nil), samples[key]...)
			sort.Float64s(sorted)
			gs.RandomCI95[key] = [2]float64{round4(percentile(sorted, 0.025)), round4(percentile(sorted, 0.975))}
		}
		// 逐问随机均值的组平均（与样本组均值口径一致，留档）。
		var qEmpty, qP, qMRR, qRank, qChance float64
		for _, rs := range randAcc {
			qEmpty += rs.MeanEmpty
			qP += rs.MeanPAtK
			qMRR += rs.MeanMRR
			qRank += rs.MeanBestDocRank
			qChance += rs.ChanceHitK
		}
		gs.RandomMean["per_query_empty"] = qEmpty / n
		gs.RandomMean["per_query_p_at_k"] = qP / n
		gs.RandomMean["per_query_mrr"] = qMRR / n
		gs.RandomMean["per_query_best_rank"] = qRank / n
		gs.RandomMean["chance_hit_k"] = qChance / n

		// 置换 p 值（组级零分布）。
		gs.PermutationP["empty_rate_le_obs"] = permPLE(samples["empty_rate"], gs.Observed["empty_rate"], *trials)
		gs.PermutationP["p_at_k_ge_obs"] = permPGE(samples["p_at_k"], gs.Observed["p_at_k_mean"], *trials)
		gs.PermutationP["mrr_ge_obs"] = permPGE(samples["mrr"], gs.Observed["mrr_mean"], *trials)
		gs.PermutationP["best_rank_le_obs"] = permPLE(samples["best_rank"], gs.Observed["bm25_full_best_rank_mean"], *trials)

		if nRec > 0 {
			nr := float64(nRec)
			gs.Recovery = map[string]float64{
				"n":                   nr,
				"empty_rate":          recEmpty / nr,
				"p_at_k_mean":         recP / nr,
				"mrr_mean":            recMRR / nr,
				"ap_mean":             recAP / nr,
				"best_gold_rank_mean": recRank / nr,
				"empty_rate_drop_pp":  (gs.Observed["empty_rate"] - recEmpty/nr) * 100,
			}
		}
		gs.RouteAgreeHuman = routeAgree
		groups[gt] = gs
	}

	// 4) 写 per-query.jsonl（按输入顺序）。
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "mkdir out:", err)
		os.Exit(1)
	}
	jf, err := os.Create(filepath.Join(*outDir, "per_query.jsonl"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "create jsonl:", err)
		os.Exit(1)
	}
	enc := json.NewEncoder(jf)
	enc.SetEscapeHTML(false)
	for i := range records {
		if err := enc.Encode(records[i]); err != nil {
			fmt.Fprintln(os.Stderr, "encode record:", err)
			os.Exit(1)
		}
	}
	jf.Close()

	corpusSHA, _ := sha256File(corpusPath)
	queriesSHA, _ := sha256File(queriesPath)
	metrics := MetricsFile{
		Manifest: map[string]any{
			"generated_at_utc": time.Now().UTC().Format(time.RFC3339),
			"go_version":       runtime.Version(),
			"seed":             *seed,
			"trials":           *trials,
			"top_k":            *k,
			"chunk_size":       cs.Size,
			"chunk_overlap":    cs.Overlap,
			"doc_count":        len(corpus.Docs),
			"chunk_count":      len(chunks),
			"corpus_sha256":    corpusSHA,
			"queries_sha256":   queriesSHA,
			"rerank_w_bm25":    0.7,
		},
		StrategySet:     fallback.StrategySet,
		FallbackSize:    fallback.SetSize(),
		Groups:          groups,
		RouterConfusion: confusion,
	}
	if err := writeJSON(filepath.Join(*outDir, "metrics.json"), metrics); err != nil {
		fmt.Fprintln(os.Stderr, "write metrics:", err)
		os.Exit(1)
	}

	// 5) 头条解释：T1-01“怎么办”与 C0-01 对照。
	if ex := ix.Explain("怎么办", 10); true {
		if err := writeJSON(filepath.Join(*outDir, "headline_t1_zenmeban.json"),
			map[string]any{"qid": "T1-01", "utterance": "怎么办", "explain": ex}); err != nil {
			fmt.Fprintln(os.Stderr, "write headline:", err)
			os.Exit(1)
		}
	}
	{
		ex := ix.Explain("如何重置登录密码", 10)
		if err := writeJSON(filepath.Join(*outDir, "headline_c0_reset.json"),
			map[string]any{"qid": "C0-01", "utterance": "如何重置登录密码", "explain": ex}); err != nil {
			fmt.Fprintln(os.Stderr, "write headline c0:", err)
			os.Exit(1)
		}
	}
	manifest := map[string]any{
		"status": "ok", "out_dir": *outDir, "records": len(records),
		"note": "per_query.jsonl 为逐问句明细；metrics.json 为组级汇总与随机零假设；headline_*.json 为头条打分解释。",
	}
	if err := writeJSON(filepath.Join(*outDir, "manifest.json"), manifest); err != nil {
		fmt.Fprintln(os.Stderr, "write manifest:", err)
		os.Exit(1)
	}

	// 控制台摘要。
	fmt.Printf("eval done: docs=%d chunks=%d queries=%d trials=%d k=%d -> %s\n",
		len(corpus.Docs), len(chunks), len(records), *trials, *k, *outDir)
	for _, gt := range order {
		gs := groups[gt]
		if gs == nil {
			continue
		}
		rec := ""
		if gs.Recovery != nil {
			rec = fmt.Sprintf(" | recovery empty=%.3f p5=%.3f", gs.Recovery["empty_rate"], gs.Recovery["p_at_k_mean"])
		}
		fmt.Printf("  %s %-8s n=%2d rawEmpty=%.3f randEmpty=%.3f pPermEmpty=%.3f p5=%.3f(rand %.3f) rank=%.1f(rand %.1f) routeAgree=%d/%d%s\n",
			gt, gs.Name, gs.N, gs.Observed["empty_rate"], gs.RandomMean["empty_rate"],
			gs.PermutationP["empty_rate_le_obs"], gs.Observed["p_at_k_mean"], gs.RandomMean["p_at_k"],
			gs.Observed["bm25_full_best_rank_mean"], gs.RandomMean["best_rank"],
			gs.RouteAgreeHuman, gs.HumanStrategyCountsSum(), rec)
	}
}

func (g *GroupStats) HumanStrategyCountsSum() int {
	s := 0
	for _, v := range g.HumanStrategyCounts {
		s += v
	}
	return s
}

func buildRecord(eq *evalQuery, rs RandomSummary) QueryRecord {
	hs := ""
	if eq.q.Human.Strategy != nil {
		hs = *eq.q.Human.Strategy
	}
	var rec *ArmOut
	if eq.rec != nil {
		r := *eq.rec
		rec = &r
	}
	return QueryRecord{
		QID: eq.q.QID, Type: eq.q.Type, Utterance: eq.q.Utterance, Scenario: eq.q.Scenario,
		HistoryUser: ptrStr(eq.q.HistoryUser), Gold: eq.q.Gold, HumanStrategy: hs,
		HumanLocatableRaw: eq.q.Human.LocatableRaw, HumanNeedsFallback: eq.q.Human.NeedsFallback,
		Note: eq.q.Note, Route: eq.decision, Card: eq.card, Raw: eq.raw, Recovery: rec,
		Random: rs, BM25FullBestRank: eq.fullRank,
	}
}

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

// permPGE：零假设样本中 >= 观测的比例（+1 校正），用于“观测是否显著优于随机”。
func permPGE(null []float64, obs float64, trials int) float64 {
	c := 0
	for _, x := range null {
		if x >= obs-1e-12 {
			c++
		}
	}
	return round4(float64(c+1) / float64(trials+1))
}

// permPLE：零假设样本中 <= 观测的比例（+1 校正），用于空召回率/秩这类越低越好的指标。
func permPLE(null []float64, obs float64, trials int) float64 {
	c := 0
	for _, x := range null {
		if x <= obs+1e-12 {
			c++
		}
	}
	return round4(float64(c+1) / float64(trials+1))
}
