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

func TestSegmentedFacade(t *testing.T) {
	events := []StreamEvent{
		{Text: "答案写到一半"},
		{IsTool: true, Call: Result{Tool: "search", Out: "工具结果"}},
		{Text: "句子才结束。"},
	}
	flat := MeasureFlat(events)
	if flat.Breaks != 1 {
		t.Fatalf("不分段应断 1 次，实为 %d", flat.Breaks)
	}
	seg := MeasureSegmented(events, 64, 64)
	if seg.Breaks != 0 || seg.ToolInsertions != 1 || seg.BoundariesMidSent != 1 {
		t.Fatalf("分段后不应断句：%+v", seg)
	}
	sg := NewSegmenter(64, 4)
	sg.WriteAnswer("半句")
	sg.InsertTool(Result{Tool: "search", Out: "这是一个明显超长的工具返回内容"})
	segs := sg.End()
	var toolSeg *Segment
	for i := range segs {
		if segs[i].Kind == "tool" {
			toolSeg = &segs[i]
		}
	}
	if toolSeg == nil || !toolSeg.Truncated {
		t.Fatalf("超长工具结果应被摘要：%+v", toolSeg)
	}
	if !strings.Contains(RenderMarked(segs), "<<<TOOL ") {
		t.Fatal("分段标记缺失")
	}
}
