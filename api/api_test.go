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

// TestAskDedupTripleRepeat 复现“同一段话在检索结果里出现三遍”：
// 关闭去重时三条逐字块全部进入上下文；开启 τ=0.6 后只保留一条代表。
func TestAskDedupTripleRepeat(t *testing.T) {
	p := "本月结算单已生成，应付金额壹万贰仟元整，请于本月十五日前完成付款。"
	n := len([]rune(p))
	d := Doc{ID: "settle", Text: p + p + p}
	tmpl := "参考资料：\n{{context}}\n问题：{{question}}"

	raw := DefaultOptions()
	raw.ChunkSize = n
	raw.Overlap = 0
	raw.DedupThreshold = 0 // 关闭近重复去重
	raw.Budget = 2000
	_, hitsRaw, _, err := Ask(d, "结算单应付金额", tmpl, raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(hitsRaw) != 3 {
		t.Fatalf("关闭去重时应召回 3 条逐字重复块，实为 %d", len(hitsRaw))
	}
	// 三块文本相同，但 ID 必须各自保留（#0/#1/#2），不能被文本相等回映射串成同一条。
	seenIDs := map[string]bool{}
	for _, h := range hitsRaw {
		seenIDs[h.Chunk.ID] = true
	}
	if len(seenIDs) != 3 {
		t.Fatalf("三条重复命中应保留三个不同块 ID，实为 %v", seenIDs)
	}

	on := DefaultOptions()
	on.ChunkSize = n
	on.Overlap = 0
	on.DedupThreshold = 0.6
	on.Budget = 2000
	out, hitsOn, _, err := Ask(d, "结算单应付金额", tmpl, on)
	if err != nil {
		t.Fatal(err)
	}
	if len(hitsOn) != 1 {
		t.Fatalf("τ=0.6 去重后应只剩 1 条代表，实为 %d", len(hitsOn))
	}
	if !strings.Contains(out, p) {
		t.Fatalf("提示词中应仍包含该结算段落：%s", out)
	}
}

func TestRejectBadDedupThreshold(t *testing.T) {
	opt := DefaultOptions()
	opt.DedupThreshold = 1.5
	if err := opt.validate(); err == nil {
		t.Fatal("DedupThreshold=1.5 应校验失败")
	}
	opt.DedupThreshold = -0.1
	if err := opt.validate(); err == nil {
		t.Fatal("DedupThreshold=-0.1 应校验失败")
	}
}
