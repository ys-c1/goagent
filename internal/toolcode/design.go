package toolcode

import "fmt"

// 题目规定的码域：码 0 为成功；非零码恰取五种，其中 202 是异步受理。
const (
	CodeOK          = 0
	CodeAccepted    = 202 // 异步受理（非失败）
	CodeBadRequest  = 400 // 请求非法（不可重试）
	CodeForbidden   = 403 // 授权不足（不可重试）
	CodeRateLimited = 429 // 限流（可重试）
	CodeUnavailable = 503 // 服务暂不可用（可重试）
)

// NonZeroCodes 是本题示例使用的五种非零返回码（固定顺序）。
var NonZeroCodes = []int{CodeAccepted, CodeBadRequest, CodeForbidden, CodeRateLimited, CodeUnavailable}

// AllCodes 是码域完整顺序（0 + 五种非零）。
func AllCodes() []int {
	return append([]int{CodeOK}, NonZeroCodes...)
}

// codeSemantic 是五个非零码的全局语义骨架；逐工具的中文说明与动作细节
// 由 ToolDesign.Docs 覆盖/补充——同一码在不同工具里的处置提示并不相同
// （例如 202 有的给轮询句柄、有的给回调地址；503 在支付工具上要求先查单再带幂等键重试）。
type codeSemantic struct {
	Class     Class
	Retryable bool
	Action    Action
	Name      string
}

var codeSemantics = map[int]codeSemantic{
	CodeAccepted:    {ClassAccepted, false, ActionPoll, "异步受理 Accepted"},
	CodeBadRequest:  {ClassPermanent, false, ActionFix, "请求参数非法 Bad Request"},
	CodeForbidden:   {ClassPermanent, false, ActionFix, "授权不足 Forbidden"},
	CodeRateLimited: {ClassRetryable, true, ActionRetry, "触发限流 Too Many Requests"},
	CodeUnavailable: {ClassRetryable, true, ActionRetry, "服务暂不可用 Service Unavailable"},
}

// CodeDoc 是某个工具对某个码的逐工具说明（写进工具说明文档的文案）。
type CodeDoc struct {
	Meaning string
	Hint    string
}

// ToolDesign 是一个示例工具的固定设计：所属组、调用总数在六个码上的
// 确定性计数矩阵，以及各码的逐工具语义文案。计数之和恒为 CallsPerTool。
type ToolDesign struct {
	GroupID string
	Group   string
	Tool    string
	Title   string
	// Counts[code] = 该工具在日志中该码的调用次数；未出现的码为 0。
	Counts map[int]int
	Docs   map[int]CodeDoc
}

// CallsPerTool 是每个示例工具的调用条数（8 × 200 = 1600 条总日志）。
const CallsPerTool = 200

// DesignTools 返回四组 × 每组两个 = 八个示例工具的固定设计。
//
// 计数矩阵是刻意钉死的设计（不是随机抽样）：所有比率都能由计数精确复算，
// 测试与独立审计脚本对同一矩阵各自聚合，数字必须完全一致。
func DesignTools() []ToolDesign {
	return []ToolDesign{
		// ── G1 知识检索组：同步读工具，不产生 202 ─────────────────────────
		{
			GroupID: "G1", Group: "知识检索组", Tool: "kb_search", Title: "知识库 BM25 检索",
			Counts: map[int]int{CodeOK: 150, CodeBadRequest: 12, CodeRateLimited: 24, CodeUnavailable: 14},
			Docs: map[int]CodeDoc{
				CodeOK:          {Meaning: "检索完成，返回命中片段列表", Hint: "直接采用 hits 进入提示词上下文"},
				CodeBadRequest:  {Meaning: "查询串为空或 top_k 越界", Hint: "修正 query/top_k 参数，不要原样重试"},
				CodeRateLimited: {Meaning: "检索 QPS 超租户配额（文档中约定超限返回 429）", Hint: "按 Retry-After 指数退避后重试"},
				CodeUnavailable: {Meaning: "倒排/重排后端暂不可用", Hint: "退避重试；只读查询，重试无副作用"},
			},
		},
		{
			GroupID: "G1", Group: "知识检索组", Tool: "doc_read", Title: "文档正文读取",
			Counts: map[int]int{CodeOK: 160, CodeForbidden: 18, CodeRateLimited: 10, CodeUnavailable: 12},
			Docs: map[int]CodeDoc{
				CodeOK:          {Meaning: "文档正文读取成功", Hint: "按版本号缓存，无需重复拉取"},
				CodeForbidden:   {Meaning: "当前租户无权访问该文档（跨租户隔离）", Hint: "换有权凭证或走授权流程，重试无效"},
				CodeRateLimited: {Meaning: "文档存储读限流", Hint: "退避重试"},
				CodeUnavailable: {Meaning: "文档存储超时", Hint: "退避重试；可改读缓存副本"},
			},
		},
		// ── G2 异步任务组：提交类工具，202 占比最高 ───────────────────────
		{
			GroupID: "G2", Group: "异步任务组", Tool: "export_report", Title: "报表导出（异步任务）",
			Counts: map[int]int{CodeOK: 110, CodeAccepted: 60, CodeBadRequest: 10, CodeRateLimited: 12, CodeUnavailable: 8},
			Docs: map[int]CodeDoc{
				CodeOK:          {Meaning: "小报表同步生成并返回下载链接", Hint: "直接下载"},
				CodeAccepted:    {Meaning: "导出任务已受理，返回 job_id（202 不是失败）", Hint: "凭 job_id 轮询 /v1/exports/jobs/{id}；严禁把同一导出重复提交"},
				CodeBadRequest:  {Meaning: "时间范围/格式参数非法", Hint: "修正导出规格后重新提交"},
				CodeRateLimited: {Meaning: "并发导出任务数超限", Hint: "退避后重试提交，带幂等键"},
				CodeUnavailable: {Meaning: "任务队列暂不可用", Hint: "退避重试提交；带幂等键防重复建任务"},
			},
		},
		{
			GroupID: "G2", Group: "异步任务组", Tool: "batch_index", Title: "批量文档索引（异步任务）",
			Counts: map[int]int{CodeOK: 90, CodeAccepted: 80, CodeForbidden: 14, CodeRateLimited: 8, CodeUnavailable: 8},
			Docs: map[int]CodeDoc{
				CodeOK:          {Meaning: "小批量索引同步完成", Hint: "确认索引版本"},
				CodeAccepted:    {Meaning: "批量索引任务已入队，返回 task_id", Hint: "轮询任务进度或等完成回调；重复提交会产生重复索引任务"},
				CodeForbidden:   {Meaning: "对目标索引没有写权限", Hint: "申请索引写权限，重试无效"},
				CodeRateLimited: {Meaning: "索引写入限流", Hint: "退避重试"},
				CodeUnavailable: {Meaning: "索引集群暂不可用", Hint: "退避重试；按 doc_id upsert 天然幂等"},
			},
		},
		// ── G3 写入变更组 ────────────────────────────────────────────────
		{
			GroupID: "G3", Group: "写入变更组", Tool: "create_ticket", Title: "工单创建（同步写）",
			Counts: map[int]int{CodeOK: 155, CodeBadRequest: 20, CodeForbidden: 10, CodeUnavailable: 15},
			Docs: map[int]CodeDoc{
				CodeOK:          {Meaning: "工单创建成功，返回 ticket_id", Hint: "登记工单，不要重复创建"},
				CodeBadRequest:  {Meaning: "标题/优先级/字段校验失败", Hint: "按错误明细改字段后再提交"},
				CodeForbidden:   {Meaning: "当前角色无权建单", Hint: "换账号或申请权限"},
				CodeUnavailable: {Meaning: "工单服务暂时不可用", Hint: "带客户端幂等键重试，避免重复建单"},
			},
		},
		{
			GroupID: "G3", Group: "写入变更组", Tool: "webhook_send", Title: "Webhook 投递（异步队列）",
			Counts: map[int]int{CodeOK: 120, CodeAccepted: 40, CodeBadRequest: 12, CodeRateLimited: 16, CodeUnavailable: 12},
			Docs: map[int]CodeDoc{
				CodeOK:          {Meaning: "Webhook 已同步投递并收到 2xx 回执", Hint: "记录投递成功"},
				CodeAccepted:    {Meaning: "投递已进入异步队列（202 不是发送失败）", Hint: "等投递回调或查投递记录；勿当失败重发，否则接收方重复收到"},
				CodeBadRequest:  {Meaning: "回调 URL 非法或载荷不符合 schema", Hint: "修正 URL/载荷；重发同样失败"},
				CodeRateLimited: {Meaning: "对端或本端投递限流", Hint: "退避重试"},
				CodeUnavailable: {Meaning: "投递队列/对端暂不可用", Hint: "退避重试；投递按事件 ID 幂等"},
			},
		},
		// ── G4 外部集成组 ─────────────────────────────────────────────────
		{
			GroupID: "G4", Group: "外部集成组", Tool: "payment_charge", Title: "支付扣款（外部网关）",
			Counts: map[int]int{CodeOK: 140, CodeBadRequest: 15, CodeForbidden: 8, CodeUnavailable: 37},
			Docs: map[int]CodeDoc{
				CodeOK:          {Meaning: "扣款成功，返回交易号", Hint: "按交易号入账"},
				CodeBadRequest:  {Meaning: "金额/币种/卡参数非法", Hint: "修正支付参数；重试不会成功"},
				CodeForbidden:   {Meaning: "商户号被禁用或未开通该渠道", Hint: "联系支付运营，勿重试"},
				CodeUnavailable: {Meaning: "支付网关超时/503：请求可能已到达甚至已扣款", Hint: "必须带同一幂等键并先查单再决定重放，严禁无键整单重试（否则重复扣款）"},
			},
		},
		{
			GroupID: "G4", Group: "外部集成组", Tool: "llm_generate", Title: "大模型生成（外部推理服务）",
			Counts: map[int]int{CodeOK: 130, CodeBadRequest: 10, CodeForbidden: 12, CodeRateLimited: 30, CodeUnavailable: 18},
			Docs: map[int]CodeDoc{
				CodeOK:          {Meaning: "生成完成，返回补全文本与用量", Hint: "进入引用对齐/输出解析"},
				CodeBadRequest:  {Meaning: "prompt 超长或参数不合法", Hint: "裁剪上下文/改参数后重试"},
				CodeForbidden:   {Meaning: "该模型/租户未授权访问", Hint: "换已授权模型或申请权限"},
				CodeRateLimited: {Meaning: "推理 RPM/TPM 限流", Hint: "退避重试；可降级到更小模型"},
				CodeUnavailable: {Meaning: "推理服务暂时不可用", Hint: "指数退避重试；生成类请求无副作用，可安全重试"},
			},
		},
	}
}

// DefaultCatalog 由固定设计生成完整的逐工具语义目录：
// 每个工具登记码 0 一条 + 矩阵中实际出现的非零码各一条。
func DefaultCatalog() *Catalog {
	c := NewCatalog()
	for _, t := range DesignTools() {
		c.MustRegister(Spec{
			Group: t.GroupID, Tool: t.Tool, Code: CodeOK, Class: ClassOK,
			Action:  ActionComplete,
			Meaning: t.Title + " 调用成功（码 0）",
			Hint:    "结果可用；二分策略与语义策略在此码上判定一致",
		})
		for _, code := range NonZeroCodes {
			n := t.Counts[code]
			if n == 0 {
				continue
			}
			sem := codeSemantics[code]
			doc := t.Docs[code]
			c.MustRegister(Spec{
				Group: t.GroupID, Tool: t.Tool, Code: code,
				Class: sem.Class, Retryable: sem.Retryable, Action: sem.Action,
				Meaning: doc.Meaning, Hint: doc.Hint,
			})
		}
	}
	return c
}

// MatrixCheck 校验设计矩阵的结构约束，返回问题列表（空表示通过）。
func MatrixCheck(tools []ToolDesign) []string {
	var problems []string
	if len(tools) != 8 {
		problems = append(problems, fmt.Sprintf("示例工具数应为 8，实际 %d", len(tools)))
	}
	groups := map[string]int{}
	seenTool := map[string]bool{}
	nonZeroSeen := map[int]bool{}
	for _, t := range tools {
		groups[t.GroupID]++
		if seenTool[t.Tool] {
			problems = append(problems, "工具重复: "+t.Tool)
		}
		seenTool[t.Tool] = true
		sum := 0
		for code, n := range t.Counts {
			if n < 0 {
				problems = append(problems, fmt.Sprintf("%s 码 %d 计数为负", t.Tool, code))
			}
			if code != CodeOK {
				if !isNonZeroCode(code) {
					problems = append(problems, fmt.Sprintf("%s 出现码域外非零码 %d", t.Tool, code))
				}
				nonZeroSeen[code] = true
			}
			sum += n
		}
		if sum != CallsPerTool {
			problems = append(problems, fmt.Sprintf("%s 计数合计 %d ≠ %d", t.Tool, sum, CallsPerTool))
		}
	}
	if len(groups) != 4 {
		problems = append(problems, fmt.Sprintf("工具组数应为 4，实际 %d", len(groups)))
	}
	for gid, n := range groups {
		if n != 2 {
			problems = append(problems, fmt.Sprintf("组 %s 应有 2 个工具，实际 %d", gid, n))
		}
	}
	if len(nonZeroSeen) != len(NonZeroCodes) {
		problems = append(problems, fmt.Sprintf("非零码应恰为五种，实际出现 %v", nonZeroSeen))
	}
	return problems
}

func isNonZeroCode(code int) bool {
	for _, c := range NonZeroCodes {
		if c == code {
			return true
		}
	}
	return false
}
