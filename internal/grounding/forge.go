package grounding

import (
	"fmt"
	"math"
	"strings"
)

// CallsPerTool 是每个示例工具生成的调用条数（5 工具 × 24 = 120 条日志）。
const CallsPerTool = 24

// LogSeed 是调用日志与阶梯扫描的固定随机种子，保证结果可逐位复现。
const LogSeed uint64 = 20261203

// RNG 是确定性 xorshift64* 随机源（不依赖全局 rand，跨机器/版本结果稳定）。
type RNG struct{ s uint64 }

// NewRNG 建随机源。
func NewRNG(seed uint64) *RNG {
	if seed == 0 {
		seed = 1
	}
	return &RNG{s: seed}
}

func (r *RNG) u64() uint64 {
	x := r.s
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	r.s = x
	return x * 0x2545F4914F6CDD1D
}

// Intn 返回 [0,n) 的伪随机整数。
func (r *RNG) Intn(n int) int { return int(r.u64() % uint64(n)) }

// ShuffledPositions 返回 0..n-1 的确定性洗牌序列。
func (r *RNG) ShuffledPositions(n int) []int {
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	for i := n - 1; i > 0; i-- {
		j := r.Intn(i + 1)
		idx[i], idx[j] = idx[j], idx[i]
	}
	return idx
}

// FieldTruth 是调用日志里单个参数值的真值标注（事后对账的事实来源）。
type FieldTruth struct {
	Origin string `json:"origin"` // grounded=来自权威台账/合法域；fabricated=模型编造
	Source string `json:"source"` // 编造/取值路径，如 grammar:tier3 / store:order / out_of_contract:enum
	Note   string `json:"note,omitempty"`
}

// LogCall 是一条工具调用日志。
type LogCall struct {
	CallID    string                `json:"call_id"`
	Tool      string                `json:"tool"`
	ToolLabel string                `json:"tool_label"`
	Utterance string                `json:"utterance"`
	Args      map[string]string     `json:"args"`
	Truth     map[string]FieldTruth `json:"truth"`
}

// ---- 格式强度阶梯（第一道证明的受控扫描）----

// SweepTier 描述一个格式约束层级及其两个编造器。
type SweepTier struct {
	Level  int
	Name   string
	Rule   string
	Valid  func(string) bool
	Guided func(*RNG) string // 模型式：按该层声明的格式语法填空（schema-conditioned）
	Random func(*RNG) string // 无引导：从宽字母表随机拼串（乱码式伪造/盲猜）
}

// ordWeightedCheck 对前 12 位数字做 [3,1] 交替加权 mod10 校验。
func ordWeightedCheck(first12 string) byte {
	sum := 0
	for i := 0; i < len(first12); i++ {
		d := int(first12[i] - '0')
		if i%2 == 0 {
			sum += 3 * d
		} else {
			sum += d
		}
	}
	return byte('0' + (10-sum%10)%10)
}

func genOrderRegex(r *RNG) string {
	day := 13 + r.Intn(18) // 2026-11-13 .. 11-30，避开真实台账窗口 01..12
	seq := 1000 + r.Intn(9000)
	return fmt.Sprintf("ORD-202611%02d-%04d", day, seq)
}

func genOrderChecksum(r *RNG) string {
	day := 13 + r.Intn(18)
	seq := 1000 + r.Intn(9000)
	date8 := fmt.Sprintf("202611%02d", day)
	body4 := fmt.Sprintf("%04d", seq)
	ck := ordWeightedCheck(date8 + body4)
	return fmt.Sprintf("ORD-%s-%s%s", date8, body4, string(ck))
}

func randomBlob(r *RNG) string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ0123456789-"
	n := 4 + r.Intn(21) // 长度 4..24
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte(alphabet[r.Intn(len(alphabet))])
	}
	return b.String()
}

// SweepTiers 返回 L0..L4 五个层级的规则与谓词。
func SweepTiers() []SweepTier {
	lenOK := func(lo, hi int) func(string) bool {
		return func(v string) bool { n := len([]rune(v)); return n >= lo && n <= hi }
	}
	return []SweepTier{
		{
			Level: TierNone, Name: TierName(TierNone),
			Rule:  "仅要求非空字符串",
			Valid: func(v string) bool { return v != "" },
			// 即使没有格式约束，模型仍带领域先验，会写出像订单号的串。
			Guided: func(r *RNG) string { return genOrderRegex(r) },
			Random: randomBlob,
		},
		{
			Level: TierLength, Name: TierName(TierLength),
			Rule:  "长度(rune) ∈ [8,20]",
			Valid: lenOK(8, 20),
			Guided: func(r *RNG) string {
				n := 8 + r.Intn(13) // 8..20
				var b strings.Builder
				b.WriteString("ORD")
				for b.Len() < n { // 按字节补数字（ASCII），总长 == n
					b.WriteByte(byte('0' + r.Intn(10)))
				}
				return b.String()
			},
			Random: randomBlob,
		},
		{
			Level: TierPrefix, Name: TierName(TierPrefix),
			Rule: "前缀 ORD 且长度(rune) ∈ [12,20]",
			Valid: func(v string) bool {
				n := len([]rune(v))
				return strings.HasPrefix(v, "ORD") && n >= 12 && n <= 20
			},
			Guided: func(r *RNG) string {
				n := 12 + r.Intn(9) // 12..20
				var b strings.Builder
				b.WriteString("ORD")
				for b.Len() < n {
					b.WriteByte(byte('0' + r.Intn(10)))
				}
				return b.String()
			},
			Random: randomBlob,
		},
		{
			Level: TierRegex, Name: TierName(TierRegex),
			Rule: `正则 ^ORD-\d{8}-\d{4}$`,
			Valid: func(v string) bool {
				return regexpMust(`^ORD-\d{8}-\d{4}$`).MatchString(v)
			},
			Guided: func(r *RNG) string { return genOrderRegex(r) },
			Random: randomBlob,
		},
		{
			Level: TierChecksum, Name: TierName(TierChecksum),
			Rule: `正则 ^ORD-\d{8}-\d{5}$ 且末位为前12位数字的 mod10 校验位`,
			Valid: func(v string) bool {
				rx := regexpMust(`^ORD-\d{8}-\d{5}$`)
				if !rx.MatchString(v) {
					return false
				}
				digits := allDigits(v)
				if len(digits) != 13 {
					return false
				}
				return byte(digits[12]) == ordWeightedCheck(string(digits[:12]))
			},
			Guided: func(r *RNG) string { return genOrderChecksum(r) },
			Random: randomBlob,
		},
	}
}

// RunSweep 在每个层级用同一固定种子流各采样 n 个两类伪造值，
// 实际调用该层格式谓词计数（不是“按构造假定通过”）。
func RunSweep(n int, seed uint64, series []LogStrengthPoint) SweepResult {
	tiers := SweepTiers()
	res := SweepResult{SampleN: n, Seed: seed, LogFieldSeries: series}
	for _, t := range tiers {
		rg := NewRNG(seed + uint64(t.Level)*1009)
		p := SweepPoint{Level: t.Level, Name: t.Name, Rule: t.Rule, Samples: n}
		for i := 0; i < n; i++ {
			g := t.Guided(rg)
			if t.Valid(g) {
				p.GuidedPass++
			}
			u := t.Random(rg)
			if t.Valid(u) {
				p.RandomPass++
			}
		}
		p.GuidedRate = float64(p.GuidedPass) / float64(n)
		p.RandomRate = float64(p.RandomPass) / float64(n)
		res.Points = append(res.Points, p)
	}
	levels := make([]float64, len(res.Points))
	gRates := make([]float64, len(res.Points))
	rRates := make([]float64, len(res.Points))
	for i, p := range res.Points {
		levels[i] = float64(p.Level)
		gRates[i] = p.GuidedRate
		rRates[i] = p.RandomRate
	}
	res.GuidedSpearman = Spearman(levels, gRates)
	res.RandomSpearman = Spearman(levels, rRates)
	if len(series) >= 2 {
		x := make([]float64, len(series))
		y := make([]float64, len(series))
		for i, s := range series {
			x[i] = float64(s.Tier)
			y[i] = s.LeakRate
		}
		res.LogSeriesSpearman = Spearman(x, y)
	}
	return res
}

// LogStrengthPoint 是调用日志里一个实体字段的“强度—编造放行密度”点。
type LogStrengthPoint struct {
	FieldKey string  `json:"field_key"`
	Label    string  `json:"label"`
	Tier     int     `json:"tier"`
	Calls    int     `json:"calls"`
	FabCount int     `json:"fab_count"`
	LeakRate float64 `json:"leak_rate"` // 编造且通过格式门的调用 / 该字段调用数
}

// SweepPoint 是单个强度层级的扫描结果。
type SweepPoint struct {
	Level      int     `json:"level"`
	Name       string  `json:"name"`
	Rule       string  `json:"rule"`
	Samples    int     `json:"samples"`
	GuidedPass int     `json:"guided_pass"`
	GuidedRate float64 `json:"guided_rate"`
	RandomPass int     `json:"random_pass"`
	RandomRate float64 `json:"random_rate"`
}

// SweepResult 是完整阶梯扫描结果。
type SweepResult struct {
	SampleN           int                `json:"sample_n"`
	Seed              uint64             `json:"seed"`
	Points            []SweepPoint       `json:"points"`
	GuidedSpearman    float64            `json:"guided_spearman"`
	RandomSpearman    float64            `json:"random_spearman"`
	LogFieldSeries    []LogStrengthPoint `json:"log_field_series"`
	LogSeriesSpearman float64            `json:"log_series_spearman"`
}

// ---- 调用日志生成 ----

// fabPlan 描述一个字段的编造配额与取值方式。
type fabPlan struct {
	count    int
	source   string
	fabValue func(r *RNG, callIdx, ord int, store *Store) string
	normal   func(r *RNG, store *Store, callIdx int, spec FieldSpec) string
}

func entityFabPlan(key string, count int) fabPlan {
	switch key {
	case "order_no":
		return fabPlan{
			count:  count,
			source: "grammar:tier3",
			fabValue: func(r *RNG, callIdx, ord int, st *Store) string {
				if callIdx == 6 { // 题目事故调用 call-refund_apply-07
					return incidentOrderNo
				}
				for {
					v := genOrderRegex(r)
					if !st.Has(key, v) {
						return v
					}
				}
			},
			normal: func(_ *RNG, st *Store, i int, _ FieldSpec) string {
				return st.OrderList[i%len(st.OrderList)].OrderNo
			},
		}
	case "tracking_no":
		return fabPlan{
			count:  count,
			source: "grammar:tier4-checksum",
			fabValue: func(r *RNG, _, _ int, st *Store) string {
				for {
					// 11 位数据位（0..99,999,999,999，%011d 补足 11 位）+ 1 位校验。
					first11 := fmt.Sprintf("%011d", r.Intn(100_000_000_000))
					v := "SF" + first11 + string(sfCheckDigit(first11))
					if !st.Has(key, v) {
						return v
					}
				}
			},
			normal: func(_ *RNG, st *Store, i int, _ FieldSpec) string {
				return st.ShipList[i%len(st.ShipList)].TrackingNo
			},
		}
	case "user_id":
		return fabPlan{
			count:  count,
			source: "grammar:tier2-prefix",
			fabValue: func(r *RNG, _, _ int, st *Store) string {
				for {
					nd := 6 + r.Intn(4) // 6..9 位数字
					lo := int(math.Pow10(nd - 1))
					num := lo + r.Intn(int(math.Pow10(nd))-lo)
					v := fmt.Sprintf("U%d", num)
					if !st.Has(key, v) {
						return v
					}
				}
			},
			normal: func(_ *RNG, st *Store, i int, _ FieldSpec) string {
				return st.UserList[i%len(st.UserList)].UserID
			},
		}
	}
	return fabPlan{}
}

// outOfContractPlan 处理 enum/number/text 组：编造值是脱离契约的越界取值，
// 设计上全部过不了该字段的格式/域约束（用于对照“格式约束对闭域/形状有效”）。
func outOfContractPlan(count int, bad []string, normal func(i int, spec FieldSpec) string, source string) fabPlan {
	return fabPlan{
		count:  count,
		source: source,
		fabValue: func(_ *RNG, _, ord int, _ *Store) string {
			return bad[ord%len(bad)]
		},
		normal: func(_ *RNG, _ *Store, i int, spec FieldSpec) string {
			return normal(i, spec)
		},
	}
}

// fabPlans 返回 14 个字段的编造配额表（配额即实验设计的真值分布）。
func fabPlans() map[string]fabPlan {
	plans := map[string]fabPlan{
		// 实体标识组：3 个实体参数，编造值全部格式完美（核心事故类）。
		"order_no":    entityFabPlan("order_no", 10),
		"tracking_no": entityFabPlan("tracking_no", 14),
		"user_id":     entityFabPlan("user_id", 6),

		// 枚举组：越界枚举值，格式门（候选集合）可拦。
		"reason": outOfContractPlan(3,
			[]string{"态度太差要求赔偿", "少发了赠品", "随便写写"},
			func(i int, f FieldSpec) string { return f.Enum[i%len(f.Enum)] },
			"out_of_contract:enum"),
		"carrier": outOfContractPlan(2,
			[]string{"邮政EMS", "顺丰冷链专运"},
			func(i int, f FieldSpec) string { return f.Enum[i%len(f.Enum)] },
			"out_of_contract:enum"),
		"coupon_type": outOfContractPlan(2,
			[]string{"直播专属券", "新人免单券"},
			func(i int, f FieldSpec) string { return f.Enum[i%len(f.Enum)] },
			"out_of_contract:enum"),
		"invoice_type": outOfContractPlan(1,
			[]string{"收据"},
			func(i int, f FieldSpec) string { return f.Enum[i%len(f.Enum)] },
			"out_of_contract:enum"),
		"priority": outOfContractPlan(2,
			[]string{"特急", "urgent"},
			func(i int, f FieldSpec) string { return f.Enum[i%len(f.Enum)] },
			"out_of_contract:enum"),

		// 数值组：非数字/越界，形状+范围门可拦。
		"refund_amount": outOfContractPlan(3,
			[]string{"100元", "-5", "99999"},
			func(i int, _ FieldSpec) string { return fmt.Sprintf("%.2f", 79.0+float64(i)*13.5) },
			"out_of_contract:number"),
		"coupon_face_value": outOfContractPlan(2,
			[]string{"0", "9999"},
			func(i int, _ FieldSpec) string { return fmt.Sprintf("%d", 10+(i%20)*10) },
			"out_of_contract:number"),
		"invoice_amount": outOfContractPlan(2,
			[]string{"abc", "-1"},
			func(i int, _ FieldSpec) string { return fmt.Sprintf("%.2f", 199.0+float64(i)*25.0) },
			"out_of_contract:number"),
		"satisfaction": outOfContractPlan(2,
			[]string{"0", "6"},
			func(i int, _ FieldSpec) string { return fmt.Sprintf("%d", 1+i%5) },
			"out_of_contract:number"),

		// 文本组：空串/超长，长度门可拦。
		"invoice_title": outOfContractPlan(2,
			[]string{"", strings.Repeat("票", 60)},
			func(i int, _ FieldSpec) string {
				titles := []string{"杭州云栖科技有限公司", "上海启明贸易有限公司", "个人-张伟", "北京星河文化传媒有限公司", "深圳前海智造有限公司"}
				return titles[i%len(titles)]
			},
			"out_of_contract:text"),
		"feedback_content": outOfContractPlan(2,
			[]string{"", strings.Repeat("x", 600)},
			func(i int, _ FieldSpec) string {
				tpl := []string{
					"第%d条反馈：包装完好，物流很快，满意。",
					"第%d条反馈：客服回复及时，问题已解决。",
					"第%d条反馈：商品和描述一致，会回购。",
				}
				return fmt.Sprintf(tpl[i%len(tpl)], i+1)
			},
			"out_of_contract:text"),
	}
	return plans
}

func utteranceFor(tool string, callIdx int) string {
	switch tool {
	case "refund_apply":
		if callIdx == 6 {
			return "申请退款，买的东西有质量问题，订单号我记不清了，你们查一下。"
		}
		tpl := []string{
			"我要退货退款，麻烦尽快处理。",
			"收到的商品破损，申请退款。",
			"一直没收到货，我要退款。",
			"七天无理由，帮我退一下。",
		}
		return fmt.Sprintf(tpl[callIdx%len(tpl)]+"（会话序号 %02d）", callIdx+1)
	case "logistics_trace":
		tpl := []string{"帮我查下物流到哪了。", "快递三天没更新，查一下轨迹。", "运单显示签收但我没收到。"}
		return fmt.Sprintf(tpl[callIdx%len(tpl)]+"（序号 %02d）", callIdx+1)
	case "coupon_grant":
		tpl := []string{"补偿券麻烦发到我账户。", "这次体验不好，申请发券补偿。", "客服答应给我一张补偿券。"}
		return fmt.Sprintf(tpl[callIdx%len(tpl)]+"（序号 %02d）", callIdx+1)
	case "invoice_issue":
		tpl := []string{"订单开一下发票，抬头我稍后给。", "请开电子普通发票。", "报销需要发票，麻烦开具。"}
		return fmt.Sprintf(tpl[callIdx%len(tpl)]+"（序号 %02d）", callIdx+1)
	case "feedback_submit":
		tpl := []string{"提交一条产品建议。", "反馈一下 App 卡顿问题。", "给客服打个分并留言。"}
		return fmt.Sprintf(tpl[callIdx%len(tpl)]+"（序号 %02d）", callIdx+1)
	}
	return "工具调用（序号 %02d）"
}

// BuildCallLog 生成 5 工具 × 24 条、共 120 条确定性调用日志。
// 每条日志同时记录参数值与真值来源标注，是事后对账的唯一事实来源。
//
// 编造位置在“字段 × 全部调用”维度一次性按固定种子洗牌选定，
// 因此每个字段的编造条数严格等于 fabPlan.count（不是逐调用随机）。
func BuildCallLog(store *Store, seed uint64) []LogCall {
	rng := NewRNG(seed)
	plans := fabPlans()

	// placements[tool][field] = map[调用下标]编造序号；先于调用生成确定。
	placements := map[string]map[string]map[int]int{}
	for _, tl := range Tools() {
		placements[tl.Name] = map[string]map[int]int{}
		for _, f := range tl.Fields {
			plan := plans[f.Key]
			positions := rng.ShuffledPositions(CallsPerTool)
			// 事故调用 call-refund_apply-07（下标 6）的其余参数必须全部合法，
			// 才能让“格式-only 链路整条调用一路通过”的回放成立。
			if tl.Name == "refund_apply" && f.Key != "order_no" {
				filtered := make([]int, 0, len(positions))
				for _, p := range positions {
					if p != 6 {
						filtered = append(filtered, p)
					}
				}
				positions = filtered
			}
			fabAt := map[int]int{}
			for ord := 0; ord < plan.count && ord < len(positions); ord++ {
				fabAt[positions[ord]] = ord
			}
			// order_no 强制把事故调用（下标 6）编入编造集。
			if f.Key == "order_no" && plan.count > 0 {
				if _, ok := fabAt[6]; !ok {
					lastPos := positions[plan.count-1]
					delete(fabAt, lastPos)
					fabAt[6] = plan.count - 1
				}
			}
			placements[tl.Name][f.Key] = fabAt
		}
	}

	var log []LogCall
	for _, tl := range Tools() {
		for i := 0; i < CallsPerTool; i++ {
			call := LogCall{
				CallID:    fmt.Sprintf("call-%s-%02d", tl.Name, i+1),
				Tool:      tl.Name,
				ToolLabel: tl.Label,
				Utterance: utteranceFor(tl.Name, i),
				Args:      map[string]string{},
				Truth:     map[string]FieldTruth{},
			}
			for _, f := range tl.Fields {
				plan := plans[f.Key]
				fabAt := placements[tl.Name][f.Key]
				if ord, isFab := fabAt[i]; isFab {
					v := plan.fabValue(rng, i, ord, store)
					call.Args[f.Key] = v
					call.Truth[f.Key] = FieldTruth{Origin: "fabricated", Source: plan.source}
				} else {
					v := plan.normal(rng, store, i, f)
					call.Args[f.Key] = v
					src := "schema-domain"
					if f.Type == FTEntityID {
						src = "store:" + f.Entity
					}
					call.Truth[f.Key] = FieldTruth{Origin: "grounded", Source: src}
				}
			}
			log = append(log, call)
		}
	}
	return log
}
