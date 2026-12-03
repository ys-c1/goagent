package api

import (
	"strings"
	"testing"
)

const semanticAnchor120 = "当检索召回的文本块在固定长度窗口处被从句子中间截断时，" +
	"块首只能看到上一句的后半截而块尾只能留下本句的前半段，" +
	"模型即使读完整个上下文也难以还原主语、谓语与关键约束，" +
	"因此切分必须先按句末标点严格对齐，" +
	"再对超过上限的超长句单独成块并打上截断标记。"

func TestSemanticChunkingOption(t *testing.T) {
	d := Doc{ID: "d", Text: semanticAnchor120}
	opt := DefaultOptions()
	opt.ChunkSize = 60 // 目标上限 60，而例句 120 字 → 超长句必须单独成块
	opt.Overlap = 0
	opt.SemanticChunk = true

	_, cs, err := NewIndex(d, opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("单句文档语义切分应得 1 块，实为 %d", len(cs))
	}
	if !cs[0].Oversize || cs[0].Kind != "oversize_sentence" || cs[0].Note == "" {
		t.Fatalf("120 字句在 cap=60 下应带超长标记：%+v", cs[0])
	}

	out, hits, _, err := Ask(d, "超长句截断标记", "参考：{{context}}\n问：{{question}}", opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || out == "" {
		t.Fatalf("语义块应能被召回并组装提示词：hits=%d out_len=%d", len(hits), len(out))
	}
	if !hits[0].Chunk.Oversize {
		t.Fatal("召回命中应保留超长块元数据")
	}
	if !strings.Contains(out, "截断标记") {
		t.Fatalf("截断标记应随 Note 进入提示词，out=%q", out)
	}

	// 默认选项仍走旧窗口切分（行为不变）。
	def := DefaultOptions()
	if def.SemanticChunk {
		t.Fatal("DefaultOptions 应默认关闭语义切分以保持旧行为")
	}
}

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
