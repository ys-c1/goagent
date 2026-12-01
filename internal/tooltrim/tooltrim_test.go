package tooltrim

import (
	"strings"
	"testing"
)

const (
	S1 = "工具：query_metrics\n"          // 23 字节
	S2 = "参数：tenant=acme, window=5m\n" // 32 字节
	S3 = "结论：限流触发。\n"                  // 25 字节，关键行
)

var fixture = S1 + S2 + S3

func TestFixtureIs80Bytes(t *testing.T) {
	if len(fixture) != 80 {
		t.Fatalf("示例应为八十字节，实为 %d", len(fixture))
	}
	if len(Split(fixture)) != 3 {
		t.Fatalf("示例应为三段，实为 %d", len(Split(fixture)))
	}
}

func TestLengthVsStructure(t *testing.T) {
	segs := Split(fixture)
	pols := Policies(segs)
	if len(pols) != len(segs) {
		t.Fatalf("策略数 %d 应等于段数 %d", len(pols), len(segs))
	}

	byLen := TrimByLength(fixture, 60)
	if !byLen.MidLine {
		t.Fatalf("60 字节按长度裁剪应切在行中：%+v", byLen)
	}
	ok, rate := KeyRetention(fixture, byLen.Text, S3)
	if ok || rate <= 0 || rate >= 1 {
		t.Fatalf("关键行应被切掉一部分：ok=%v rate=%v", ok, rate)
	}

	byStruct := TrimByStructure(fixture, 60, pols[2])
	if byStruct.MidLine {
		t.Fatal("结构裁剪不应切在行中")
	}
	if len(byStruct.KeptSegments) != 2 || byStruct.KeptSegments[0] != 1 || byStruct.KeptSegments[1] != 2 {
		t.Fatalf("60 字节下应保留参数行与结论行：%+v", byStruct.KeptSegments)
	}
	ok, rate = KeyRetention(fixture, byStruct.Text, S3)
	if !ok || rate != 1 {
		t.Fatalf("结构裁剪应完整保留关键行：ok=%v rate=%v", ok, rate)
	}

	// 200 字节：按长度裁剪就是全文，与结构裁剪一致。
	full := TrimByLength(fixture, 200)
	if full.Text != fixture || full.MidLine || len(full.KeptSegments) != 3 {
		t.Fatalf("200 字节应保留全文：%+v", full)
	}
	two := TrimByStructure(fixture, 200, pols[0])
	if len(two.KeptSegments) != 3 || two.MidLine {
		t.Fatalf("预算充足时结构裁剪应保留全部三段：%+v", two.KeptSegments)
	}
}

func TestEveryPolicyAtSixty(t *testing.T) {
	segs := Split(fixture)
	// 60 字节：S1 只放得下自己+参数行；S2/S3 放得下参数行+结论行。
	want := map[int][]int{0: {0, 1}, 1: {1, 2}, 2: {1, 2}}
	for _, p := range Policies(segs) {
		c := TrimByStructure(fixture, 60, p)
		if c.AnchorOverBudget {
			t.Fatalf("%s 锚段不应超预算：%d > 60", p.Name, len(segs[p.Anchor].Text))
		}
		got := c.KeptSegments
		if len(got) != len(want[p.Anchor]) || got[0] != want[p.Anchor][0] || got[len(got)-1] != want[p.Anchor][len(want[p.Anchor])-1] {
			t.Fatalf("%s 在 60 字节下应保留 %v，实为 %v", p.Name, want[p.Anchor], got)
		}
		if !strings.Contains(c.Text, segs[p.Anchor].Text) {
			t.Fatalf("%s 未完整保留锚段", p.Name)
		}
	}
}

// TestLossTable 把四组长度 × 三种策略的关键行丢失次数钉死，供日志核对。
// 偏差 = 该策略丢失次数 - 同长度按长度裁剪的丢失次数（基线恒为 0 或 1）。
func TestLossTable(t *testing.T) {
	segs := Split(fixture)
	pols := Policies(segs)
	lengths := []int{40, 60, 80, 200}
	wantLen := map[int]int{40: 1, 60: 1, 80: 0, 200: 0}
	wantLoss := map[int]map[int]bool{ // 长度 -> 策略下标 -> 是否丢失
		40:  {0: true, 1: true, 2: false},
		60:  {0: true, 1: false, 2: false},
		80:  {},
		200: {},
	}
	for _, L := range lengths {
		base := 0
		if ok, _ := KeyRetention(fixture, TrimByLength(fixture, L).Text, S3); !ok {
			base = 1
		}
		if base != wantLen[L] {
			t.Fatalf("长度 %d 按长度裁剪丢失次数=%d want %d", L, base, wantLen[L])
		}
		total, devs := base, 0
		var lostBy []string
		for i, p := range pols {
			_, r := KeyRetention(fixture, TrimByStructure(fixture, L, p).Text, S3)
			lost := 0
			if r < 1 {
				lost = 1
				lostBy = append(lostBy, p.Name)
			}
			if got := r < 1; got != wantLoss[L][i] {
				t.Fatalf("长度 %d 策略 %s 丢失=%v want %v", L, p.Name, got, wantLoss[L][i])
			}
			total += lost
			devs += lost - base
		}
		t.Logf("len=%3d 基线丢失=%d 结构丢失=%v 合计=%d 偏差=%+d", L, base, lostBy, total, devs)
		if total > 1 {
			// 丢失超一次：逐条写出长度、策略与相对基线的次数偏差。
			for _, p := range pols {
				_, r := KeyRetention(fixture, TrimByStructure(fixture, L, p).Text, S3)
				d := 0
				if r < 1 {
					d = 1
				}
				t.Logf("  超失 len=%d policy=%s loss=%d delta=%+d", L, p.Name, d, d-base)
			}
		}
	}
}

// TestIntervalShiftsUp 反解区间 [LengthForRate(total,n,r), total]，
// 固定保留率时段数越多下界越高。
func TestIntervalShiftsUp(t *testing.T) {
	var prev float64
	for _, n := range []int{3, 5, 8} {
		lo := LengthForRate(80, n, 0.5)
		if lo <= prev {
			t.Fatalf("n=%d 下界 %v 未上移（前值 %v）", n, lo, prev)
		}
		if lo >= 80 {
			t.Fatalf("n=%d 下界 %v 应低于总量", n, lo)
		}
		prev = lo
	}
	// 段数不变时，保留率越高下界也越高。
	if a, b := LengthForRate(80, 3, 0.2), LengthForRate(80, 3, 0.8); !(a < b) {
		t.Fatalf("保留率越高下界应越高：0.2->%v 0.8->%v", a, b)
	}
}

func TestRateInversion(t *testing.T) {
	for _, tc := range []struct {
		segs, limit int
		want        float64
	}{
		{3, 60, 0.25},
		{3, 200, 1},
		{3, 52, 0}, // 52 < 160/3，末段尚未开始，保留率 0
		{5, 60, 0}, // 总量 80 分 5 段时末段起点 64
		{3, 0, 0},
	} {
		got := RateAtLength(80, tc.segs, tc.limit)
		if d := got - tc.want; d < -1e-9 || d > 1e-9 {
			t.Fatalf("RateAtLength(80,%d,%d)=%v want %v", tc.segs, tc.limit, got, tc.want)
		}
	}
	if v := LengthForRate(80, 3, 1); v != 80 {
		t.Fatalf("满保留率需要全文，实为 %v", v)
	}
	if v := LengthForRate(80, 3, 0); v < 80-80.0/3-1e-9 || v > 80-80.0/3+1e-9 {
		t.Fatalf("0 保留率下界应为末段起点，实为 %v", v)
	}
}

func TestCJKAndWhitespace(t *testing.T) {
	// 纯中文行没有 ASCII 字节，60 字节的按长度裁剪会切在第三行。
	text := "状态：失败\n原因：字段缺失，解析中断。\n" +
		"关键结论：缺少 tenant 参数，请求被拒绝。\n"
	byLen := TrimByLength(text, 60)
	if !byLen.MidLine {
		t.Fatalf("应切在行中：%+v", byLen)
	}
	c := TrimByStructure(text, 60, Policies(Split(text))[2])
	if !strings.Contains(c.Text, "请求被拒绝") {
		t.Fatalf("结构裁剪应保留结论整行：%q", c.Text)
	}
}
