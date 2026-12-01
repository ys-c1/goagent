package evalkit

import "testing"

// TestRunFunnelInvariants 用内联小语料验证评测驱动的关键不变量：
// 同义词零命中 → 无候选且拒答；金块可见 → 渲染带标记答案。
func TestRunFunnelInvariants(t *testing.T) {
	docs := []CorpusDoc{{
		ID:   "kb",
		Text: "幂等键必须携带。缺少幂等键会重复扣费。退款三个工作日原路退回。",
	}}
	qs := []Question{
		{ID: "Q1", Text: "幂等键有什么用", GoldChunkIDs: []string{"kb#0"},
			AnswerTemplate: "重试必须携带幂等键，缺少会重复扣费。[{cite}]"},
		{ID: "Q2", Text: "退费怎么办", GoldChunkIDs: []string{"kb#0"},
			AnswerTemplate: "退费在三个工作日退回。[{cite}]"},
	}
	cfgs := []Config{{Name: "fusion", Label: "fusion", WBM25: 0.7}}
	groups := []Group{{Name: "G200", Budget: 200, TopK: 3}, {Name: "G800", Budget: 800, TopK: 3}}

	rep, err := Run(docs, qs, cfgs, groups, 40, 8)
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if len(rep.Rows) != 4 {
		t.Fatalf("行数 = %d， want 4（1 配置 × 2 组 × 2 题）", len(rep.Rows))
	}
	for _, r := range rep.Rows {
		switch r.QID {
		case "Q1":
			if len(r.Candidates) == 0 {
				t.Fatalf("Q1 应召回 kb#0，候选为空")
			}
			if !r.GoldInKept || r.AnswerMode != "scripted" {
				t.Fatalf("Q1 金块应保留并作答: kept=%v mode=%s", r.GoldInKept, r.AnswerMode)
			}
			if len(r.Markers) != 1 || r.Markers[0] != "[kb#0]" {
				t.Fatalf("Q1 标记异常: %v", r.Markers)
			}
		case "Q2":
			// 「退费」与语料「退款」无二元组重合 → BM25 全 0 被过滤
			if len(r.Candidates) != 0 || r.GoldInTopK || r.GoldInKept {
				t.Fatalf("Q2 应为零命中: cand=%d topk=%v kept=%v",
					len(r.Candidates), r.GoldInTopK, r.GoldInKept)
			}
			if r.AnswerMode != "abstain" {
				t.Fatalf("Q2 应拒答，实为 %s", r.AnswerMode)
			}
		}
	}
}

// TestWriteJSONCreatesDir 验证结果落盘会自动建目录。
func TestWriteJSONCreatesDir(t *testing.T) {
	path := t.TempDir() + "/nested/dir/r.json"
	if err := WriteJSON(path, map[string]int{"rows": 144}); err != nil {
		t.Fatalf("WriteJSON 失败: %v", err)
	}
}
