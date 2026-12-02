package freshlab

import "fmt"

// 脚本化事故时间线（虚拟毫秒）：
//
//	t=0      首次查询 SKU-8801，上游真实可售 12 件（版本 v1）；旧工具输出无 fetched_at，
//	         旧缓存把这段原始字符串永久复用。
//	t=300000 （5min）渠道大单把 12 件全部买走，真实可售 0（v2）。
//	t=599000 订单 ORD-A 到达，使用缓存快照。
//	t=600000 （10min，题目锚点）订单 ORD-B 到达——工具给出的仍是 t=0 的十分钟前快照。
const (
	IncidentFetchAtMS  int64 = 0
	IncidentChangeAtMS int64 = 300_000
	IncidentOrderA_MS  int64 = 599_000
	IncidentOrderB_MS  int64 = 600_000
	IncidentStockBefore int64 = 12
	IncidentStockAfter  int64 = 0
	IncidentRefreshLatMS int64 = 150
	IncidentHitLatMS    int64 = 2
)

// IncidentRow 是事故对照中一笔订单在某策略下的完整判定行。
type IncidentRow struct {
	OrderID        string  `json:"order_id" csv:"order_id"`
	TMS            int64   `json:"t_ms" csv:"t_ms"`
	Policy         string  `json:"policy" csv:"policy"`
	TTLMS          int64   `json:"ttl_ms" csv:"ttl_ms"`
	CacheState     string  `json:"cache_state" csv:"cache_state"`
	OutputStamped  bool    `json:"output_stamped" csv:"output_stamped"`
	FetchedAtMS    int64   `json:"fetched_at_ms" csv:"fetched_at_ms"`
	ServedAgeMS    int64   `json:"served_age_ms" csv:"served_age_ms"`
	LatencyMS      int64   `json:"latency_ms" csv:"latency_ms"`
	SnapAvailable  int64   `json:"snap_available" csv:"snap_available"`
	TruthAvailable int64   `json:"truth_available" csv:"truth_available"`
	Decision       string  `json:"decision" csv:"decision"`
	Outcome        string  `json:"outcome" csv:"outcome"`
}

// IncidentPolicyResult 是一个策略在脚本时间线上的对照结果。
type IncidentPolicyResult struct {
	Policy         string         `json:"policy"`
	TTLMS          int64          `json:"ttl_ms"`
	Rows           []IncidentRow  `json:"rows"`
	StaleFailures  int            `json:"stale_failures"` // 按旧快照下单导致的真实失败数
	FalseRejects   int            `json:"false_rejects"`
	CorrectRejects int            `json:"correct_rejects"`
	Successes      int            `json:"successes"`
	MaxServedAgeMS int64          `json:"max_served_age_ms"`
	AlwaysFresh    bool           `json:"always_fresh"` // 所有订单结局都不是 stale_error
	Note           string         `json:"note"`
}

// incidentTruth 脚本世界的真实可售件数（单向耗竭）。
func incidentTruthAt(tMS int64) int64 {
	if tMS < IncidentChangeAtMS {
		return IncidentStockBefore
	}
	return IncidentStockAfter
}

// RunIncident 跑六个策略（legacy + 四组 TTL + always）在同一条脚本时间线上的对照。
func RunIncident() []IncidentPolicyResult {
	type cfg struct {
		policy Policy
		ttl    int64
		label  string
		note   string
	}
	cfgs := []cfg{
		{PolicyLegacy, 0, string(PolicyLegacy), "现状：结果无抓取时刻，首次取回后无限期复用（事故形态）"},
		{PolicyTTL, Catalog()[0].TTLMS(), "ttl_G1_10s", "G1：10s 有效期，远早于 5min 的库存耗尽"},
		{PolicyTTL, Catalog()[1].TTLMS(), "ttl_G2_60s", "G2：60s 有效期"},
		{PolicyTTL, Catalog()[2].TTLMS(), "ttl_G3_300s", "G3：300s=5min，恰好等于耗尽发生时刻量级"},
		{PolicyTTL, Catalog()[3].TTLMS(), "ttl_G4_600s", "G4：600s=10min，题目示例高值/旧配置"},
		{PolicyAlways, 0, string(PolicyAlways), "每次强制刷新：每单都取上游最新值"},
	}

	orders := []struct {
		id string
		t  int64
		q  int64
	}{
		{"ORD-000", IncidentFetchAtMS, 1},
		{"ORD-A-599s", IncidentOrderA_MS, 1},
		{"ORD-B-600s", IncidentOrderB_MS, 1},
	}

	out := make([]IncidentPolicyResult, 0, len(cfgs))
	for _, c := range cfgs {
		res := IncidentPolicyResult{Policy: c.label, TTLMS: c.ttl, Note: c.note}
		var (
			cachedAt  int64 = -1
			cachedAvail int64
		)
		for _, o := range orders {
			fetch := false
			switch c.policy {
			case PolicyAlways:
				fetch = true
			case PolicyLegacy:
				fetch = cachedAt < 0
			case PolicyTTL:
				fetch = cachedAt < 0 || o.t-cachedAt >= c.ttl
			}

			var (
				lat      int64
				state    string
				stamped  bool
				fetched  int64
				snapAv   int64
			)
			if fetch {
				lat = IncidentRefreshLatMS
				fetched = o.t
				snapAv = incidentTruthAt(o.t)
				cachedAt = o.t
				cachedAvail = snapAv
				stamped = c.policy != PolicyLegacy
				switch c.policy {
				case PolicyAlways:
					state = string(StateAlways)
				case PolicyLegacy:
					state = string(StateLegacyPrime)
				default:
					state = string(StateRefresh)
				}
			} else {
				lat = IncidentHitLatMS
				fetched = cachedAt
				snapAv = cachedAvail
				stamped = c.policy != PolicyLegacy
				if c.policy == PolicyLegacy {
					state = string(StateLegacyReuse)
				} else {
					state = string(StateHit)
				}
			}

			td := o.t + lat
			age := o.t - fetched
			if age > res.MaxServedAgeMS {
				res.MaxServedAgeMS = age
			}
			truthAv := incidentTruthAt(td)

			decision := "accept_by_snapshot"
			outcome := OutcomeServedFresh
			if snapAv >= o.q {
				if truthAv >= o.q {
					outcome = "success"
					res.Successes++
				} else {
					outcome = OutcomeStaleError
					res.StaleFailures++
				}
			} else {
				decision = "reject_snapshot_short"
				if truthAv >= o.q {
					outcome = "false_reject"
					res.FalseRejects++
				} else {
					outcome = "correct_reject"
					res.CorrectRejects++
				}
			}

			res.Rows = append(res.Rows, IncidentRow{
				OrderID: o.id, TMS: o.t, Policy: c.label, TTLMS: c.ttl,
				CacheState: state, OutputStamped: stamped, FetchedAtMS: fetched,
				ServedAgeMS: age, LatencyMS: lat, SnapAvailable: snapAv,
				TruthAvailable: truthAv, Decision: decision, Outcome: outcome,
			})
		}
		res.AlwaysFresh = res.StaleFailures == 0
		out = append(out, res)
	}
	return out
}

// IncidentAnchorRow 返回 legacy 策略下 t=600s 那笔事故订单行（测试与报告锚点）。
func IncidentAnchorRow() (IncidentRow, bool) {
	for _, pr := range RunIncident() {
		if pr.Policy == string(PolicyLegacy) {
			for _, r := range pr.Rows {
				if r.OrderID == "ORD-B-600s" {
					return r, true
				}
			}
		}
	}
	return IncidentRow{}, false
}

func (r IncidentRow) String() string {
	return fmt.Sprintf("%s t=%d policy=%s age=%dms snap=%d truth=%d -> %s/%s",
		r.OrderID, r.TMS, r.Policy, r.ServedAgeMS, r.SnapAvailable, r.TruthAvailable, r.Decision, r.Outcome)
}
