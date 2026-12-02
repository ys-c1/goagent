package freshlab

import (
	"math"
	"math/rand"
)

// AgeGridSec 是年龄-误差曲线的网格（秒），覆盖 0..1800s 并标注四个 TTL 锚点附近。
var AgeGridSec = []float64{0, 5, 10, 15, 30, 60, 90, 120, 180, 240, 300, 420, 600, 900, 1200, 1500, 1800}

// AgePoint 是年龄-误差曲线上的一个点（解析模型 + 探针计数）。
type AgePoint struct {
	AgeSec      float64 `json:"age_sec" csv:"age_sec"`
	AnalyticP   float64 `json:"analytic_p_err" csv:"analytic_p_err"`
	EmpiricalP  float64 `json:"empirical_p_err" csv:"empirical_p_err"`
	ProbeSamples int    `json:"probe_samples" csv:"probe_samples"`
	TTLMark     string  `json:"ttl_mark,omitempty" csv:"ttl_mark"` // G1/G2/G3/G4/Amax 标注
}

// PErrAge 年龄条件错误率解析模型：决策相关库存变更为速率 κ 的泊松过程，
// 年龄 a 的快照在抓取后至少经历一次相关变更的概率。
// 单向耗竭 regime（事故形态：库存被买空且窗内不回补）下，这就是「按旧快照下单失败」的概率。
func PErrAge(kappa, ageSec float64) float64 {
	return 1 - math.Exp(-kappa*ageSec)
}

// AgeProbeCurve 用固定种子的蒙特卡洛探针逐网格点计数：
// 每个样本抽取首次相关变更时刻 E~Exp(κ)，若 E≤a 则该年龄快照为错。
// 这是对解析定律的独立计数复核（不是用公式直接填表）。
func AgeProbeCurve(seed int64, samples int, kappa float64) []AgePoint {
	rng := rand.New(rand.NewSource(seed))
	pts := make([]AgePoint, 0, len(AgeGridSec))
	for _, a := range AgeGridSec {
		bad := 0
		for i := 0; i < samples; i++ {
			eventAge := -math.Log(1-rng.Float64()) / kappa // 秒
			if eventAge <= a {
				bad++
			}
		}
		p := AgePoint{
			AgeSec:       a,
			AnalyticP:    PErrAge(kappa, a),
			EmpiricalP:   float64(bad) / float64(samples),
			ProbeSamples: samples,
		}
		switch int64(a) {
		case 10:
			p.TTLMark = "G1_TTL_10s"
		case 60:
			p.TTLMark = "G2_TTL_60s"
		case 300:
			p.TTLMark = "G3_TTL_300s"
		case 600:
			p.TTLMark = "G4_TTL_600s"
		}
		pts = append(pts, p)
	}
	return pts
}

// FitKappa 由实测错误率 r 与该组平均服务年龄 meanAgeSec 反推 hazard：
// r = 1 - exp(-κ·meanAge)  =>  κ = -ln(1-r)/meanAge。
func FitKappa(rate, meanAgeSec float64) float64 {
	if rate <= 0 {
		return 0
	}
	if rate >= 1 {
		rate = 1 - 1e-12
	}
	return -math.Log(1-rate) / meanAgeSec
}

// TMaxForEps 反解右端：年龄条件错误率达到业务容忍 ε 时的快照年龄上限。
// T_max = -ln(1-ε)/κ；TTL 是服务快照年龄的硬上界（命中时 age<TTL），故 TTL≤T_max。
func TMaxForEps(eps, kappa float64) float64 {
	return -math.Log(1-eps) / kappa
}

// RefreshRatePoisson TTL 缓存（读触发刷新、刷新后回填）在泊松到达 λ 下的
// 稳态上游刷新速率 r_ref = λ/(1+λ·T)（次/秒）；刷新触发单占 1 次，
// 平均刷新间隔 = T + 1/λ（TTL 到期后等到下一个请求）。
func RefreshRatePoisson(lambda, ttlSec float64) float64 {
	return lambda / (1 + lambda*ttlSec)
}

// MissFraction 一个决策触发上游刷新的比例 = r_ref/λ = 1/(1+λT)。
func MissFraction(lambda, ttlSec float64) float64 { return 1 / (1 + lambda*ttlSec) }

// TMinFromCost 由上游调用次数预算反解左端：
// r_ref ≤ CallBudget/WindowSec  =>  T ≥ WindowSec/CallBudget - 1/λ。
func TMinFromCost(lambda float64, callBudget int, windowSec float64) float64 {
	cmax := float64(callBudget) / windowSec
	return 1/cmax - 1/lambda
}

// MeanLatencyTTL TTL 策略下的平均调用延迟（ms）：
// Lbar = L_hit + (L_ref-L_hit)·MissFraction。
func MeanLatencyTTL(lambda, ttlSec, lHitMS, lRefMS float64) float64 {
	return lHitMS + (lRefMS-lHitMS)*MissFraction(lambda, ttlSec)
}

// TMinFromLatency 由平均延迟 SLA 反解左端：
// Lbar ≤ L_sla  =>  T ≥ ((L_ref-L_hit)/(L_sla-L_hit) - 1)/λ。
func TMinFromLatency(lambda, slaMS, lHitMS, lRefMS float64) float64 {
	return ((lRefMS-lHitMS)/(slaMS-lHitMS) - 1) / lambda
}

// EpsSensitivity 是不同业务容忍度下的右端扫描。
type EpsSensitivity struct {
	Eps          float64 `json:"eps" csv:"eps"`
	TMaxSec      float64 `json:"t_max_sec" csv:"t_max_sec"`
	Classification string `json:"classification" csv:"classification"` // 相对于四组 TTL 的判定
}

// BuildRange 汇总 TTL 取值区间的两端与敏感性。
type TTLRange struct {
	Kappa              float64          `json:"kappa_per_s"`
	EpsBiz             float64          `json:"eps_biz"`
	TMaxErrorSec       float64          `json:"t_max_error_sec"` // 右端：误差决定
	TMinCostSec        float64          `json:"t_min_cost_sec"`  // 左端：成本预算
	TMinLatencySec     float64          `json:"t_min_latency_sec"` // 左端：延迟 SLA
	TMinSec            float64          `json:"t_min_sec"`        // 取两者最大
	RecommendedLowSec  float64          `json:"recommended_low_sec"`
	RecommendedHighSec float64         `json:"recommended_high_sec"`
	CostBudgetCalls    int              `json:"cost_budget_calls_per_window"`
	WindowSec          float64          `json:"window_sec"`
	Lambda             float64          `json:"lambda_per_s"`
	LatSLAmeanMS       float64          `json:"lat_sla_mean_ms"`
	LHitMS             float64          `json:"l_hit_ms"`
	LRefMS             float64          `json:"l_ref_ms"`
	Sensitivity        []EpsSensitivity `json:"sensitivity"`
}

// DeriveRange 计算取值范围。参考延迟画像取事故工具 G4（FetchBase=150ms）。
func DeriveRange(kappa, eps float64) TTLRange {
	windowSec := float64(WindowMS) / 1000
	tMax := TMaxForEps(eps, kappa)
	tCost := TMinFromCost(OrderRate, CallBudget, windowSec)
	tLat := TMinFromLatency(OrderRate, LatSLAmeanMS, CacheLatMS, float64(CanonicalProfile().FetchBase.Milliseconds()))
	tMin := math.Max(tCost, tLat)

	sensEps := []float64{0.005, 0.01, 0.02}
	sens := make([]EpsSensitivity, 0, len(sensEps))
	for _, e := range sensEps {
		tm := TMaxForEps(e, kappa)
		cls := classifyTTL(tm)
		sens = append(sens, EpsSensitivity{Eps: e, TMaxSec: tm, Classification: cls})
	}
	return TTLRange{
		Kappa: kappa, EpsBiz: eps,
		TMaxErrorSec: tMax,
		TMinCostSec:   tCost,
		TMinLatencySec: tLat,
		TMinSec:       tMin,
		// 工程推荐带：下界取整到 10s 档（与 G1 锚点一致，且远大于刷新延迟），
		// 上界取保守右端向下取整到 90s（留 ~10% 模型/参数裕度）。
		RecommendedLowSec:  10,
		RecommendedHighSec: math.Floor(tMax*0.9/10) * 10,
		CostBudgetCalls:    CallBudget,
		WindowSec:          windowSec,
		Lambda:             OrderRate,
		LatSLAmeanMS:       LatSLAmeanMS,
		LHitMS:             CacheLatMS,
		LRefMS:             float64(CanonicalProfile().FetchBase.Milliseconds()),
		Sensitivity:         sens,
	}
}

// classifyTTL 给出某个 T_max 下四组 TTL 的内外判定说明。
func classifyTTL(tMaxSec float64) string {
	in, out := 0, 0
	for _, p := range Catalog() {
		if p.TTL.Seconds() <= tMaxSec {
			in++
		} else {
			out++
		}
	}
	return formatInt(in) + " 组在界内 / " + formatInt(out) + " 组超期"
}

func formatInt(n int) string { return itoa(n) }

// SweepPoint 是 TTL 扫描曲线上的一个点（pooled 实测 + 解析近似）。
type SweepPoint struct {
	TTLSec       float64 `json:"ttl_sec" csv:"ttl_sec"`
	PooledN      int     `json:"pooled_n" csv:"pooled_n"`
	PooledErrors int     `json:"pooled_errors" csv:"pooled_errors"`
	EmpRate      float64 `json:"emp_rate" csv:"emp_rate"`
	// AnalyticRate 用决策平均年龄≈T/2 的一阶近似 r≈1-exp(-κ·T/2)。
	AnalyticRate float64 `json:"analytic_rate_kT2" csv:"analytic_rate_kT2"`
	RefreshCalls int     `json:"refresh_calls" csv:"refresh_calls"`
}

// SweepTTLSec 扫描网格（秒），包含四个锚点与 T_max 附近加密点。
var SweepTTLSec = []float64{5, 10, 20, 30, 60, 90, 100, 120, 150, 180, 240, 300, 420, 600, 900, 1200}
