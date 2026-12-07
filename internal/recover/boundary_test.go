package recover

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestAnalyzeBoundaryGrammar(t *testing.T) {
	cases := []struct {
		name string
		text string
		want int // 期望 BoundaryEnd 字节偏移
	}{
		{"空串", "", 0},
		{"无标点残尾", "流式输出到一半", 0},
		{"句号", "结论。", len("结论。")},
		{"句号加闭合引号", "他说“完成。”", len("他说“完成。”")},
		{"问号感叹号", "真的吗？当然！", len("真的吗？当然！")},
		{"省略号连续", "等等……", len("等等……")},
		{"分号不是边界", "甲；乙", 0},
		{"逗号不是边界", "你好，世界", 0},
		{"顿号不是边界", "一、二、三", 0},
		{"冒号不是边界", "结论：如下", 0},
		{"换行段落边界", "第一段\n第二段", len("第一段\n")},
		{"句号后换行（换行属间隔）", "第一段。\n第二段", len("第一段。")},
		{"ASCII问号感叹号", "really? wow!", len("really? wow!")},
		{"ASCII句点不切（防 1.2 误判）", "k1=1.2、b=0.75", 0},
		{"终止符后ASCII括号", "done!)", len("done!)")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := LastBoundaryEnd(tc.text)
			if got != tc.want {
				t.Fatalf("LastBoundaryEnd(%q)=%d，期望 %d", tc.text, got, tc.want)
			}
			an := Analyze(tc.text)
			if an.BoundaryEnd != got {
				t.Fatalf("Analyze.BoundaryEnd=%d 与 LastBoundaryEnd=%d 不一致", an.BoundaryEnd, got)
			}
			if an.BoundaryEnd > 0 && an.Residue != tc.text[an.BoundaryEnd:] {
				t.Fatalf("Residue 切片错误：%q", an.Residue)
			}
		})
	}
}

func TestScanUnitsSeqAndPara(t *testing.T) {
	text := "第一段第一句。第一段第二句。\n\n第二段第一句。"
	us := ScanUnits(text)
	if len(us) != 3 {
		t.Fatalf("应切出 3 个完整段，实得 %d：%+v", len(us), us)
	}
	wantPara := []int{0, 0, 1}
	for i, u := range us {
		if u.Seq != i {
			t.Fatalf("Seq 应为 %d，实得 %d", i, u.Seq)
		}
		if u.Para != wantPara[i] {
			t.Fatalf("unit %d Para=%d，期望 %d", i, u.Para, wantPara[i])
		}
		if u.Start < 0 || u.End <= u.Start || u.End > len(text) {
			t.Fatalf("非法偏移：%+v（len=%d）", u, len(text))
		}
		if text[u.Start:u.End] != u.Text {
			t.Fatalf("Unit.Text 与偏移切片不一致")
		}
	}
	// 最后一个 unit 的 End 必须等于 Analyze 的 B；全文以句末标点收尾，
	// 所以残尾为空。
	if got := Analyze(text).BoundaryEnd; got != us[len(us)-1].End {
		t.Fatalf("B=%d 与最后 unit.End=%d 不一致", got, us[len(us)-1].End)
	}
	if Analyze(text).Residue != "" {
		t.Fatalf("全文以句号收尾时残尾应为空，实际 %q", Analyze(text).Residue)
	}
	// 连续两个换行只算一次段落分隔，第三句 Para=1。
	if us[2].Para != 1 {
		t.Fatalf("连续空行应只产生一次段落递增，us[2].Para=%d", us[2].Para)
	}
}

func TestAnalyzeCutUniquenessOnSmallText(t *testing.T) {
	// 构造含多种边界与句内停顿的文本。
	a := "计费按租户隔离。超限返回 429；重试必须带幂等键，否则重复扣费。\n\n日志保留三十天。"
	pf := ProofResult{}
	// 直接复用 ExhaustiveProof 的核心断言逻辑（单语料）。
	pf = ExhaustiveProof([]Answer{{ID: "t", Text: a}})
	if pf.Violations != 0 || !pf.UniqueSafeCut {
		t.Fatalf("唯一性证明出现违例：%+v", pf)
	}
	if pf.RuneCutsChecked != utf8.RuneCountInString(a)+1 {
		t.Fatalf("rune 切点计数=%d，期望 %d", pf.RuneCutsChecked, utf8.RuneCountInString(a)+1)
	}

	// 手工核对一个深断连点：断在“否则重复”之后（字节偏移，rune 对齐）。
	needle := "否则重复"
	pos := strings.Index(a, needle)
	if pos < 0 {
		t.Fatal("测试语料缺少锚定子串")
	}
	cut := pos + len(needle)
	ca := AnalyzeCut(a, cut)
	if ca.AnchorEnd >= cut {
		t.Fatalf("锚点必须在切点之前：B=%d k=%d", ca.AnchorEnd, cut)
	}
	if LastBoundaryEnd(ca.Residue) != 0 {
		t.Fatalf("残尾内不得含完整边界：%q", ca.Residue)
	}
	if ca.Residue == "" {
		t.Fatal("该切点应留下非空残尾")
	}
	// B 必须是 ≤k 的最大边界。
	for c := 0; c <= cut; c++ {
		if IsBoundaryEnd(a, c) && c > ca.AnchorEnd {
			t.Fatalf("存在比 B 更晚的边界 c=%d > B=%d", c, ca.AnchorEnd)
		}
	}
}

func TestExhaustiveProofCorpus(t *testing.T) {
	p := ExhaustiveProof(Corpus())
	if p.Violations != 0 {
		t.Fatalf("全语料切点证明有 %d 个违例", p.Violations)
	}
	if !p.UniqueSafeCut {
		t.Fatal("UniqueSafeCut 应为 true")
	}
	if p.RuneCutsChecked < 2000 || p.ByteCutsChecked < 5000 {
		t.Fatalf("枚举规模异常：rune=%d byte=%d", p.RuneCutsChecked, p.ByteCutsChecked)
	}
}
