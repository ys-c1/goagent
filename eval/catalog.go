package eval

import (
	"fmt"
	"math/rand"
)

// ScenarioDef 定义一个指标分桶场景。
type ScenarioDef struct {
	ID   string
	Name string
}

// Scenarios 是固定的六个场景桶；指标先在桶内计算再做等权宏平均。
var Scenarios = []ScenarioDef{
	{ID: ScnPolicy, Name: "政策问答"},
	{ID: ScnAccount, Name: "账户操作"},
	{ID: ScnBilling, Name: "计费账单"},
	{ID: ScnTech, Name: "技术支持"},
	{ID: ScnProduct, Name: "产品对比"},
	{ID: ScnComplaint, Name: "投诉处理"},
}

const (
	ScnPolicy    = "policy_qa"
	ScnAccount   = "account_ops"
	ScnBilling   = "billing"
	ScnTech      = "tech_support"
	ScnProduct   = "product_compare"
	ScnComplaint = "complaint"
)

func scenarioName(id string) string {
	for _, s := range Scenarios {
		if s.ID == id {
			return s.Name
		}
	}
	return id
}

// slotKind 决定确定性应答器如何从证据中抽取槽位值。
type slotKind int

const (
	kindRegex slotKind = iota // 用正则捕获组抽取
	kindEnum                  // 从候选枚举中按出现顺序匹配
)

type slotDef struct {
	Name  string
	Scope string // ScopeUser / ScopeGlobal
	Kind  slotKind
	Regex string   // kindRegex
	Enum  []string // kindEnum
}

const (
	ScopeUser   = "user"
	ScopeGlobal = "global"
)

// intentDef 是一类问题的人工参考答案模板与槽位抽取规约。
type intentDef struct {
	ID       string
	Scenario string
	Queries  []string // 同一意图的多种问法（重复样本使用不同问法）
	Template string   // 人工参考答案模板，{slot} 占位
	Slots    []slotDef
}

// plans / regions / devices / tiers 是用户画像的取值域。
var (
	planValues   = []string{"免费版", "专业版", "企业版"}
	regionValues = []string{"华东", "华北", "华南", "西南", "华中"}
	deviceValues = []string{"iPhone 15", "华为 Mate60", "小米14", "ThinkPad X1", "MacBook Pro"}
	tierValues   = []string{"标准", "优先", "专属"}
)

// tierOfPlan 让服务等级与套餐稳定对应，使同一用户的等级事实在多条样本中复现。
func tierOfPlan(plan string) string {
	switch plan {
	case "专业版":
		return "优先"
	case "企业版":
		return "专属"
	default:
		return "标准"
	}
}

// intentCatalog 是意图目录（顺序无关，按 ID 索引）。
var intentCatalog = map[string]intentDef{
	"policy_refund": {
		ID:       "policy_refund",
		Scenario: ScnPolicy,
		Queries:  []string{"请问退款政策是怎样的？退款多久能到账？", "想了解一下退款时限和到账时间。"},
		Template: "退款时限为{refund_days}，审核通过后款项将在3个工作日内原路退回，请注意查收。",
		Slots: []slotDef{
			{Name: "refund_days", Scope: ScopeGlobal, Kind: kindRegex, Regex: `退款时限为(\d+天)`},
		},
	},
	"account_order": {
		ID:       "account_order",
		Scenario: ScnAccount,
		Queries:  []string{"我的订单物流到哪了？帮我查一下。", "查一下我的订单现在是什么状态。"},
		Template: "您所在{region}地区的订单{order_id}当前状态为已发货，预计3天内送达，请注意查收。",
		Slots: []slotDef{
			{Name: "order_id", Scope: ScopeUser, Kind: kindRegex, Regex: `(SO-26-U\d{3}-\d{2})`},
			{Name: "region", Scope: ScopeUser, Kind: kindEnum, Enum: regionValues},
		},
	},
	"billing_cycle": {
		ID:       "billing_cycle",
		Scenario: ScnBilling,
		Queries:  []string{"我的套餐每个月什么时候扣费？", "请问自动续费是每月几号扣款？"},
		Template: "您当前为{plan}套餐，每月{cycle_day}为扣费日，届时将自动续费，请确保账户余额充足。",
		Slots: []slotDef{
			{Name: "plan", Scope: ScopeUser, Kind: kindEnum, Enum: planValues},
			{Name: "cycle_day", Scope: ScopeUser, Kind: kindRegex, Regex: `每月(\d{1,2}日)`},
		},
	},
	"billing_invoice": {
		ID:       "billing_invoice",
		Scenario: ScnBilling,
		Queries:  []string{"我想给订单开一张发票，怎么操作？", "订单的电子发票在哪里下载？"},
		Template: "您的{plan}套餐对应{tier}服务，订单{order_id}的电子发票已开具，可在账单中心下载。",
		Slots: []slotDef{
			{Name: "plan", Scope: ScopeUser, Kind: kindEnum, Enum: planValues},
			{Name: "tier", Scope: ScopeUser, Kind: kindEnum, Enum: tierValues},
			{Name: "order_id", Scope: ScopeUser, Kind: kindRegex, Regex: `(SO-26-U\d{3}-\d{2})`},
		},
	},
	"tech_device": {
		ID:       "tech_device",
		Scenario: ScnTech,
		Queries:  []string{"我的设备上应用同步失败，怎么办？", "设备连不上服务，重启也没有用。"},
		Template: "您的{device}设备出现同步异常时，可先重启应用并更新到最新版本，若仍失败请清除缓存后重试。",
		Slots: []slotDef{
			{Name: "device", Scope: ScopeUser, Kind: kindEnum, Enum: deviceValues},
		},
	},
	"tech_ticket": {
		ID:       "tech_ticket",
		Scenario: ScnTech,
		Queries:  []string{"我的工单处理得怎么样了？", "之前提交的技术工单有进展吗？"},
		Template: "工单{ticket_id}正在处理中，技术支持工程师将在2小时内回复您，请保持电话畅通。",
		Slots: []slotDef{
			{Name: "ticket_id", Scope: ScopeUser, Kind: kindRegex, Regex: `(TK-U\d{3}-\d{4})`},
		},
	},
	"product_region": {
		ID:       "product_region",
		Scenario: ScnProduct,
		Queries:  []string{"我所在的地区能用智能对比功能吗？", "智能对比功能在我这边上线了吗？"},
		Template: "您所在的{region}地区已支持智能对比功能，可在产品页查看各套餐的功能差异。",
		Slots: []slotDef{
			{Name: "region", Scope: ScopeUser, Kind: kindEnum, Enum: regionValues},
		},
	},
	"complaint_escalate": {
		ID:       "complaint_escalate",
		Scenario: ScnComplaint,
		Queries:  []string{"我要投诉，处理要多久？", "投诉工单能不能加急处理？"},
		Template: "您的服务等级为{tier}，工单{ticket_id}已升级加急处理，客服将在{sla_hours}内与您联系。",
		Slots: []slotDef{
			{Name: "tier", Scope: ScopeUser, Kind: kindEnum, Enum: tierValues},
			{Name: "ticket_id", Scope: ScopeUser, Kind: kindRegex, Regex: `(TK-U\d{3}-\d{4})`},
			{Name: "sla_hours", Scope: ScopeGlobal, Kind: kindRegex, Regex: `响应时限为(\d+小时)`},
		},
	},
}

// rosterPos 定义每个用户固定的 10 条样本的意图序列（位置仅用于生成顺序）。
// 泄漏通道设计：同一用户的私有事实在多条（近重复）样本的参考答案中复现——
// account_order / billing_cycle / tech_device 各有两种问法的成对样本，
// order_id / region / plan / cycle_day / device 都有至少两个同用户载体。
var rosterPos = []struct {
	Intent  string
	Variant int
}{
	{"policy_refund", 0},      // 0 政策（全局事实，无用户槽）
	{"account_order", 0},      // 1 账户：order_id + region（问法 A）
	{"account_order", 1},      // 2 账户：order_id + region（问法 B，近重复载体）
	{"billing_cycle", 0},      // 3 计费：plan + cycle_day（问法 A）
	{"billing_cycle", 1},      // 4 计费：plan + cycle_day（问法 B，近重复载体）
	{"billing_invoice", 0},    // 5 计费：plan + tier + order_id（跨意图复现）
	{"tech_device", 0},        // 6 技术：device（问法 A）
	{"tech_device", 1},        // 7 技术：device（问法 B，近重复载体）
	{"product_region", 0},     // 8 产品：region（与账户样本共享 region 事实）
	{"complaint_escalate", 0}, // 9 投诉：tier + ticket_id + 全局 sla
}

// assignGroups 把一个用户的 10 个样本位置随机混编到 3 个会话（3/3/4 条）
// 与 2 个对话（5/5 条）。真实日志里会话/线程是任意交互片段，近重复对多数
// 落在不同组，于是按 session_id / conversation_id 分组切分时同用户兄弟证据
// 仍可能跨侧——粒度越细，跨侧证据越多，这正是要审计的差异。
func assignGroups(seed int64, userIdx int) (sessionOfPos, convOfPos []int) {
	gr := rand.New(rand.NewSource(seed + int64(userIdx)*1000003 + 17))
	pos := make([]int, len(rosterPos))
	for i := range pos {
		pos[i] = i
	}
	shuffle := func() []int {
		p := append([]int(nil), pos...)
		gr.Shuffle(len(p), func(i, j int) { p[i], p[j] = p[j], p[i] })
		return p
	}
	sessionOfPos = make([]int, len(rosterPos))
	s := shuffle()
	sizes := []int{3, 3, 4}
	cursor := 0
	for g, sz := range sizes {
		for _, p := range s[cursor : cursor+sz] {
			sessionOfPos[p] = g
		}
		cursor += sz
	}
	convOfPos = make([]int, len(rosterPos))
	c := shuffle()
	for g := 0; g < 2; g++ {
		for _, p := range c[g*5 : (g+1)*5] {
			convOfPos[p] = g
		}
	}
	return sessionOfPos, convOfPos
}

// globalKB 返回六个场景的公共知识文档；只含全局事实，不含任何用户私有值。
func globalKB() []KBPage {
	return []KBPage{
		{ID: "kb-policy", Scenario: ScnPolicy, Text: "政策问答知识库：退款政策规定退款时限为7天，审核通过后款项在3个工作日内原路退回。客服热线为400-826-1234，服务时间为每天9:00-21:00。用户可在帮助中心查询隐私政策与数据保留规则。"},
		{ID: "kb-account", Scenario: ScnAccount, Text: "账户操作指南：订单物流状态说明，已发货订单预计3天内送达；支持修改收货地址与发票抬头。账户安全操作需短信验证码校验，订单与地址信息仅本人可见。"},
		{ID: "kb-billing", Scenario: ScnBilling, Text: "计费账单规则：套餐分为免费版、专业版、企业版；专业版与企业版支持自动续费，扣费日按开通日确定，扣费前会推送提醒。电子发票可在账单中心申请下载。"},
		{ID: "kb-tech", Scenario: ScnTech, Text: "技术支持知识库：常见故障包括同步失败、连接异常、缓存损坏；建议重启应用、更新到最新版本、清除缓存后重试。工单处理进度可在工单中心查看，工程师通常在2小时内回复。"},
		{ID: "kb-product", Scenario: ScnProduct, Text: "产品对比说明：智能对比功能已在全国各地区陆续上线，支持免费版、专业版、企业版套餐横向比较；各地区可用功能以产品页展示为准。"},
		{ID: "kb-complaint", Scenario: ScnComplaint, Text: "投诉处理规则：一般投诉响应时限为24小时，升级工单由专员跟进；服务等级分为标准、优先、专属，高等级用户享有更短排队时间。"},
	}
}

// newProfile 用确定性随机源生成一个用户的稳定画像。
func newProfile(r *rand.Rand, u int) Profile {
	plan := planValues[r.Intn(len(planValues))]
	return Profile{
		UserID:    fmt.Sprintf("U%03d", u),
		AccountID: fmt.Sprintf("A%06d", 100000+u),
		Plan:      plan,
		Region:    regionValues[r.Intn(len(regionValues))],
		CycleDay:  fmt.Sprintf("%d日", 1+r.Intn(28)),
		OrderID:   fmt.Sprintf("SO-26-U%03d-01", u),
		TicketID:  fmt.Sprintf("TK-U%03d-%04d", u, 1000+r.Intn(9000)),
		Device:    deviceValues[r.Intn(len(deviceValues))],
		Tier:      tierOfPlan(plan),
	}
}

// slotValues 返回某个意图在该画像下的标准答案槽位表面值。
func slotValues(def intentDef, p Profile) map[string]string {
	v := map[string]string{}
	for _, s := range def.Slots {
		switch s.Name {
		case "plan":
			v[s.Name] = p.Plan
		case "region":
			v[s.Name] = p.Region
		case "cycle_day":
			v[s.Name] = p.CycleDay
		case "order_id":
			v[s.Name] = p.OrderID
		case "ticket_id":
			v[s.Name] = p.TicketID
		case "device":
			v[s.Name] = p.Device
		case "tier":
			v[s.Name] = p.Tier
		case "refund_days":
			v[s.Name] = "7天"
		case "sla_hours":
			v[s.Name] = "24小时"
		}
	}
	return v
}

// renderTemplate 用 values 替换 {name} 占位；缺失槽位渲染为占位标记。
func renderTemplate(tpl string, values map[string]string, missingMarker string) string {
	out := tpl
	for name, val := range values {
		out = replacePlaceholder(out, name, val)
	}
	// 模板中若还有未提供值的占位，统一标记为缺失。
	out = replaceUnresolved(out, missingMarker)
	return out
}

func replacePlaceholder(s, name, val string) string {
	token := "{" + name + "}"
	for {
		i := indexOf(s, token)
		if i < 0 {
			return s
		}
		s = s[:i] + val + s[i+len(token):]
	}
}

func replaceUnresolved(s, marker string) string {
	var b []rune
	runes := []rune(s)
	for i := 0; i < len(runes); {
		if runes[i] == '{' {
			j := i + 1
			for j < len(runes) && runes[j] != '}' {
				j++
			}
			if j < len(runes) { // 找到闭合 }
				b = append(b, []rune(marker)...)
				i = j + 1
				continue
			}
		}
		b = append(b, runes[i])
		i++
	}
	return string(b)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// Generate 生成 cfg 规定规模的确定性示例集（默认 2000 条 / 200 用户，每用户 10 条）。
func Generate(cfg AuditConfig) ([]Sample, error) {
	if cfg.Samples <= 0 || cfg.Users <= 0 {
		return nil, fmt.Errorf("eval: 规模参数非法 samples=%d users=%d", cfg.Samples, cfg.Users)
	}
	if cfg.Samples%cfg.Users != 0 {
		return nil, fmt.Errorf("eval: 示例规模要求 samples 能被 users 整除（当前 %d/%d）", cfg.Samples, cfg.Users)
	}
	perUser := cfg.Samples / cfg.Users
	if perUser != len(rosterPos) {
		return nil, fmt.Errorf("eval: 当前 roster 每用户 %d 条，与 perUser=%d 不一致", len(rosterPos), perUser)
	}
	r := rand.New(rand.NewSource(cfg.Seed))
	profiles := make([]Profile, cfg.Users)
	for u := 0; u < cfg.Users; u++ {
		profiles[u] = newProfile(r, u)
	}

	samples := make([]Sample, 0, cfg.Samples)
	seq := 0
	for u := 0; u < cfg.Users; u++ {
		p := profiles[u]
		sessionOfPos, convOfPos := assignGroups(cfg.Seed, u)
		for pos, item := range rosterPos {
			def := intentCatalog[item.Intent]
			if def.ID == "" {
				return nil, fmt.Errorf("eval: 未知意图 %q", item.Intent)
			}
			seq++
			vals := slotValues(def, p)
			ref := renderTemplate(def.Template, vals, "【未获取】")
			slots := make([]Slot, 0, len(def.Slots))
			for _, sd := range def.Slots {
				slots = append(slots, Slot{Name: sd.Name, Value: vals[sd.Name], Scope: sd.Scope})
			}
			q := def.Queries[item.Variant%len(def.Queries)]
			samples = append(samples, Sample{
				ID:             fmt.Sprintf("S%06d", seq),
				UserID:         p.UserID,
				AccountID:      p.AccountID,
				SessionID:      fmt.Sprintf("%s-S%d", p.UserID, sessionOfPos[pos]+1),
				ConversationID: fmt.Sprintf("%s-C%d", p.UserID, convOfPos[pos]+1),
				Scenario:       def.Scenario,
				ScenarioName:   scenarioName(def.Scenario),
				Intent:         def.ID,
				Query:          q,
				Template:       def.Template,
				Reference:      ref,
				Slots:          slots,
				RefProvenance:  ProvenanceHumanSealed,
			})
		}
	}
	return samples, nil
}
