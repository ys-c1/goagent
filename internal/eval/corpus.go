// Package eval 用固定语料和人工标注，度量词面召回在同义改写下的损失，
// 以及同义扩展带来的召回增益与无关块代价。
package eval

import "goagent/internal/model"

// Level 是改写程度。0 为原问，数值越大离原文词面越远。
type Level int

const (
	LevelOriginal Level = iota
	LevelLight
	LevelMedium
	LevelHeavy
)

var levelNames = [...]string{"L0 原问", "L1 轻度", "L2 中度", "L3 重度"}

func (l Level) String() string { return levelNames[l] }

// Variant 是同一意图的一种问法。
type Variant struct {
	Level  Level
	Query  string
	Method string // 该档改写的具体做法
}

// Topic 是一个意图，以及四种改写程度的问法。Relevant 为人工标注的答案块。
type Topic struct {
	ID       string
	Name     string
	Intent   string
	Relevant []string
	Variants []Variant
}

// Corpus 是 30 个知识块，按主题穿插，刻意让同义词在别的主题里出现。
var Corpus = []model.Chunk{
	{ID: "bill-1", DocID: "kb", Text: "重试必须携带幂等键，否则同一笔扣费请求会被重复处理。"},
	{ID: "bill-2", DocID: "kb", Text: "幂等键（又称防重令牌）由客户端生成，服务端按租户和业务单号去重，保存二十四小时。"},
	{ID: "bill-3", DocID: "kb", Text: "计费账单每天凌晨汇总，按租户维度出账，支持导出 CSV。"},
	{ID: "bill-4", DocID: "kb", Text: "支付回调可能乱序到达，必须校验签名后再更新订单状态。"},
	{ID: "bill-5", DocID: "kb", Text: "防重令牌泄露后应立即轮换，并吊销关联的客户端证书。"},
	{ID: "bill-6", DocID: "kb", Text: "退款申请需在支付成功后七天内提交，过期只能走人工审核。"},

	{ID: "quota-1", DocID: "kb", Text: "租户超限时接口返回 429，并附带 Retry-After 响应头。"},
	{ID: "quota-2", DocID: "kb", Text: "超额租户在次月一日恢复配额，恢复前写入请求继续返回 429，读取不受影响。"},
	{ID: "quota-3", DocID: "kb", Text: "数组越界会触发 panic，上线前必须开启边界检查。"},
	{ID: "quota-4", DocID: "kb", Text: "客户经理可以在后台调整企业客户的授信额度。"},
	{ID: "quota-5", DocID: "kb", Text: "限流器采用令牌桶算法，每秒补充一百个令牌。"},
	{ID: "quota-6", DocID: "kb", Text: "服务端熔断后，客户端应指数退避重试。"},

	{ID: "log-1", DocID: "kb", Text: "审计日志（又称操作记录）默认保留三十天，到期后自动归档到冷存储。"},
	{ID: "log-2", DocID: "kb", Text: "日志留存期限可按租户调整，最长三百六十五天，调整需审批。"},
	{ID: "log-3", DocID: "kb", Text: "DNS 解析记录缓存十分钟，修改后需等待 TTL 过期。"},
	{ID: "log-4", DocID: "kb", Text: "流水账目每晚对账，差异超过一元自动生成工单。"},
	{ID: "log-5", DocID: "kb", Text: "用户行为埋点写入消息队列，异步落盘到数据仓库。"},
	{ID: "log-6", DocID: "kb", Text: "追踪号可在网关日志中串联一次调用的全部下游请求。"},

	{ID: "auth-1", DocID: "kb", Text: "会话令牌（也叫访问凭证）过期后，可用刷新令牌换取新的访问凭证。"},
	{ID: "auth-2", DocID: "kb", Text: "刷新令牌有效期三十天，连续使用会滑动续期，但最长不超过九十天。"},
	{ID: "auth-3", DocID: "kb", Text: "身份凭据作废后必须重新登录，不能仅靠本地缓存恢复。"},
	{ID: "auth-4", DocID: "kb", Text: "客户端证书轮换期间，旧证书有二十四小时重叠窗口。"},
	{ID: "auth-5", DocID: "kb", Text: "订单状态更新使用乐观锁，版本号冲突时返回 409。"},
	{ID: "auth-6", DocID: "kb", Text: "网关在每个请求头注入追踪号，便于日志关联。"},

	{ID: "deploy-1", DocID: "kb", Text: "灰度发布（又称金丝雀发布）失败时，控制台一键回滚到上一版本。"},
	{ID: "deploy-2", DocID: "kb", Text: "回滚前必须确认数据库迁移可逆，否则需走备份恢复流程。"},
	{ID: "deploy-3", DocID: "kb", Text: "新版本分批上线，首批只放百分之一的流量，观察十分钟再扩大。"},
	{ID: "deploy-4", DocID: "kb", Text: "发布窗口固定在周二和周四，紧急修复需值班经理审批。"},
	{ID: "deploy-5", DocID: "kb", Text: "配置中心支持热更新，变更会推送到所有节点。"},
	{ID: "deploy-6", DocID: "kb", Text: "备份恢复演练每季度一次，恢复时间目标为四小时。"},
}

// Topics 是五个意图，每个意图四种问法。Relevant 由人工逐条判定：
// 只有直接回答该意图的块才标为相关，同主题但不答题的块不标。
var Topics = []Topic{
	{
		ID:       "idempotency",
		Name:     "幂等键的作用",
		Intent:   "询问幂等键用来解决什么问题",
		Relevant: []string{"bill-1", "bill-2"},
		Variants: []Variant{
			{LevelOriginal, "幂等键有什么用", "原样使用文档术语"},
			{LevelLight, "幂等键的作用是什么", "保留核心词，替换虚词与句式"},
			{LevelMedium, "重复提交怎么防止多次扣费", "核心动词换成同义说法，保留少量字面"},
			{LevelHeavy, "有人手滑点两遍，如何只收一份钱", "整体口语化，专业术语全部替换"},
		},
	},
	{
		ID:       "quota-status",
		Name:     "超限返回码",
		Intent:   "询问租户超限时返回什么状态码",
		Relevant: []string{"quota-1", "quota-2"},
		Variants: []Variant{
			{LevelOriginal, "租户超限返回什么状态码", "原样使用文档术语"},
			{LevelLight, "租户超过限额时返回哪个状态码", "保留租户、返回、状态码，改超限一词"},
			{LevelMedium, "客户用量越界时接口回什么错误码", "换主语与术语：客户/越界/错误码"},
			{LevelHeavy, "公司额度花超了，后台会回一个什么错误编号", "换主语与术语：公司/额度/花超/错误编号"},
		},
	},
	{
		ID:       "log-retention",
		Name:     "日志保留期限",
		Intent:   "询问日志默认保留多久",
		Relevant: []string{"log-1", "log-2"},
		Variants: []Variant{
			{LevelOriginal, "日志保留多少天", "原样使用文档术语"},
			{LevelLight, "审计日志保存多久", "保留日志，替换保留/多少天"},
			{LevelMedium, "操作流水存几个月", "日志换成操作流水，保留换成存"},
			{LevelHeavy, "系统里的老底子要留多长时间，过期会不会被清掉", "全部口语化，加入过期等歧义词"},
		},
	},
	{
		ID:       "session-renew",
		Name:     "会话续期",
		Intent:   "询问会话过期后如何续期",
		Relevant: []string{"auth-1", "auth-2"},
		Variants: []Variant{
			{LevelOriginal, "会话过期后怎么续期", "原样使用文档术语"},
			{LevelLight, "登录会话失效如何延长", "保留会话，失效/延长替换过期/续期"},
			{LevelMedium, "访问凭证到期了怎样换新的", "会话令牌换成访问凭证，续期换成换新"},
			{LevelHeavy, "登录凭据失效了，拿什么再换一张接着用", "全部换成凭据、换一张等口语说法"},
		},
	},
	{
		ID:       "rollback",
		Name:     "灰度回滚",
		Intent:   "询问灰度发布失败时如何回滚",
		Relevant: []string{"deploy-1", "deploy-2"},
		Variants: []Variant{
			{LevelOriginal, "灰度发布失败怎么回滚", "原样使用文档术语"},
			{LevelLight, "灰度发布出错如何撤回", "保留灰度发布，失败/回滚换成出错/撤回"},
			{LevelMedium, "新版本分批上线出问题怎么退回上一版", "灰度发布换成新版本分批上线，回滚换成退回上一版"},
			{LevelHeavy, "程序分批投放砸了，怎样退回老的那一版", "全部口语化，失败换成砸了"},
		},
	},
}
