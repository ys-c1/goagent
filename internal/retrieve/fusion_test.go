package retrieve

import (
	"math"
	"testing"

	"goagent/internal/model"
)

func chunk(id string) model.Chunk { return model.Chunk{ID: id, DocID: "d", Text: id} }

func hit(id string, bm25, kw, cos float64) model.Hit {
	return model.Hit{Chunk: chunk(id), BM25: bm25, Keyword: kw, Cosine: cos}
}

func threeRoutes() map[RouteName][]model.Hit {
	return map[RouteName][]model.Hit{
		RouteBM25:    {hit("a", 10, 0, 0), hit("b", 5, 0, 0), hit("c", 1, 0, 0)},
		RouteKeyword: {hit("a", 0, 0.9, 0), hit("b", 0, 0.5, 0)},
		// z 仅第三路召回且是该路最强候选：模拟主路漏掉、模糊路救回的好结果
		RouteTermVec: {hit("z", 0, 0, 0.8), hit("a", 0, 0, 0.3)},
	}
}

// 归一化必须压到 [0,1] 且本路最强候选为 1、最弱为 0。
func TestNormalizeMinMaxWithinQuery(t *testing.T) {
	scores := []RouteScore{
		{Raw: 2}, {Raw: 5}, {Raw: 8},
	}
	normalize(scores)
	if scores[0].Norm != 0 || scores[1].Norm != 0.5 || scores[2].Norm != 1 {
		t.Fatalf("min-max 归一化错误：%+v", scores)
	}
}

// 原始分全部相等时退化全 0，不凭空制造名次。
func TestNormalizeFlatDistribution(t *testing.T) {
	scores := []RouteScore{{Raw: 3}, {Raw: 3}}
	normalize(scores)
	if scores[0].Norm != 0 || scores[1].Norm != 0 {
		t.Fatalf("无区分度时应全 0：%+v", scores)
	}
}

// 核心命题：融合名次对路序排列严格不变。
func TestFuseOrderInvariant(t *testing.T) {
	routes := threeRoutes()
	w := DefaultWeights()
	base, _, err := Fuse(routes, w, 10)
	if err != nil {
		t.Fatal(err)
	}
	perms := [][]RouteName{
		{RouteTermVec, RouteKeyword, RouteBM25},
		{RouteKeyword, RouteBM25, RouteTermVec},
		{RouteTermVec, RouteBM25, RouteKeyword},
	}
	for _, p := range perms {
		restore := RouteOrder
		RouteOrder = p
		got, _, err := Fuse(routes, w, 10)
		RouteOrder = restore
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(base) {
			t.Fatalf("候选数随路序变化：%d vs %d", len(got), len(base))
		}
		for i := range base {
			if got[i].Chunk.ID != base[i].Chunk.ID ||
				math.Abs(got[i].Fused-base[i].Fused) > 1e-12 {
				t.Fatalf("路序 %v 改变了融合名次：#%d %v vs %v",
					p, i, got[i], base[i])
			}
		}
	}
}

// 第三路独有的好结果必须能进前列；拼接版里它永远排在前两路候选之后。
func TestThirdRouteCandidateCanRankHigh(t *testing.T) {
	routes := threeRoutes()
	w := DefaultWeights()
	fused, _, err := Fuse(routes, w, 10)
	if err != nil {
		t.Fatal(err)
	}
	pos := -1
	for i, f := range fused {
		if f.Chunk.ID == "z" {
			pos = i
		}
	}
	if pos < 0 {
		t.Fatal("融合结果丢失第三路候选 z")
	}
	if pos >= 3 {
		t.Fatalf("第三路独有候选 z 应靠多路归一化分进入前三，实际在 #%d", pos+1)
	}
	concat := ConcatBaseline(routes, 10)
	if concat[len(concat)-1].Chunk.ID != "z" {
		t.Fatalf("拼接版里第三路独有候选应垫底，实际序列：%v", ids(concat))
	}
}

// 权重全零/缺路必须报错，不静默给出误导性融合分。
func TestFuseRejectsBadWeights(t *testing.T) {
	routes := threeRoutes()
	if _, _, err := Fuse(routes, RouteWeights{}, 10); err == nil {
		t.Fatal("缺权重应报错")
	}
	if _, _, err := Fuse(routes, RouteWeights{
		RouteBM25: 0, RouteKeyword: 0, RouteTermVec: 0,
	}, 10); err == nil {
		t.Fatal("权重和为零应报错")
	}
}

// 每路 topN 截断生效。
func TestFuseRespectsTopN(t *testing.T) {
	routes := map[RouteName][]model.Hit{
		RouteBM25:    {hit("a", 9, 0, 0), hit("b", 8, 0, 0), hit("c", 7, 0, 0)},
		RouteKeyword: {hit("a", 0, 1, 0)},
		RouteTermVec: {hit("a", 0, 0, 1)},
	}
	_, perRoute, err := Fuse(routes, DefaultWeights(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(perRoute[RouteBM25]) != 1 {
		t.Fatalf("topN=1 应只保留每路最强候选，实为 %d", len(perRoute[RouteBM25]))
	}
}

// 留痕：融合结果必须带齐每路原始分与归一化分，未召回路显式缺省。
func TestFuseKeepsIntermediateScores(t *testing.T) {
	routes := threeRoutes()
	fused, _, err := Fuse(routes, DefaultWeights(), 10)
	if err != nil {
		t.Fatal(err)
	}
	var z *FusedHit
	for i := range fused {
		if fused[i].Chunk.ID == "z" {
			z = &fused[i]
		}
	}
	if z == nil {
		t.Fatal("候选 z 丢失")
	}
	if z.ByRoute[RouteTermVec].Norm != 1 || z.ByRoute[RouteTermVec].Rank != 1 {
		t.Fatalf("第三路留痕错误：%+v", z.ByRoute[RouteTermVec])
	}
	if z.ByRoute[RouteBM25].Rank != 0 || z.ByRoute[RouteKeyword].Rank != 0 {
		t.Fatal("未召回路应以 Rank=0 显式标注缺省")
	}
}

func ids(hits []FusedHit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.Chunk.ID
	}
	return out
}
