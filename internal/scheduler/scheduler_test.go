package scheduler

import (
	"testing"
	"time"
)

func TestSerialPairs(t *testing.T) {
	r := NewExampleRegistry()
	pairs := r.SerialPairs()

	got := map[string]Pair{}
	for _, p := range pairs {
		got[p.A+"|"+p.B] = p
	}
	// 两个写工具 + 四个读工具，依赖关系：
	// 写写 1 对；写后读 4 对（W1→R1、W1→R3、W2→R2、W2→R3），R4 无写依赖。
	// Pair 按名字字典序归一（audit_both/get_order/get_quota 首字母均在写工具前）。
	want := map[string]string{
		W2PayOrder + "|" + W1SetQuota:  "ww",
		R1GetQuota + "|" + W1SetQuota:  "war",
		R3AuditBoth + "|" + W1SetQuota: "war",
		R2GetOrder + "|" + W2PayOrder:  "war",
		R3AuditBoth + "|" + W2PayOrder: "war",
	}
	if len(pairs) != len(want) {
		t.Fatalf("串行对数 = %d，期望 %d：%+v", len(pairs), len(want), pairs)
	}
	for id, kind := range want {
		p, ok := got[id]
		if !ok {
			t.Errorf("缺少必须串行对 %s", id)
			continue
		}
		if p.Kind != kind {
			t.Errorf("%s 类型 = %s，期望 %s", id, p.Kind, kind)
		}
	}
	// R4 不与任何写工具构成串行对。
	for _, p := range pairs {
		if p.A == R4GetUsage || p.B == R4GetUsage {
			t.Errorf("无依赖读工具不应出现在串行对中：%+v", p)
		}
	}
	// 写后读边数 = Σ_w (#依赖 w 的读工具) = 2 + 2 = 4。
	if r.WarCount() != 4 {
		t.Errorf("WarCount = %d，期望 4", r.WarCount())
	}
	if r.WriteCount() != 2 || r.ReaderCount() != 4 {
		t.Errorf("写/读工具数 = %d/%d，期望 2/4", r.WriteCount(), r.ReaderCount())
	}
}

func TestStrictScheduleIsCorrect(t *testing.T) {
	r := NewExampleRegistry()
	for _, p := range []int{1, 2, 3, 4} {
		rep, err := r.Run(ExampleCalls(), Strict, p, NewExampleStore())
		if err != nil {
			t.Fatalf("p=%d 运行失败：%v", p, err)
		}
		if len(rep.Stale) != 0 {
			t.Fatalf("p=%d strict 不应读到旧值：%+v", p, rep.Stale)
		}
		if rep.PeakWidth > p {
			t.Fatalf("p=%d 实测并发 %d 超过并行度上限", p, rep.PeakWidth)
		}
	}
}

func TestStrictWavesAndTiming(t *testing.T) {
	r := NewExampleRegistry()
	// 分层结果（写 20ms、读 10ms，实测）：
	// p=1：6 波 80ms；p≥2：均为 3 波 50ms（W1+R4、W2+R1、R2+R3）。
	// 写写必须串行，首波最多 1 写 + 无依赖的 R4，故本序列实测峰值并发为 2；
	// 4 是读工具总数给出的并行度上限，需四读同波（无前置写）的序列才能达到。
	cases := []struct {
		p         int
		wantWaves int
		wantMin   time.Duration
		wantMax   time.Duration
		wantWidth int
	}{
		{1, 6, 80 * time.Millisecond, 120 * time.Millisecond, 1},
		{2, 3, 50 * time.Millisecond, 90 * time.Millisecond, 2},
		{3, 3, 50 * time.Millisecond, 90 * time.Millisecond, 2},
		{4, 3, 50 * time.Millisecond, 90 * time.Millisecond, 2},
	}
	for _, c := range cases {
		rep, err := r.Run(ExampleCalls(), Strict, c.p, NewExampleStore())
		if err != nil {
			t.Fatalf("p=%d：%v", c.p, err)
		}
		if rep.Waves != c.wantWaves {
			t.Errorf("p=%d 波次数 = %d，期望 %d", c.p, rep.Waves, c.wantWaves)
		}
		if rep.PeakWidth != c.wantWidth {
			t.Errorf("p=%d 峰值并发 = %d，期望 %d", c.p, rep.PeakWidth, c.wantWidth)
		}
		if rep.Elapsed < c.wantMin || rep.Elapsed > c.wantMax {
			t.Errorf("p=%d 耗时 %v 不在 [%v,%v]", c.p, rep.Elapsed, c.wantMin, c.wantMax)
		}
	}
}

func TestNaiveScheduleDetectsStaleReads(t *testing.T) {
	r := NewExampleRegistry()
	// p=1 退化为全串行，与基准一致，无旧值。
	rep1, err := r.Run(ExampleCalls(), Naive, 1, NewExampleStore())
	if err != nil {
		t.Fatal(err)
	}
	if len(rep1.Stale) != 0 {
		t.Fatalf("p=1 不应有旧值：%+v", rep1.Stale)
	}

	// p=4：首个波次把 2 写 + 前 2 读（R1、R2）一起放行，R1/R2 读到版本 0。
	rep4, err := r.Run(ExampleCalls(), Naive, 4, NewExampleStore())
	if err != nil {
		t.Fatal(err)
	}
	if len(rep4.Stale) == 0 {
		t.Fatal("p=4 naive 应当复现读旧值")
	}
	byReader := map[string]StaleEvent{}
	for _, ev := range rep4.Stale {
		byReader[ev.Reader] = ev
	}
	ev1, ok := byReader[R1GetQuota]
	if !ok || ev1.Observed != 0 || ev1.Expected != 1 || ev1.Diff != 1 || ev1.Key != KQuota {
		t.Errorf("R1 旧值记录异常：%+v", byReader)
	}
	ev2, ok := byReader[R2GetOrder]
	if !ok || ev2.Observed != 0 || ev2.Expected != 1 || ev2.Diff != 1 || ev2.Key != KOrder {
		t.Errorf("R2 旧值记录异常：%+v", byReader)
	}
	// R3 在第二波执行，此时两个写已完成，版本正确；R4 无写依赖。
	if _, bad := byReader[R3AuditBoth]; bad {
		t.Errorf("R3 不应读旧：%+v", byReader[R3AuditBoth])
	}
	if _, bad := byReader[R4GetUsage]; bad {
		t.Errorf("R4 无写依赖，不应读旧：%+v", byReader[R4GetUsage])
	}
}

func TestBadParallelism(t *testing.T) {
	r := NewExampleRegistry()
	if _, err := r.Run(ExampleCalls(), Strict, 0, nil); err == nil {
		t.Fatal("并行度 0 应报错")
	}
}
