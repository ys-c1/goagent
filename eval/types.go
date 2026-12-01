// Package eval 实现评测集治理：参考答案封存、流水线入口闸门、
// 按用户维度的划分键校验、场景分桶指标，以及四组划分键的泄漏对照审计。
//
// 本包是任务工单要求的“评测流水线入口”的可执行参考实现：
//   - 参考答案必须在任何模型运行之前封存（Seal / VerifyManifest）；
//   - 模型生成的参考答案一律拒收（ValidateProvenance）；
//   - 按用户切分时，划分键必须与 user_id 在用户维度上一一对应
//     （AnalyzeKey / ValidateUserSplitKey），切分后再做跨侧用户断言；
//   - 指标一律按 scenario 分桶后再做宏平均（BucketMetrics）。
//
// cmd/evalaudit 用一个 2000 条样本、200 个用户的确定性示例集跑通
// 四组划分键（sample_id / session_id / conversation_id / user_id），
// 输出虚高幅度与人工复核对照。
package eval

// 样本与参考答案的来源标记。只有 human_sealed 允许进入正式评测。
const (
	ProvenanceHumanSealed    = "human_sealed"    // 人工撰写并已封存
	ProvenanceHumanReviewed  = "human_reviewed"  // 人工复核后封存（等价可信）
	ProvenanceModelGenerated = "model_generated" // 模型生成：入口拒收
)

// 划分键粒度分类。
const (
	GrainSample       = "sample"       // 样本粒度（比用户细）
	GrainSession      = "session"      // 会话粒度（比用户细）
	GrainConversation = "conversation" // 对话/线程粒度（比用户细）
	GrainUser         = "user"         // 用户粒度（与 user_id 1:1）
	GrainAccount      = "account"      // 账户粒度（示例中与 user_id 1:1）
	GrainScenario     = "scenario"     // 场景粒度（指标分桶轴，不是用户切分键）
	GrainTenant       = "tenant"       // 租户/组织粒度（比用户粗，回答另一泛化轴）
	GrainUnknown      = "unknown"
)

// Slot 是参考答案中必须命中的事实槽位。
type Slot struct {
	Name  string `json:"name"`
	Value string `json:"value"` // 标准答案的表面形式，同时是证据检索的锚点
	Scope string `json:"scope"` // "user"（用户私有事实）或 "global"（场景公共知识）
}

// Sample 是一条评测样本，同时携带候选划分键与封存参考答案。
type Sample struct {
	ID             string `json:"sample_id"`
	UserID         string `json:"user_id"`
	AccountID      string `json:"account_id"`
	SessionID      string `json:"session_id"`
	ConversationID string `json:"conversation_id"`
	Scenario       string `json:"scenario"`
	ScenarioName   string `json:"scenario_name"`
	Intent         string `json:"intent"`
	Query          string `json:"query"`
	// Template 是人工撰写参考答案所用的槽位模板（{slot_name} 占位），
	// 仅用于生成封存文本与确定性应答器复现措辞；评测时以 Reference 为准。
	Template      string `json:"template,omitempty"`
	Reference     string `json:"reference"`
	Slots         []Slot `json:"slots"`
	RefProvenance string `json:"ref_provenance"`
	RefSHA256     string `json:"ref_sha256"`
}

// Profile 是一个用户的稳定画像；用户私有槽位全部来自这里。
type Profile struct {
	UserID    string
	AccountID string
	Plan      string // 套餐
	Region    string // 地区
	CycleDay  string // 扣费日，表面形式如 "18日"
	OrderID   string // 用户唯一订单号
	TicketID  string // 用户唯一工单号
	Device    string // 绑定设备
	Tier      string // 服务等级（标准/优先/专属，由套餐稳定派生）
}

// KBPage 是场景公共知识文档（全局检索索引），不含任何用户私有信息。
type KBPage struct {
	ID       string
	Scenario string
	Text     string
}

// KeyCatalogEntry 描述一个候选划分键在示例 schema 中的粒度与判定。
type KeyCatalogEntry struct {
	Key                 string `json:"key"`
	Label               string `json:"label"`
	Grain               string `json:"grain"`
	DistinctValues      int    `json:"distinct_values"`
	DistinctUsers       int    `json:"distinct_users"`
	KeyValuesManyUsers  int    `json:"key_values_many_users"`  // 一个键值对应多个用户的键值数
	UsersManyKeys       int    `json:"users_many_keys"`        // 一个用户对应多个键值的用户数
	UserDimensionUnique bool   `json:"user_dimension_unique"`  // 键值与用户是否 1:1
	AllowedForUserSplit bool   `json:"allowed_for_user_split"` // 入口闸门是否放行
	GuardReason         string `json:"guard_reason"`
}

// Split 是一次分组切分的结果（下标指向 Samples 切片）。
type Split struct {
	Key        string   `json:"key"`
	Seed       uint64   `json:"seed"`
	TestFrac   float64  `json:"test_frac"`
	TrainIdx   []int    `json:"train_idx"`
	TestIdx    []int    `json:"test_idx"`
	TrainN     int      `json:"train_n"`
	TestN      int      `json:"test_n"`
	GroupsTest []string `json:"groups_test"`
	// 泄漏统计
	CrossSideUsers  int     `json:"cross_side_users"`  // 同时出现在训练侧与评测侧的用户数
	LeakTestSamples int     `json:"leak_test_samples"` // 评测侧中“该用户在训练侧有样本”的条数
	LeakTestFrac    float64 `json:"leak_test_frac"`
}

// ScenarioMetric 是单个场景桶的指标。
type ScenarioMetric struct {
	Scenario     string  `json:"scenario"`
	ScenarioName string  `json:"scenario_name"`
	N            int     `json:"n"`
	ExactAcc     float64 `json:"exact_acc"` // 全部必需槽位命中的样本比例（主指标）
	SlotRecall   float64 `json:"slot_recall"`
	TokenF1      float64 `json:"token_f1"`             // 系统答案与封存参考答案的字符/二元组 F1
	ReviewAcc    float64 `json:"review_acc,omitempty"` // 人工复核面板在该桶的严格正确率
	ReviewN      int     `json:"review_n,omitempty"`
}

// KeyRun 是一个划分键下的完整对照运行结果。
type KeyRun struct {
	Key             string           `json:"key"`
	Label           string           `json:"label"`
	Grain           string           `json:"grain"`
	GuardAllowed    bool             `json:"guard_allowed"`
	GuardReason     string           `json:"guard_reason"`
	Split           Split            `json:"split"`
	ByScenario      []ScenarioMetric `json:"by_scenario"`
	MacroExact      float64          `json:"macro_exact"`
	MacroTokenF1    float64          `json:"macro_token_f1"`
	MacroSlotRecall float64          `json:"macro_slot_recall"`
	// 与合法键 user_id 的对照差值（百分点）
	DeltaVsUserSplitPP float64 `json:"delta_vs_user_split_pp"`
	// 相对固定人工复核锚点的虚高
	HumanAnchorExact float64 `json:"human_anchor_exact"`
	InflationPP      float64 `json:"inflation_pp"`      // MacroExact - HumanAnchorExact
	InflationRelPct  float64 `json:"inflation_rel_pct"` // (MacroExact-HumanAnchor)/HumanAnchor*100
	Over10Pct        bool    `json:"over_10pct"`
	// 该键评测集自己的分层复核（独立严格规则），用于交叉验证
	OwnReviewExact float64 `json:"own_review_exact"`
	OwnReviewN     int     `json:"own_review_n"`
}

// Finding 是虚高超阈值的键的显式记录（工单要求写出键、幅度与差值）。
type Finding struct {
	Key             string  `json:"key"`
	Label           string  `json:"label"`
	Grain           string  `json:"grain"`
	InflationRelPct float64 `json:"inflation_rel_pct"`      // 虚高幅度（相对人工复核锚点，%）
	InflationPP     float64 `json:"inflation_pp"`           // 虚高幅度（绝对百分点）
	DeltaVsUserPP   float64 `json:"delta_vs_user_split_pp"` // 与合法 user_id 切分的差值（pp）
	ReportedExact   float64 `json:"reported_exact"`
	HumanAnchor     float64 `json:"human_anchor_exact"`
	CrossSideUsers  int     `json:"cross_side_users"`
	LeakTestFrac    float64 `json:"leak_test_frac"`
}

// ReviewRecord 是人工复核面板中的一条记录。
type ReviewRecord struct {
	SampleID      string          `json:"sample_id"`
	Scenario      string          `json:"scenario"`
	UserID        string          `json:"user_id"`
	RunKey        string          `json:"run_key"`
	AutoExact     bool            `json:"auto_exact"`
	ReviewVerdict bool            `json:"review_correct"`
	SlotChecks    map[string]bool `json:"slot_checks"`
	Grounded      bool            `json:"grounded"`
	Reason        string          `json:"reason"`
}

// GateReport 是流水线入口闸门的检查报告。
type GateReport struct {
	SealVerified    bool     `json:"seal_verified"`
	ManifestSHA     string   `json:"manifest_sha256"`
	ProvenanceOK    bool     `json:"provenance_ok"`
	RejectedSamples []string `json:"rejected_samples,omitempty"`
	ProductionKey   string   `json:"production_key"`
	KeyGuardOK      bool     `json:"key_guard_ok"`
	KeyGuardReason  string   `json:"key_guard_reason"`
	NoUserOverlap   bool     `json:"no_user_overlap"`
	Errors          []string `json:"errors"`
	Passed          bool     `json:"passed"`
}

// AuditReport 是 cmd/evalaudit 的全部产物的内存结构。
type AuditReport struct {
	Config           AuditConfig       `json:"config"`
	GeneratedAt      string            `json:"generated_at"`
	SealedBeforeEval bool              `json:"sealed_before_eval"`
	Gate             GateReport        `json:"gate"`
	KeyCatalog       []KeyCatalogEntry `json:"key_catalog"`
	HumanPanel       []ReviewRecord    `json:"human_panel"`
	HumanAnchor      ScenarioMetric    `json:"human_anchor"` // 总体 + 分桶复核率
	Runs             []KeyRun          `json:"runs"`
	FindingsOver10   []Finding         `json:"findings_over_10pct"`
}

// AuditConfig 是示例规模与随机性参数。
type AuditConfig struct {
	Samples           int     `json:"samples"`
	Users             int     `json:"users"`
	TestFrac          float64 `json:"test_frac"`
	Seed              int64   `json:"seed"`
	ReviewPerScenario int     `json:"review_per_scenario"`
	TopKGlobal        int     `json:"topk_global"`
	TopKUser          int     `json:"topk_user"`
}

// DefaultConfig 是工单给定的示例规模：2000 条样本、200 个用户。
func DefaultConfig() AuditConfig {
	return AuditConfig{
		Samples:           2000,
		Users:             200,
		TestFrac:          0.2,
		Seed:              20261202,
		ReviewPerScenario: 40,
		TopKGlobal:        4,
		TopKUser:          10,
	}
}
