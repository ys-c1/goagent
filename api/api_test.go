package api

import (
	"errors"
	"strings"
	"testing"

	"goagent/internal/model"
)

var errBad = errors.New("429 rate limited")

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

func TestBatchItemizedVsSummary(t *testing.T) {
	reg := NewRegistry()
	err := reg.Register(Tool{Name: "echo", Fn: func(arg string) (string, error) {
		if arg == "bad" {
			return "", errBad
		}
		return "ok", nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	calls := make([]Call, 10)
	for i := range calls {
		calls[i] = Call{Tool: "echo", Arg: "ok"}
	}
	calls[1], calls[4], calls[7] = Call{Tool: "echo", Arg: "bad"}, Call{Tool: "echo", Arg: "bad"}, Call{Tool: "echo", Arg: "bad"}
	rs, err := reg.Orchestrate(calls, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := Summarize(rs)
	if b.Failed != 3 {
		t.Fatalf("失败条数应为 3，实为 %d", b.Failed)
	}
	if b.Status != model.StatusPartial {
		t.Fatalf("汇总状态应为 partial，实为 %s", b.Status)
	}
	sum := RenderSummary(b)
	if strings.Contains(sum, "failed") || strings.Contains(sum, "echo") {
		t.Fatalf("汇总形态不应暴露逐项信息：%s", sum)
	}
	item := RenderItemized(b)
	if !strings.Contains(item, `"failed":3`) || !strings.Contains(item, `"status":"failed"`) {
		t.Fatalf("逐项形态应包含失败状态：%s", item)
	}
	// 逐项形态点名了具体失败项。
	if !strings.Contains(item, `"i":1,"tool":"echo","status":"failed"`) {
		t.Fatalf("逐项形态应能定位第 1 项失败：%s", item)
	}
}
