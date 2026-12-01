package api

import (
	"strings"
	"testing"
)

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

func TestAskMarkerQuestionVerbatim(t *testing.T) {
	d := Doc{ID: "kb", Text: "计费按租户隔离。超限返回 429。重试必须带幂等键。"}
	tmpl := "参考资料：\n{{context}}\n问题：{{question}}\n请给出结论并标注引用。"
	q := "正文带标记：{{context}} 里的 429 是什么意思？"
	out, _, _, err := Ask(d, q, tmpl, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, q) {
		t.Fatalf("带标记的用户问题未原样填入提示词:\n%s", out)
	}
	if copies := strings.Count(out, "计费按租户隔离"); copies != 1 {
		t.Fatalf("检索上下文被用户标记二次展开，关键句出现 %d 次（期望 1）\n%s", copies, out)
	}
	if copies := strings.Count(out, "{{context}}"); copies != 1 {
		t.Fatalf("问题中的 {{context}} 应原样保留 1 次，实际 %d\n%s", copies, out)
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
