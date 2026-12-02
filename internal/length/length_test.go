package length

import (
	"errors"
	"strings"
	"testing"
)

func TestCountCalibers(t *testing.T) {
	s := "你好，世界！RAG，123"
	// 非空白 rune：你好世界(4) + 全角标点 ，！，(3) + RAG(3) + 123(3) = 13
	if got := CountAuto(s); got != 13 {
		t.Fatalf("CountAuto=%d want 13", got)
	}
	// 人工口径：4 个汉字 + 2 个全角标点（，！，）实为 3 个全角标点 + 2 个拉丁/数字串
	if got := CountHuman(s); got != 4+3+2 {
		t.Fatalf("CountHuman=%d want %d", got, 4+3+2)
	}
	if got := CountTokens("你好"); got != 2 {
		t.Fatalf("EstTokens CJK=%d want 2", got)
	}
	if got := CountTokens("abcd"); got != 1 {
		t.Fatalf("EstTokens latin=%d want 1", got)
	}
}

func TestCheckDeviation(t *testing.T) {
	rep := Check(strings.Repeat("字", 150), 100)
	if !rep.Over || rep.AutoChars != 150 {
		t.Fatalf("report=%+v", rep)
	}
	if rep.DeviationPct != 50.0 || rep.Ratio != 1.5 {
		t.Fatalf("deviation/ratio = %v/%v", rep.DeviationPct, rep.Ratio)
	}
	if Check(strings.Repeat("字", 100), 100).Over {
		t.Fatal("恰好等于目标不应判超限")
	}
}

func TestPromptRuleAndDecodeCap(t *testing.T) {
	p := PromptRule(300)
	if !strings.Contains(p, "300") || !strings.Contains(p, "收尾") {
		t.Fatalf("PromptRule 缺少目标或收尾要求：%s", p)
	}
	if got := DecodeCap(100, 0.6); got != 60+32 {
		t.Fatalf("DecodeCap(100,0.6)=%d want 92", got)
	}
	if got := DecodeCap(100, 0); got != 132 { // 保守 1:1 + 32
		t.Fatalf("DecodeCap(100,0)=%d want 132", got)
	}
	if got := DecodeCap(10, 0.9); got != 48 { // 下限保护
		t.Fatalf("DecodeCap 下限=%d want 48", got)
	}
}

func TestHardTruncateHoldsCapAndCutsConclusion(t *testing.T) {
	s := strings.Repeat("甲", 250) // 无句末标点的长段
	cut := TruncateHard(s, 100)
	if cut.Mode != "hard" {
		t.Fatalf("mode=%s want hard", cut.Mode)
	}
	if CountAuto(cut.Text) != 100 {
		t.Fatalf("硬截断后字数=%d want 100（上限必须守住）", CountAuto(cut.Text))
	}
	if !cut.ConclusionCut || cut.EndsAtBoundary {
		t.Fatalf("无句界文本硬切应判定切掉结尾且不落句界：%+v", cut)
	}

	// 含结论标志词的长文：硬切把"总之……"留在被删尾部
	long := strings.Repeat("铺垫内容", 40) + "。总之，这就是最终结论。"
	cut2 := TruncateHard(long, 100)
	if CountAuto(cut2.Text) > 100 {
		t.Fatal("硬截断超上限")
	}
	if !cut2.MarkerInRemovedTail || !cut2.ConclusionCut {
		t.Fatalf("应检测到结论被切：%+v", cut2)
	}
}

func TestSentenceTruncateKeepsCompleteSentences(t *testing.T) {
	// 5 个完整句，每句 30 个甲 + 句号 = 31 个非空白字符
	sent := strings.Repeat("甲", 30) + "。"
	s := strings.Repeat(sent, 5) // 155 字
	cut := TruncateSentence(s, 100)
	if cut.Mode != "sentence" {
		t.Fatalf("mode=%s want sentence", cut.Mode)
	}
	if CountAuto(cut.Text) > 100 {
		t.Fatalf("句界截断后 %d 字超上限", CountAuto(cut.Text))
	}
	if !cut.EndsAtBoundary {
		t.Fatalf("句界截断应落在句号上：%q", cut.Text[len(cut.Text)-1:])
	}
	// 3 句 = 93 字放得下，第 4 句放不下；最后一句（第 5 句）被切
	if !cut.ConclusionCut {
		t.Fatal("保留 3 句时结尾句应被判定为未完整保留")
	}
	if strings.Count(cut.Text, "。") != 3 {
		t.Fatalf("应完整保留 3 句，实际句号数=%d", strings.Count(cut.Text, "。"))
	}

	// 全部放得下 -> full
	if full := TruncateSentence(s, 500); full.Mode != "full" {
		t.Fatalf("预算充足应 full， got %s", full.Mode)
	}

	// 第一句自身超长且无句界 -> hard_fallback，仍守上限
	big := strings.Repeat("乙", 300)
	fb := TruncateSentence(big, 100)
	if fb.Mode != "hard_fallback" || CountAuto(fb.Text) != 100 {
		t.Fatalf("首句超长应 hard_fallback 且守 cap：%+v", fb)
	}
}

func TestEnforceStack(t *testing.T) {
	// 1) 合规直接放行
	ok := Enforce("这是一段符合要求的短摘要。", 100, nil)
	if ok.ResolvedBy != "R1_compliant" || len(ok.Path) != 1 || ok.Path[0] != "R3_pass" {
		t.Fatalf("合规路径错：%+v %v", ok.Report, ok.Path)
	}

	// 2) R4 修复成功
	long := strings.Repeat("内容", 80) + "。总之结论如下。"
	rwOK := func(text string, target, cur int) (string, error) {
		if cur <= target {
			t.Fatal("回调应收到超限当前字数")
		}
		return "压缩后的完整结论。", nil
	}
	res := Enforce(long, 100, rwOK)
	if res.ResolvedBy != "R4_repair" || !res.Repaired || res.Report.Over {
		t.Fatalf("R4 应修复成功：%+v path=%v", res.Report, res.Path)
	}

	// 3) R4 修复后仍超 -> R5 句界兜底
	rwBad := func(string, int, int) (string, error) {
		return strings.Repeat("丁", 200) + "。尾句。", nil
	}
	res2 := Enforce(long, 100, rwBad)
	if res2.ResolvedBy != "R5_hard_fallback" || res2.Report.Over {
		t.Fatalf("R5 兜底后不得超限：resolved=%s report=%+v path=%v", res2.ResolvedBy, res2.Report, res2.Path)
	}
	if res2.Cut == nil || !res2.Cut.ConclusionCut {
		t.Fatal("硬兜底应记录结论损伤")
	}

	// 4) R4 回调报错 -> 直接 R5
	rwErr := func(string, int, int) (string, error) { return "", errors.New("gateway 500") }
	res3 := Enforce(long, 100, rwErr)
	if res3.ResolvedBy != "R5_sentence" && res3.ResolvedBy != "R5_hard_fallback" {
		t.Fatalf("修复失败应走 R5：%s path=%v", res3.ResolvedBy, res3.Path)
	}
	if res3.Report.Over {
		t.Fatal("兜底后仍超限")
	}
	if !strings.Contains(strings.Join(res3.Path, " "), "R4_error") {
		t.Fatalf("动作链应记录 R4 错误：%v", res3.Path)
	}
}
