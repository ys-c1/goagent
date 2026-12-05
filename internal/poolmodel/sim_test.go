package poolmodel

import "testing"

func TestLittleLawLinearInHoldTime(t *testing.T) {
	// L = λT：固定到达率，占用随事务时长严格线性增长（同向变化的解析证明）。
	lambda := 0.05 // 50 请求/秒（时间单位 ms 下即 0.05/ms）
	prev := 0.0
	for _, hold := range []float64{100, 200, 400, 800, 1600} {
		l := LittleOccupancy(lambda, hold)
		if l <= prev {
			t.Fatalf("Little 占用应随持有时间递增：hold=%v L=%v prev=%v", hold, l, prev)
		}
		prev = l
	}
	if got := LittleOccupancy(lambda, 1000); got != 50 {
		t.Fatalf("L=0.05*1000=50，实为 %v", got)
	}
}

func TestSimulatePeakNeverExceedsPool(t *testing.T) {
	cfg := SimConfig{PoolSize: 4, WaitTimeoutMS: 50}
	reqs := BurstArrivals(40, 10)
	for i := range reqs {
		reqs[i].HoldMS = 300
	}
	st := Simulate(cfg, reqs)
	if st.PeakInUse > cfg.PoolSize {
		t.Fatalf("峰值占用 %d 超过池容量 %d", st.PeakInUse, cfg.PoolSize)
	}
	if st.Served+st.Timeouts != st.Requests {
		t.Fatalf("请求去向不守恒：served=%d timeouts=%d total=%d", st.Served, st.Timeouts, st.Requests)
	}
}

func TestSimulateDeterministic(t *testing.T) {
	cfg := SimConfig{PoolSize: 6, WaitTimeoutMS: 80}
	reqs := BurstArrivals(50, 15)
	for i := range reqs {
		reqs[i].HoldMS = 250
	}
	a := Simulate(cfg, reqs)
	b := Simulate(cfg, reqs)
	if a != b {
		t.Fatalf("确定性仿真两次结果不一致：%+v vs %+v", a, b)
	}
}

// TestHoldTimeSweepCoMoves 验证核心结论：池耗尽超时随事务时长（远程段）同向增加，
// 且扫描序列单调、与持有时长强相关。
func TestHoldTimeSweepCoMoves(t *testing.T) {
	cfg := SimConfig{PoolSize: 10, WaitTimeoutMS: 100}
	steps := []float64{0, 100, 200, 400, 700, 1100}
	points := SweepHoldTime(cfg, 80, 20, 100, steps)

	if len(points) != len(steps) {
		t.Fatalf("扫描档数=%d want %d", len(points), len(steps))
	}
	if !MonotonicTimeouts(points) {
		t.Fatalf("超时数未随持有时长非递减：%+v", points)
	}
	holds := make([]float64, len(points))
	timeouts := make([]float64, len(points))
	for i, p := range points {
		holds[i] = p.MeanHoldMS
		timeouts[i] = float64(p.Timeouts)
	}
	corr := Pearson(holds, timeouts)
	if corr < 0.8 {
		t.Fatalf("持有时长与耗尽超时相关性=%.3f， want >= 0.8；points=%+v", corr, points)
	}
	// 最长事务档必须出现耗尽，最短档（无远程段）应不耗尽——形成对照。
	if points[len(points)-1].Timeouts == 0 {
		t.Fatalf("长事务档应出现池耗尽：%+v", points[len(points)-1])
	}
	if points[0].Timeouts != 0 {
		t.Fatalf("无远程段的短事务档不应耗尽：%+v", points[0])
	}
}

// TestRemoteInsideTxWorsensPool 验证改造（远程调用移出事务）在相同负载下
// 显著降低连接持有与池耗尽。
func TestRemoteInsideTxWorsensPool(t *testing.T) {
	cfg := SimConfig{PoolSize: 8, WaitTimeoutMS: 200}
	cmp := ComparePatterns(cfg, 60, 25, 120, 900)

	t.Logf("bad(remote in tx): %+v", cmp.Bad)
	t.Logf("good(remote out) : %+v", cmp.Good)
	t.Logf("hold reduction=%.2f timeout reduction=%.2f peak reduction=%.2f",
		cmp.HoldReductionRatio, cmp.TimeoutReductionRatio, cmp.PeakReductionRatio)

	if cmp.Bad.Timeouts == 0 {
		t.Fatal("反模式（事务内夹 900ms 远程调用）在该负载下应出现耗尽超时")
	}
	if cmp.Good.Timeouts != 0 {
		t.Fatalf("改造后（仅 120ms DB 段）不应耗尽，实为 %d 次", cmp.Good.Timeouts)
	}
	if cmp.HoldReductionRatio < 0.5 {
		t.Fatalf("平均持有时长下降比例=%.2f， want >= 0.5", cmp.HoldReductionRatio)
	}
	if cmp.TimeoutReductionRatio != 1 {
		t.Fatalf("改造后超时应清零，下降比例=%.2f", cmp.TimeoutReductionRatio)
	}
	if cmp.Good.PeakInUse > cmp.Bad.PeakInUse {
		t.Fatalf("改造后峰值占用不应更高：good=%d bad=%d", cmp.Good.PeakInUse, cmp.Bad.PeakInUse)
	}
}
