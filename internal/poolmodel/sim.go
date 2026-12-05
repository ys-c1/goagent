package poolmodel

import (
	"container/heap"
	"math"
	"sort"
)

// SimConfig 是连接池仿真参数。时间单位统一为毫秒。
type SimConfig struct {
	// PoolSize 池上限（最大同时借出的连接数）。
	PoolSize int `json:"pool_size"`
	// WaitTimeoutMS 获取连接的最长等待；超过即记一次“池耗尽/获取超时”。
	WaitTimeoutMS float64 `json:"wait_timeout_ms"`
}

// Request 是一次借连接请求。
type Request struct {
	// ArrivalMS 到达时间。
	ArrivalMS float64
	// HoldMS 拿到连接后的持有时长，即事务时长；
	// 反模式下包含事务内远程调用耗时，改造后只剩本地 DB 段。
	HoldMS float64
}

// SimStats 是一次仿真的汇总。
type SimStats struct {
	Requests     int     `json:"requests"`
	Served       int     `json:"served"`
	Timeouts     int     `json:"timeouts"`
	TimeoutRatio float64 `json:"timeout_ratio"`
	PeakInUse    int     `json:"peak_in_use"`
	TotalHoldMS  float64 `json:"total_hold_ms"`
	MeanHoldMS   float64 `json:"mean_hold_ms"`
	MaxWaitMS    float64 `json:"max_wait_ms"`
	MeanWaitMS   float64 `json:"mean_wait_ms"`
	Waiters      int     `json:"waiters"`
}

// releaseHeap 是当前忙连接的释放时间表（小顶堆）。
type releaseHeap []float64

func (h releaseHeap) Len() int           { return len(h) }
func (h releaseHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h releaseHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *releaseHeap) Push(x any)        { *h = append(*h, x.(float64)) }
func (h *releaseHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

// Simulate 用确定性的释放时间表做 FIFO 连接池仿真：
//   - 请求按 ArrivalMS 非递减处理；
//   - 到达时先归还所有释放时间 <= 到达时间的连接；
//   - 有空闲连接立即借出，持有 HoldMS；
//   - 否则等待最早释放的连接；等待时长超过 WaitTimeoutMS 记一次耗尽超时；
//   - 等待成功者在“连接释放时刻”借到，并从该时刻起持有 HoldMS。
//
// 仿真不使用随机数，相同输入必然得到相同输出，便于测试与复现。
func Simulate(cfg SimConfig, reqs []Request) SimStats {
	ordered := append([]Request(nil), reqs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].ArrivalMS != ordered[j].ArrivalMS {
			return ordered[i].ArrivalMS < ordered[j].ArrivalMS
		}
		return ordered[i].HoldMS < ordered[j].HoldMS
	})

	busy := &releaseHeap{}
	heap.Init(busy)

	st := SimStats{Requests: len(ordered)}
	var waitSum float64
	for _, rq := range ordered {
		// 归还已到期连接。
		for busy.Len() > 0 && (*busy)[0] <= rq.ArrivalMS {
			heap.Pop(busy)
		}

		start := rq.ArrivalMS
		waited := 0.0
		if busy.Len() >= cfg.PoolSize {
			nextRelease := (*busy)[0]
			waited = nextRelease - rq.ArrivalMS
			if waited > cfg.WaitTimeoutMS {
				// 等待超时：池耗尽，请求失败且不占用连接。
				st.Timeouts++
				continue
			}
			// 复用最早释放的连接。
			heap.Pop(busy)
			start = nextRelease
			st.Waiters++
			waitSum += waited
			if waited > st.MaxWaitMS {
				st.MaxWaitMS = waited
			}
		}

		heap.Push(busy, start+rq.HoldMS)
		st.Served++
		st.TotalHoldMS += rq.HoldMS
		if busy.Len() > st.PeakInUse {
			st.PeakInUse = busy.Len()
		}
	}

	if st.Requests > 0 {
		st.TimeoutRatio = float64(st.Timeouts) / float64(st.Requests)
	}
	if st.Served > 0 {
		st.MeanHoldMS = st.TotalHoldMS / float64(st.Served)
	}
	if st.Waiters > 0 {
		st.MeanWaitMS = waitSum / float64(st.Waiters)
	}
	return st
}

// BurstArrivals 生成确定性突发到达：n 个请求从 0 时刻起每隔 intervalMS 到达。
func BurstArrivals(n int, intervalMS float64) []Request {
	out := make([]Request, n)
	for i := range out {
		out[i] = Request{ArrivalMS: float64(i) * intervalMS}
	}
	return out
}

// SweepPoint 是持有时长扫描中的一个档位。
type SweepPoint struct {
	RemoteMS      float64 `json:"remote_in_tx_ms"`
	MeanHoldMS    float64 `json:"mean_hold_ms"`
	Timeouts      int     `json:"timeouts"`
	TimeoutRatio  float64 `json:"timeout_ratio"`
	PeakInUse     int     `json:"peak_in_use"`
	MeanOccupancy float64 `json:"little_occupancy"`
}

// SweepHoldTime 固定到达负载与 DB 段时长，逐档增加“事务内远程调用”耗时，
// 观察池耗尽超时是否随事务时长同向增加。
func SweepHoldTime(cfg SimConfig, n int, intervalMS, dbHoldMS float64, remoteSteps []float64) []SweepPoint {
	arrivals := BurstArrivals(n, intervalMS)
	ratePerMS := 1.0 / intervalMS
	points := make([]SweepPoint, 0, len(remoteSteps))
	for _, remote := range remoteSteps {
		reqs := make([]Request, len(arrivals))
		hold := dbHoldMS + remote
		for i, a := range arrivals {
			reqs[i] = Request{ArrivalMS: a.ArrivalMS, HoldMS: hold}
		}
		st := Simulate(cfg, reqs)
		points = append(points, SweepPoint{
			RemoteMS:      remote,
			MeanHoldMS:    st.MeanHoldMS,
			Timeouts:      st.Timeouts,
			TimeoutRatio:  st.TimeoutRatio,
			PeakInUse:     st.PeakInUse,
			MeanOccupancy: LittleOccupancy(ratePerMS, hold),
		})
	}
	return points
}

// MonotonicTimeouts 报告扫描档位的超时数是否非递减（同向变化的仿真判据）。
func MonotonicTimeouts(points []SweepPoint) bool {
	for i := 1; i < len(points); i++ {
		if points[i].Timeouts < points[i-1].Timeouts {
			return false
		}
	}
	return true
}

// Pearson 计算两个等长序列的皮尔逊相关系数；常值序列返回 0。
func Pearson(x, y []float64) float64 {
	if len(x) != len(y) || len(x) < 2 {
		return 0
	}
	var mx, my float64
	for i := range x {
		mx += x[i]
		my += y[i]
	}
	mx /= float64(len(x))
	my /= float64(len(y))
	var sxx, syy, sxy float64
	for i := range x {
		dx := x[i] - mx
		dy := y[i] - my
		sxx += dx * dx
		syy += dy * dy
		sxy += dx * dy
	}
	if sxx == 0 || syy == 0 {
		return 0
	}
	return sxy / math.Sqrt(sxx*syy)
}

// LittleOccupancy 由 Little 定律给出平均占用连接数 L = λ·T。
// arrivalRatePerMS 为每毫秒到达请求数，holdMS 为平均持有毫秒数，单位一致。
// 这是“事务越长、池占用越高”的解析证明：L 对 T 严格线性递增。
func LittleOccupancy(arrivalRatePerMS, holdMS float64) float64 {
	return arrivalRatePerMS * holdMS
}

// PatternComparison 是同一负载下两种用法的对照结果。
type PatternComparison struct {
	Config SimConfig `json:"config"`
	// Workload 描述负载参数。
	Requests      int     `json:"requests"`
	IntervalMS    float64 `json:"interval_ms"`
	DBHoldMS      float64 `json:"db_hold_ms"`
	RemoteMS      float64 `json:"remote_latency_ms"`
	WaitTimeoutMS float64 `json:"wait_timeout_ms"`

	// Bad 反模式：远程调用夹在事务内，连接持有 T = DB 段 + 远程段。
	Bad SimStats `json:"bad_remote_inside_tx"`
	// Good 正确模式：远程调用在事务外完成，事务只持有 DB 段。
	Good SimStats `json:"good_remote_outside_tx"`

	// HoldReductionRatio 单请求平均持有时长下降比例。
	HoldReductionRatio float64 `json:"hold_time_reduction_ratio"`
	// TimeoutReductionRatio 耗尽超时下降比例（Bad 为 0 时记 0）。
	TimeoutReductionRatio float64 `json:"timeout_reduction_ratio"`
	// PeakReductionRatio 峰值占用下降比例。
	PeakReductionRatio float64 `json:"peak_in_use_reduction_ratio"`
}

// ComparePatterns 在完全相同的到达负载与池配置下对照两种连接用法。
func ComparePatterns(cfg SimConfig, n int, intervalMS, dbHoldMS, remoteMS float64) PatternComparison {
	arrivals := BurstArrivals(n, intervalMS)

	badReqs := make([]Request, n)
	goodReqs := make([]Request, n)
	for i, a := range arrivals {
		badReqs[i] = Request{ArrivalMS: a.ArrivalMS, HoldMS: dbHoldMS + remoteMS}
		goodReqs[i] = Request{ArrivalMS: a.ArrivalMS, HoldMS: dbHoldMS}
	}
	bad := Simulate(cfg, badReqs)
	good := Simulate(cfg, goodReqs)

	cmp := PatternComparison{
		Config:        cfg,
		Requests:      n,
		IntervalMS:    intervalMS,
		DBHoldMS:      dbHoldMS,
		RemoteMS:      remoteMS,
		WaitTimeoutMS: cfg.WaitTimeoutMS,
		Bad:           bad,
		Good:          good,
	}
	if bad.MeanHoldMS > 0 {
		cmp.HoldReductionRatio = 1 - good.MeanHoldMS/bad.MeanHoldMS
	}
	if bad.Timeouts > 0 {
		cmp.TimeoutReductionRatio = 1 - float64(good.Timeouts)/float64(bad.Timeouts)
	}
	if bad.PeakInUse > 0 {
		cmp.PeakReductionRatio = 1 - float64(good.PeakInUse)/float64(bad.PeakInUse)
	}
	return cmp
}
