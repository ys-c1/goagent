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

func TestAuditAnswerDetectsDangling(t *testing.T) {
	// universe：答案生成时可见的三个块；kept：预算裁剪后只留前两个。
	universe := []Hit{
		{Chunk: Chunk{ID: "kb#0", Text: "甲"}},
		{Chunk: Chunk{ID: "kb#1", Text: "乙"}},
		{Chunk: Chunk{ID: "kb#6", Text: "限流退避"}},
	}
	kept := universe[:2]
	// 答案引用了保留集内的 kb#1，也引用了已被裁剪掉的 kb#6。
	answer := "结论见[kb#1]，限流退避见[kb#6]。"
	dangling := AuditAnswer(answer, universe, kept)
	if len(dangling) != 1 || dangling[0].BlockID != "kb#6" {
		t.Fatalf("应只检出 kb#6 悬空，实为 %+v", dangling)
	}
	refs := ExtractCitations(answer, universe)
	if len(refs) != 2 {
		t.Fatalf("应解析出 2 个引用，实为 %d", len(refs))
	}
	// 若误把保留集当解析白名单，kb#6 会被滤掉 → 该测试会失败，守住两级口径。
	if got := ExtractCitations(answer, kept); len(got) != 1 || got[0].BlockID != "kb#1" {
		t.Fatalf("保留集白名单应只解析出 kb#1，实为 %+v", got)
	}
}
