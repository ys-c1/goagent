package api

import "testing"

func TestChunkOverlap(t *testing.T) {
	d := Doc{ID: "d", Text: "一二三四五六七八九十。甲乙丙丁戊己庚辛壬癸。"}
	opt := DefaultOptions()
	opt.ChunkSize = 10
	opt.Overlap = 3
	_, cs, err := NewIndex(d, opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) < 2 {
		t.Fatalf("应切出多块，实为 %d", len(cs))
	}
	if cs[0].End <= cs[0].Start {
		t.Fatalf("块边界非法：%+v", cs[0])
	}
}

func TestRejectBadOverlap(t *testing.T) {
	_, _, err := NewIndex(Doc{ID: "d", Text: "abc"}, Options{ChunkSize: 10, Overlap: 10, TopK: 1, Budget: 10, MaxSteps: 1, WBM25: 0.5})
	if err == nil {
		t.Fatal("重叠不小于窗口时应报错")
	}
}

func TestAskCites(t *testing.T) {
	d := Doc{ID: "kb", Text: "计费按租户隔离。超限返回 429。重试必须带幂等键。"}
	out, hits, _, err := Ask(d, "幂等键", "上下文 {{context}} 问题 {{question}}", DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || out == "" {
		t.Fatalf("应有命中与输出：hits=%d", len(hits))
	}
}

func TestStreamAndJSON(t *testing.T) {
	s := ParseStream([]string{`data: {"choices":[{"delta":{"content":"ab"}}]}`, `data: [DONE]`})
	if s != "ab" {
		t.Fatalf("流式拼接错：%q", s)
	}
	obj, err := ParseJSON("```json\n{\"a\":1}\n```")
	if err != nil || obj["a"] == nil {
		t.Fatalf("结构化解析失败：%v %v", obj, err)
	}
}

func TestNewTimeIndexRejectsMissingTime(t *testing.T) {
	_, _, err := NewTimeIndex([]Doc{{ID: "d", Text: "计费规则"}}, DefaultOptions())
	if err == nil {
		t.Fatal("缺 Published 的文档应拒绝入时间索引")
	}
}

func TestAskRangeExcludesOutOfRange(t *testing.T) {
	base := int64(1735689600) // 2025-01-01 UTC
	docs := []Doc{
		{ID: "old", Text: "计费规则 配额上限 v-old。", Published: base},
		{ID: "new", Text: "计费规则 配额上限 v-new。", Published: base + 40*86400},
	}
	out, hits, _, err := AskRange(docs, "配额上限", "引用 {{context}}；问题 {{question}}", DefaultOptions(),
		TimeRange{From: base + 30*86400, To: base + 70*86400})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 {
		t.Fatal("区间内应有命中")
	}
	for _, h := range hits {
		if h.Chunk.DocID != "new" {
			t.Fatalf("越界引用：%s", h.Chunk.ID)
		}
	}
	if !contains(out, "v-new") {
		t.Fatalf("输出应只含区间内取值：%s", out)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
