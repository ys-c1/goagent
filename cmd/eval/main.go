// 离线评测：三路召回各取前十，对照「按路顺序拼接」与「查询内归一化后加权融合」。
//
// 运行：go run ./cmd/eval
// 产物（写在 --out 目录，默认 artifacts/eval）：
//   - trace.jsonl   每个查询、每条候选的三路原始分/归一化分/名次/融合分，复盘用
//   - report.json   汇总指标：前五命中率、前三命中率、P@5、MRR、前三名错位率
//
// 合成语料与查询由固定随机种子生成，结果可复现；不依赖任何外部服务。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"

	"goagent/internal/evaldata"
	"goagent/internal/retrieve"
)

type report struct {
	NumQueries      int                 `json:"num_queries"`
	Top1HitRate     map[string]float64  `json:"top1_hit_rate"`
	Top3HitRate     map[string]float64  `json:"top3_hit_rate"`
	Top5HitRate     map[string]float64  `json:"top5_hit_rate"`
	Top5Precision   map[string]float64  `json:"top5_precision"` // 前五中相关块占比，对排位敏感
	MRR             map[string]float64  `json:"mrr"`            // 首个相关块倒数名次的均值
	RouteTop5Hit    map[string]float64  `json:"route_top5_hit_rate"`
	Top3Disjoint    float64             `json:"top3_disjoint_rate"` // 两版前三名位置级错位占比
	ConcatRouteBias map[string]float64  `json:"concat_top5_route_origin"`
	HitRateByKind   map[string]kindRate `json:"hit_rate_by_kind"`
}

type kindRate struct {
	N          int     `json:"n"`
	ConcatTop5 float64 `json:"concat_top5"`
	FusedTop5  float64 `json:"fused_top5"`
	ConcatTop3 float64 `json:"concat_top3"`
	FusedTop3  float64 `json:"fused_top3"`
}

type traceRow struct {
	Query      string                    `json:"query"`
	Kind       string                    `json:"kind"`
	Topic      int                       `json:"topic"`
	Version    string                    `json:"version"` // concat / fused
	Rank       int                       `json:"rank"`
	ChunkID    string                    `json:"chunk_id"`
	Fused      float64                   `json:"fused_score,omitempty"`
	Relevant   bool                      `json:"relevant"`
	RouteScore map[string]routeScoreJSON `json:"route_scores"`
}

type routeScoreJSON struct {
	Raw     float64 `json:"raw"`
	Norm    float64 `json:"norm"`
	Rank    int     `json:"rank"`
	Present bool    `json:"present"`
}

func main() {
	outDir := flag.String("out", "artifacts/eval", "中间分数与报告输出目录")
	seed := flag.Int64("seed", 20261208, "随机种子")
	topN := flag.Int("topn", 10, "每路召回条数")
	flag.Parse()

	rng := rand.New(rand.NewSource(*seed))
	corp := evaldata.BuildCorpus(rng, 12)  // 6 主题 × 12 事实块 + 18 干扰块 = 90 块
	cases := evaldata.BuildQueries(rng, 2) // 6 主题 × 3 难度 × 2 = 36 查询

	mr := retrieve.NewMulti(corp.Chunks)
	weights := retrieve.DefaultWeights()

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatal(err)
	}
	tracePath := filepath.Join(*outDir, "trace.jsonl")
	tf, err := os.Create(tracePath)
	if err != nil {
		fatal(err)
	}
	defer tf.Close()
	enc := json.NewEncoder(tf)

	rep := report{
		Top1HitRate:     map[string]float64{},
		Top3HitRate:     map[string]float64{},
		Top5HitRate:     map[string]float64{},
		Top5Precision:   map[string]float64{},
		MRR:             map[string]float64{},
		RouteTop5Hit:    map[string]float64{},
		ConcatRouteBias: map[string]float64{},
		HitRateByKind:   map[string]kindRate{},
	}
	hit5 := map[string]int{"concat": 0, "fused": 0}
	hit3 := map[string]int{"concat": 0, "fused": 0}
	hit1 := map[string]int{"concat": 0, "fused": 0}
	prec5 := map[string]int{"concat": 0, "fused": 0}
	mrrSum := map[string]float64{"concat": 0, "fused": 0}
	routeHit := map[string]int{}
	routeTotal := map[string]int{}
	concatOrigin := map[string]int{}
	kindAgg := map[string]*struct{ n, c5, f5, c3, f3 int }{}
	disjointQueries, disjointPairs := 0, 0

	for _, qc := range cases {
		routes := mr.Recall(qc.Text, *topN)
		fused, _, err := retrieve.Fuse(routes, weights, *topN)
		if err != nil {
			fatal(err)
		}
		concat := retrieve.ConcatBaseline(routes, *topN)
		isRel := func(id string) bool { return corp.TopicOf[id] == qc.Topic }

		for _, r := range retrieve.RouteOrder {
			hits := routes[r]
			routeTotal[string(r)] += minInt(5, len(hits))
			for i := 0; i < 5 && i < len(hits); i++ {
				if isRel(hits[i].Chunk.ID) {
					routeHit[string(r)]++
				}
			}
		}

		if hitAtK(concat, 5, isRel) {
			hit5["concat"]++
		}
		if hitAtK(fused, 5, isRel) {
			hit5["fused"]++
		}
		if hitAtK(concat, 3, isRel) {
			hit3["concat"]++
		}
		if hitAtK(fused, 3, isRel) {
			hit3["fused"]++
		}
		if len(concat) > 0 && isRel(concat[0].Chunk.ID) {
			hit1["concat"]++
		}
		if len(fused) > 0 && isRel(fused[0].Chunk.ID) {
			hit1["fused"]++
		}
		prec5["concat"] += relevantCount(concat, 5, isRel)
		prec5["fused"] += relevantCount(fused, 5, isRel)
		mrrSum["concat"] += reciprocalRank(concat, isRel)
		mrrSum["fused"] += reciprocalRank(fused, isRel)

		// 拼接版前五的「出身路」分布，量化第三路被压制
		for i := 0; i < 5 && i < len(concat); i++ {
			for _, r := range retrieve.RouteOrder {
				if concat[i].ByRoute[r].Rank > 0 {
					concatOrigin[string(r)]++
					break
				}
			}
		}

		// 前三名位置级错位：逐条比较两版前三个位置的块 ID
		diff := 0
		for i := 0; i < 3; i++ {
			var cID, fID string
			if i < len(concat) {
				cID = concat[i].Chunk.ID
			}
			if i < len(fused) {
				fID = fused[i].Chunk.ID
			}
			if cID != fID {
				diff++
			}
		}
		if diff > 0 {
			disjointQueries++
		}
		disjointPairs += diff

		agg, ok := kindAgg[qc.Kind]
		if !ok {
			agg = &struct{ n, c5, f5, c3, f3 int }{}
			kindAgg[qc.Kind] = agg
		}
		agg.n++
		if hitAtK(concat, 5, isRel) {
			agg.c5++
		}
		if hitAtK(fused, 5, isRel) {
			agg.f5++
		}
		if hitAtK(concat, 3, isRel) {
			agg.c3++
		}
		if hitAtK(fused, 3, isRel) {
			agg.f3++
		}

		writeTrace(enc, qc, "concat", concat, isRel)
		writeTrace(enc, qc, "fused", fused, isRel)
	}

	n := len(cases)
	rep.NumQueries = n
	for v, c := range hit5 {
		rep.Top5HitRate[v] = float64(c) / float64(n)
	}
	for v, c := range hit3 {
		rep.Top3HitRate[v] = float64(c) / float64(n)
	}
	for v, c := range hit1 {
		rep.Top1HitRate[v] = float64(c) / float64(n)
	}
	for v, c := range prec5 {
		rep.Top5Precision[v] = float64(c) / float64(5*n)
	}
	for v, s := range mrrSum {
		rep.MRR[v] = s / float64(n)
	}
	for _, r := range retrieve.RouteOrder {
		if tot := routeTotal[string(r)]; tot > 0 {
			rep.RouteTop5Hit[string(r)] = float64(routeHit[string(r)]) / float64(tot)
		}
		rep.ConcatRouteBias[string(r)] = float64(concatOrigin[string(r)]) / float64(5*n)
	}
	rep.Top3Disjoint = float64(disjointPairs) / float64(3*n)
	for k, agg := range kindAgg {
		rep.HitRateByKind[k] = kindRate{
			N:          agg.n,
			ConcatTop5: float64(agg.c5) / float64(agg.n),
			FusedTop5:  float64(agg.f5) / float64(agg.n),
			ConcatTop3: float64(agg.c3) / float64(agg.n),
			FusedTop3:  float64(agg.f3) / float64(agg.n),
		}
	}

	reportPath := filepath.Join(*outDir, "report.json")
	rf, err := os.Create(reportPath)
	if err != nil {
		fatal(err)
	}
	jenc := json.NewEncoder(rf)
	jenc.SetIndent("", "  ")
	if err := jenc.Encode(rep); err != nil {
		fatal(err)
	}
	rf.Close()

	printSummary(rep, *topN, tracePath, reportPath, disjointQueries, n)
}

func hitAtK(hits []retrieve.FusedHit, k int, isRel func(string) bool) bool {
	for i := 0; i < k && i < len(hits); i++ {
		if isRel(hits[i].Chunk.ID) {
			return true
		}
	}
	return false
}

func relevantCount(hits []retrieve.FusedHit, k int, isRel func(string) bool) int {
	c := 0
	for i := 0; i < k && i < len(hits); i++ {
		if isRel(hits[i].Chunk.ID) {
			c++
		}
	}
	return c
}

// reciprocalRank 返回首个相关块的倒数名次；候选中没有则为 0。
func reciprocalRank(hits []retrieve.FusedHit, isRel func(string) bool) float64 {
	for i, h := range hits {
		if isRel(h.Chunk.ID) {
			return 1.0 / float64(i+1)
		}
	}
	return 0
}

func writeTrace(enc *json.Encoder, qc evaldata.Query, version string,
	hits []retrieve.FusedHit, isRel func(string) bool) {
	for rank, h := range hits {
		row := traceRow{
			Query: qc.Text, Kind: qc.Kind, Topic: qc.Topic,
			Version: version, Rank: rank + 1, ChunkID: h.Chunk.ID,
			Fused: h.Fused, Relevant: isRel(h.Chunk.ID),
			RouteScore: map[string]routeScoreJSON{},
		}
		for _, r := range retrieve.RouteOrder {
			rs := h.ByRoute[r]
			raw := rs.Raw
			if rs.Rank == 0 {
				raw = 0 // 该路未召回，NaN 不可序列化，用 present=false 表达缺省
			}
			row.RouteScore[string(r)] = routeScoreJSON{
				Raw: raw, Norm: rs.Norm, Rank: rs.Rank, Present: rs.Rank > 0,
			}
		}
		if err := enc.Encode(row); err != nil {
			fatal(err)
		}
	}
}

func printSummary(rep report, topN int, tracePath, reportPath string, disjointQ, n int) {
	fmt.Printf("评测查询 %d 条，每路召回前 %d 条\n", rep.NumQueries, topN)
	fmt.Println("———— 命中率 / 排序质量（拼接 → 归一融合）————")
	line := func(label string, c, f float64) {
		fmt.Printf("  %-24s 拼接 %.3f | 融合 %.3f | 提升 %+.3f\n", label, c, f, f-c)
	}
	line("前五命中率 hit@5", rep.Top5HitRate["concat"], rep.Top5HitRate["fused"])
	line("前三命中率 hit@3", rep.Top3HitRate["concat"], rep.Top3HitRate["fused"])
	line("第一名命中率 hit@1", rep.Top1HitRate["concat"], rep.Top1HitRate["fused"])
	line("前五精确率 P@5", rep.Top5Precision["concat"], rep.Top5Precision["fused"])
	line("MRR（首相关倒数名次）", rep.MRR["concat"], rep.MRR["fused"])
	fmt.Println("———— 各路单独前五的相关块占比（单路上限）————")
	for _, r := range retrieve.RouteOrder {
		fmt.Printf("  %-8s %.3f\n", r, rep.RouteTop5Hit[string(r)])
	}
	fmt.Println("———— 拼接版前五候选的出身路占比（顺序压制的证据）————")
	for _, r := range retrieve.RouteOrder {
		fmt.Printf("  %-8s %.3f\n", r, rep.ConcatRouteBias[string(r)])
	}
	fmt.Printf("———— 前三名错位：%d/%d 个查询存在错位，位置级错位占比 %.3f ————\n",
		disjointQ, n, rep.Top3Disjoint)
	fmt.Println("———— 按查询难度（hit@5 / hit@3，拼接 → 融合）————")
	for _, k := range []string{"exact", "reform", "noisy"} {
		kr := rep.HitRateByKind[k]
		fmt.Printf("  %-6s n=%d  hit@5 %.3f→%.3f  hit@3 %.3f→%.3f\n",
			k, kr.N, kr.ConcatTop5, kr.FusedTop5, kr.ConcatTop3, kr.FusedTop3)
	}
	fmt.Printf("中间分数：%s\n汇总报告：%s\n", tracePath, reportPath)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "eval failed:", err)
	os.Exit(1)
}
