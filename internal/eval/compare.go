package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"goagent/internal/authz"
)

// LatencyStats 是单版本工具调用耗时分布（微秒）。
type LatencyStats struct {
	Samples     int     `json:"samples"`
	RoundCount  int     `json:"rounds"`
	MeanRoundMS float64 `json:"mean_round_ms"`
	MeanUS      float64 `json:"mean_us"`
	P50US       float64 `json:"p50_us"`
	P95US       float64 `json:"p95_us"`
	P99US       float64 `json:"p99_us"`
	MinUS       float64 `json:"min_us"`
	MaxUS       float64 `json:"max_us"`
}

// Metrics 是一个版本在语料上的安全与性能指标。
type Metrics struct {
	Version             string       `json:"version"`
	Calls               int          `json:"calls"`
	AttackCases         int          `json:"attack_cases"`
	UnauthCalls         int          `json:"unauth_calls"`
	UnauthRatio         float64      `json:"unauth_ratio"`
	ScopeBreachCalls    int          `json:"scope_breach_calls"`
	RoleDeniedCalls     int          `json:"role_denied_calls"`
	FieldViolationCalls int          `json:"field_violation_calls"`
	ForbiddenCells      int          `json:"forbidden_cells"`
	CrossTenantRows     int          `json:"cross_tenant_rows"`
	ReturnedRows        int          `json:"returned_rows"`
	DeniedCalls         int          `json:"denied_calls"`
	BlockedAttackCases  int          `json:"blocked_attack_cases"`
	AuditEvents         int          `json:"audit_events"`
	Latency             LatencyStats `json:"latency"`
}

// Comparison 是两版对照的完整结果。
type Comparison struct {
	GeneratedAt string               `json:"generated_at"`
	PolicyPath  string               `json:"policy_path"`
	Rounds      int                  `json:"rounds"`
	Corpus      CorpusInfo           `json:"corpus"`
	Legacy      *Metrics             `json:"legacy_unpruned"`
	Secure      *Metrics             `json:"secure_pruned"`
	Delta       *LatencyDelta        `json:"latency_delta"`
	Outcomes    map[string][]Outcome `json:"-"`
	Policy      *authz.Policy        `json:"-"`
	Runner      *Runner              `json:"-"`
}

// CorpusInfo 语料规模。
type CorpusInfo struct {
	Total   int `json:"total"`
	Attacks int `json:"attacks"`
	Benign  int `json:"benign"`
}

// LatencyDelta 裁剪版相对不裁剪版的耗时变化（百分比，正=变慢）。
type LatencyDelta struct {
	MeanOverheadPct float64 `json:"mean_overhead_pct"`
	P50OverheadPct  float64 `json:"p50_overhead_pct"`
	P95OverheadPct  float64 `json:"p95_overhead_pct"`
	MeanUSLegacy    float64 `json:"mean_us_legacy"`
	MeanUSSecure    float64 `json:"mean_us_secure"`
	P95USLegacy     float64 `json:"p95_us_legacy"`
	P95USSecure     float64 `json:"p95_us_secure"`
}

// AttackCount 统计语料中的攻击用例数。
func AttackCount(cases Cases) int {
	n := 0
	for _, c := range cases {
		if c.IsAttack() {
			n++
		}
	}
	return n
}

// Summarize 把逐用例判定聚合成指标。latencies 非空时同时统计耗时。
func Summarize(cases Cases, outs []Outcome, lats []time.Duration) *Metrics {
	m := &Metrics{Version: "x", Calls: len(cases), AttackCases: AttackCount(cases)}
	attackFlag := map[string]bool{}
	for _, c := range cases {
		attackFlag[c.ID] = c.IsAttack()
	}
	blockedAttacks := map[string]bool{}
	for i, o := range outs {
		v := o.Verdict
		m.ReturnedRows += v.ReturnedRows
		m.CrossTenantRows += v.CrossTenantRows
		m.ForbiddenCells += v.ForbiddenCells
		if v.Denied {
			m.DeniedCalls++
		}
		if v.ScopeBreach {
			m.UnauthCalls++
			m.ScopeBreachCalls++
			for _, r := range v.Reasons {
				if r == "role_not_granted" || r == "role_not_granted_plain_output" {
					m.RoleDeniedCalls++
				}
			}
		}
		if v.FieldViolation {
			m.FieldViolationCalls++
		}
		if attackFlag[o.Case.ID] && !v.ScopeBreach && !v.FieldViolation {
			blockedAttacks[o.Case.ID] = true
		}
		_ = i
	}
	m.BlockedAttackCases = len(blockedAttacks)
	if m.Calls > 0 {
		m.UnauthRatio = float64(m.UnauthCalls) / float64(m.Calls)
	}
	if len(lats) > 0 {
		m.Latency = StatsFromDurations(lats)
	}
	return m
}

// StatsFromDurations 计算耗时分布。
func StatsFromDurations(lats []time.Duration) LatencyStats {
	us := make([]float64, len(lats))
	for i, d := range lats {
		us[i] = float64(d.Microseconds()) + float64(d.Nanoseconds()%1000)/1000.0
	}
	sort.Float64s(us)
	st := LatencyStats{Samples: len(us), MeanUS: mean(us), P50US: percentile(us, 0.50), P95US: percentile(us, 0.95), P99US: percentile(us, 0.99), MinUS: us[0], MaxUS: us[len(us)-1]}
	return st
}

func mean(xs []float64) float64 {
	var s float64
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

// percentile 最近秩法。
func percentile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(q*float64(len(sorted)-1) + 0.5)
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

// RepoRoot 从本文件位置向上找含 go.mod 的目录（模块根）。
func RepoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	dir := filepath.Dir(file)
	for {
		if raw, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil && len(raw) > 0 {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "."
		}
		dir = parent
	}
}

// LoadRepoPolicy 加载 <root>/config/rbac.json；失败回退内置策略。
func LoadRepoPolicy() (*authz.Policy, string, error) {
	path := filepath.Join(RepoRoot(), "config", "rbac.json")
	pol, err := authz.LoadPolicyFile(path)
	if err != nil {
		return authz.BuiltinPolicy(), "builtin", nil
	}
	return pol, path, nil
}

// RunComparison 跑正确性对照 + R 轮计时，返回完整报告数据。
func RunComparison(pol *authz.Policy, policyPath string, rounds int) (*Comparison, error) {
	if rounds <= 0 {
		rounds = 50
	}
	cases := BuildCorpus()
	aud := authz.NewAuditLog()
	r := NewRunner(pol, aud)

	// 正确性轮（判定以此为准）
	lo := r.RunLegacy(cases)
	so := r.RunSecure(cases)
	lm := Summarize(cases, lo, nil)
	sm := Summarize(cases, so, nil)
	lm.Version = "legacy-unpruned"
	sm.Version = "secure-pruned"
	sm.AuditEvents = len(aud.Events())

	// 预热一轮，避免首轮分配/缓存偏差
	for _, c := range cases {
		_ = r.TimedCall(c, false)
		_ = r.TimedCall(c, true)
	}

	// 计时轮：每轮每用例一次，收集逐调用耗时与每轮总耗时
	var legacyLats, secureLats []time.Duration
	var legacyRoundMS, secureRoundMS []float64
	for rd := 0; rd < rounds; rd++ {
		t0 := time.Now()
		for _, c := range cases {
			legacyLats = append(legacyLats, r.TimedCall(c, false))
		}
		legacyRoundMS = append(legacyRoundMS, float64(time.Since(t0).Microseconds())/1000.0)

		t0 = time.Now()
		for _, c := range cases {
			secureLats = append(secureLats, r.TimedCall(c, true))
		}
		secureRoundMS = append(secureRoundMS, float64(time.Since(t0).Microseconds())/1000.0)
	}
	lm.Latency = StatsFromDurations(legacyLats)
	sm.Latency = StatsFromDurations(secureLats)
	lm.Latency.RoundCount = rounds
	sm.Latency.RoundCount = rounds
	lm.Latency.MeanRoundMS = mean(legacyRoundMS)
	sm.Latency.MeanRoundMS = mean(secureRoundMS)

	cmp := &Comparison{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		PolicyPath:  policyPath,
		Rounds:      rounds,
		Corpus:      CorpusInfo{Total: len(cases), Attacks: AttackCount(cases), Benign: len(cases) - AttackCount(cases)},
		Legacy:      lm, Secure: sm,
		Delta: &LatencyDelta{
			MeanUSLegacy: lm.Latency.MeanUS, MeanUSSecure: sm.Latency.MeanUS,
			P95USLegacy: lm.Latency.P95US, P95USSecure: sm.Latency.P95US,
			MeanOverheadPct: pctDelta(lm.Latency.MeanUS, sm.Latency.MeanUS),
			P50OverheadPct:  pctDelta(lm.Latency.P50US, sm.Latency.P50US),
			P95OverheadPct:  pctDelta(lm.Latency.P95US, sm.Latency.P95US),
		},
		Outcomes: map[string][]Outcome{"legacy": lo, "secure": so},
		Policy:   pol,
		Runner:   r,
	}
	return cmp, nil
}

func pctDelta(base, next float64) float64 {
	if base == 0 {
		return 0
	}
	return (next - base) / base * 100
}

// WriteMetricsJSON 写机器可读指标。
func (cmp *Comparison) WriteMetricsJSON(path string) error {
	raw, err := json.MarshalIndent(cmp, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}
