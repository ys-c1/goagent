package evalcompare

import (
	"fmt"
	"math"
	"math/rand"
)

// ---------------------------------------------------------------- 命题与读数

// SwapReadout 是“只换题集、模型/评分/汇总全不动”的读数。
//
//	旧题集 A 分 mA，新题集 B 分 mB，两套题等长、公共题数为 s、重合比 ρ=s/n。
//
// 命题：mA = ρ·s_shared + (1−ρ)·s_只A，mB = ρ·s_shared + (1−ρ)·s_只B，
// 故 mB − mA = (1−ρ)·Δ，Δ = 只B均分 − 只A均分。
// 模型没动，差值却完全由题集构成决定；ρ 越小，Δ 前面的系数越大。
func SwapReadout(size int, rho float64, seed int64) (mA, mB, delta float64, o Overlap) {
	pool := NewPool(120, seed)
	a, b := PairedPapers(pool, size, rho, seed+10)
	m := Model{Name: "同一个模型", Ability: 0.80}
	r, ag := CanonicalRubric(), CanonicalAggregate()
	mA = Metric(m, a, r, ag)
	mB = Metric(m, b, r, ag)
	delta = Metric(m, Only(b, a), r, ag) - Metric(m, Only(a, b), r, ag)
	o = OverlapOf(a, b)
	return
}

// ---------------------------------------------------------------- 固定题与过拟合

// TuneResult 是一轮调参的读数。
type TuneResult struct {
	Round    int     `json:"round"`
	Public   float64 `json:"public"` // 固定题上选出的最好分（被选择偏差抬高）
	True     float64 `json:"true"`   // 同一配置在从未曝光留出题上的真实分
	Overfit  float64 `json:"overfit"`
	Ability  float64 `json:"ability"`
	Exposure int     `json:"exposure"` // 固定题被评估的轮数（每题相同）
}

// Tune 模拟“固定一份题反复调参”：候选配置的真实质量都差不多（能力挤在
// 一个窄带里，差异小于评分噪声），每轮在固定题上带评分抖动全部评一遍，
// 报告“有史以来最高分”。再把选中的那个配置放到从未曝光的留出题上测真实分。
//
// 期望行为：公开分随轮数按 σ·√(2ln r) 的量级上升，真实分在窄带均值附近
// 不动，过拟合单调扩大——固定题被反复调参后的选择偏差，与模型本身无关。
func Tune(rounds, candidates int, seed int64) []TuneResult {
	pool := NewPool(120, seed)
	fixed := pool.Sample("固定题", 150, OldMix, seed+20, map[string]bool{})
	held := pool.Sample("留出题", 150, OldMix, seed+21, fixed.ids())
	rng := rand.New(rand.NewSource(seed + 22))
	abilities := make([]float64, candidates)
	for i := range abilities {
		// 窄带：0.82~0.88，跨度的真实差约 3pp，小于单次评估噪声。
		abilities[i] = 0.82 + 0.06*float64(i)/float64(maxi(1, candidates-1))
	}
	var out []TuneResult
	best, bestAbility := math.Inf(-1), 0.0
	for r := 1; r <= rounds; r++ {
		bestPub, bestCand := math.Inf(-1), 0.0
		for _, ab := range abilities {
			pub := JitteredMetric(Model{Ability: ab}, fixed, CanonicalRubric(), CanonicalAggregate(), 0.12, rng)
			if pub > bestPub {
				bestPub, bestCand = pub, ab
			}
		}
		if bestPub > best {
			best, bestAbility = bestPub, bestCand
		}
		tr := Metric(Model{Ability: bestAbility}, held, CanonicalRubric(), CanonicalAggregate())
		out = append(out, TuneResult{Round: r, Public: best, True: tr, Overfit: best - tr,
			Ability: bestAbility, Exposure: r})
	}
	return out
}

// ---------------------------------------------------------------- 可比性条件集合

// Group 是四组口径对照的一个单元。
type Group struct {
	Name    string    `json:"name"`
	Paper   Paper     `json:"-"`
	Overlap Overlap   `json:"overlap"`
	Rubric  Rubric    `json:"rubric"`
	Agg     Aggregate `json:"aggregate"`
}

// Cond 是可比性条件在三个口径维度上的判定。
type Cond struct {
	PaperFixed  bool // c1：题集重合度 100%
	RubricFixed bool // c2：评分口径一致
	AggFixed    bool // c3：汇总口径一致
}

// OK 表示三个维度全部一致。
func (c Cond) OK() bool { return c.PaperFixed && c.RubricFixed && c.AggFixed }

// Key 返回不满足的条件标识，便于报告写“缺口在哪个维度”。
func (c Cond) Key() string {
	var parts []string
	if !c.PaperFixed {
		parts = append(parts, "c1题集")
	}
	if !c.RubricFixed {
		parts = append(parts, "c2评分")
	}
	if !c.AggFixed {
		parts = append(parts, "c3汇总")
	}
	if len(parts) == 0 {
		return "无"
	}
	s := parts[0]
	for _, p := range parts[1:] {
		s += " " + p
	}
	return s
}

// Same 用题面哈希判断两套题是否 100% 重合（c1 成立）。
func Same(a, b Paper) bool {
	ha, hb := a.ids(), b.ids()
	if len(ha) != len(hb) {
		return false
	}
	for id := range ha {
		if !hb[id] {
			return false
		}
	}
	return true
}

// CondOf 判定一组相对基准组的三维条件。
func CondOf(g, base Group) Cond {
	return Cond{
		PaperFixed:  Same(g.Paper, base.Paper),
		RubricFixed: g.Rubric.Name == base.Rubric.Name,
		AggFixed:    g.Agg.Name == base.Agg.Name,
	}
}

// CondTrial 是一组相对 A 只动一个维度的对照读数。
type CondTrial struct {
	Name       string  `json:"name"`
	Metric     float64 `json:"metric"`
	DiffA      float64 `json:"diff_vs_a"`
	Cond       string  `json:"cond"`
	Overlap    Overlap `json:"overlap"`
	Compatible bool    `json:"comparable"`
}

// ConditionTrials 让 B/C/D 各自相对 A 只动一个可判定维度：
//
//	A：旧题集 + 严格评分 + micro
//	B：新题集 + 严格评分 + micro（只动 c1）
//	C：旧题集 + 宽松评分 + micro（只动 c2）
//	D：旧题集 + 严格评分 + macro（只动 c3）
//
// 任一组读数都与 A 不可比——这就是“条件数 = 3”的实证。
func ConditionTrials(size int, seed int64) []CondTrial {
	pool := NewPool(120, seed)
	base := pool.Sample("A旧题集", size, OldMix, seed+3, map[string]bool{})
	bPaper := pool.Sample("B新题集", size, NewMix, seed+4, base.ids())
	m := OldModel()
	groups := []Group{
		{"A: 旧题集/严格/micro", base, OverlapOf(base, base), CanonicalRubric(), CanonicalAggregate()},
		{"B: 新题集/严格/micro", bPaper, OverlapOf(base, bPaper), CanonicalRubric(), CanonicalAggregate()},
		{"C: 旧题集/宽松/micro", base, OverlapOf(base, base), LenientRubric(), CanonicalAggregate()},
		{"D: 旧题集/严格/macro", base, OverlapOf(base, base), CanonicalRubric(), MacroAggregate()},
	}
	out := make([]CondTrial, len(groups))
	metrics := make([]float64, len(groups))
	for i, g := range groups {
		metrics[i] = Metric(m, g.Paper, g.Rubric, g.Agg)
	}
	for i, g := range groups {
		c := CondOf(g, groups[0])
		out[i] = CondTrial{
			Name:       g.Name,
			Metric:     metrics[i],
			DiffA:      metrics[i] - metrics[0],
			Cond:       c.Key(),
			Overlap:    g.Overlap,
			Compatible: c.OK(),
		}
	}
	return out
}

// ---------------------------------------------------------------- 四组重合度 + 人工复核

// OverlapCase 是一个重合度组的核算结果。
//
// 口径与真实工单一致：旧指标是旧模型在旧题集 F 上的读数（历史数字，固定不动），
// 新指标是新模型在该组题集上的读数。两组读数之间既可能有模型变化，也可能有
// 题集构成变化；只有公共题上的配对差才是干净的模型估计。
type OverlapCase struct {
	Name       string  `json:"name"`
	Rho        float64 `json:"rho"`   // 实测重合比
	Kappa      float64 `json:"kappa"` // 1/ρ
	OldOnFixed float64 `json:"old_on_fixed"`
	NewOnP     float64 `json:"new_on_p"`
	Reported   float64 `json:"reported_diff"`
	SharedDiff float64 `json:"shared_diff"` // 只在公共题上配对，正确估计
	SharedN    int     `json:"shared_n"`
	ReviewDiff float64 `json:"review_diff"` // 人工复核对公共题的配对差
	ReviewN    int     `json:"review_n"`
	ReviewCI   float64 `json:"review_ci"`   // 95% 半宽
	ReviewRoom int     `json:"review_room"` // 面板中可复核的题数上限
	Cond       string  `json:"cond"`
	Comparable bool    `json:"comparable"`
}

// FourOverlapCases 生成四组题集（ρ=100%/90%/30%/0%），同一旧/新模型、
// 同一严格评分与 micro 汇总，对照同一块人工复核面板（封存于固定题 F）。
//
// 旧指标固定在 F 上，不随组变化；新指标在新题集上。于是除 ρ=1 外，
// 报告差都被题集构成项污染。人工复核只能覆盖“面板∩该组题集”的公共题：
// 重合越低可复核的题越少、配对差的置信区间越宽；ρ=0 组连一道公共题都没有，
// 复核完全失效。
func FourOverlapCases(size, panelPer int, seed int64) ([]OverlapCase, Paper) {
	pool := NewPool(120, seed)
	fixed := pool.Sample("F固定题", size, OldMix, seed+40, map[string]bool{})
	panel := Panel(fixed, panelPer, seed+41)
	mOld, mNew := OldModel(), NewModel()
	r, ag := CanonicalRubric(), CanonicalAggregate()
	base := Group{Name: "F", Paper: fixed, Rubric: r, Agg: ag}
	reviewer := rand.New(rand.NewSource(seed + 42))
	oldOnFixed := Metric(mOld, fixed, r, ag)

	var cases []OverlapCase
	for _, rho := range []float64{1.0, 0.9, 0.3, 0.0} {
		var p Paper
		if math.Abs(rho-1) < 1e-9 {
			p = fixed
		} else {
			sharedN := int(math.Round(rho * float64(size)))
			perm := rand.New(rand.NewSource(seed + 43)).Perm(len(fixed.Items))
			p = Paper{Name: fmt.Sprintf("ρ=%.0f%%", rho*100)}
			for i := 0; i < sharedN; i++ {
				p.Items = append(p.Items, fixed.Items[perm[i]])
			}
			used := map[string]bool{}
			for _, it := range fixed.Items {
				used[it.ID] = true
			}
			fresh := pool.Sample("新题", size-sharedN, NewMix, seed+44+int64(rho*100), used)
			p.Items = append(p.Items, fresh.Items...)
		}
		g := Group{Paper: p, Rubric: r, Agg: ag}
		inter := Intersection(fixed, p)
		oc := OverlapCase{
			Name:       p.Name,
			OldOnFixed: oldOnFixed,
			NewOnP:     Metric(mNew, p, r, ag),
			SharedDiff: pairedDiff(mOld, mNew, inter, r),
			SharedN:    len(inter.Items),
			Cond:       CondOf(g, base).Key(),
		}
		oc.Reported = oc.NewOnP - oc.OldOnFixed
		oc.Rho = OverlapOf(fixed, p).Ratio
		oc.Kappa = 1 / oc.Rho
		oc.Comparable = oc.Cond == "无"
		// 人工复核：只复核“面板 ∩ 该组题集”的公共题。复核员同时看新旧两版
		// 答案并逐题配对判对错，标错率 5% 独立作用（模拟人工判分噪声）。
		sub := Intersection(panel, p)
		oc.ReviewN = len(sub.Items)
		oc.ReviewRoom = len(Intersection(panel, fixed).Items)
		if oc.ReviewN > 0 {
			_, _, diffs := reviewPair(mOld, mNew, sub, r, 0.05, reviewer)
			oc.ReviewDiff = mean(diffs)
			oc.ReviewCI = 1.96 * sampleSD(diffs) / math.Sqrt(float64(len(diffs)))
		} else {
			oc.ReviewDiff = math.NaN()
			oc.ReviewCI = math.NaN()
		}
		cases = append(cases, oc)
	}
	return cases, panel
}

func mean(x []float64) float64 {
	if len(x) == 0 {
		return math.NaN()
	}
	var s float64
	for _, v := range x {
		s += v
	}
	return s / float64(len(x))
}

// pairedDiff 在给定题集上逐题配对求新模型−旧模型的分差（评分口径 r）。
func pairedDiff(mOld, mNew Model, p Paper, r Rubric) float64 {
	if len(p.Items) == 0 {
		return math.NaN()
	}
	var s float64
	for _, it := range p.Items {
		s += r.Pass(mNew, it) - r.Pass(mOld, it)
	}
	return s / float64(len(p.Items))
}

// reviewPair 模拟人工逐题复核：对每道题的旧/新答案分别以 errRate 概率判错，
// 返回复核均分与逐题配对差样本。
func reviewPair(mOld, mNew Model, p Paper, r Rubric, errRate float64, rng *rand.Rand) (revOld, revNew float64, diffs []float64) {
	if len(p.Items) == 0 {
		return math.NaN(), math.NaN(), nil
	}
	for _, it := range p.Items {
		lo := r.Pass(mOld, it)
		ln := r.Pass(mNew, it)
		if rng.Float64() < errRate {
			lo = 1 - lo
		}
		if rng.Float64() < errRate {
			ln = 1 - ln
		}
		revOld += lo
		revNew += ln
		diffs = append(diffs, ln-lo)
	}
	n := float64(len(p.Items))
	return revOld / n, revNew / n, diffs
}

func sampleSD(x []float64) float64 {
	n := float64(len(x))
	if n < 2 {
		return math.NaN()
	}
	var mean float64
	for _, v := range x {
		mean += v
	}
	mean /= n
	var ss float64
	for _, v := range x {
		ss += (v - mean) * (v - mean)
	}
	return math.Sqrt(ss / (n - 1))
}

// ---------------------------------------------------------------- 精度: κ = 1/ρ

// PairedSE 用蒙特卡洛测“配对差估计”的标准误在重合比 ρ 下的膨胀：
// 固定题全量（n 道）配对 vs 只取公共子集（ρn 道）配对。
// 返回两者标准误之比，理论值 1/√ρ。
func PairedSE(size int, rho float64, reps int, seed int64) (seFull, seShared float64) {
	pool := NewPool(120, seed)
	fixed := pool.Sample("F", size, OldMix, seed+50, map[string]bool{})
	mOld, mNew := OldModel(), NewModel()
	r, ag := CanonicalRubric(), CanonicalAggregate()
	_ = ag
	rng := rand.New(rand.NewSource(seed + 51))
	k := int(math.Round(rho * float64(size)))
	perm := rand.New(rand.NewSource(seed + 52)).Perm(len(fixed.Items))

	var fullDiffs, sharedDiffs []float64
	for rep := 0; rep < reps; rep++ {
		var sf, ss float64
		for i, it := range fixed.Items {
			ln := jitterPass(mNew, it, r, rng)
			lo := jitterPass(mOld, it, r, rng)
			sf += ln - lo
			if i < k {
				ss += ln - lo
			}
		}
		fullDiffs = append(fullDiffs, sf/float64(len(fixed.Items)))
		sharedDiffs = append(sharedDiffs, ss/float64(k))
	}
	_ = perm
	return sampleSD(fullDiffs), sampleSD(sharedDiffs)
}

func jitterPass(m Model, it Item, r Rubric, rng *rand.Rand) float64 {
	v := m.Latent(it) + 0.06*rng.NormFloat64()
	if v >= r.Threshold {
		return 1
	}
	return 0
}

// ---------------------------------------------------------------- 分解

// Decomposition 把“报告差”拆成公共题上的模型项与独有题上的题集项。
//
//	raw = newOnB − oldOnA
//	    = ρ·(newOnShared − oldOnShared) + (1−ρ)·(newOnOnlyNew − oldOnOnlyA)
//	      └──────── 可比部分（模型项） ────────┘   └──── 不可比部分（题集项） ────┘
//
// 只有 ρ=100% 时题集项为 0，报告差才完全归因于模型。
type Decomposition struct {
	OldOnA           float64 `json:"old_on_a"`
	NewOnB           float64 `json:"new_on_b"`
	NewOnShared      float64 `json:"new_on_shared"`
	OldOnShared      float64 `json:"old_on_shared"`
	NewOnOnlyNew     float64 `json:"new_on_only_new"`
	OldOnOnlyA       float64 `json:"old_on_only_a"`
	SharedModelDiff  float64 `json:"shared_model_diff"` // 公共题上的新−旧
	OnlyDiff         float64 `json:"only_diff"`         // 独有题上的差（题集构成项的内核）
	RawDiff          float64 `json:"raw_diff"`
	ModelTerm        float64 `json:"model_term"`         // ρ·SharedModelDiff
	DesignTerm       float64 `json:"design_term"`        // (1−ρ)·OnlyDiff
	TruthModelChange float64 `json:"truth_model_change"` // 全题库上的真实模型变化（真实评测不可得）
	Ratio            float64 `json:"ratio"`
	Kappa            float64 `json:"kappa"`
}

// Decompose 计算示例的分解。
func Decompose(size int, rho float64, seed int64) Decomposition {
	pool := NewPool(120, seed)
	a, b := PairedPapers(pool, size, rho, seed+10)
	mOld, mNew := OldModel(), NewModel()
	r, ag := CanonicalRubric(), CanonicalAggregate()
	var d Decomposition
	d.OldOnA = Metric(mOld, a, r, ag)
	d.NewOnB = Metric(mNew, b, r, ag)
	shared := Intersection(a, b)
	onlyNew := Only(b, a)
	onlyA := Only(a, b)
	d.NewOnShared = Metric(mNew, shared, r, ag)
	d.OldOnShared = Metric(mOld, shared, r, ag)
	d.NewOnOnlyNew = Metric(mNew, onlyNew, r, ag)
	d.OldOnOnlyA = Metric(mOld, onlyA, r, ag)
	d.SharedModelDiff = d.NewOnShared - d.OldOnShared
	d.OnlyDiff = d.NewOnOnlyNew - d.OldOnOnlyA
	d.RawDiff = d.NewOnB - d.OldOnA
	o := OverlapOf(a, b)
	d.Ratio = o.Ratio
	d.Kappa = o.Kappa
	d.ModelTerm = o.Ratio * d.SharedModelDiff
	d.DesignTerm = (1 - o.Ratio) * d.OnlyDiff
	// “全题库真值”：在未抽样的完整题库上测新旧模型分差。真实评测里拿不到
	// 这一行——它只用来判定上面的分解是否把方向搞反。
	all := Paper{Items: pool.Items}
	d.TruthModelChange = Metric(mNew, all, r, ag) - Metric(mOld, all, r, ag)
	return d
}

// Intersection 返回两套题的公共题（按题面哈希）。
func Intersection(a, b Paper) Paper {
	hb := map[string]bool{}
	for _, it := range b.Items {
		hb[it.Hash()] = true
	}
	out := Paper{Name: "A∩B"}
	for _, it := range a.Items {
		if hb[it.Hash()] {
			out.Items = append(out.Items, it)
		}
	}
	return out
}

// Pair 是候选的 (旧模型能力, 新模型能力) 组合。
type Pair struct {
	M1, M2   float64
	OldA     float64
	NewB     float64
	ModelChg float64
}

// TaintBand 返回“报告差被题集项抬到至少 threshold 的 ρ 区间”与两端读数。
func TaintBand(size int, threshold float64, seed int64) (lo, hi, diffLo, diffHi float64, ok bool) {
	for r := 0.01; r <= 1.0+1e-9; r += 0.01 {
		_, _, delta, o := SwapReadout(size, r, seed)
		d := (1 - o.Ratio) * delta
		if math.Abs(d) >= threshold {
			if !ok {
				lo, diffLo, ok = o.Ratio, d, true
			}
			hi, diffHi = o.Ratio, d
		}
	}
	return
}

// SearchRegion 在能力网格上找“旧题集 80 出头、新题集 70 出头”的组合，
// 按真实变化绝对值升序返回。最靠前者即“指标从八成掉到七成、模型几乎没变”。
func SearchRegion(size int, rho float64, seed int64) []Pair {
	pool := NewPool(120, seed)
	a, b := PairedPapers(pool, size, rho, seed+10)
	r, ag := CanonicalRubric(), CanonicalAggregate()
	var pairs []Pair
	for m1 := 0.60; m1 <= 0.95+1e-9; m1 += 0.005 {
		for m2 := 0.60; m2 <= 0.95+1e-9; m2 += 0.005 {
			oldA := Metric(Model{Ability: m1}, a, r, ag)
			newB := Metric(Model{Ability: m2}, b, r, ag)
			if oldA >= 0.80 && oldA < 0.85 && newB >= 0.70 && newB < 0.75 {
				chg := Metric(Model{Ability: m2}, a, r, ag) - oldA
				pairs = append(pairs, Pair{M1: round3(m1), M2: round3(m2), OldA: oldA, NewB: newB, ModelChg: chg})
			}
		}
	}
	sortByAbsChange(pairs)
	return pairs
}

func sortByAbsChange(p []Pair) {
	for i := 1; i < len(p); i++ {
		for j := i; j > 0 && math.Abs(p[j].ModelChg) < math.Abs(p[j-1].ModelChg); j-- {
			p[j], p[j-1] = p[j-1], p[j]
		}
	}
}

func round3(x float64) float64 { return math.Round(x*1000) / 1000 }

func maxi(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// taintThreshold 是“题集项足以击穿”的报告差量级：3pp，约为一次 A/B 读数
// 能讲清的最小差异（人工复核 CI 通常就有这个量级的一半）。
const taintThreshold = 0.03

// Report 汇总一次完整核算，供 CLI 与文档引用同一组数字。
type Report struct {
	Size    int              `json:"size"`
	Seed    int64            `json:"seed"`
	Swaps   []SwapReadoutRow `json:"swaps"`
	Quartet []CondTrial      `json:"quartet"`
	Decomp  []DecompRow      `json:"decomp"`
	Overlap []OverlapCase    `json:"four_overlap"`
	SE      []SERow          `json:"paired_se"`
	Tune    []TuneResult     `json:"tune"`
	Search  []Pair           `json:"search_region"`
	Sweep   []SweepRow       `json:"same_model_swap_sweep"`
	TaintLo float64          `json:"taint_lo_rho"`
	TaintHi float64          `json:"taint_hi_rho"`
	TaintTh float64          `json:"taint_threshold"`
	TaintOK bool             `json:"taint_ok"`
}

// DecompRow 是表 3 的一行（map[float64] 不能直接 JSON 化，所以用切片）。
type DecompRow struct {
	Rho   float64       `json:"rho"`
	ByRho Decomposition `json:"decomposition"`
}

// SwapReadoutRow 是表 1 的一行。
type SwapReadoutRow struct {
	Rho       float64 `json:"rho"`
	Shared    int     `json:"shared"`
	Kappa     float64 `json:"kappa"`
	OnlyA     int     `json:"only_a_n"`
	OnlyB     int     `json:"only_b_n"`
	OldScore  float64 `json:"old_score"`
	NewScore  float64 `json:"new_score"`
	Diff      float64 `json:"diff"`
	Delta     float64 `json:"delta"`
	Predicted float64 `json:"predicted_diff"`
	Loss      float64 `json:"loss"`
}

// SERow 是表 5 的一行。
type SERow struct {
	Rho      float64 `json:"rho"`
	SEFull   float64 `json:"se_full"`
	SEShared float64 `json:"se_shared"`
	Ratio    float64 `json:"ratio"`
	Theory   float64 `json:"theory_1_over_sqrt_rho"`
}

// Run 跑完整核算。所有报告的“差值”都是原始值（非绝对值）。
func Run(size, panelPer int, seed int64) Report {
	rep := Report{Size: size, Seed: seed}
	for _, rho := range []float64{1.0, 0.9, 0.3, 0.0} {
		old, new, delta, o := SwapReadout(size, rho, seed)
		rep.Swaps = append(rep.Swaps, SwapReadoutRow{
			Rho: o.Ratio, Shared: o.Shared, Kappa: o.Kappa,
			OnlyA: o.OnlyA, OnlyB: o.OnlyB, OldScore: old, NewScore: new,
			Diff: new - old, Delta: delta, Predicted: (1 - o.Ratio) * delta,
			Loss: math.Abs((1 - o.Ratio) * delta),
		})
	}
	rep.Quartet = ConditionTrials(size, seed)
	for _, rho := range []float64{0.30, 0.90} {
		rep.Decomp = append(rep.Decomp, DecompRow{Rho: rho, ByRho: Decompose(size, rho, seed)})
	}
	rep.Overlap, _ = FourOverlapCases(size, panelPer, seed)
	for _, rho := range []float64{0.90, 0.30} {
		seFull, seShared := PairedSE(size, rho, 400, seed+100)
		rep.SE = append(rep.SE, SERow{Rho: rho, SEFull: seFull, SEShared: seShared,
			Ratio: seShared / seFull, Theory: 1 / math.Sqrt(rho)})
	}
	rep.Tune = Tune(20, 61, seed+200)
	rep.Search = SearchRegion(size, 0.30, seed)
	for _, rho := range []float64{1.0, 0.9, 0.3, 0.0} {
		rep.Sweep = append(rep.Sweep, SwapSweep(size, rho, 12, seed))
	}
	rep.TaintLo, rep.TaintHi, _, _, rep.TaintOK = TaintBand(size, taintThreshold, seed)
	rep.TaintTh = taintThreshold
	return rep
}

// SweepRow 是同一重合比下跨种子的“只换题集”读数分布。
type SweepRow struct {
	Rho      float64 `json:"rho"`
	Kappa    float64 `json:"kappa"`
	Seeds    int     `json:"seeds"`
	MeanAbs  float64 `json:"mean_abs_diff"`
	MinDiff  float64 `json:"min_diff"`
	MaxDiff  float64 `json:"max_diff"`
	SignFlip int     `json:"sign_flip_seeds"` // 差值为正（新题集反而更高）的种子数
}

// SwapSweep 在多个种子下重复“同一模型换题”，给出差值分布。
// 单个种子的差值可正可负；随 ρ 下降，|差| 的均值单调放大，这是可比性崩塌的直接证据。
func SwapSweep(size int, rho float64, seeds int, seed0 int64) SweepRow {
	row := SweepRow{Rho: rho, Kappa: 1 / rho, Seeds: seeds}
	row.MinDiff = math.Inf(1)
	row.MaxDiff = math.Inf(-1)
	var sum float64
	for i := 0; i < seeds; i++ {
		mA, mB, _, _ := SwapReadout(size, rho, seed0+int64(i)*17)
		d := mB - mA
		sum += math.Abs(d)
		if d < row.MinDiff {
			row.MinDiff = d
		}
		if d > row.MaxDiff {
			row.MaxDiff = d
		}
		if d > 0 {
			row.SignFlip++
		}
	}
	row.MeanAbs = sum / float64(seeds)
	return row
}
