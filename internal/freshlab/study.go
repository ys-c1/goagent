package freshlab

import (
	"math"
	"math/rand"
	"time"
)

// PoolStat 是一个策略组（四个 TTL 组或两个基线）的聚合统计。
type PoolStat struct {
	Kind             string  `json:"kind"` // ttl_group | baseline
	Group            string  `json:"group"`
	Tool             string  `json:"tool"`
	Business         string  `json:"business,omitempty"`
	Tier             string  `json:"tier,omitempty"`
	Policy           string  `json:"policy"`
	TTLMS            int64   `json:"ttl_ms"`
	TTLSec           float64 `json:"ttl_sec"`
	PooledOrders     int     `json:"pooled_orders"`
	PooledErrors     int     `json:"pooled_stale_errors"`
	PooledRefreshes  int     `json:"pooled_upstream_calls"`
	PooledHits       int     `json:"pooled_cache_hits"`
	PooledCostYuan   float64 `json:"pooled_cost_yuan"`
	MeanCostPerWin   float64 `json:"mean_cost_per_window_yuan"`
	ErrorRate        float64 `json:"error_rate"`
	MeanLatMS        float64 `json:"mean_latency_ms"`
	CanonOrders      int     `json:"canon_orders"`
	CanonErrors      int     `json:"canon_stale_errors"`
	CanonP50LatMS    int64   `json:"canon_p50_latency_ms"`
	CanonP95LatMS    int64   `json:"canon_p95_latency_ms"`
	CanonP99LatMS    int64   `json:"canon_p99_latency_ms"`
	MaxAgeMS         int64   `json:"max_served_age_ms"`
	MeanAgeMS        float64 `json:"mean_served_age_ms"`
	ErrPerWinMean    float64 `json:"errors_per_window_mean"`
	ErrPerWinSD      float64 `json:"errors_per_window_sd"`
	OverRange        bool    `json:"over_ttl_range"`
	RateOverEps      bool    `json:"rate_over_eps"`
	DeviationPP      float64 `json:"deviation_vs_eps_pp"`
	RelativeDevPct   float64 `json:"relative_deviation_pct"`
	TTLOverTMaxPct   float64 `json:"ttl_over_tmax_pct"`
	AuditAllPass     bool    `json:"audit_all_pass"`
}

// StudyResult 是一次完整研究的全部可序列化结果。
type StudyResult struct {
	GeneratedAt string             `json:"generated_at"`
	SeedMaster  int64              `json:"seed_master"`
	Replicates  int                `json:"replicates"`
	Config      StudyConfig        `json:"config"`
	Range       TTLRange           `json:"range"`
	AgeCurve    []AgePoint         `json:"age_curve"`
	Sweep       []SweepPoint       `json:"ttl_sweep"`
	Groups      []PoolStat         `json:"groups"`
	Baselines   []PoolStat         `json:"baselines"`
	Incident    []IncidentPolicyResult `json:"incident"`
	Audit       AuditReport        `json:"audit"`
	Ledger      []WindowRow        `json:"window_ledger"`

	// 不序列化：canonical 窗口的逐调用日志，供 output 写 CSV。
	CanonLogs map[string][]CallRecord `json:"-"`
}

// StudyConfig 记录实验的显式参数（报告假设节同源）。
type StudyConfig struct {
	WindowMS      int64   `json:"window_ms"`
	OrderRate     float64 `json:"order_rate_per_s"`
	Kappa         float64 `json:"kappa_per_s"`
	EpsBiz        float64 `json:"eps_biz"`
	Replicates    int     `json:"replicates"`
	SweepRepls    int     `json:"sweep_replicates"`
	ProbeSamples  int     `json:"probe_samples"`
	SKU           string  `json:"sku"`
}

// RunStudy 执行全部实验并返回结果（纯确定性，固定种子）。
func RunStudy(generatedAt string) *StudyResult {
	cfg := StudyConfig{
		WindowMS: WindowMS, OrderRate: OrderRate, Kappa: Kappa, EpsBiz: EpsBiz,
		Replicates: Replicates, SweepRepls: SweepReplicates, ProbeSamples: ProbeSamples, SKU: SKU,
	}
	res := &StudyResult{
		GeneratedAt: generatedAt, SeedMaster: SeedMaster, Replicates: Replicates,
		Config: cfg, Range: DeriveRange(Kappa, EpsBiz),
		AgeCurve: AgeProbeCurve(SeedMaster+7, ProbeSamples, Kappa),
		CanonLogs: map[string][]CallRecord{},
	}

	// 配对复制窗口：同一 r 的流量/事实流被所有策略共用。
	inputs := make([]WindowInput, Replicates)
	for r := 0; r < Replicates; r++ {
		inputs[r] = NewWindowInput(SeedMaster + int64(r)*1009)
	}

	catalog := Catalog()
	audits := make([]AuditSummary, 0, len(catalog)+2)

	// 四组 TTL（四个工具）。
	for _, p := range catalog {
		stat, canon := runPool(p, PolicyTTL, inputs, res)
		stat.Kind = "ttl_group"
		stat.Policy = string(PolicyTTL)
		applyRangeJudgement(&stat, res.Range)
		au := AuditRecords(canon, 12)
		au.Group = p.Group
		au.Policy = string(PolicyTTL)
		stat.AuditAllPass = au.AllPass
		audits = append(audits, au)
		res.Groups = append(res.Groups, stat)
		res.CanonLogs[p.Group] = canon
	}

	// 两个基线：无标记无限复用（事故现状）与每次强制刷新；画像用事故工具 G4。
	base := CanonicalProfile()
	baseCases := []struct {
		group  string
		policy Policy
	}{
		{"BASE-LEGACY", PolicyLegacy},
		{"BASE-ALWAYS", PolicyAlways},
	}
	for _, bc := range baseCases {
		p := base
		p.Group = bc.group
		stat, canon := runPool(p, bc.policy, inputs, res)
		stat.Kind = "baseline"
		stat.Policy = string(bc.policy)
		stat.Tool = base.Tool
		stat.Business = base.Business
		// 基线不参与 TTL 区间判定（TTL=0 / ∞）。
		au := AuditRecords(canon, 12)
		au.Group = bc.group
		au.Policy = string(bc.policy)
		stat.AuditAllPass = au.AllPass
		applyDeviation(&stat, res.Range.EpsBiz)
		audits = append(audits, au)
		res.Baselines = append(res.Baselines, stat)
		res.CanonLogs[bc.group] = canon
	}
	res.Audit = AuditReport{AllPass: allAuditsPass(audits), Groups: audits}

	// TTL 扫描（pooled 全部配对窗口，曲线更平滑；锚点与四组主表同源同种子族）。
	res.Sweep = runSweep(inputs)

	// 脚本化事故对照。
	res.Incident = RunIncident()

	return res
}

// runPool 在 R 个配对窗口上跑同一策略并汇总；r=0 的记录作为 canonical 日志返回。
func runPool(p Profile, policy Policy, inputs []WindowInput, res *StudyResult) (PoolStat, []CallRecord) {
	stat := PoolStat{
		Group: p.Group, Tool: p.Tool, Business: p.Business, Tier: p.Tier,
		Policy: string(policy), TTLMS: p.TTLMS(), TTLSec: p.TTL.Seconds(),
	}
	var (
		latSumAll  int64
		latNAll    int
		ageWeight  float64 // Σ 窗口平均年龄 × N
		errPerWin  []float64
		canon      []CallRecord
	)
	for r, in := range inputs {
		latRng := rand.New(rand.NewSource(SeedMaster + int64(r)*100003 + int64(p.Group[len(p.Group)-1]-'0')*77 + int64(policyIndex(policy))*13))
		keep := r == 0
		wr := RunWindow(in, p, policy, r, latRng, keep)
		res.Ledger = append(res.Ledger, wr.Row)

		stat.PooledOrders += wr.Row.N
		stat.PooledErrors += wr.Row.StaleErrors
		stat.PooledRefreshes += wr.Row.Refreshes
		stat.PooledHits += wr.Row.Hits
		stat.PooledCostYuan += wr.Row.CostYuan
		if wr.Row.MaxAgeMS > stat.MaxAgeMS {
			stat.MaxAgeMS = wr.Row.MaxAgeMS
		}
		for _, l := range wr.LatMS {
			latSumAll += l
		}
		latNAll += len(wr.LatMS)
		ageWeight += wr.Row.MeanAgeMS * float64(wr.Row.N)
		errPerWin = append(errPerWin, float64(wr.Row.StaleErrors))
		if keep {
			canon = wr.Records
			stat.CanonOrders = wr.Row.N
			stat.CanonErrors = wr.Row.StaleErrors
			stat.CanonP50LatMS = QuantileRecords(wr.Records, 0.50)
			stat.CanonP95LatMS = QuantileRecords(wr.Records, 0.95)
			stat.CanonP99LatMS = QuantileRecords(wr.Records, 0.99)
		}
	}
	R := len(inputs)
	stat.MeanLatMS = float64(latSumAll) / float64(max(1, latNAll))
	stat.MeanAgeMS = ageWeight / float64(max(1, stat.PooledOrders))
	stat.MeanCostPerWin = stat.PooledCostYuan / float64(R)
	if stat.PooledOrders > 0 {
		stat.ErrorRate = float64(stat.PooledErrors) / float64(stat.PooledOrders)
	}
	mean := 0.0
	for _, e := range errPerWin {
		mean += e
	}
	mean /= float64(R)
	sd := 0.0
	for _, e := range errPerWin {
		sd += (e - mean) * (e - mean)
	}
	sd /= float64(R) // 总体标准差
	stat.ErrPerWinMean = mean
	stat.ErrPerWinSD = math.Sqrt(sd)
	return stat, canon
}

func policyIndex(p Policy) int {
	switch p {
	case PolicyLegacy:
		return 1
	case PolicyAlways:
		return 2
	default:
		return 3
	}
}

// applyDeviation 计算实测错误率相对业务容忍 ε 的占比偏差（pp 与相对 %）。
func applyDeviation(s *PoolStat, eps float64) {
	s.DeviationPP = (s.ErrorRate - eps) * 100
	s.RelativeDevPct = (s.ErrorRate/eps - 1) * 100
}

// applyRangeJudgement 用反解区间给四组打「超期/越限」标记与占比偏差。
func applyRangeJudgement(s *PoolStat, r TTLRange) {
	s.OverRange = s.TTLSec > r.TMaxErrorSec
	s.RateOverEps = s.ErrorRate > r.EpsBiz
	applyDeviation(s, r.EpsBiz)
	if r.TMaxErrorSec > 0 {
		s.TTLOverTMaxPct = (s.TTLSec/r.TMaxErrorSec - 1) * 100
	}
}

// runSweep 在扫描网格上 pooled 跑 TTL 策略（画像用 G4 经济/延迟）。
func runSweep(inputs []WindowInput) []SweepPoint {
	base := CanonicalProfile()
	out := make([]SweepPoint, 0, len(SweepTTLSec))
	for _, ttlSec := range SweepTTLSec {
		p := base
		p.Group = "SWEEP"
		p.TTL = time.Duration(ttlSec*float64(time.Second)) * time.Duration(1)
		var n, errs, refs int
		for r, in := range inputs {
			latRng := rand.New(rand.NewSource(SeedMaster + int64(r)*100003 + int64(ttlSec*1000) + 5))
			wr := RunWindow(in, p, PolicyTTL, r, latRng, false)
			n += wr.Row.N
			errs += wr.Row.StaleErrors
			refs += wr.Row.Refreshes
		}
		rate := 0.0
		if n > 0 {
			rate = float64(errs) / float64(n)
		}
		out = append(out, SweepPoint{
			TTLSec: ttlSec, PooledN: n, PooledErrors: errs, EmpRate: rate,
			AnalyticRate: PErrAge(Kappa, ttlSec/2), RefreshCalls: refs,
		})
	}
	return out
}

func allAuditsPass(a []AuditSummary) bool {
	for _, x := range a {
		if !x.AllPass {
			return false
		}
	}
	return true
}

// KappaFitFromGroups 用 G3/G4 的 pooled 率与平均年龄拟合 κ（报告里的模型复核）。
func KappaFitFromGroups(gs []PoolStat) map[string]float64 {
	out := map[string]float64{}
	for _, g := range gs {
		if g.Group == "G3" || g.Group == "G4" {
			out[g.Group] = FitKappa(g.ErrorRate, g.MeanAgeMS/1000)
		}
	}
	return out
}
