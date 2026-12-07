// Package orchsim 用一个固定的多实体工具编排数据集，复现并核对
// “写先于读导致读到旧值”的问题，以及按读写属性重排后的效果。
//
// 约定：
//   - 每次编排（Batch）开始时对实体存储拍快照，读工具读到的是快照值；
//     同一次编排内更早执行的同实体写工具会让该次读变为 stale（旧值）。
//   - 同一实体的读、写工具必须在同一次编排内成对出现（见 tools.ValidatePairs）；
//     只在本批读取、不写入的实体可以单读，天然读到快照、不会旧值。
package orchsim

import (
	"goagent/internal/model"
	"goagent/internal/tools"
)

// 实体名。
const (
	EntAccount = "account"
	EntBilling = "billing"
	EntOrder   = "order"
	EntProfile = "profile"
	EntQuota   = "quota"
)

// 工具名。刻意混用不同动词，使字典序下只有部分实体的写排在同实体读之前：
//
//	set_billing   < view_billing    （billing 写在前 → 可旧值）
//	create_order  < get_order       （order   写在前 → 可旧值）
//	put_quota     < query_quota     （quota   写在前 → 可旧值）
//	get_account   < update_account  （account 读在前 → 字典序也不旧值）
//	load_profile  < save_profile    （profile 读在前 → 字典序也不旧值）
const (
	GetAccount    = "get_account"
	UpdateAccount = "update_account"
	ViewBilling   = "view_billing"
	SetBilling    = "set_billing"
	GetOrder      = "get_order"
	CreateOrder   = "create_order"
	LoadProfile   = "load_profile"
	SaveProfile   = "save_profile"
	QueryQuota    = "query_quota"
	PutQuota      = "put_quota"
)

// Batch 是一次编排：同一实体的读写都在这一次内成对出现。
type Batch struct {
	Name  string
	Calls []model.Call
}

// NewRegistry 注册带读写属性与实体声明的 10 个工具。
func NewRegistry() *tools.Registry {
	r := tools.NewRegistry()
	specs := []struct {
		name, ent string
		mode      tools.Mode
	}{
		{GetAccount, EntAccount, tools.ModeRead}, {UpdateAccount, EntAccount, tools.ModeWrite},
		{ViewBilling, EntBilling, tools.ModeRead}, {SetBilling, EntBilling, tools.ModeWrite},
		{GetOrder, EntOrder, tools.ModeRead}, {CreateOrder, EntOrder, tools.ModeWrite},
		{LoadProfile, EntProfile, tools.ModeRead}, {SaveProfile, EntProfile, tools.ModeWrite},
		{QueryQuota, EntQuota, tools.ModeRead}, {PutQuota, EntQuota, tools.ModeWrite},
	}
	for _, s := range specs {
		s := s
		// Fn 在本模拟里不参与计数，注册仅要求非 nil。
		_ = r.Register(tools.Tool{
			Name:   s.name,
			Mode:   s.mode,
			Entity: s.ent,
			Fn:     func(string) (string, error) { return "ok", nil },
		})
	}
	return r
}

// Dataset 返回固定的 10 次编排。
//
// 结构：B1–B5 是 5 个实体各自的“读后写”专属批次（每个实体的写只出现一次，
// 与它的配对读同批，满足 tools.ValidatePairs）；B6–B10 是纯读批次（无写，读快照）。
//
// 字典序执行下，只有 billing/order/quota 三个“写在前”实体的同实体读会旧值；
// account/profile 的读本就排在写前，字典序下也新鲜。各批 stale 数（由 Run 实测）：
//
//	B1 billing=2, B2 order=2, B3 quota=3, B4 account=0, B5 profile=0,
//	B6–B10 纯读=0；合计 stale=7；读总数=25，占比 7/25 = 28.0%。
//
// 按读写属性重排（读在前写在后）后，任何读执行时同实体写都尚未发生，stale=0。
func Dataset() []Batch {
	return []Batch{
		// ===== 专属写批次：每实体只写一次，配对读同批 =====

		// B1：billing。set_billing 字典序在前 → 两次 view_billing 均旧值（2）；account 单读新鲜。
		{"B1", []model.Call{
			{Tool: ViewBilling, Arg: "b1"},
			{Tool: SetBilling, Arg: "b=v2"},
			{Tool: ViewBilling, Arg: "b2"},
			{Tool: GetAccount, Arg: "a"},
		}},
		// B2：order。create_order 在前 → 两次 get_order 均旧值（2）；profile 单读新鲜。
		{"B2", []model.Call{
			{Tool: LoadProfile, Arg: "p"},
			{Tool: CreateOrder, Arg: "o=v2"},
			{Tool: GetOrder, Arg: "o1"},
			{Tool: GetOrder, Arg: "o2"},
		}},
		// B3：quota。put_quota 在前 → 三次 query_quota 均旧值（3）；account 单读新鲜。
		{"B3", []model.Call{
			{Tool: GetAccount, Arg: "a"},
			{Tool: PutQuota, Arg: "q=v2"},
			{Tool: QueryQuota, Arg: "q1"},
			{Tool: QueryQuota, Arg: "q2"},
			{Tool: QueryQuota, Arg: "q3"},
		}},
		// B4：account。get_account 字典序本就在 update_account 前 → 读新鲜（0）。
		{"B4", []model.Call{
			{Tool: UpdateAccount, Arg: "a=v2"},
			{Tool: GetAccount, Arg: "a1"},
			{Tool: GetAccount, Arg: "a2"},
		}},
		// B5：profile。load_profile 本就在 save_profile 前 → 读新鲜（0）。
		{"B5", []model.Call{
			{Tool: SaveProfile, Arg: "p=v2"},
			{Tool: LoadProfile, Arg: "p1"},
			{Tool: LoadProfile, Arg: "p2"},
		}},

		// ===== 纯读批次：无写，全部读快照，stale 恒为 0 =====

		// B6：account、billing 各读一次（2 读）。
		{"B6", []model.Call{
			{Tool: GetAccount, Arg: "a"},
			{Tool: ViewBilling, Arg: "b"},
		}},
		// B7：order、profile 各读一次（2 读）。
		{"B7", []model.Call{
			{Tool: GetOrder, Arg: "o"},
			{Tool: LoadProfile, Arg: "p"},
		}},
		// B8：quota、account 各读一次（2 读）。
		{"B8", []model.Call{
			{Tool: QueryQuota, Arg: "q"},
			{Tool: GetAccount, Arg: "a"},
		}},
		// B9：billing、quota 各读一次（2 读）。
		{"B9", []model.Call{
			{Tool: ViewBilling, Arg: "b"},
			{Tool: QueryQuota, Arg: "q"},
		}},
		// B10：account、profile、order 各读一次（3 读）。
		{"B10", []model.Call{
			{Tool: GetAccount, Arg: "a"},
			{Tool: LoadProfile, Arg: "p"},
			{Tool: GetOrder, Arg: "o"},
		}},
	}
}
