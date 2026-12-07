// 路序排定实验：遍历 3 路的 6 种排列，分别测量
//   - 拼接版：出身路顺序如何决定名次（顺序敏感性）
//   - 归一融合版：路序是否还影响名次（应只影响并列时的稳定 tie-break）
//
// 运行：go run ./cmd/orderstudy
package main

import (
	"fmt"
	"math/rand"

	"goagent/internal/evaldata"
	"goagent/internal/retrieve"
)

func main() {
	rng := rand.New(rand.NewSource(20261208))
	corp := evaldata.BuildCorpus(rng, 12)
	cases := evaldata.BuildQueries(rng, 2)
	mr := retrieve.NewMulti(corp.Chunks)
	weights := retrieve.DefaultWeights()

	perms := [][]retrieve.RouteName{
		{retrieve.RouteBM25, retrieve.RouteKeyword, retrieve.RouteTermVec},
		{retrieve.RouteBM25, retrieve.RouteTermVec, retrieve.RouteKeyword},
		{retrieve.RouteKeyword, retrieve.RouteBM25, retrieve.RouteTermVec},
		{retrieve.RouteKeyword, retrieve.RouteTermVec, retrieve.RouteBM25},
		{retrieve.RouteTermVec, retrieve.RouteBM25, retrieve.RouteKeyword},
		{retrieve.RouteTermVec, retrieve.RouteKeyword, retrieve.RouteBM25},
	}

	fmt.Println("路序排列                            | 拼接 hit@3 | 拼接 P@5 | 融合 hit@3 | 融合 P@5 | 融合前五序列")
	fmt.Println("------------------------------------|------------|----------|------------|----------|-------------")
	refPerQuery := map[string]string{}
	for pi, order := range perms {
		restore := retrieve.RouteOrder
		retrieve.RouteOrder = order
		var h3c, h3f, p5c, p5f int
		perQuery := map[string]string{}
		for _, qc := range cases {
			routes := mr.Recall(qc.Text, 10)
			isRel := func(id string) bool { return corp.TopicOf[id] == qc.Topic }
			concat := retrieve.ConcatBaseline(routes, 10)
			fused, _, err := retrieve.Fuse(routes, weights, 10)
			if err != nil {
				panic(err)
			}
			if hit3(concat, isRel) {
				h3c++
			}
			if hit3(fused, isRel) {
				h3f++
			}
			p5c += relCount(concat, 5, isRel)
			p5f += relCount(fused, 5, isRel)
			sig := ""
			for i := 0; i < 5 && i < len(fused); i++ {
				sig += fused[i].Chunk.ID + ","
			}
			perQuery[qc.Text] = sig
		}
		retrieve.RouteOrder = restore
		n := len(cases)
		if pi == 0 {
			refPerQuery = perQuery
		}
		stable := "与基准一致"
		for q, sig := range perQuery {
			if refPerQuery[q] != sig {
				stable = "发生变化"
				break
			}
		}
		fmt.Printf("%-36s| %10.3f | %8.3f | %10.3f | %8.3f | %s\n",
			orderName(order),
			float64(h3c)/float64(n), float64(p5c)/float64(5*n),
			float64(h3f)/float64(n), float64(p5f)/float64(5*n), stable)
	}
	fmt.Println()
	fmt.Println("读法：融合版六种排列指标与前五序列完全一致——归一化后名次只由加权分决定，")
	fmt.Println("路序仅在分数并列时作为确定性 tie-break；拼接版指标随路序漂移，因为名次由出身顺序决定。")
	fmt.Println("路间优先级应通过权重排定，默认 bm25=0.5 > keyword=0.3 > termvec=0.2。")
}

func orderName(o []retrieve.RouteName) string {
	return fmt.Sprintf("%s > %s > %s", o[0], o[1], o[2])
}

func hit3(hits []retrieve.FusedHit, isRel func(string) bool) bool {
	for i := 0; i < 3 && i < len(hits); i++ {
		if isRel(hits[i].Chunk.ID) {
			return true
		}
	}
	return false
}

func relCount(hits []retrieve.FusedHit, k int, isRel func(string) bool) int {
	c := 0
	for i := 0; i < k && i < len(hits); i++ {
		if isRel(hits[i].Chunk.ID) {
			c++
		}
	}
	return c
}
