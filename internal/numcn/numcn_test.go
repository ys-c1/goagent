package numcn

import (
	"encoding/csv"
	"os"
	"strconv"
	"testing"
)

// 本文件是「数值归一必须先于抽取」的对照实验：
//   - TestRuleCardinality：归一规则条数 == 中文数量词种类数；
//   - TestParseQuantityForms：规则引擎对锚点、八种示例与复合/零占位形态的解析；
//   - TestOrderingMustNormalizeFirst：复现「两千三→23」，并用碰撞证明先抽取不可逆；
//   - TestFourGroupsManualReview：四组共 32 条人工复核底稿逐条核对错误条数。

// TestRuleCardinality 规则集合与数量词种类一一对应：一种数量词一条规则。
func TestRuleCardinality(t *testing.T) {
	rs := Rules()
	if len(rs) != len(QuantityWordTypes) {
		t.Fatalf("规则条数 %d 应等于中文数量词种类数 %d", len(rs), len(QuantityWordTypes))
	}
	wantScale := map[string]int64{}
	for _, ty := range QuantityWordTypes {
		wantScale[ty.Word] = ty.Scale
	}
	seenWord := map[string]bool{}
	seenID := map[string]bool{}
	for _, r := range rs {
		if seenWord[r.Word] {
			t.Errorf("数量词 %s 对应多条规则", r.Word)
		}
		seenWord[r.Word] = true
		if seenID[r.ID] {
			t.Errorf("规则 ID 重复 %s", r.ID)
		}
		seenID[r.ID] = true
		if r.Scale != wantScale[r.Word] {
			t.Errorf("规则 %s 位权 %d 与类型定义 %d 不一致", r.ID, r.Scale, wantScale[r.Word])
		}
	}
	if len(seenWord) != len(QuantityWordTypes) {
		t.Fatalf("规则覆盖的数量词种类 %d != %d", len(seenWord), len(QuantityWordTypes))
	}
	t.Logf("归一规则集合 ℛ：%d 条 = 中文数量词种类数 K=%d（%s）",
		len(rs), len(QuantityWordTypes), words())
}

func words() string {
	out := ""
	for i, ty := range QuantityWordTypes {
		if i > 0 {
			out += "、"
		}
		out += ty.Word
	}
	return out
}

// TestParseQuantityForms 规则引擎在锚点、八示例与边界形态上的真值。
func TestParseQuantityForms(t *testing.T) {
	cases := []struct {
		form string
		want int64
	}{
		// 事故锚点（用到「千」）。
		{"两千三", 2300},
		// 八种示例（数量词只取百与万）。
		{"三百", 300}, {"两百三", 230}, {"2百", 200}, {"2百3", 230},
		{"三万", 30000}, {"三万五", 35000}, {"3万", 30000}, {"3万5", 35000},
		// 同构碰撞族。
		{"二十三", 23}, {"二百三", 230}, {"两万三", 23000},
		{"2千3", 2300}, {"2万3", 23000},
		// 复合量级与段边界。
		{"百", 100}, {"万", 10000}, {"十万", 100000}, {"十二万", 120000},
		{"一百万", 1000000}, {"两百万", 2000000}, {"三百万", 3000000},
		{"12万", 120000}, {"200万", 2000000}, {"12百", 1200},
		{"一亿", 100000000}, {"三亿五千万", 350000000},
		// 零占位。
		{"三百零二", 302}, {"一万零五", 10005}, {"4万零6", 40006},
		{"3百零5", 305}, {"五万零三百", 50300}, {"一万零三百零五", 10305},
	}
	for _, c := range cases {
		got, ok := ParseQuantity(c.form)
		if !ok {
			t.Errorf("ParseQuantity(%q) 应成功", c.form)
			continue
		}
		if got != c.want {
			t.Errorf("ParseQuantity(%q) = %d，人工真值 %d", c.form, got, c.want)
		}
	}
}

// TestOrderingMustNormalizeFirst 证明顺序不可颠倒：
// 旧管线「先抽取」把量级词删掉，输出多对一碰撞；事后对 23 做归一无法恢复真值。
func TestOrderingMustNormalizeFirst(t *testing.T) {
	anchor := "两千三"
	naive, ok := ExtractNaive(anchor)
	if !ok || naive != 23 {
		t.Fatalf("旧抽取应复现事故输出 23（即「二三」），实得 %d ok=%v", naive, ok)
	}
	// 先抽取得到的 23 再做归一：没有量级词可触发规则，原样不动 → 无法救回。
	post := ExtractArabicNumbers(NormalizeText(strconv.FormatInt(naive, 10)))
	if len(post) != 1 || post[0] != 23 {
		t.Fatalf("抽取后再归一不应改变 23，实得 %v", post)
	}
	// 正确顺序：先归一，再抽取。
	fixed, ok := ExtractNormalized(anchor)
	if !ok || fixed != 2300 {
		t.Fatalf("先归一后抽取应得 2300，实得 %d ok=%v", fixed, ok)
	}
	if got := NormalizeText(anchor); got != "2300" {
		t.Fatalf("NormalizeText(%q) = %q，期望 2300", anchor, got)
	}

	// 碰撞族：五个不同真值在旧抽取下全部塌缩为 23 —— 抽取结果不含量级信息，
	// 任何事后函数都不可能同时还原这些真值（非可逆的形式化证据）。
	collisions := []struct {
		form  string
		truth int64
	}{
		{"二十三", 23}, {"二百三", 230}, {"两千三", 2300},
		{"两万三", 23000}, {"2百3", 230}, {"2千3", 2300}, {"2万3", 23000},
	}
	for _, c := range collisions {
		n, _ := ExtractNaive(c.form)
		if n != 23 {
			t.Errorf("碰撞族 %q 旧抽取应=23，实得 %d", c.form, n)
		}
		f, ok := ExtractNormalized(c.form)
		if !ok || f != c.truth {
			t.Errorf("先归一后抽取 %q 应=%d，实得 %d ok=%v", c.form, c.truth, f, ok)
		}
	}
	t.Logf("顺序证明：%q 旧抽取=%d（事故）；抽取后归一仍=%d；先归一后抽取=%d",
		anchor, naive, post[0], fixed)
	t.Logf("碰撞不可逆：%d 个不同真值（23/230/2300/23000…）在旧抽取下均为 23", len(collisions))

	// 真实上下文句的端到端归一。
	sentences := map[string]string{
		"上下文：本次补贴预算为两千三元，分三百批发放。": "上下文：本次补贴预算为2300元，分300批发放。",
		"答案原文：核销数量为3万5，误差不超过2百。":  "答案原文：核销数量为35000，误差不超过200。",
	}
	for in, want := range sentences {
		if got := NormalizeText(in); got != want {
			t.Errorf("句子归一\n  in : %s\n  got: %s\n  want: %s", in, got, want)
		}
	}
}

// TestArabicOnlySplitsMixed 对应工单机制句「中文数量词与阿拉伯数字混排，
// 抽取只认后者，于是前者被拆成单个字符」：未归一时，纯阿数抽取把量级词
// 两侧的数字切成互不相干的 run（单位与数值拆散）；纯中文表述则抽不到任何
// 阿数，中文数字字素只能被逐字拆开下游读成「二三」。
func TestArabicOnlySplitsMixed(t *testing.T) {
	if got := ExtractArabicNumbers("2百3"); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Errorf("阿数-only 对原文 2百3 应切出 [2 3]（百夹在中间被丢），实得 %v", got)
	}
	if got := ExtractArabicNumbers("3万5"); len(got) != 2 || got[0] != 3 || got[1] != 5 {
		t.Errorf("阿数-only 对原文 3万5 应切出 [3 5]（万夹在中间被丢），实得 %v", got)
	}
	if got := ExtractArabicNumbers("200万"); len(got) != 1 || got[0] != 200 {
		t.Errorf("阿数-only 对 200万 只拿到系数 200，万被丢，实得 %v", got)
	}
	if got := ExtractArabicNumbers("两千三"); len(got) != 0 {
		t.Errorf("纯中文 两千三 在阿数-only 下应无阿数 run，实得 %v", got)
	}
	// 对照：先归一后，同一混排串合并为唯一一个规范数值。
	if got := ExtractArabicNumbers(NormalizeText("2百3")); len(got) != 1 || got[0] != 230 {
		t.Errorf("先归一后 2百3 应得 [230]，实得 %v", got)
	}
	if got := ExtractArabicNumbers(NormalizeText("3万5")); len(got) != 1 || got[0] != 35000 {
		t.Errorf("先归一后 3万5 应得 [35000]，实得 %v", got)
	}
	t.Logf("阿数-only 原文拆分：2百3 -> %v；3万5 -> %v；200万 -> %v；两千三 -> %v",
		ExtractArabicNumbers("2百3"), ExtractArabicNumbers("3万5"),
		ExtractArabicNumbers("200万"), ExtractArabicNumbers("两千三"))
}

// reviewRow 是人工复核底稿的一行。
type reviewRow struct {
	ID            string
	Group         string
	Form          string
	Scale         string
	Script        string
	Rules         string
	Truth         int64
	ReviewedNaive int64
	Verdict       string // 基线错误 / 基线正确
	Note          string
}

func loadReview(t *testing.T) []reviewRow {
	t.Helper()
	f, err := os.Open("testdata/manual_review.csv")
	if err != nil {
		t.Fatalf("打开人工复核底稿失败: %v", err)
	}
	defer f.Close()
	r := csv.NewReader(f)
	records, err := r.ReadAll()
	if err != nil {
		t.Fatalf("解析 CSV 失败: %v", err)
	}
	var rows []reviewRow
	for i, rec := range records {
		if i == 0 {
			continue // 表头
		}
		truth, err := strconv.ParseInt(rec[6], 10, 64)
		if err != nil {
			t.Fatalf("%s truth 非法: %v", rec[0], err)
		}
		naive, err := strconv.ParseInt(rec[7], 10, 64)
		if err != nil {
			t.Fatalf("%s reviewed_naive 非法: %v", rec[0], err)
		}
		rows = append(rows, reviewRow{
			ID: rec[0], Group: rec[1], Form: rec[2], Scale: rec[3], Script: rec[4],
			Rules: rec[5], Truth: truth, ReviewedNaive: naive, Verdict: rec[8], Note: rec[9],
		})
	}
	return rows
}

// TestFourGroupsManualReview 四组表述逐条与人工复核核对：
// 代码复现的旧抽取值必须等于人工模拟值；错误标记必须与人工结论一致；
// 先归一后抽取必须 32/32 全对。
func TestFourGroupsManualReview(t *testing.T) {
	rows := loadReview(t)
	if len(rows) != 32 {
		t.Fatalf("复核底稿应为 32 条（四组×8），实得 %d", len(rows))
	}

	groupOrder := []string{"G1", "G2", "G3", "G4"}
	groupName := map[string]string{
		"G1": "纯中文·百", "G2": "阿中混排·百",
		"G3": "纯中文·万", "G4": "阿中混排·万",
	}
	type gstat struct{ total, manualErr, codeErr, fixedErr, magErr int }
	stats := map[string]*gstat{}
	for _, g := range groupOrder {
		stats[g] = &gstat{}
	}

	// 八种指定示例（每组 2 条）的量级档差期望。
	curated := map[string]int{"E01": 2, "E02": 1, "E09": 2, "E10": 1,
		"E17": 4, "E18": 3, "E25": 4, "E26": 3}

	for _, r := range rows {
		st := stats[r.Group]
		st.total++

		// 1) 代码旧抽取 vs 人工模拟旧抽取（双向核对）。
		gotNaive, okNaive := ExtractNaive(r.Form)
		if !okNaive || gotNaive != r.ReviewedNaive {
			t.Errorf("%s %q 代码旧抽取=%d ok=%v，人工复核值=%d",
				r.ID, r.Form, gotNaive, okNaive, r.ReviewedNaive)
		}

		// 2) 旧抽取错误判定 vs 人工复核结论。
		codeErr := gotNaive != r.Truth
		manualErr := r.Verdict == "基线错误"
		if codeErr {
			st.codeErr++
		}
		if manualErr {
			st.manualErr++
		}
		if codeErr != manualErr {
			t.Errorf("%s %q 代码错误判定=%v 与人工复核结论 %q 不一致（truth=%d naive=%d）",
				r.ID, r.Form, codeErr, r.Verdict, r.Truth, gotNaive)
		}

		// 3) 正确管线（先归一后抽取）必须与人工真值一致。
		fixed, okFixed := ExtractNormalized(r.Form)
		if !okFixed || fixed != r.Truth {
			t.Errorf("%s %q 归一后抽取=%d ok=%v，人工真值=%d", r.ID, r.Form, fixed, okFixed, r.Truth)
		}
		if fixed != r.Truth {
			st.fixedErr++
		}

		// 4) 占比偏差与量级档差日志（错量级行）。
		rel, gap := Deviation(r.Truth, gotNaive)
		mag := IsMagnitudeError(r.Truth, gotNaive, okNaive)
		if mag {
			st.magErr++
		}
		t.Logf("%s [%s|%s] %-14s 规则=%-16s 真值=%-8d 旧抽取=%-8d 归一后=%-8d 偏差=%+7.2f%% 档差=%d %s",
			r.ID, r.Group, r.Scale, r.Form, r.Rules, r.Truth, gotNaive, fixed,
			100*rel, gap, r.Verdict)

		// 八种示例必须全部是错量级，且档差与设计一致。
		if wantGap, isCurated := curated[r.ID]; isCurated {
			if !mag {
				t.Errorf("示例 %s %q 应为错量级错误", r.ID, r.Form)
			}
			if gap != wantGap {
				t.Errorf("示例 %s %q 档差=%d，期望 %d", r.ID, r.Form, gap, wantGap)
			}
			if r.Scale != "百" && r.Scale != "万" {
				t.Errorf("八种示例数量词只能取百与万，%s=%s", r.ID, r.Scale)
			}
		}
	}

	// 四组错误条数：代码计数、人工复核计数必须相等，且与设计基线一致。
	wantCodeErr := map[string]int{"G1": 5, "G2": 7, "G3": 7, "G4": 8}
	t.Logf("")
	t.Logf("四组抽取错误条数核对（每组 8 条）：")
	for _, g := range groupOrder {
		st := stats[g]
		match := "一致"
		if st.codeErr != st.manualErr {
			match = "不一致!"
		}
		t.Logf("  %s %-12s 人工复核错误=%d 代码实抽错误=%d 核对=%s；错量级=%d；归一后错误=%d",
			g, groupName[g], st.manualErr, st.codeErr, match, st.magErr, st.fixedErr)
		if st.codeErr != st.manualErr {
			t.Errorf("%s 代码错误 %d 与人工复核 %d 不符", g, st.codeErr, st.manualErr)
		}
		if st.codeErr != wantCodeErr[g] {
			t.Errorf("%s 错误条数=%d，设计期望 %d", g, st.codeErr, wantCodeErr[g])
		}
		if st.fixedErr != 0 {
			t.Errorf("%s 归一后仍有 %d 条错误", g, st.fixedErr)
		}
	}
}
