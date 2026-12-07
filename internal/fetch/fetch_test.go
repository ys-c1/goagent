package fetch

import (
	"strings"
	"testing"

	"goagent/internal/chunk"
	"goagent/internal/excerpt"
)

// 整页 HTML 清洗后只留正文，脚本/样式/标签不占 token。
func TestCleanStripsMarkup(t *testing.T) {
	out := Clean(Page("计费规则", 2))
	for _, bad := range []string{"<p>", "<script", "tracking()", ".x{}", "<h1>"} {
		if strings.Contains(out, bad) {
			t.Fatalf("清洗后仍含标记 %q：\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "第1段：") || !strings.Contains(out, "版权页脚") {
		t.Fatalf("正文丢失：\n%s", out)
	}
	if twice := Clean(out); twice != out {
		t.Fatalf("Clean 应幂等：\n一次=%q\n两次=%q", out, twice)
	}
}

// 抓取工具的摘要体：分段编号指向清洗后正文的第 N 段，且能逐字回查。
func TestFetchSummarizerTraceable(t *testing.T) {
	html := Page("计费规则", 40)
	raw := chunk.EstimateTokens(html)
	e, err := Summarizer(excerpt.Policy{Budget: 300, SegmentRunes: 200, ShortSegs: 2, LongSegs: 3})("fetch", "https://kb.example/ billing ", html)
	if err != nil {
		t.Fatal(err)
	}
	if err := excerpt.Verify(Clean(html), e); err != nil {
		t.Fatalf("摘要体与清洗正文不一致：%v", err)
	}
	if got := chunk.EstimateTokens(excerpt.Render(e)); got > 300 {
		t.Fatalf("摘要体 %d token 超预算", got)
	}
	if raw <= 300 {
		t.Fatalf("测试样本应大于预算：%d", raw)
	}
	// 第 1 段必须能回查到"第1段："所在的原文。
	txt, ok := excerpt.Trace("", e, excerpt.Label("https://kb.example/ billing", 1))
	if !ok {
		t.Fatal("第 1 段应可回查")
	}
	if !strings.Contains(txt, "第1段") && !strings.Contains(txt, "计费规则") {
		t.Fatalf("回查内容不对：%q", txt)
	}
}

// 长文与短文用不同段数阈值：同配置下短文整篇保留，长文截断。
func TestFetchPolicyLongVsShort(t *testing.T) {
	p := excerpt.Policy{Budget: 0, SegmentRunes: 100, ShortSegs: 0, LongSegs: 2, LongRunes: 1500}
	short, err := Summarizer(p)("fetch", "short", Page("短页", 3))
	if err != nil {
		t.Fatal(err)
	}
	if short.OmittedRunes != 0 {
		t.Fatalf("短文应整篇保留，实为省略 %d", short.OmittedRunes)
	}
	long, err := Summarizer(p)("fetch", "long", Page("长页", 200))
	if err != nil {
		t.Fatal(err)
	}
	if long.Kept != 2 {
		t.Fatalf("长文应只留 2 段，实为 %d", long.Kept)
	}
}

// 预算裁剪下的"挤爆占比"：不裁剪时远超预算，摘要后落在预算内。
func TestSqueezeAccounting(t *testing.T) {
	html := Page("计费规则", 300)
	e, err := Summarizer(excerpt.Policy{Budget: 400, SegmentRunes: 150, ShortSegs: 2, LongSegs: 3})("fetch", "big", html)
	if err != nil {
		t.Fatal(err)
	}
	full := chunk.EstimateTokens(html)
	kept := chunk.EstimateTokens(excerpt.Render(e))
	if full <= 400 || kept > 400 {
		t.Fatalf("预算核算不符：full=%d kept=%d", full, kept)
	}
	if e.OmitRatio < 0.9 {
		t.Fatalf("整页抓取应剔除九成以上，实为 %.2f", e.OmitRatio)
	}
}
