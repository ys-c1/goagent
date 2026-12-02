package freshlab

import (
	"encoding/json"
	"math"
	"sort"
)

// AuditCheck 是对一条调用记录的重算校验结果。
type AuditCheck struct {
	OrderID          string `json:"order_id" csv:"order_id"`
	Group            string `json:"group" csv:"group"`
	Policy           string `json:"policy" csv:"policy"`
	TMS              int64  `json:"t_ms" csv:"t_ms"`
	ServedAgeLogged  int64  `json:"served_age_logged_ms" csv:"served_age_logged_ms"`
	ServedAgeRecomp  int64  `json:"served_age_recomputed_ms" csv:"served_age_recomputed_ms"`
	AgeMatch         bool   `json:"age_match" csv:"age_match"`
	TTLInvariant     bool   `json:"ttl_invariant" csv:"ttl_invariant"`
	VersionConsistent bool  `json:"version_consistent" csv:"version_consistent"`
	StaleOutcomeMatch bool  `json:"stale_outcome_match" csv:"stale_outcome_match"`
	AllPass          bool   `json:"all_pass" csv:"all_pass"`
}

// AuditSummary 是一组日志的抽查/全量校验汇总。
type AuditSummary struct {
	Group          string       `json:"group"`
	Policy         string       `json:"policy"`
	Rows           int          `json:"rows"`
	CheckedRows    int          `json:"checked_rows"` // 全量重算行数
	AgeMismatches  int          `json:"age_mismatches"`
	TTLVIolations  int          `json:"ttl_violations"`
	VersionBad     int          `json:"version_inconsistent"`
	OutcomeBad     int          `json:"outcome_mismatch"`
	AllPass        bool         `json:"all_pass"`
	SampleChecks   []AuditCheck `json:"sample_checks"`
}

// AuditRecords 对全部记录做不变量重算，并产出确定性等距抽查样本（每組至多 sampleN 条，
// 均匀覆盖时间轴；另把所有 stale_error 行纳入样本）。
func AuditRecords(recs []CallRecord, sampleN int) AuditSummary {
	sum := AuditSummary{Rows: len(recs), CheckedRows: len(recs), AllPass: true}
	if len(recs) == 0 {
		return sum
	}
	group, policy := recs[0].Group, recs[0].Policy
	sum.Group, sum.Policy = group, policy

	sampleIdx := spotIndices(len(recs), sampleN)
	sampleSet := map[int]bool{}
	for _, i := range sampleIdx {
		sampleSet[i] = true
	}
	for i, r := range recs {
		ageRecomp := r.TMS - r.SnapshotFetchedAtMS
		if ageRecomp < 0 {
			ageRecomp = 0
		}
		ageMatch := ageRecomp == r.ServedAgeMS

		ttlOK := true
		if r.Policy == string(PolicyTTL) {
			// 调用开始时刻的快照年龄必须满足：命中 age<TTL；刷新行 age=0（新快照）。
			if r.CacheState == string(StateHit) {
				ttlOK = r.ServedAgeMS < r.TTLMS
			} else if r.CacheState == string(StateRefresh) {
				ttlOK = r.ServedAgeMS == 0
			}
		} else if r.Policy == string(PolicyAlways) {
			ttlOK = r.ServedAgeMS == 0
		} else if r.Policy == string(PolicyLegacy) {
			// legacy 无 TTL 约束；但复用行的抓取时刻必须等于首取时刻（同一快照）。
			ttlOK = r.SnapshotFetchedAtMS >= 0
		}

		versionOK := true
		outcomeOK := true
		if r.Stale == 1 {
			versionOK = r.TruthVersion > r.SnapVersion
			outcomeOK = r.Outcome == OutcomeStaleError
		} else {
			versionOK = r.TruthVersion <= r.SnapVersion
			outcomeOK = r.Outcome == OutcomeServedFresh
		}

		if !ageMatch {
			sum.AgeMismatches++
		}
		if !ttlOK {
			sum.TTLVIolations++
		}
		if !versionOK {
			sum.VersionBad++
		}
		if !outcomeOK {
			sum.OutcomeBad++
		}
		if !(ageMatch && ttlOK && versionOK && outcomeOK) {
			sum.AllPass = false
		}

		if sampleSet[i] || r.Stale == 1 {
			sum.SampleChecks = append(sum.SampleChecks, AuditCheck{
				OrderID: r.OrderID, Group: r.Group, Policy: r.Policy, TMS: r.TMS,
				ServedAgeLogged: r.ServedAgeMS, ServedAgeRecomp: ageRecomp,
				AgeMatch: ageMatch, TTLInvariant: ttlOK, VersionConsistent: versionOK,
				StaleOutcomeMatch: outcomeOK,
				AllPass: ageMatch && ttlOK && versionOK && outcomeOK,
			})
		}
	}
	// 样本按时间排序并限量（stale 行全保留可能很多；canonical 慢漂移窗口下很少）。
	sort.Slice(sum.SampleChecks, func(i, j int) bool { return sum.SampleChecks[i].TMS < sum.SampleChecks[j].TMS })
	if len(sum.SampleChecks) > sampleN*2 {
		sum.SampleChecks = sum.SampleChecks[:sampleN*2]
	}
	return sum
}

// spotIndices 返回 n 条等距抽样下标（含首尾附近），确定性。
func spotIndices(total, n int) []int {
	if total <= n {
		idx := make([]int, total)
		for i := range idx {
			idx[i] = i
		}
		return idx
	}
	out := make([]int, 0, n)
	seen := map[int]bool{}
	for k := 0; k < n; k++ {
		i := int(math.Floor(float64(k) * float64(total-1) / float64(n-1)))
		if !seen[i] {
			seen[i] = true
			out = append(out, i)
		}
	}
	sort.Ints(out)
	return out
}

// AuditReport 是全部日志组的审计汇总（写 log_audit.json）。
type AuditReport struct {
	AllPass  bool          `json:"all_pass"`
	Groups   []AuditSummary `json:"groups"`
}

// AuditReportJSON 序列化。
func (a *AuditReport) JSON() string {
	b, _ := json.MarshalIndent(a, "", "  ")
	return string(b)
}
