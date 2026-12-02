package retrieve

import (
	"testing"

	"goagent/internal/model"
)

// diversityHits 构造一个微型「官方通报谱系 + 其他视角 + 干扰事件」候选集，
// BM25 已按相关性降序手工赋值（与 Search 输出形态一致）。
func diversityHits() []model.Hit {
	mk := func(id, text string, bm25 float64) model.Hit {
		return model.Hit{Chunk: model.Chunk{ID: id, Text: text}, BM25: bm25}
	}
	return []model.Hit{
		mk("P1-C", "市应急管理局发布地铁施工坍塌事故通报。通报称地铁施工基坑发生坍塌，事故调查组成立，依法调查事故原因。", 3.50),
		mk("P1-R1", "来源：新华社。市应急管理局发布地铁施工坍塌事故通报。通报称地铁施工基坑发生坍塌，事故调查组成立，依法调查事故原因。", 3.44),
		mk("P1-R2", "转自：澎湃新闻。市应急管理局发布地铁施工坍塌事故通报。通报称地铁施工基坑发生垮塌，事故调查组成立，依法调查事故原因。", 3.43),
		mk("P2-C", "消防救援队伍在地铁坍塌现场彻夜搜救，生命探测仪定位被困人员，伤员送往医院救治，救援通道逐步打通。", 3.00),
		mk("P5-C", "岩土工程专家分析地铁基坑坍塌，支护结构与降水监测存在疑点，规范要求基坑分层开挖严禁超挖。", 2.80),
		mk("X-D1", "某煤矿井下发生瓦斯事故，矿山调查组赶赴现场，政府发布事故通报要求全省煤矿开展安全排查。", 2.60),
	}
}

func TestDiversifyAlphaZeroKeepsBM25Order(t *testing.T) {
	hits := diversityHits()
	got := Diversify(hits, 0, 3)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	want := []string{"P1-C", "P1-R1", "P1-R2"}
	for i, id := range want {
		if got[i].Chunk.ID != id {
			t.Errorf("position %d = %s, want %s (alpha=0 应等价 BM25 降序)", i, got[i].Chunk.ID, id)
		}
	}
	// 输入切片不被修改
	if hits[0].Chunk.ID != "P1-C" || len(hits) != 6 {
		t.Fatal("Diversify 修改了输入切片")
	}
}

func TestDiversifyStrongAlphaSpreadsPerspectives(t *testing.T) {
	hits := diversityHits()
	got := Diversify(hits, 1.0, 3)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	if got[0].Chunk.ID != "P1-C" {
		t.Fatalf("首个选择应为最高相关 P1-C， got %s", got[0].Chunk.ID)
	}
	// 强惩罚下，P1 谱系的两条转载不应再进入前 3：第二个/第三个名额
	// 应让给低相似度的其他视角或干扰事件。
	for _, h := range got[1:] {
		if h.Chunk.ID == "P1-R1" || h.Chunk.ID == "P1-R2" {
			t.Fatalf("强多样性惩罚下近重复转载仍进入 Top3: %s; order=%v",
				h.Chunk.ID, ids(got))
		}
	}
	idsSet := map[string]bool{}
	for _, h := range got {
		idsSet[h.Chunk.ID] = true
	}
	if len(idsSet) != 3 {
		t.Fatalf("Top3 出现重复文档: %v", ids(got))
	}
}

func TestDiversifyClampsK(t *testing.T) {
	hits := diversityHits()
	if got := Diversify(hits, 0.5, 0); len(got) != len(hits) {
		t.Errorf("k=0 应返回全部 %d 条，got %d", len(hits), len(got))
	}
	if got := Diversify(hits, 0.5, 99); len(got) != len(hits) {
		t.Errorf("k>n 应返回全部 %d 条，got %d", len(hits), len(got))
	}
	if got := Diversify(nil, 0.5, 3); got != nil {
		t.Errorf("空输入应返回 nil，got %v", got)
	}
}

func TestDeduplicateNearDuplicates(t *testing.T) {
	hits := diversityHits()
	// 阈值 0.8：两条 P1 转载与原创近乎逐字重合（实验实测转载↔原创均值 0.94），
	// 应被剔除；P2/P5/X-D1 跨视角相似度低，应保留。
	got := DeduplicateNearDuplicates(hits, 0.8)
	kept := map[string]bool{}
	for _, h := range got {
		kept[h.Chunk.ID] = true
	}
	if kept["P1-R1"] || kept["P1-R2"] {
		t.Fatalf("近重复转载未被去重: kept=%v", ids(got))
	}
	if !kept["P1-C"] || !kept["P2-C"] || !kept["P5-C"] {
		t.Fatalf("原创与其他视角被误删: kept=%v", ids(got))
	}
	// 输入按 BM25 降序，去重后顺序应保持
	if got[0].Chunk.ID != "P1-C" {
		t.Fatalf("去重后首条应为最高分代表 P1-C，got %s", got[0].Chunk.ID)
	}
}

func TestSimilarityBlockStructure(t *testing.T) {
	hits := diversityHits()
	sim := tfidfCosineMatrix(hits)
	iP1, iR1, iP2 := indexOf(hits, "P1-C"), indexOf(hits, "P1-R1"), indexOf(hits, "P2-C")
	dup := sim[iP1][iR1]
	cross := sim[iP1][iP2]
	if dup < 0.8 {
		t.Errorf("同谱系转载相似度过低: %.3f（期望 ≥0.8）", dup)
	}
	if cross > 0.35 {
		t.Errorf("跨视角相似度过高: %.3f（期望 ≤0.35）", cross)
	}
	if dup <= cross {
		t.Errorf("近重复相似度 %.3f 应显著高于跨视角 %.3f", dup, cross)
	}
}

func indexOf(hits []model.Hit, id string) int {
	for i, h := range hits {
		if h.Chunk.ID == id {
			return i
		}
	}
	return -1
}

func ids(hits []model.Hit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.Chunk.ID
	}
	return out
}
