// Package freshlab 是「工具结果时效（TTL）」实验：
// 用确定性虚拟时钟仿真库存查询工具的缓存复用策略，证明
//  1. 不带抓取时刻的结果会被无限期复用、过期错误率随快照年龄上升；
//  2. 每次强制刷新保证新鲜，但延迟与调用成本显著上升；
//  3. 由业务可接受误差反解 TTL 取值区间（右端由误差决定，左端由成本/延迟预算决定）；
//  4. 四组有效期（10s / 60s / 300s / 600s，对应四个库存工具）的过期错误计数与调用日志抽查。
//
// 所有数字由固定种子的确定性仿真产生，`go run ./cmd/freshlab` 可逐位复现。
package freshlab

import (
	"time"

	"goagent/internal/model"
	"goagent/internal/tools"
)

// 题目锚点与显式实验假设（与 connlab 一样，负载为显式声明参数）。
const (
	// WindowMS 单次仿真窗口：30 分钟（事故快照年龄锚点 600s = 10 分钟落在窗内）。
	WindowMS int64 = 1800_000
	// OrderRate 每个工具面对的下单决策到达率（req/s），显式负载假设 λ=5。
	OrderRate = 5.0
	// Kappa 决策相关库存事实的漂移 hazard（/s）：快照年龄 a 内发生至少一次
	// 相关变更的概率 p(a)=1-exp(-κ·a)。取值 1e-4（平均约 2.8h 一次事实翻转），
	// 并用四组 pooled 实测率反推拟合（G3/G4 得 κ_fit≈1.01e-4/1.09e-4，见 age.go）。
	Kappa = 1.0e-4
	// EpsBiz 业务可接受的单均过期错误率（下单路径）：1%。
	EpsBiz = 0.01
	// SeedMaster 主种子（与同系列实验一致取 20261203）。
	SeedMaster int64 = 20261203
	// Replicates 四组主表的确定性复制窗口数（pooled 计数，降低慢漂移过程的单窗抽样波动）。
	Replicates = 128
	// SweepReplicates TTL 扫描的复制窗口数。
	SweepReplicates = 48
	// ProbeSamples 年龄-误差探针在每个年龄网格点的蒙特卡洛样本数。
	ProbeSamples = 20000
	// LatSLAmean 下单路径平均延迟预算（ms），用于 TTL 下界的延迟反解。
	LatSLAmeanMS = 20.0
	// CacheLatMS 缓存命中的典型延迟（ms）。
	CacheLatMS = 2.0
	// CallBudget 每个工具每个 30min 窗口允许的上游调用次数预算（成本反解用）。
	CallBudget = 1000
	// SKU 事故 SKU。
	SKU = "SKU-8801"
)

// Policy 是工具结果的复用策略。
type Policy string

const (
	// PolicyLegacy 现状：工具结果不带抓取时刻，缓存条目被视为永久有效，首次取回后无限期复用。
	PolicyLegacy Policy = "legacy_none_marker"
	// PolicyAlways 每次调用都强制刷新上游。
	PolicyAlways Policy = "always_refresh"
	// PolicyTTL 带 fetched_at 时效标记的有效期缓存。
	PolicyTTL Policy = "ttl"
)

// Profile 描述四个库存工具中的一个及其 TTL 实验组。
type Profile struct {
	Group       string        // G1..G4（四组有效期）
	Tool        string        // 注册到 tools.Registry 的工具名
	Business    string        // 业务含义
	Tier        string        // 新鲜度档位说明
	TTL         time.Duration // 本组有效期（G1=10s、G2=60s、G3=300s、G4=600s）
	FetchBase   time.Duration // 上游刷新基础延迟
	TailP       float64       // 尾延迟概率
	TailMax     time.Duration // 尾延迟附加上限
	CostPerCall float64       // 每次上游调用成本（元）
	Canonical   bool          // 是否为事故工具（十分钟快照来源）
}

// TTLMS 返回以毫秒计的有效期。
func (p Profile) TTLMS() int64 { return int64(p.TTL / time.Millisecond) }

// Catalog 返回四个库存工具；题目给定的两个示例有效期 10s 与 10min 分别落在 G1 与 G4，
// 60s/300s 为补齐四组而取的业务常见中间档（可在此一处修改后重跑）。
func Catalog() []Profile {
	return []Profile{
		{
			Group: "G1", Tool: "inventory.realtime_stock",
			Business: "下单前实时可售校验（强新鲜档）", Tier: "TTL=10s，秒级新鲜",
			TTL: 10 * time.Second, FetchBase: 120 * time.Millisecond,
			TailP: 0.06, TailMax: 260 * time.Millisecond, CostPerCall: 0.0020,
		},
		{
			Group: "G2", Tool: "inventory.stock_query",
			Business: "常规库存查询（缓存档）", Tier: "TTL=60s，分钟级",
			TTL: 60 * time.Second, FetchBase: 90 * time.Millisecond,
			TailP: 0.06, TailMax: 120 * time.Millisecond, CostPerCall: 0.0010,
		},
		{
			Group: "G3", Tool: "inventory.warehouse_snapshot",
			Business: "仓级库存快照（慢变档）", Tier: "TTL=300s=5min",
			TTL: 5 * time.Minute, FetchBase: 180 * time.Millisecond,
			TailP: 0.06, TailMax: 300 * time.Millisecond, CostPerCall: 0.0008,
		},
		{
			Group: "G4", Tool: "inventory.stock_snapshot",
			Business: "库存总览快照（事故工具，旧配置即十分钟缓存）", Tier: "TTL=600s=10min（题目锚点）",
			TTL: 10 * time.Minute, FetchBase: 150 * time.Millisecond,
			TailP: 0.06, TailMax: 200 * time.Millisecond, CostPerCall: 0.0010, Canonical: true,
		},
	}
}

// CanonicalProfile 返回事故工具 G4。
func CanonicalProfile() Profile {
	for _, p := range Catalog() {
		if p.Canonical {
			return p
		}
	}
	return Catalog()[3]
}

// Snapshot 是带时效标记的工具结果（修复后形态）。
type Snapshot struct {
	SKU        string `json:"sku"`
	Available  int64  `json:"available"`
	Version    int64  `json:"version"`
	FetchedAt  int64  `json:"fetched_at_ms"` // 抓取时刻（虚拟时钟，ms）；事故旧结果没有这个字段
	Stamped    bool   `json:"-"`
	LegacyRaw  string `json:"-"` // 旧工具的无标记原始输出
}

// RegisterTools 把四个工具注册进仓库自带的 tools.Registry；
// 工具 Fn 走 freshlab 的确定性上游 Fetch（与仿真同一条代码路径）。
func RegisterTools(up *Upstream) *tools.Registry {
	reg := tools.NewRegistry()
	for _, p := range Catalog() {
		prof := p
		_ = reg.Register(tools.Tool{
			Name: prof.Tool,
			Fn: func(arg string) (string, error) {
				snap, _, err := up.Fetch(prof, arg)
				if err != nil {
					return "", err
				}
				return snap.StampedJSON(), nil
			},
		})
	}
	return reg
}

// OrchestrateFour 用仓库的 Registry.Orchestrate 顺序调用四个工具各一次，
// 证明实验装置挂在仓库既有的工具编排之上（供 cmd 演示与集成测试使用）。
func OrchestrateFour(reg *tools.Registry) ([]model.Result, error) {
	calls := make([]model.Call, 0, 4)
	for _, name := range reg.Names() {
		calls = append(calls, model.Call{Tool: name, Arg: SKU})
	}
	return reg.Orchestrate(calls, 8, nil)
}
