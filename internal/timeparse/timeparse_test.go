package timeparse

import (
	"testing"
	"time"
)

func mustAnchor(date string) time.Time {
	t, err := time.ParseInLocation("2006-01-02", date, ShanghaiLocation())
	if err != nil {
		panic(err)
	}
	return t
}

func dateOf(t time.Time) string { return t.In(ShanghaiLocation()).Format("2006-01-02") }

// TestFourGroupsContract 覆盖题目四组相对时间：成分数 == 字段数，窗口与人工复核一致。
func TestFourGroupsContract(t *testing.T) {
	anchor := mustAnchor("2026-12-03") // 题目指定基准：当日（Asia/Shanghai）
	cases := []struct {
		expr        string
		wantFields  int
		wantKV      [][2]string // 字段名=规范化值，按产出顺序
		wantStart   string
		wantEnd     string
		wantGrain   string
		boundaryIn  []string // 应在区间内的日期
		boundaryOut []string // 应在区间外的日期
	}{
		{
			expr:       "上月",
			wantFields: 2, // 成分：上（序位）+ 月（单位）
			wantKV:     [][2]string{{"deixis", "prev"}, {"unit", "month"}},
			wantStart:  "2026-11-01", wantEnd: "2026-12-01", wantGrain: UnitMonth,
			boundaryIn:  []string{"2026-11-01", "2026-11-15", "2026-11-30"},
			boundaryOut: []string{"2026-10-31", "2026-12-01", "2026-12-03"},
		},
		{
			expr:       "近七天",
			wantFields: 3, // 成分：近（近指）+ 七（数量）+ 天（单位）
			wantKV:     [][2]string{{"deixis", "recent"}, {"amount", "7"}, {"unit", "day"}},
			wantStart:  "2026-11-27", wantEnd: "2026-12-04", wantGrain: UnitDay,
			boundaryIn:  []string{"2026-11-27", "2026-11-30", "2026-12-03"},
			boundaryOut: []string{"2026-11-26", "2026-12-04", "2026-11-20"},
		},
		{
			expr:       "上周",
			wantFields: 2, // 成分：上 + 周（周一为一周起点）
			wantKV:     [][2]string{{"deixis", "prev"}, {"unit", "week"}},
			wantStart:  "2026-11-23", wantEnd: "2026-11-30", wantGrain: UnitWeek,
			boundaryIn:  []string{"2026-11-23", "2026-11-27", "2026-11-29"},
			boundaryOut: []string{"2026-11-22", "2026-11-30", "2026-12-03"},
		},
		{
			expr:       "近三个月",
			wantFields: 3, // 成分：近 + 三 + 个月（单位词）
			wantKV:     [][2]string{{"deixis", "recent"}, {"amount", "3"}, {"unit", "month"}},
			wantStart:  "2026-10-01", wantEnd: "2027-01-01", wantGrain: UnitMonth,
			boundaryIn:  []string{"2026-10-01", "2026-11-30", "2026-12-03"},
			boundaryOut: []string{"2026-09-30", "2026-09-03", "2027-01-01"},
		},
	}
	for _, c := range cases {
		t.Run(c.expr, func(t *testing.T) {
			r, err := Parse(c.expr, anchor)
			if err != nil {
				t.Fatalf("Parse(%q): %v", c.expr, err)
			}
			if len(r.Fields) != c.wantFields {
				t.Fatalf("字段数=%d，期望 %d（成分数=%d）", len(r.Fields), c.wantFields, len(r.Constituents))
			}
			if len(r.Fields) != len(r.Constituents) {
				t.Fatalf("契约破坏：字段数 %d != 成分数 %d", len(r.Fields), len(r.Constituents))
			}
			if len(r.Fields) != len(c.wantKV) {
				t.Fatalf("字段序列 %v 与期望 %v 长度不符", r.Fields, c.wantKV)
			}
			for i, kv := range c.wantKV {
				if r.Fields[i].Name != kv[0] || r.Fields[i].Value != kv[1] {
					t.Fatalf("字段[%d]=%s=%q，期望 %s=%q（raw=%q）", i, r.Fields[i].Name, r.Fields[i].Value, kv[0], kv[1], r.Fields[i].Raw)
				}
				// 每个字段必须能回溯到同序成分的原文片段。
				if r.Fields[i].Raw != r.Constituents[i].Raw {
					t.Fatalf("字段[%d] raw=%q 与成分 raw=%q 不一致", i, r.Fields[i].Raw, r.Constituents[i].Raw)
				}
			}
			if got := dateOf(r.Range.Start); got != c.wantStart {
				t.Errorf("Start=%s，期望 %s", got, c.wantStart)
			}
			if got := dateOf(r.Range.End); got != c.wantEnd {
				t.Errorf("End=%s，期望 %s", got, c.wantEnd)
			}
			if r.Range.Grain != c.wantGrain {
				t.Errorf("Grain=%s，期望 %s", r.Range.Grain, c.wantGrain)
			}
			for _, d := range c.boundaryIn {
				dt := mustAnchor(d)
				if !r.Range.Contains(dt) {
					t.Errorf("边界日 %s 应在区间 [%s,%s) 内", d, c.wantStart, c.wantEnd)
				}
			}
			for _, d := range c.boundaryOut {
				dt := mustAnchor(d)
				if r.Range.Contains(dt) {
					t.Errorf("边界日 %s 不应在区间 [%s,%s) 内", d, c.wantStart, c.wantEnd)
				}
			}
		})
	}
}

// TestFieldCountEqualsConstituentCountAllVariants 对全部支持表达式断言字段数=成分数，
// 并锁定常见变体的归一化结果。
func TestFieldCountEqualsConstituentCountAllVariants(t *testing.T) {
	anchor := mustAnchor("2026-12-03")
	exprs := []string{
		"上月", "上个月", "上一个月", "本月", "这个月", "下月", "下个月",
		"上周", "上星期", "上一周", "本周", "这星期", "下周", "下星期",
		"近七天", "最近7天", "近7日", "近三天", "近三个月", "最近3个月",
		"去年", "明年", "昨天",
	}
	for _, e := range exprs {
		r, err := Parse(e, anchor)
		if err != nil {
			t.Errorf("Parse(%q) 意外报错: %v", e, err)
			continue
		}
		if len(r.Fields) != len(r.Constituents) {
			t.Errorf("%q: 字段数 %d != 成分数 %d", e, len(r.Fields), len(r.Constituents))
		}
		if len(r.Fields) == 0 {
			t.Errorf("%q: 未产出任何字段", e)
		}
	}

	// 变体归一化与 canonical 等价。
	a, _ := Parse("上个月", anchor)
	b, _ := Parse("上月", anchor)
	if a.Range.Start != b.Range.Start || a.Range.End != b.Range.End {
		t.Errorf("上个月 与 上月 区间应相同：%s vs %s", a.Range, b.Range)
	}
	c, _ := Parse("上星期", anchor)
	d, _ := Parse("上周", anchor)
	if c.Range.Start != d.Range.Start || c.Range.End != d.Range.End {
		t.Errorf("上星期 与 上周 区间应相同")
	}
	e1, _ := Parse("最近7天", anchor)
	e2, _ := Parse("近七天", anchor)
	if e1.Range.Start != e2.Range.Start || e1.Range.End != e2.Range.End {
		t.Errorf("最近7天 与 近七天 区间应相同")
	}
}

// TestAnchorShift 证明基准时点写错会整体平移窗口。
func TestAnchorShift(t *testing.T) {
	// 正确基准：当日 2026-12-03（CST）。
	correct := mustAnchor("2026-12-03")
	// 错误基准 A：用 UTC 日历日 2026-12-02（环境快照时刻 2026-12-02T16:06Z 正是此边界）。
	utcWrong := mustAnchor("2026-12-02")
	// 错误基准 B：把最近一个完整月月末 2026-11-30 当今日（陈旧/批处理基准）。
	stale := mustAnchor("2026-11-30")

	lastMonthCorrect, _ := Parse("上月", correct)
	lastMonthStale, _ := Parse("上月", stale)
	if got := dateOf(lastMonthStale.Range.Start); got != "2026-10-01" {
		t.Errorf("陈旧基准下「上月」起点=%s，期望 2026-10-01（整体偏移一个月）", got)
	}
	if got := dateOf(lastMonthStale.Range.End); got != "2026-11-01" {
		t.Errorf("陈旧基准下「上月」终点=%s，期望 2026-11-01", got)
	}
	if dateOf(lastMonthCorrect.Range.Start) != "2026-11-01" {
		t.Errorf("正确基准下「上月」应为 2026-11，实得 %s", dateOf(lastMonthCorrect.Range.Start))
	}

	sevenCorrect, _ := Parse("近七天", correct)
	sevenUTC, _ := Parse("近七天", utcWrong)
	if got := dateOf(sevenUTC.Range.Start); got != "2026-11-26" {
		t.Errorf("UTC 错基准下「近七天」起点=%s，期望 2026-11-26（向前错一天）", got)
	}
	if got := dateOf(sevenUTC.Range.End); got != "2026-12-03" {
		t.Errorf("UTC 错基准下「近七天」终点=%s，期望 2026-12-03", got)
	}
	// 错窗口包含 11-26、漏掉 12-03；正确窗口相反。
	if !sevenUTC.Range.Contains(mustAnchor("2026-11-26")) {
		t.Error("错基准窗口应包含边界日 2026-11-26")
	}
	if sevenUTC.Range.Contains(mustAnchor("2026-12-03")) {
		t.Error("错基准窗口不应包含锚点当日 2026-12-03")
	}
	if !sevenCorrect.Range.Contains(mustAnchor("2026-12-03")) {
		t.Error("正确窗口必须包含当日 2026-12-03")
	}

	// 同一 UTC 瞬间：UTC 日历日与上海日历日不同，AnchorDate 必须按指定时区折算。
	inst := time.Date(2026, 12, 2, 16, 10, 0, 0, time.UTC)
	if got := AnchorDate(inst, ShanghaiLocation()).Format("2006-01-02"); got != "2026-12-03" {
		t.Errorf("UTC 16:10 折算上海当日应为 2026-12-03，实得 %s", got)
	}
	if got := AnchorDate(inst, time.UTC).Format("2006-01-02"); got != "2026-12-02" {
		t.Errorf("UTC 当日应为 2026-12-02，实得 %s", got)
	}
}

func TestFindExpressionInQuestion(t *testing.T) {
	cases := map[string]string{
		"上月的数据":      "上月",
		"请问近七天的经营数据": "近七天",
		"上周订单量是多少":   "上周",
		"近三个月营收趋势":   "近三个月",
	}
	for q, want := range cases {
		got, span, ok := FindExpression(q)
		if !ok || got != want {
			t.Errorf("FindExpression(%q)=%q,%v,%v，期望 %q", q, got, span, ok, want)
		}
	}
	if _, _, ok := FindExpression("计费规则按租户隔离"); ok {
		t.Error("无时间表达式的问题不应命中")
	}
}

func TestParseErrors(t *testing.T) {
	anchor := mustAnchor("2026-12-03")
	if _, err := Parse("", anchor); err == nil {
		t.Error("空表达式应报错")
	}
	if _, err := Parse("随便聊聊", anchor); err == nil {
		t.Error("无法识别的表达式应报错")
	}
	if _, err := Parse("近", anchor); err == nil {
		t.Error("近量型缺数量成分应报错")
	}
}

func TestParseNumber(t *testing.T) {
	cases := map[string]int{"七": 7, "三": 3, "两": 2, "十": 10, "十二": 12, "二十": 20, "9": 9, "3": 3}
	for in, want := range cases {
		got, err := parseNumber(in)
		if err != nil || got != want {
			t.Errorf("parseNumber(%q)=%d,%v，期望 %d", in, got, err, want)
		}
	}
}
