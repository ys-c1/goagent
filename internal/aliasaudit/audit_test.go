package aliasaudit

import (
	"math"
	"strings"
	"testing"
)

func loadReport(t *testing.T) *Report {
	t.Helper()
	fx, r, err := LoadDefaults()
	if err != nil {
		t.Fatalf("加载默认夹具/词典失败: %v", err)
	}
	rep, err := Run(fx, r)
	if err != nil {
		t.Fatalf("核对运行失败: %v", err)
	}
	return rep
}

func stageBy(rep *Report, name string) StageSummary {
	for _, s := range rep.Stages {
		if s.Stage == name {
			return s
		}
	}
	return StageSummary{}
}

func retrievalBy(rep *Report, mode string) RetrievalSummary {
	for _, s := range rep.Retrieval {
		if s.Mode == mode {
			return s
		}
	}
	return RetrievalSummary{}
}

func rowByQuery(s RetrievalSummary, qid string) RetrievalRow {
	for _, row := range s.Rows {
		if row.QueryID == qid {
			return row
		}
	}
	return RetrievalRow{}
}

// TestHeadlineBrokenRatioIs42Percent 锁定任务给出的基线事实：
// 50 条链接中 21 条挂在分裂写法节点上，断链占比恰为 42%；归一后为 0。
func TestHeadlineBrokenRatioIs42Percent(t *testing.T) {
	rep := loadReport(t)
	if rep.LinksTotal != 50 {
		t.Fatalf("链接总数应为 50，实为 %d", rep.LinksTotal)
	}
	b := rep.Broken
	if b.RawBroken != 21 {
		t.Fatalf("基线断链数应为 21，实为 %d；IDs=%v", b.RawBroken, b.RawBrokenIDs)
	}
	if math.Abs(b.RawRatio-0.42) > 1e-9 {
		t.Fatalf("基线断链率应为 0.42，实为 %v", b.RawRatio)
	}
	if b.NormalizedBroken != 0 || b.NormalizedRatio != 0 {
		t.Fatalf("归一后断链应为 0，实为 %d / %v", b.NormalizedBroken, b.NormalizedRatio)
	}
	wantIDs := map[string]bool{"L02": true, "L03": true, "L17": true, "L18": true, "L44": true}
	got := map[string]bool{}
	for _, id := range b.RawBrokenIDs {
		got[id] = true
	}
	for id := range wantIDs {
		if !got[id] {
			t.Fatalf("断链清单应包含 %s，实际 %v", id, b.RawBrokenIDs)
		}
	}
	if len(b.CollapsedIdentityLinks) != 1 || b.CollapsedIdentityLinks[0] != "L44" {
		t.Fatalf("L44 应折叠为同实体别名链接，实为 %v", b.CollapsedIdentityLinks)
	}
	if b.DedupCanonicalEdges != 6 {
		t.Fatalf("应收敛去重 6 条规范边，实为 %d", b.DedupCanonicalEdges)
	}
}

// TestConnectedComponentsConverge 核对归一前后连通分量与节点收敛，
// 并验证关闭反查兜底时旗舰实体仍三分。
func TestConnectedComponentsConverge(t *testing.T) {
	rep := loadReport(t)
	raw := stageBy(rep, "raw_unnormalized")
	fwd := stageBy(rep, "forward_only_no_reverse_fallback")
	norm := stageBy(rep, "normalized_bidirectional")

	if raw.Nodes != 55 || raw.WeakComponents != 7 {
		t.Fatalf("基线图应为 55 节点/7 分量，实为 %d 节点/%d 分量", raw.Nodes, raw.WeakComponents)
	}
	if norm.Nodes != 33 || norm.WeakComponents != 5 {
		t.Fatalf("归一图应为 33 节点/5 分量，实为 %d 节点/%d 分量", norm.Nodes, norm.WeakComponents)
	}
	if norm.Nodes >= raw.Nodes {
		t.Fatalf("归一后节点应减少：raw=%d norm=%d", raw.Nodes, norm.Nodes)
	}
	if norm.WeakComponents > raw.WeakComponents {
		t.Fatalf("归一后连通分量不应增多：raw=%d norm=%d", raw.WeakComponents, norm.WeakComponents)
	}
	if fwd.Nodes != 51 {
		t.Fatalf("仅正查消融应为 51 节点，实为 %d", fwd.Nodes)
	}

	f := rep.Flagship
	if f.RawNodeCount != 3 {
		t.Fatalf("旗舰实体字面应有 3 个节点，实为 %d：%v", f.RawNodeCount, f.RawLiteralNodes)
	}
	if !f.ForwardOnlySplit {
		t.Fatalf("关闭反查兜底时三种写法应仍分裂，节点=%v", f.ForwardOnlyNodeIDs)
	}
	if !f.NormMergedNodeExists || !f.RawLabelsAbsentNorm {
		t.Fatalf("归一后应存在合并节点且旧写法标签消失：exists=%v absent=%v",
			f.NormMergedNodeExists, f.RawLabelsAbsentNorm)
	}
	if f.RawAnchorToEnNode || f.RawAnchorToAliasNode {
		t.Fatal("字面图中规范入口不应直接到达另外两个写法节点")
	}
	if f.RawReachQueue {
		t.Fatal("字面图中规范入口不应到达仅挂在英文副本下的队列节点")
	}
	if !f.NormReachQueue {
		t.Fatal("归一后规范实体应能经合并后的重试节点到达队列")
	}
	for _, rv := range f.Resolutions {
		if rv.EntityID != "ent.idempotency-key" {
			t.Fatalf("三种写法都应解析到同一 ID，%s -> %s", rv.Surface, rv.EntityID)
		}
	}
}

// TestRetrievalHitsImprove 核对别名双向扩展后检索命中数上升，
// 尤其跨语种扩展让中文查询能命中英文写法文档、英文查询能命中中文文档。
func TestRetrievalHitsImprove(t *testing.T) {
	rep := loadReport(t)
	raw := retrievalBy(rep, "raw")
	same := retrievalBy(rep, "same_language_bidirectional")
	cross := retrievalBy(rep, "cross_language_via_shared_id")

	if raw.GoldHits != 35 || raw.GoldSlots != 52 {
		t.Fatalf("基线检索应为 35/52 gold 命中，实为 %d/%d", raw.GoldHits, raw.GoldSlots)
	}
	if same.GoldHits < raw.GoldHits {
		t.Fatalf("同语种扩展不应降低命中：raw=%d same=%d", raw.GoldHits, same.GoldHits)
	}
	if cross.GoldHits <= raw.GoldHits+8 {
		t.Fatalf("跨语种扩展应带来显著命中提升：raw=%d cross=%d", raw.GoldHits, cross.GoldHits)
	}
	if cross.GoldRecall <= raw.GoldRecall {
		t.Fatalf("召回率应提升：raw=%.3f cross=%.3f", raw.GoldRecall, cross.GoldRecall)
	}

	// Q03 是纯英文查询旗舰实体：原始 BM25 只能命中英文文档（3/6），
	// 跨语种扩展补入中文规范写法后应命中至少 5/6。
	q03Raw := rowByQuery(raw, "Q03")
	q03Cross := rowByQuery(cross, "Q03")
	if q03Raw.GoldHits != 3 {
		t.Fatalf("Q03 基线应命中 3 个英文 gold 块，实为 %d", q03Raw.GoldHits)
	}
	if q03Cross.GoldHits < 5 {
		t.Fatalf("Q03 跨语种扩展后应命中 ≥5 个 gold 块，实为 %d top=%v", q03Cross.GoldHits, q03Cross.TopKChunks)
	}
	// Q09 中文查询日志保留：英文文档 D14 基线零分，扩展后必须进入 TopK。
	q09Raw := rowByQuery(raw, "Q09")
	q09Cross := rowByQuery(cross, "Q09")
	if q09Raw.GoldHits != 1 || q09Cross.GoldHits != 2 {
		t.Fatalf("Q09 应从 1/2 提升到 2/2：raw=%d cross=%d", q09Raw.GoldHits, q09Cross.GoldHits)
	}
	// 普通查询不受影响（控制组）。
	q13 := rowByQuery(raw, "Q13")
	if !q13.QueryHit || q13.GoldHits != 1 {
		t.Fatalf("Q13 普通查询基线应命中 D19，实为 %+v", q13)
	}
}

// TestMinimalDictionaryIsExactlyTheProjection 核对词典即最小条目集：
// 18 个分表行（9 实体 × 中英）、13 条别名、无多余写法、金标簇全覆盖。
func TestMinimalDictionaryIsExactlyTheProjection(t *testing.T) {
	rep := loadReport(t)
	m := rep.Minimal
	if !m.OK {
		t.Fatalf("最小性核对失败：多余=%v 漏覆盖=%v", m.UnusedDictionaryForms, m.MissingGoldWritings)
	}
	if m.LogicalEntityCount != 9 || m.TableRowCount != 18 || m.AliasFormCount != 13 {
		t.Fatalf("最小集规模错：实体=%d 行=%d 别名=%d", m.LogicalEntityCount, m.TableRowCount, m.AliasFormCount)
	}
	if len(m.Entries) != 18 {
		t.Fatalf("条目数应为 18，实为 %d", len(m.Entries))
	}
}

// TestMarkdownReportContainsHeadline 报告渲染必须带上可核对的关键数字与条目。
func TestMarkdownReportContainsHeadline(t *testing.T) {
	rep := loadReport(t)
	md := RenderMarkdown(rep)
	for _, want := range []string{"42%", "断链", "连通分量", "检索命中", "幂等键", "Idempotency-Key",
		"data/aliases/zh.json", "data/aliases/en.json", "L44", "最小条目集"} {
		if !strings.Contains(md, want) {
			t.Errorf("报告缺少关键内容 %q", want)
		}
	}
}
