// Package toolcode 定义工具数字返回码的「逐工具语义契约」。
//
// 问题背景：模型侧曾把“返回码是否为 0”当作成功/失败的唯一判据——这在代码形态上
// 等价于只看 model.Result.Err 是否为 nil（internal/tools.Orchestrate 把工具函数的
// error 原样放进 Result.Err）。但工具返回码中存在 202 Accepted：它表示异步受理，
// 是非零码、却不是失败。零/非零二分把 202 与 400/403/429/503 等真实错误压成同一个
// “失败”类，于是异步任务被模型当成失败、触发重试，进而重复提交任务。
//
// 本包把「每个工具 × 每个返回码」的语义写成显式目录 Spec：分类器按 (tool, code)
// 查出互斥语义类 Class 与调用方动作 Action；可重试错误集合由目录派生，其基数等于
// 语义上可重试的返回码种数，并由测试钉死。
package toolcode

import "fmt"

// Class 是返回码的语义分类（按调用方决策划分；在本契约域内互斥且穷尽）。
type Class string

const (
	// ClassOK 码 0：同步成功，结果可直接采用。
	ClassOK Class = "ok"
	// ClassAccepted 码 202：异步受理，请求已进入任务队列，不是失败。
	ClassAccepted Class = "accepted"
	// ClassRetryable 可重试错误：限流/瞬时故障，退避后可安全重试。
	ClassRetryable Class = "retryable"
	// ClassPermanent 不可重试错误：请求参数或授权本身有问题，须先修复。
	ClassPermanent Class = "permanent"
	// ClassUnknown 语义目录未登记：fail-closed，升级告警，不得按零/非零想当然。
	ClassUnknown Class = "unknown"
)

// Action 是语义分类对应的调用方动作。
type Action string

const (
	ActionComplete Action = "complete" // 采用结果、结束
	ActionPoll     Action = "poll"     // 凭任务句柄轮询/等回调；禁止重提
	ActionRetry    Action = "retry"    // 退避 + 幂等键重试同一请求
	ActionFix      Action = "fix"      // 修正参数/凭证/权限后再调用
	ActionEscalate Action = "escalate" // 未知码：告警并人工介入
)

// Group 是一组示例工具。题目要求四组工具，每组两个，共八个示例工具。
type Group struct {
	ID   string
	Name string
}

// Groups 返回固定的四组工具划分。
func Groups() []Group {
	return []Group{
		{ID: "G1", Name: "知识检索组"},
		{ID: "G2", Name: "异步任务组"},
		{ID: "G3", Name: "写入变更组"},
		{ID: "G4", Name: "外部集成组"},
	}
}

// Spec 是「某个工具对某个返回码」的一条语义说明——也就是必须写进工具说明、
// 并随工具演进维护的最小单元。零/非零二分策略不需要任何 Spec；语义分类需要
// 为每个 (tool, code) 维护一条，这正是维护成本的来源（见报告 §4 与 maintenance 表）。
type Spec struct {
	Group     string
	Tool      string
	Code      int
	Class     Class
	Retryable bool
	Action    Action
	// Meaning 是该码在该工具语境下的中文语义。
	Meaning string
	// Hint 是动作细节：轮询句柄、退避/幂等要求、修复项等，逐工具不同。
	Hint string
}

// Catalog 是逐工具语义目录（(tool, code) -> Spec）。
type Catalog struct {
	specs map[string]Spec
	order []Spec
}

func specKey(tool string, code int) string { return fmt.Sprintf("%s#%d", tool, code) }

// NewCatalog 建空目录。
func NewCatalog() *Catalog { return &Catalog{specs: map[string]Spec{}} }

// Register 登记一条语义；同一 (tool, code) 重复登记或字段不全返回错误，
// 让说明漂移在启动/测试期就暴露，而不是在线上静默生效。
func (c *Catalog) Register(s Spec) error {
	if s.Tool == "" {
		return fmt.Errorf("toolcode: 空工具名")
	}
	if s.Class == "" {
		return fmt.Errorf("toolcode: %s 缺少语义类", specKey(s.Tool, s.Code))
	}
	k := specKey(s.Tool, s.Code)
	if _, ok := c.specs[k]; ok {
		return fmt.Errorf("toolcode: 语义重复登记 %s", k)
	}
	c.specs[k] = s
	c.order = append(c.order, s)
	return nil
}

// MustRegister 登记语义，失败即 panic（仅用于构造固定契约表）。
func (c *Catalog) MustRegister(s Spec) {
	if err := c.Register(s); err != nil {
		panic(err)
	}
}

// Specs 按登记顺序返回全部语义条目。
func (c *Catalog) Specs() []Spec { return append([]Spec(nil), c.order...) }

// Lookup 查 (tool, code) 的语义；未登记返回 false。
func (c *Catalog) Lookup(tool string, code int) (Spec, bool) {
	s, ok := c.specs[specKey(tool, code)]
	return s, ok
}

// Classify 是语义分类器：命中目录返回登记的类与动作；未登记返回
// ClassUnknown + ActionEscalate（fail-closed），绝不回退到“非零即失败”。
func (c *Catalog) Classify(tool string, code int) (Spec, Class, Action) {
	if s, ok := c.Lookup(tool, code); ok {
		return s, s.Class, s.Action
	}
	missing := Spec{
		Tool: tool, Code: code, Class: ClassUnknown, Action: ActionEscalate,
		Meaning: "语义目录未登记该返回码",
		Hint:    "不得按零/非零想当然；先在工具说明与本目录补语义并加测试，再放行",
	}
	return missing, ClassUnknown, ActionEscalate
}

// RetryableCodes 返回目录中所有「语义上可重试」的不同返回码构成的集合。
// 集合的元素是码值；其基数 RetryableCodeCount 必须等于语义上可重试的返回码种数。
func (c *Catalog) RetryableCodes() map[int]bool {
	out := map[int]bool{}
	for _, s := range c.order {
		if s.Class == ClassRetryable || s.Retryable {
			out[s.Code] = true
		}
	}
	return out
}

// RetryableCodeCount 返回语义上可重试的返回码种数（= RetryableCodes() 的基数）。
func (c *Catalog) RetryableCodeCount() int { return len(c.RetryableCodes()) }
