package freshlab

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"sort"
)

// WindowInput 是一次复制窗口的配对输入：同一组到达时刻与库存事实变更时刻
// 被 G1..G4 与各基线共用，使组间差异只来自 TTL/策略与工具画像。
type WindowInput struct {
	Seed     int64    `json:"seed"`
	Arrivals []int64  `json:"arrivals_ms"` // 下单决策到达时刻（ms，升序）
	Qty      []int    `json:"qty"`         // 与 Arrivals 对齐的下单件数
	Changes  []int64  `json:"changes_ms"`  // 决策相关库存事实变更时刻（ms，升序，Poisson κ）
}

// NewWindowInput 用固定种子生成一个窗口的配对输入。
func NewWindowInput(seed int64) WindowInput {
	rng := rand.New(rand.NewSource(seed))
	arr := poissonTimesMS(rng, OrderRate, WindowMS)
	qty := make([]int, len(arr))
	for i := range arr {
		// 下单件数分布：1 件为主，少量 2/3 件。
		u := rng.Float64()
		switch {
		case u < 0.62:
			qty[i] = 1
		case u < 0.88:
			qty[i] = 2
		case u < 0.97:
			qty[i] = 3
		default:
			qty[i] = 5
		}
	}
	chg := poissonTimesMS(rng, Kappa, WindowMS)
	return WindowInput{Seed: seed, Arrivals: arr, Qty: qty, Changes: chg}
}

// poissonTimesMS 生成 [0,H] 内速率 rate（次/秒）的泊松事件时刻（ms）。
func poissonTimesMS(rng *rand.Rand, ratePerSec float64, hMS int64) []int64 {
	var out []int64
	t := 0.0
	for {
		t += -math.Log(1-rng.Float64()) / ratePerSec * 1000.0
		if t >= float64(hMS) {
			break
		}
		out = append(out, int64(t+0.5))
	}
	return out
}

// versionAt 返回时刻 t（ms）之前（含）发生的事实变更数，即上游 FactVersion。
func versionAt(changes []int64, tMS int64) int64 {
	return int64(sort.Search(len(changes), func(i int) bool { return changes[i] > tMS }))
}

// Upstream 是被四个工具共享的确定性虚拟上游库存服务。
// 它不推进真实时钟；Fetch 只按画像抽取虚拟延迟并读取给定窗口的事实版本。
type Upstream struct {
	input *WindowInput
	rng   *rand.Rand
	// stockBase 仅用于日志里的具体库存数字（事实版本是陈旧判定的权威信号）。
	stockBase int64
}

// NewUpstream 建一个绑定到某窗口输入的上游。
func NewUpstream(in *WindowInput, seed int64) *Upstream {
	return &Upstream{input: in, rng: rand.New(rand.NewSource(seed)), stockBase: 128}
}

// Fetch 模拟一次上游工具调用：在调用开始时刻 callMS 读取库存事实，
// 返回带抓取时刻的快照与本次虚拟延迟（ms）。延迟由工具画像决定。
func (u *Upstream) Fetch(p Profile, arg string) (*Snapshot, int64, error) {
	if arg == "" {
		arg = SKU
	}
	lat := p.FetchBase.Milliseconds()
	if u.rng.Float64() < p.TailP {
		lat += p.TailMax.Milliseconds()
	}
	lat += u.rng.Int63n(21) // 0..20ms 抖动
	// 调用开始时刻由调用方通过时钟上下文给出；这里用 rng 无关的方式：
	// 由 FetchAt 负责传入时刻。此方法保留给 Registry Fn（演示用，时刻取 0 不影响测试）。
	return u.FetchAt(p, arg, 0, lat)
}

// FetchAt 在指定调用开始时刻 callMS 读取上游并返回快照。
// latencyMS 由仿真管线按画像抽取后传入（保证日志与计时一致）。
func (u *Upstream) FetchAt(p Profile, arg string, callMS, latencyMS int64) (*Snapshot, int64, error) {
	_ = p
	if arg == "" {
		arg = SKU
	}
	v := versionAt(u.input.Changes, callMS)
	// 具体可售件数随事实版本单调下移（每个相关变更代表一轮渠道消耗），
	// 仅用于日志对账；陈旧判定以 FactVersion 为准。
	avail := u.stockBase - v*7
	if avail < 0 {
		avail = 0
	}
	snap := &Snapshot{
		SKU:       arg,
		Available: avail,
		Version:   v + 1, // 版本从 1 起
		FetchedAt: callMS,
		Stamped:   true,
	}
	return snap, latencyMS, nil
}

// LegacyOutput 构造事故形态的旧工具输出：只有 sku/available/version，
// 刻意不带 fetched_at（题目指出的缺陷）。
func LegacyOutput(snap *Snapshot) string {
	raw := map[string]any{
		"sku":       snap.SKU,
		"available": snap.Available,
		"version":   snap.Version,
	}
	b, _ := json.Marshal(raw)
	return string(b)
}

// StampedJSON 是修复后带时效标记的工具输出。
func (s *Snapshot) StampedJSON() string {
	b, _ := json.Marshal(s)
	return string(b)
}

// ParseSnapshot 解析工具输出的快照 JSON（带标记或旧格式均可）。
func ParseSnapshot(out string) (*Snapshot, error) {
	var s Snapshot
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		return nil, fmt.Errorf("解析工具输出失败: %w", err)
	}
	return &s, nil
}

// latencySample 按画像抽取一次刷新延迟（ms）。
func drawRefreshLatency(rng *rand.Rand, p Profile) int64 {
	lat := p.FetchBase.Milliseconds()
	if rng.Float64() < p.TailP {
		lat += p.TailMax.Milliseconds()
	}
	lat += rng.Int63n(21)
	return lat
}

// drawCacheLatency 缓存命中延迟（ms，1..3）。
func drawCacheLatency(rng *rand.Rand) int64 { return CacheLatMS - 1 + rng.Int63n(3) }
