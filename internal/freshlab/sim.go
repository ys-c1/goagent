package freshlab

import (
	"math"
	"math/rand"
	"sort"
)

// CacheState 是一条调用记录里的缓存行为。
type CacheState string

const (
	StateRefresh      CacheState = "refresh"         // TTL 过期/未命中，触发上游刷新
	StateHit          CacheState = "hit"             // TTL 缓存命中
	StateAlways       CacheState = "always_refresh"  // 强制刷新
	StateLegacyPrime  CacheState = "legacy_prime"    // 无标记策略的首次取数
	StateLegacyReuse  CacheState = "legacy_reuse"    // 无标记结果被无限期复用
)

// Outcome 是一次下单决策的业务结局（实验口径见包注释与 REPORT）。
const (
	OutcomeStaleError  = "stale_error"   // 使用了版本滞后的快照 → 履约时库存不足，下单失败
	OutcomeServedFresh = "served_fresh"  // 快照事实版本与上游一致
)

// CallRecord 是调用日志的一行：一次下单决策对库存工具的一次使用。
// 字段同时服务于「调用日志抽查」的独立重算（scripts/audit_call_logs.py）。
type CallRecord struct {
	Group               string  `csv:"group"`
	Tool                string  `csv:"tool"`
	Rep                 int     `csv:"rep"`
	Seed                int64   `csv:"seed"`
	OrderSeq            int     `csv:"order_seq"`
	OrderID             string  `csv:"order_id"`
	TMS                 int64   `csv:"t_ms"`               // 订单到达 / 调用开始（虚拟时钟）
	DecisionMS          int64   `csv:"decision_ms"`        // 拿到结果、做下单决策的时刻
	Policy              string  `csv:"policy"`
	TTLMS               int64   `csv:"ttl_ms"`
	CacheState          string  `csv:"cache_state"`
	OutputStamped       bool    `csv:"output_stamped"`     // 工具输出本身是否带 fetched_at
	SnapshotFetchedAtMS int64   `csv:"snapshot_fetched_at_ms"` // 日志侧记录的快照抓取时刻（旧输出里没有，日志可观测）
	ServedAgeMS         int64   `csv:"served_age_ms"`      // = t_ms - snapshot_fetched_at_ms
	CallLatencyMS       int64   `csv:"call_latency_ms"`    // 调用方实际等待的虚拟延迟
	UpstreamCalls       int     `csv:"upstream_calls"`     // 本次是否产生一次上游调用（0/1）
	CostYuan            float64 `csv:"cost_yuan"`
	SnapVersion         int64   `csv:"snap_version"`
	TruthVersion        int64   `csv:"truth_version"`
	Qty                 int     `csv:"qty"`
	Stale               int     `csv:"stale"`              // 1 = 快照版本滞后
	Outcome             string  `csv:"outcome"`
}

// WindowRow 是一个复制窗口的聚合台账（window_summary.csv 一行，亦写入 study.json）。
type WindowRow struct {
	Rep         int     `json:"rep" csv:"rep"`
	Seed        int64   `json:"seed" csv:"seed"`
	Group       string  `json:"group" csv:"group"`
	Policy      string  `json:"policy" csv:"policy"`
	TTLMS       int64   `json:"ttl_ms" csv:"ttl_ms"`
	N           int     `json:"orders" csv:"orders"`
	StaleErrors int     `json:"stale_errors" csv:"stale_errors"`
	Refreshes   int     `json:"upstream_calls" csv:"upstream_calls"`
	Hits        int     `json:"cache_hits" csv:"cache_hits"`
	CostYuan    float64 `json:"cost_yuan" csv:"cost_yuan"`
	MeanLatMS   float64 `json:"mean_latency_ms" csv:"mean_latency_ms"`
	P95LatMS    int64   `json:"p95_latency_ms" csv:"p95_latency_ms"`
	MaxAgeMS    int64   `json:"max_served_age_ms" csv:"max_served_age_ms"`
	MeanAgeMS   float64 `json:"mean_served_age_ms" csv:"mean_served_age_ms"`
}

// WindowResult 是单个窗口的仿真结果。
type WindowResult struct {
	Row     WindowRow
	LatMS   []int64 // 本窗口全部调用延迟（用于分位；聚合后可丢弃）
	Records []CallRecord
}

// RunWindow 在一个配对输入上按指定策略跑完整窗口。
// latRng 负责延迟抖动（按 组×rep 派生，保证可复现且组间不共享随机流）。
// keepLogs=true 时保留逐调用记录（canonical 窗口）。
func RunWindow(in WindowInput, p Profile, policy Policy, rep int, latRng *rand.Rand, keepLogs bool) WindowResult {
	ttlMS := p.TTLMS()
	var (
		cachedAt  int64 = -1
		cachedVer int64
		recs      []CallRecord
		lats      []int64
		latSum    int64
		ageSum    int64
		maxAge    int64
		errs      int
		refreshes int
		hits      int
		cost      float64
	)

	for i, t := range in.Arrivals {
		qty := in.Qty[i]
		fetch := false
		switch policy {
		case PolicyAlways:
			fetch = true
		case PolicyLegacy:
			fetch = cachedAt < 0
		case PolicyTTL:
			fetch = cachedAt < 0 || t-cachedAt >= ttlMS
		}

		var (
			lat      int64
			state    CacheState
			stamped  bool
			upCalls  int
			snapVer  int64
		)

		if fetch {
			lat = drawRefreshLatency(latRng, p)
			upCalls = 1
			cost += p.CostPerCall
			refreshes++
			cachedAt = t
			cachedVer = versionAt(in.Changes, t) + 1 // 事实版本从 1 起，与快照 JSON 的 version 同口径
			snapVer = cachedVer
			stamped = policy != PolicyLegacy
			switch policy {
			case PolicyAlways:
				state = StateAlways
			case PolicyLegacy:
				state = StateLegacyPrime
			default:
				state = StateRefresh
			}
		} else {
			lat = drawCacheLatency(latRng)
			hits++
			snapVer = cachedVer
			stamped = policy != PolicyLegacy // TTL 命中的快照本身带标记；legacy 复用的旧输出不带
			if policy == PolicyLegacy {
				state = StateLegacyReuse
			} else {
				state = StateHit
			}
		}

		td := t + lat
		age := t - cachedAt // 快照年龄按调用开始时刻口径（日志重算用同一口径）
		if age < 0 {
			age = 0
		}
		if age > maxAge {
			maxAge = age
		}
		ageSum += age
		latSum += lat
		lats = append(lats, lat)

		truthVer := versionAt(in.Changes, td) + 1
		stale := truthVer > snapVer
		outcome := OutcomeServedFresh
		staleFlag := 0
		if stale {
			staleFlag = 1
			errs++
			outcome = OutcomeStaleError
		}

		if keepLogs {
			recs = append(recs, CallRecord{
				Group:               p.Group,
				Tool:                p.Tool,
				Rep:                 rep,
				Seed:                in.Seed,
				OrderSeq:            i + 1,
				OrderID:             orderID(rep, i+1),
				TMS:                 t,
				DecisionMS:          td,
				Policy:              string(policy),
				TTLMS:               ttlMS,
				CacheState:          string(state),
				OutputStamped:       stamped,
				SnapshotFetchedAtMS: cachedAt,
				ServedAgeMS:         age,
				CallLatencyMS:       lat,
				UpstreamCalls:       upCalls,
				CostYuan:            p.CostPerCall * float64(upCalls),
				SnapVersion:         snapVer,
				TruthVersion:        truthVer,
				Qty:                 qty,
				Stale:               staleFlag,
				Outcome:             outcome,
			})
		}
	}

	n := len(in.Arrivals)
	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	row := WindowRow{
		Rep: rep, Seed: in.Seed, Group: p.Group, Policy: string(policy), TTLMS: ttlMS,
		N: n, StaleErrors: errs, Refreshes: refreshes, Hits: hits, CostYuan: cost,
		MeanLatMS: float64(latSum) / float64(max(1, n)),
		P95LatMS:  quantileMSorted(lats, 0.95),
		MaxAgeMS:  maxAge,
		MeanAgeMS: float64(ageSum) / float64(max(1, n)),
	}
	return WindowResult{Row: row, LatMS: lats, Records: recs}
}

func orderID(rep, seq int) string {
	return "ORD-r" + itoa(rep) + "-" + itoa(seq)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// quantileMSorted 对已升序的延迟切片取分位（最近秩）。
func quantileMSorted(sorted []int64, q float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(q*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

// QuantileRecords 从调用记录的延迟字段取分位。
func QuantileRecords(recs []CallRecord, q float64) int64 {
	ls := make([]int64, len(recs))
	for i, r := range recs {
		ls[i] = r.CallLatencyMS
	}
	sort.Slice(ls, func(i, j int) bool { return ls[i] < ls[j] })
	return quantileMSorted(ls, q)
}
