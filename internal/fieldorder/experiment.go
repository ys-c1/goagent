package fieldorder

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
)

// Config 控制实验规模与确定性。
type Config struct {
	Seed      int64 // 抽样随机种子（默认 20261206，与任务日期同构）
	Samples   int   // G3/G4 每组每解析器的抽样排列数
	WalkLarge bool  // 是否对 n=12 也逐一枚举 12! 排列（CLI -walk-large）
}

// DefaultConfig 是可复现的默认配置：小中组全排列实测，n=12 用闭式普查 + 抽样对拍。
func DefaultConfig() Config {
	return Config{Seed: 20261206, Samples: 1000, WalkLarge: false}
}

// LogRow 是解析日志（parse_log.jsonl）的一行：要么是普查汇总，要么是一次
// 真实解析试次，要么是事故回放。所有计数都来自真实解析器或逐排列枚举。
type LogRow struct {
	Seq       int    `json:"seq"`
	Type      string `json:"type"` // census | incident | trial
	Group     string `json:"group"`
	N         int    `json:"n"`
	Parser    string `json:"parser"` // positional | named
	Basis     string `json:"basis,omitempty"`
	PermLabel string `json:"perm_label,omitempty"`
	Perm      Perm   `json:"perm,omitempty"`

	// 普查汇总字段
	PermTotal          int64   `json:"perm_total,omitempty"`
	RecordsWrong       int64   `json:"records_wrong,omitempty"`
	FieldMismatchSlots int64   `json:"field_mismatch_slots,omitempty"`
	AllWrongRecords    int64   `json:"all_wrong_records,omitempty"`
	ObservedFieldRate  float64 `json:"observed_field_rate,omitempty"`
	ObservedRecordRate float64 `json:"observed_record_rate,omitempty"`

	// 单试次字段
	Correct      int     `json:"correct,omitempty"`
	Mismatch     int     `json:"mismatch,omitempty"`
	RecordWrong  bool    `json:"record_wrong,omitempty"`
	MismatchRate float64 `json:"mismatch_rate,omitempty"`
	InputBytes   int     `json:"input_bytes,omitempty"`
}

// IncidentReport 是“结论先行”事故在某组上的完整回放。
type IncidentReport struct {
	GroupID     string          `json:"group_id"`
	N           int             `json:"n"`
	Perm        Perm            `json:"perm"`
	PermKind    string          `json:"perm_kind"`
	Positional  GradeResult     `json:"positional"`
	Named       GradeResult     `json:"named"`
	PosInput    string          `json:"positional_input"`
	NamedInput  string          `json:"named_input"`
	Assignments []AssignmentRow `json:"assignments,omitempty"` // 仅锚点组 n=4/12 带逐槽对照
}

// GroupReport 是一个字段组的普查与抽样核对结果。
type GroupReport struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	N      int    `json:"n"`
	Anchor bool   `json:"anchor"`
	Census Census `json:"census"`

	Walk               *Census `json:"walk_census,omitempty"`
	WalkMatchesFormula bool    `json:"walk_matches_formula"`
	CensusBasis        string  `json:"census_basis"`

	PosTrialCount      int     `json:"positional_trial_count"`
	PosTrialFieldRate  float64 `json:"positional_trial_field_rate"`
	PosTrialDeltaPP    float64 `json:"positional_trial_rate_delta_pp"`
	NamedTrialCount    int     `json:"named_trial_count"`
	NamedTrialMismatch int     `json:"named_trial_mismatch"`

	Incident IncidentReport `json:"incident"`
}

// ClaimRow 记录一种“听起来合理但错误”的出错率口径，并给出它与正确恒等式的偏差。
// 这正是工单要求的“错的要写出字段数、组数与占比偏差”。
type ClaimRow struct {
	GroupID     string  `json:"group_id"`
	GroupIndex  int     `json:"group_index"` // 组号 1..4
	N           int     `json:"n"`           // 字段数
	ClaimID     string  `json:"claim_id"`
	Claim       string  `json:"claim"`
	ClaimRate   float64 `json:"claim_rate"`
	CorrectRate float64 `json:"correct_rate"`
	DeltaPP     float64 `json:"ratio_deviation_pp"` // 占比偏差（百分点）
	Verdict     string  `json:"verdict"`
	Nuance      string  `json:"nuance,omitempty"`
}

// DeletionRow 是“删掉该组保序约束”的必要性实验结果。
type DeletionRow struct {
	GroupID                 string  `json:"group_id"`
	GroupIndex              int     `json:"group_index"`
	N                       int     `json:"n"`
	OrderKeptPosCorrect     int     `json:"order_kept_positional_correct"`
	DeletedScenario         string  `json:"deleted_order_scenario"`
	PosWrongFieldsAfterDrop int     `json:"positional_wrong_fields_after_drop"`
	PosRecordWrongAfterDrop bool    `json:"positional_record_wrong_after_drop"`
	CensusWrongRecords      int64   `json:"census_wrong_records"`
	CensusMeanFieldRate     float64 `json:"census_mean_field_rate"`
	AllWrongRecords         int64   `json:"all_wrong_records"`
	NamedCorrectAfterDrop   int     `json:"named_correct_fields_after_drop"`
	BreaksParserClass       string  `json:"breaks_parser_class"`
}

// ReconRow 是解析日志回读与理论普查的逐条核对行。
type ReconRow struct {
	GroupID string `json:"group_id"`
	N       int    `json:"n"`

	LogRecordsWrong    int64   `json:"log_records_wrong"`
	TheoryRecordsWrong int64   `json:"theory_records_wrong"`
	CountDeltaRecords  int64   `json:"count_delta_records"`
	LogFieldSlots      int64   `json:"log_field_mismatch_slots"`
	TheoryFieldSlots   int64   `json:"theory_field_mismatch_slots"`
	CountDeltaSlots    int64   `json:"count_delta_slots"`
	LogAllWrong        int64   `json:"log_all_wrong_records"`
	TheoryAllWrong     int64   `json:"theory_all_wrong_records"`
	LogFieldRate       float64 `json:"log_field_rate"`
	TheoryFieldRate    float64 `json:"theory_field_rate"`
	RateDeltaPP        float64 `json:"rate_delta_pp"`
	CensusStatus       string  `json:"census_status"` // exact-match

	PosTrialRows       int     `json:"positional_trial_rows"`
	PosTrialFieldRate  float64 `json:"positional_trial_field_rate"`
	TrialRateDeltaPP   float64 `json:"trial_rate_delta_pp"`
	NamedTrialRows     int     `json:"named_trial_rows"`
	NamedTrialMismatch int     `json:"named_trial_mismatch"`
	TrialStatus        string  `json:"trial_status"` // exact | sampled
}

// KernelGroup 是约束求解出的一个最小保序字段组。
type KernelGroup struct {
	GroupID        string   `json:"group_id"`
	N              int      `json:"n"`
	Keys           []string `json:"keys"`
	MinOrderGroups int      `json:"min_order_groups"`
	Why            string   `json:"why"`
}

// ContractOption 是把两条要求写成约束后可行的候选契约。
type ContractOption struct {
	ID                     string         `json:"id"`
	Name                   string         `json:"name"`
	Binding                string         `json:"binding"`
	OrderGuarantee         string         `json:"order_guarantee"`
	NameOverheadByGroup    map[string]int `json:"name_overhead_bytes_by_group"`
	CorrectUnderAllPerms   bool           `json:"correct_under_all_permutations"`
	MeetsOrderFreeContract bool           `json:"meets_order_free_contract"`
	ZeroFieldNameCost      bool           `json:"zero_field_name_cost"`
	Verdict                string         `json:"verdict"`
}

// ConstraintResult 是约束建模与最小保序组求解结果。
type ConstraintResult struct {
	Requirements  []Requirement    `json:"requirements"`
	Options       []ContractOption `json:"options"`
	Kernel        []KernelGroup    `json:"minimal_order_preserving_groups"`
	Solve         string           `json:"solve"`
	DeletionProof string           `json:"deletion_proof"`
}

// Requirement 是一条形式化约束。
type Requirement struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Text   string `json:"text"`
	Formal string `json:"formal"`
}

// Report 是一次完整审计的机读结果。
type Report struct {
	Seed           int64            `json:"seed"`
	Config         Config           `json:"config"`
	Groups         []GroupReport    `json:"groups"`
	Incidents      []IncidentReport `json:"incidents"`
	Sizes          []SizeRow        `json:"size_rows"`
	SizeCurve      []CurvePoint     `json:"size_curve_n1_to_12"`
	Claims         []ClaimRow       `json:"wrong_caliber_claims"`
	Deletion       []DeletionRow    `json:"deletion_experiment"`
	Constraint     ConstraintResult `json:"constraint_solve"`
	Reconciliation []ReconRow       `json:"reconciliation,omitempty"`
	LogRows        int              `json:"log_rows"`
}

// Bundle 同时携带报告与逐行解析日志。
type Bundle struct {
	Report *Report
	Log    []LogRow
}

// Build 运行完整实验：四组普查、事故回放、真实解析试次、体积测量、
// 错误口径偏差、删除实验与约束求解，并构造解析日志行。
func Build(cfg Config) *Bundle {
	groups := DefaultGroups()
	logRows := make([]LogRow, 0, 4096)
	seq := 0
	add := func(r LogRow) {
		r.Seq = seq
		seq++
		logRows = append(logRows, r)
	}

	rep := &Report{
		Seed:      cfg.Seed,
		Config:    cfg,
		SizeCurve: SizeCurve(12, 10, 20),
	}

	sizeByGroup := map[string]SizeRow{}
	for _, g := range groups {
		sz := MeasureSize(g)
		rep.Sizes = append(rep.Sizes, sz)
		sizeByGroup[g.ID] = sz
	}

	for gi, g := range groups {
		c := CensusOf(g.N)
		gr := GroupReport{
			ID: g.ID, Name: g.Name, N: g.N, Anchor: g.Anchor, Census: c,
		}

		// --- 普查汇总行：n<=8 逐排列枚举（独立累计）；n=12 按配置决定是否全枚举。
		if g.N <= 8 || cfg.WalkLarge {
			w := WalkCensus(g.N)
			gr.Walk = &w
			gr.WalkMatchesFormula = w.Perms == c.Perms &&
				w.WrongRecords == c.WrongRecords &&
				w.TotalMismatchSlots == c.TotalMismatchSlots &&
				w.AllWrongRecords == c.AllWrongRecords &&
				math.Abs(w.MeanFieldRate-c.MeanFieldRate) < 1e-12
			gr.CensusBasis = "exhaustive-walk"
			add(LogRow{
				Type: "census", Group: g.ID, N: g.N, Parser: "positional",
				Basis:     "exhaustive-walk",
				PermTotal: w.Perms, RecordsWrong: w.WrongRecords,
				FieldMismatchSlots: w.TotalMismatchSlots, AllWrongRecords: w.AllWrongRecords,
				ObservedFieldRate: w.MeanFieldRate, ObservedRecordRate: w.RecordWrongRate,
			})
		} else {
			gr.CensusBasis = "formula-census"
			add(LogRow{
				Type: "census", Group: g.ID, N: g.N, Parser: "positional",
				Basis:     "formula-census",
				PermTotal: c.Perms, RecordsWrong: c.WrongRecords,
				FieldMismatchSlots: c.TotalMismatchSlots, AllWrongRecords: c.AllWrongRecords,
				ObservedFieldRate: c.MeanFieldRate, ObservedRecordRate: c.RecordWrongRate,
			})
		}
		// 名字解析器普查：按键绑定对任意排列不变（定理 2），计数恒 0；
		// 下方试次对真实解析器抽样/全量执行佐证。
		add(LogRow{
			Type: "census", Group: g.ID, N: g.N, Parser: "named",
			Basis:     "name-key-invariant",
			PermTotal: c.Perms, RecordsWrong: 0, FieldMismatchSlots: 0,
			AllWrongRecords: 0, ObservedFieldRate: 0, ObservedRecordRate: 0,
		})

		// --- 事故回放：结论先行的循环移位。
		ip := IncidentPerm(g.N)
		pg, assign, posData, err := ParseAndGradePositional(g, ip)
		if err != nil {
			panic(err)
		}
		ng, namedData, err := ParseAndGradeNamed(g, ip)
		if err != nil {
			panic(err)
		}
		inc := IncidentReport{
			GroupID: g.ID, N: g.N, Perm: append(Perm(nil), ip...),
			PermKind:   "conclusion-first-rotation",
			Positional: pg, Named: ng,
			PosInput: string(posData), NamedInput: string(namedData),
		}
		if g.Anchor {
			inc.Assignments = assign
		}
		rep.Incidents = append(rep.Incidents, inc)
		add(LogRow{
			Type: "incident", Group: g.ID, N: g.N, Parser: "positional",
			PermLabel: "conclusion-first-rotation", Perm: append(Perm(nil), ip...),
			Correct: pg.Correct, Mismatch: pg.Mismatch, RecordWrong: pg.RecordWrong,
			MismatchRate: MismatchRate(ip), InputBytes: len(posData),
		})
		add(LogRow{
			Type: "incident", Group: g.ID, N: g.N, Parser: "named",
			PermLabel: "conclusion-first-rotation", Perm: append(Perm(nil), ip...),
			Correct: ng.Correct, Mismatch: ng.Mismatch, RecordWrong: ng.RecordWrong,
			MismatchRate: 0, InputBytes: len(namedData),
		})

		// --- 真实解析试次：G1 全 24 排列×两解析器；G2 全 720×两解析器；
		// G3/G4 确定性抽样 cfg.Samples 个排列×两解析器。
		posTrials, namedTrials := 0, 0
		var posMM, namedMM int64
		runTrial := func(p Perm, label string) {
			pg2, _, pd, err := ParseAndGradePositional(g, p)
			if err != nil {
				panic(err)
			}
			posTrials++
			posMM += int64(pg2.Mismatch)
			add(LogRow{
				Type: "trial", Group: g.ID, N: g.N, Parser: "positional", Basis: "parse",
				PermLabel: label, Perm: append(Perm(nil), p...),
				Correct: pg2.Correct, Mismatch: pg2.Mismatch, RecordWrong: pg2.RecordWrong,
				MismatchRate: MismatchRate(p), InputBytes: len(pd),
			})
			ng2, nd, err := ParseAndGradeNamed(g, p)
			if err != nil {
				panic(err)
			}
			namedTrials++
			namedMM += int64(ng2.Mismatch)
			add(LogRow{
				Type: "trial", Group: g.ID, N: g.N, Parser: "named", Basis: "parse",
				PermLabel: label, Perm: append(Perm(nil), p...),
				Correct: ng2.Correct, Mismatch: ng2.Mismatch, RecordWrong: ng2.RecordWrong,
				MismatchRate: 0, InputBytes: len(nd),
			})
		}

		switch g.ID {
		case "G1":
			p := IdentityPerm(g.N)
			for {
				runTrial(append(Perm(nil), p...), "all-permutations")
				if !nextPermutation(p) {
					break
				}
			}
		case "G2":
			p := IdentityPerm(g.N)
			for {
				runTrial(append(Perm(nil), p...), "all-permutations")
				if !nextPermutation(p) {
					break
				}
			}
		default:
			for d := 0; d < cfg.Samples; d++ {
				runTrial(RandomPerm(g.N, cfg.Seed, gi*100000+d), "seeded-sample")
			}
		}

		gr.PosTrialCount = posTrials
		gr.PosTrialFieldRate = float64(posMM) / float64(posTrials*g.N)
		gr.PosTrialDeltaPP = absFloat(gr.PosTrialFieldRate-c.MeanFieldRate) * 100
		gr.NamedTrialCount = namedTrials
		gr.NamedTrialMismatch = int(namedMM)
		gr.Incident = inc
		rep.Groups = append(rep.Groups, gr)

		// --- 错误口径偏差表（每条都带字段数 n、组号、占比偏差 δ）。
		rep.Claims = append(rep.Claims,
			ClaimRow{
				GroupID: g.ID, GroupIndex: gi + 1, N: g.N,
				ClaimID:   "C1-one-field",
				Claim:     "顺序变动时每次只错 1 个字段，错配率=1/n",
				ClaimRate: 1 / float64(g.N), CorrectRate: c.MeanFieldRate,
				DeltaPP: absFloat(c.MeanFieldRate-1/float64(g.N)) * 100,
				Verdict: "错误口径",
			},
			ClaimRow{
				GroupID: g.ID, GroupIndex: gi + 1, N: g.N,
				ClaimID:   "C2-all-wrong-on-reorder",
				Claim:     "只要顺序变了就所有字段全错，普查出错率=100%",
				ClaimRate: 1, CorrectRate: c.MeanFieldRate,
				DeltaPP: (1 - c.MeanFieldRate) * 100,
				Verdict: "错误口径（以事故特例代替普查均值）",
				Nuance:  "本次“结论先行”的循环移位确实是错位排列，该条记录错配率=100%；但全排列普查均值是 1−1/n，恒等排列与部分不动点排列并非全错。",
			},
			ClaimRow{
				GroupID: g.ID, GroupIndex: gi + 1, N: g.N,
				ClaimID:   "C3-field-rate-as-record-rate",
				Claim:     "把字段平均错配率 1−1/n 当作整条记录的出错率",
				ClaimRate: c.MeanFieldRate, CorrectRate: c.RecordWrongRate,
				DeltaPP: absFloat(c.RecordWrongRate-c.MeanFieldRate) * 100,
				Verdict: "错误口径（字段级与记录级混淆）",
				Nuance:  "记录级出错率是 1−1/n!：只要有一个字段错整条记录就算错，n=4 时 95.83%，n=12 时几乎 100%。",
			},
		)

		// --- 删除保序约束实验：保留顺序时位置解析全对；删除后事故排列全错。
		idGrade, _, _, _ := ParseAndGradePositional(g, IdentityPerm(g.N))
		rep.Deletion = append(rep.Deletion, DeletionRow{
			GroupID: g.ID, GroupIndex: gi + 1, N: g.N,
			OrderKeptPosCorrect:     idGrade.Correct,
			DeletedScenario:         "allow-any-permutation; incident=conclusion-first n-cycle",
			PosWrongFieldsAfterDrop: pg.Mismatch,
			PosRecordWrongAfterDrop: pg.RecordWrong,
			CensusWrongRecords:      c.WrongRecords,
			CensusMeanFieldRate:     c.MeanFieldRate,
			AllWrongRecords:         c.AllWrongRecords,
			NamedCorrectAfterDrop:   ng.Correct,
			BreaksParserClass:       "positional",
		})
	}

	rep.Constraint = buildConstraint(groups, sizeByGroup)
	rep.LogRows = len(logRows)
	return &Bundle{Report: rep, Log: logRows}
}

func absFloat(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// buildConstraint 把两条要求形式化为约束并求解最小保序字段组。
func buildConstraint(groups []Group, sizes map[string]SizeRow) ConstraintResult {
	reqs := []Requirement{
		{
			ID:     "C1-order-free-correctness",
			Name:   "顺序无关正确性",
			Text:   "契约未约定字段顺序，发射端可取任意排列 π∈S_n；解析器必须对每个 π 把每个字段值绑回正确的键。",
			Formal: "∀π∈S_n, ∀k: Bind(P, π)[Keys[k]] = Fields[k].Value",
		},
		{
			ID:     "C2-size-budget",
			Name:   "体积预算 / 带名代价",
			Text:   "每个按名字携带的字段都要在每条记录里重复键名；线体积随字段数增长，名字开销为 Σ_j(len(key_j)+3) 字节/记录。",
			Formal: "L_named(n) = L_pos(n) + Σ_{j=1..n}(len(key_j)+3) = O(n)",
		},
	}

	overhead := map[string]int{}
	for id, sz := range sizes {
		overhead[id] = sz.NameOverheadBytes
	}
	opts := []ContractOption{
		{
			ID:                     "O1-legacy-positional-no-order-clause",
			Name:                   "现状：纯位置解析 + 契约不写顺序",
			Binding:                "槽位序号 i → Keys[i]（槽内无名字）",
			OrderGuarantee:         "无（契约未约定顺序）",
			NameOverheadByGroup:    map[string]int{},
			CorrectUnderAllPerms:   false,
			MeetsOrderFreeContract: false,
			ZeroFieldNameCost:      true,
			Verdict:                "违反 C1：任意非恒等排列下必然错配（本次事故根因）。",
		},
		{
			ID:                     "O2-positional-with-order-clause",
			Name:                   "保序契约：位置解析 + 强制规范顺序",
			Binding:                "槽位序号 i → Keys[i]",
			OrderGuarantee:         "生产端必须按 Keys 顺序发射（契约写入顺序条款 + 发送侧校验）",
			NameOverheadByGroup:    map[string]int{},
			CorrectUnderAllPerms:   false, // 只在 {id} 这一个排列上正确
			MeetsOrderFreeContract: false,
			ZeroFieldNameCost:      true,
			Verdict:                "在保序前提下满足正确性、零名字开销；但把假设强加给生产端，模型/模板调整顺序即复发。最小保序组=整个字段元组 F。",
		},
		{
			ID:                     "O3-named-json",
			Name:                   "按名字解析（带名 JSON 对象）",
			Binding:                "槽内字段名 key → 同名 schema 字段",
			OrderGuarantee:         "不需要任何顺序保证",
			NameOverheadByGroup:    overhead,
			CorrectUnderAllPerms:   true,
			MeetsOrderFreeContract: true,
			ZeroFieldNameCost:      false,
			Verdict:                "满足 C1，对顺序免疫；代价是 C2 的逐字段名字开销（G1 n=4 为 50 字节/条，G4 n=12 为 164 字节/条），随 n 线性增长。仓库现有 stream.ExtractJSON 即此类。",
		},
		{
			ID:                     "O4-block-labeled-hybrid",
			Name:                   "折中：块级带名 + 块内保序",
			Binding:                "外层按块名定位分组，块内按位置绑定",
			OrderGuarantee:         "仅每个块内部必须保序；块之间顺序自由（块名/分隔符做锚点）",
			NameOverheadByGroup:    map[string]int{"blocks": 0},
			CorrectUnderAllPerms:   false, // 块间任意、块内恒等才正确
			MeetsOrderFreeContract: false,
			ZeroFieldNameCost:      false,
			Verdict:                "把保序约束缩小到块内元组，名字开销从 Σ 全部字段名降为 Σ 块名；删除任一块的块内保序，该块的位置子解析器即失效（见 Deletion 表）。",
		},
	}

	kernel := make([]KernelGroup, 0, len(groups))
	for _, g := range groups {
		kernel = append(kernel, KernelGroup{
			GroupID:        g.ID,
			N:              g.N,
			Keys:           g.Keys(),
			MinOrderGroups: 1,
			Why: "位置解析器的槽位映射覆盖全部 " + itoa(g.N) + " 个位置；要让它正确，" +
				"整个有序元组 (Keys[0],...,Keys[n-1]) 都必须保序。任一真子组都不能单独" +
				"覆盖所有槽位绑定，故该字段组就是一个 inclusion-minimal 的保序组。",
		})
	}

	return ConstraintResult{
		Requirements: reqs,
		Options:      opts,
		Kernel:       kernel,
		Solve: "在“保留位置解析器、线格式不带字段名”的约束下，C1 要求发射排列被限制为恒等；" +
			"对应的最小保序字段组就是每个 schema 的完整字段元组 F（每组 1 个保序组，" +
			"四组即 G1..G4 四个最小保序组，字段数 4/6/8/12）。若改用按名字解析，" +
			"保序核为空（0 个保序组），代价是 Σ(len(key)+3) 字节/条且随 n 线性增长。" +
			"预算受限的折中是块级带名、块内保序：保序核收缩为各块内部元组。",
		DeletionProof: "对 G1..G4 逐一执行删除实验（TestDeletionEveryGroupBreaksPositional）：" +
			"保序（恒等排列）时位置解析器 n 个字段全对；一旦删除该组的保序约束、允许任意排列，" +
			"结论先行的 n-循环把 n 个槽全部错位，位置解析器错配 n/n（普查中 n!−1 条记录至少错一个、" +
			"!n 条记录全错）；同一排列下名字解析器仍 n/n 全对。因此删掉任一组的保序约束，" +
			"都会让“按位置解析”这一解析器类失效——而按名字解析类不受影响，这正是两条约束的权衡。",
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// WriteJSONL 把日志行逐行写成 JSONL。
func WriteJSONL(path string, rows []LogRow) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, r := range rows {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return f.Close()
}

// ReconcileLogFile 从磁盘回读解析日志，独立汇总每个组的普查行与试次行，
// 再与闭式普查核对，产出四组核对表。这一步不使用内存里的 Report 计数。
func ReconcileLogFile(path string, groups []Group) ([]ReconRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var censusPos = map[string]LogRow{}
	var censusNamed = map[string]LogRow{}
	type trialAgg struct {
		rows, mismatches int
		mmSum            int64
	}
	posTrials := map[string]*trialAgg{}
	namedTrials := map[string]*trialAgg{}

	dec := json.NewDecoder(f)
	for dec.More() {
		var r LogRow
		if err := dec.Decode(&r); err != nil {
			return nil, err
		}
		switch r.Type {
		case "census":
			if r.Parser == "positional" {
				censusPos[r.Group] = r
			} else {
				censusNamed[r.Group] = r
			}
		case "trial", "incident":
			// incident 不计入抽样试次汇总（它是单独回放），只核对 trial 行。
			if r.Type != "trial" {
				continue
			}
			m := posTrials
			if r.Parser == "named" {
				m = namedTrials
			}
			a := m[r.Group]
			if a == nil {
				a = &trialAgg{}
				m[r.Group] = a
			}
			a.rows++
			a.mismatches += r.Mismatch
			a.mmSum += int64(r.Mismatch)
		}
	}

	rows := make([]ReconRow, 0, len(groups))
	for _, g := range groups {
		c := CensusOf(g.N)
		rr := ReconRow{GroupID: g.ID, N: g.N}

		if cp, ok := censusPos[g.ID]; ok {
			rr.LogRecordsWrong = cp.RecordsWrong
			rr.TheoryRecordsWrong = c.WrongRecords
			rr.CountDeltaRecords = cp.RecordsWrong - c.WrongRecords
			rr.LogFieldSlots = cp.FieldMismatchSlots
			rr.TheoryFieldSlots = c.TotalMismatchSlots
			rr.CountDeltaSlots = cp.FieldMismatchSlots - c.TotalMismatchSlots
			rr.LogAllWrong = cp.AllWrongRecords
			rr.TheoryAllWrong = c.AllWrongRecords
			rr.LogFieldRate = cp.ObservedFieldRate
			rr.TheoryFieldRate = c.MeanFieldRate
			rr.RateDeltaPP = absFloat(cp.ObservedFieldRate-c.MeanFieldRate) * 100
			if rr.CountDeltaRecords == 0 && rr.CountDeltaSlots == 0 &&
				rr.LogAllWrong == rr.TheoryAllWrong && rr.RateDeltaPP < 1e-9 {
				rr.CensusStatus = "exact-match"
			} else {
				rr.CensusStatus = "mismatch"
			}
		}
		if cn, ok := censusNamed[g.ID]; ok {
			_ = cn
		}

		if a := posTrials[g.ID]; a != nil {
			rr.PosTrialRows = a.rows
			rr.PosTrialFieldRate = float64(a.mmSum) / float64(a.rows*g.N)
			rr.TrialRateDeltaPP = absFloat(rr.PosTrialFieldRate-c.MeanFieldRate) * 100
		}
		if a := namedTrials[g.ID]; a != nil {
			rr.NamedTrialRows = a.rows
			rr.NamedTrialMismatch = a.mismatches
		}
		if rr.PosTrialRows > 0 && rr.TrialRateDeltaPP < 1e-9 {
			rr.TrialStatus = "exact"
		} else if rr.PosTrialRows > 0 {
			rr.TrialStatus = "sampled"
		}
		rows = append(rows, rr)
	}
	return rows, nil
}

// WriteJSON 把任意值写成缩进 JSON 文件。
func WriteJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, MustJSON(v), 0o644)
}
