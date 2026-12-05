package sanitize

import (
	"strings"
	"testing"
)

func TestScanAllFiveTypes(t *testing.T) {
	s := `<p class="lead">正文</p><br/><img src="a.png">A&nbsp;B<!--x-->` +
		`<script>alert(1)</script><style>.a{}</style>`
	ms := Scan(s)
	got := map[MarkerType]int{}
	for _, m := range ms {
		got[m.Type]++
	}
	for _, typ := range MarkerTypes {
		if got[typ] == 0 {
			t.Fatalf("未识别 %s：%+v", typ, ms)
		}
	}
	out, rep := Clean(s)
	if len(Scan(out)) != 0 {
		t.Fatalf("清洗后仍残留标记：%q -> %q", s, out)
	}
	if rep.Removed != len(ms) {
		t.Fatalf("计数不符：removed=%d scan=%d", rep.Removed, len(ms))
	}
	if want := "正文AB"; !strings.Contains(out, want) {
		t.Fatalf("正文应保留 %q：%q", want, out)
	}
}

func TestRuleCountEqualsMarkerTypeCount(t *testing.T) {
	if len(Rules) != len(MarkerTypes) {
		t.Fatalf("规则数 %d != 标记类型数 %d", len(Rules), len(MarkerTypes))
	}
	for i, typ := range MarkerTypes {
		if Rules[i].Type != typ {
			t.Fatalf("规则 %d 未一一对应 %s", i, typ)
		}
	}
}

func TestCleanIsComplete(t *testing.T) {
	cases := []string{
		`<div><span>甲</span><br>乙</div>`,
		`a&amp;b&#160;c&#xA0;d`,
		`<!-- 注释 --><!DOCTYPE html>正文`,
		`<script type="text/javascript">var x = "<p>";</script>后文`,
		`<STYLE>.x{content:"<i>"}</STYLE>尾`,
	}
	for _, c := range cases {
		out, _ := Clean(c)
		if rest := Scan(out); len(rest) != 0 {
			t.Fatalf("残留 %d 处：in=%q out=%q rest=%+v", len(rest), c, out, rest)
		}
	}
}

func TestCleanFalsePositives(t *testing.T) {
	fp := []string{
		"用 List<string> 声明",
		"&copy; 想显示实体原文",
	}
	for _, c := range fp {
		out, _ := Clean(c)
		if out == c {
			t.Fatalf("预期误删，实际原样：%q", c)
		}
	}
	// 转义后的示例也会受伤：删掉 &lt;/&gt; 后，文档里本应显示为 "<p>" 的示例
	// 变成 "p正文/p"，是实体规则 R3 的误删。
	if out, _ := Clean("示例：&lt;p&gt;正文&lt;/p&gt;"); out != "示例：p正文/p" {
		t.Fatalf("实体规则误删不符预期：%q", out)
	}
}

func TestDisabledRuleKeepsMarker(t *testing.T) {
	in := `<b>粗</b>`
	rule, _ := RuleFor(MarkerPair)
	out, rep := CleanWith(in, nil)
	if out != "粗" || rep.ByRule[rule.ID] != 2 {
		t.Fatalf("R1 应删 2 处：%q %+v", out, rep)
	}
	out, rep = CleanWith(in, []Rule{})
	if out != in || rep.Removed != 0 {
		t.Fatalf("零规则不应改动：%q %+v", out, rep)
	}
}

func TestScanIgnoresNonMarkers(t *testing.T) {
	s := "R&D; 与 AT&T; 以及 x < y > z"
	if ms := Scan(s); len(ms) != 0 {
		t.Fatalf("不应命中：%+v", ms)
	}
}
