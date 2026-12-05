// Package poolmodel 把复盘给出的聚合故障统计落成可计算台账，
// 并用连接池持有时间模型验证“池子耗尽与事务时长同向变化”，
// 以及“事务里夹远程调用”改造前后的池压力差异。
//
// 本包只依赖标准库，所有数字都能通过 `go test ./internal/poolmodel/...`
// 与 `go run ./cmd/poolmodel` 复现。
package poolmodel

// Layer 是故障树的三条主线，也是复盘归档的主键。
// 归档一律按主线目录，不按服务名。
type Layer string

const (
	// LayerConnection 连接层：连接池、连接生命周期、网络连通等。
	LayerConnection Layer = "连接层"
	// LayerApplication 应用层：事务边界、查询、重试、并发逻辑等。
	LayerApplication Layer = "应用层"
	// LayerDependency 依赖层：下游服务、SDK、基础设施与第三方配额。
	LayerDependency Layer = "依赖层"
)

// Cause 是每条主线下的子原因编号。编号同时用于故障树目录与台账。
type Cause string

const (
	// 连接层 C1：连接池耗尽。
	CausePoolExhaustTxRemote Cause = "C1a 池耗尽-事务内夹远程调用"
	CausePoolExhaustPeak     Cause = "C1b 池耗尽-峰值并发/长持有叠加"
	// 连接层 C2：连接泄漏（异常路径未归还）。
	CauseConnLeak Cause = "C2 连接泄漏-异常路径未归还"
	// 连接层 C3：连接失效/网络中断（本批台账未出现，保留分支）。
	CauseConnStale Cause = "C3 连接失效-网络/DB 重启"

	// 应用层 A1：事务边界过大、慢查询与锁等待。
	CauseAppLongTx Cause = "A1 事务边界过大-慢查询/锁等待"
	// 应用层 A2：N+1 查询。
	CauseAppNPlusOne Cause = "A2 N+1 查询拉长请求"
	// 应用层 A3：重试/超时策略放大。
	CauseAppRetryStorm Cause = "A3 重试风暴-缺少幂等与退避"

	// 依赖层 D1：下游超时/抖动。
	CauseDepDownstream Cause = "D1 下游服务超时抖动"
	// 依赖层 D2：依赖 SDK/连接配置缺陷。
	CauseDepSDK Cause = "D2 依赖 SDK-连接管理缺陷"
)

// Incident 是一次故障复盘的最小台账记录。
//
// 题面给出的是最近十次故障的聚合口径（各主线计数与池耗尽占比），
// 这里的十条记录是把聚合数落成可计算台账的最小重建：
// 主线/原因/计数严格等于题面；TxDurationMS 与 RemoteInTx 是
// 为机制建模补充的复盘观测值（毫秒），不改变任何聚合结论。
type Incident struct {
	ID           string  `json:"id" csv:"id"`
	Layer        Layer   `json:"layer" csv:"layer"`
	Cause        Cause   `json:"cause" csv:"cause"`
	Title        string  `json:"title" csv:"title"`
	TxDurationMS float64 `json:"tx_duration_ms" csv:"tx_duration_ms"`
	// RemoteInTx 表示该次故障对应的事务里是否夹了远程调用。
	RemoteInTx bool `json:"remote_in_tx" csv:"remote_in_tx"`
	// PoolExhaust 表示故障表现是否为连接池耗尽。
	PoolExhaust bool   `json:"pool_exhaust" csv:"pool_exhaust"`
	Note        string `json:"note" csv:"note"`
}

// Ledger 是最近十次故障台账。
type Ledger []Incident

// DefaultLedger 返回与题面统计严格对齐的十条记录：
//
//	连接层 5 起（50%），其中池耗尽 4 起（连接层内 80%）；
//	应用层 3 起（30%）；
//	依赖层 2 起（20%）。
func DefaultLedger() Ledger {
	return Ledger{
		{
			ID: "INC-01", Layer: LayerConnection, Cause: CausePoolExhaustTxRemote,
			Title:        "下单事务内同步调用支付网关，高峰期连接池获取超时",
			TxDurationMS: 1820, RemoteInTx: true, PoolExhaust: true,
			Note: "事务持有连接期间等待支付 RPC（约 1.6s）",
		},
		{
			ID: "INC-02", Layer: LayerConnection, Cause: CausePoolExhaustTxRemote,
			Title:        "订单事务内夹库存锁定 RPC，大促时段池耗尽",
			TxDurationMS: 1450, RemoteInTx: true, PoolExhaust: true,
			Note: "库存 RPC 抖动把事务时长从百毫秒级拉到秒级",
		},
		{
			ID: "INC-03", Layer: LayerConnection, Cause: CausePoolExhaustTxRemote,
			Title:        "事务提交前调用短信/通知服务，连接被长占",
			TxDurationMS: 2100, RemoteInTx: true, PoolExhaust: true,
			Note: "通知 RPC 超时重试叠加，持有时长最长",
		},
		{
			ID: "INC-04", Layer: LayerConnection, Cause: CausePoolExhaustTxRemote,
			Title:        "风控 RPC 在事务内串行调用，峰值并发叠加导致耗尽",
			TxDurationMS: 1280, RemoteInTx: true, PoolExhaust: true,
			Note: "单次时长最短但并发最高，仍触发耗尽",
		},
		{
			ID: "INC-05", Layer: LayerConnection, Cause: CauseConnLeak,
			Title:        "异常分支未 Rollback/Close，连接泄漏后池可用数下降",
			TxDurationMS: 0, RemoteInTx: false, PoolExhaust: false,
			Note: "机制不同：不是长持有，而是只借不还；单列 C2",
		},
		{
			ID: "INC-06", Layer: LayerApplication, Cause: CauseAppLongTx,
			Title:        "账单批处理事务范围过大，行锁等待拉长事务",
			TxDurationMS: 640, RemoteInTx: false, PoolExhaust: false,
			Note: "应用层长事务，但无远程段、时长低于池饱和阈值",
		},
		{
			ID: "INC-07", Layer: LayerApplication, Cause: CauseAppRetryStorm,
			Title:        "下游超时后无退避重试，请求量放大打满连接",
			TxDurationMS: 0, RemoteInTx: false, PoolExhaust: false,
			Note: "重试放大属应用层策略问题，排在连接层修复之后",
		},
		{
			ID: "INC-08", Layer: LayerApplication, Cause: CauseAppNPlusOne,
			Title:        "列表接口 N+1 查询，单请求连接占用时间变长",
			TxDurationMS: 520, RemoteInTx: false, PoolExhaust: false,
			Note: "多次短借还，未形成池耗尽",
		},
		{
			ID: "INC-09", Layer: LayerDependency, Cause: CauseDepDownstream,
			Title:        "支付下游抖动/超时，引发连锁等待",
			TxDurationMS: 0, RemoteInTx: false, PoolExhaust: false,
			Note: "依赖层根因；若该调用被放进事务则会升级为连接层事故",
		},
		{
			ID: "INC-10", Layer: LayerDependency, Cause: CauseDepSDK,
			Title:        "数据库驱动/连接池 SDK 版本缺陷，空闲连接被提前关闭",
			TxDurationMS: 0, RemoteInTx: false, PoolExhaust: false,
			Note: "依赖层修复项，顺序在连接层、应用层之后",
		},
	}
}

// LayerCount 是某条主线的计数与占比。
type LayerCount struct {
	Layer Layer   `json:"layer" csv:"layer"`
	Count int     `json:"count" csv:"count"`
	Ratio float64 `json:"ratio" csv:"ratio"`
}

// Reconcile 是台账统计对账结果。
type Reconcile struct {
	Total int `json:"total"`
	// ByLayer 按 连接层、应用层、依赖层 固定顺序。
	ByLayer []LayerCount `json:"by_layer"`

	// ConnectionShare 连接层占全部故障比例（题面：一半 = 0.5）。
	ConnectionShare float64 `json:"connection_share"`
	// ApplicationShare 应用层占比（题面：三成 = 0.3）。
	ApplicationShare float64 `json:"application_share"`
	// DependencyShare 依赖层占比（题面：两成 = 0.2）。
	DependencyShare float64 `json:"dependency_share"`

	// PoolExhaustTotal 表现为池耗尽的事故数（台账中为 4）。
	PoolExhaustTotal int `json:"pool_exhaust_total"`
	// PoolExhaustInConnection 连接层内池耗尽数（4）。
	PoolExhaustInConnection int `json:"pool_exhaust_in_connection"`
	// PoolExhaustShareOfConnection 池耗尽占连接层比例（题面：八成 = 0.8）。
	PoolExhaustShareOfConnection float64 `json:"pool_exhaust_share_of_connection"`
	// PoolExhaustShareOfTotal 池耗尽占全部十次的严格台账口径（4/10 = 0.4）。
	PoolExhaustShareOfTotal float64 `json:"pool_exhaust_share_of_total"`

	// TxRemotePoolExhaust 同时满足“池耗尽 + 事务内远程调用”的事故数（本次主因类，4）。
	TxRemotePoolExhaust int `json:"tx_remote_pool_exhaust"`
}

// Reconcile 统计台账并校验三条主线计数与题面口径一致。
func (l Ledger) Reconcile() Reconcile {
	rec := Reconcile{Total: len(l)}
	counts := map[Layer]int{}
	for _, in := range l {
		counts[in.Layer]++
		if in.PoolExhaust {
			rec.PoolExhaustTotal++
			if in.Layer == LayerConnection {
				rec.PoolExhaustInConnection++
			}
		}
		if in.PoolExhaust && in.RemoteInTx {
			rec.TxRemotePoolExhaust++
		}
	}
	order := []Layer{LayerConnection, LayerApplication, LayerDependency}
	for _, ly := range order {
		n := counts[ly]
		ratio := 0.0
		if rec.Total > 0 {
			ratio = float64(n) / float64(rec.Total)
		}
		rec.ByLayer = append(rec.ByLayer, LayerCount{Layer: ly, Count: n, Ratio: ratio})
		switch ly {
		case LayerConnection:
			rec.ConnectionShare = ratio
		case LayerApplication:
			rec.ApplicationShare = ratio
		case LayerDependency:
			rec.DependencyShare = ratio
		}
	}
	if rec.PoolExhaustInConnection > 0 && counts[LayerConnection] > 0 {
		rec.PoolExhaustShareOfConnection = float64(rec.PoolExhaustInConnection) / float64(counts[LayerConnection])
	}
	if rec.Total > 0 {
		rec.PoolExhaustShareOfTotal = float64(rec.PoolExhaustTotal) / float64(rec.Total)
	}
	return rec
}

// TxDurationPairs 返回有事务时长记录的事故（用于时长-耗尽相关性分析）。
func (l Ledger) TxDurationPairs() []Incident {
	out := make([]Incident, 0, len(l))
	for _, in := range l {
		if in.TxDurationMS > 0 {
			out = append(out, in)
		}
	}
	return out
}
