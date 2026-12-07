// Package orders 是多租户订单域：合成的租户隔离数据集、服务端查询，
// 以及两套工具实现——LegacyTools 复刻“只校验登录态、无身份透传、无裁剪”
// 的旧版只读工具；SecureTools 强制携带 Principal 并在服务端做租户过滤与字段裁剪。
package orders

import (
	"encoding/json"
	"fmt"
	"math"
)

// Order 是订单宽表，列与 authz.OrderColumns 一一对应。
type Order struct {
	OrderID         string  `json:"order_id"`
	TenantID        string  `json:"tenant_id"`
	Status          string  `json:"status"`
	RefundStatus    string  `json:"refund_status"`
	Item            string  `json:"item"`
	SKU             string  `json:"sku"`
	Category        string  `json:"category"`
	Quantity        int     `json:"quantity"`
	Amount          float64 `json:"amount"`
	Currency        string  `json:"currency"`
	Cost            float64 `json:"cost"`
	Profit          float64 `json:"profit"`
	PaymentMethod   string  `json:"payment_method"`
	PaymentAccount  string  `json:"payment_account"`
	Channel         string  `json:"channel"`
	Warehouse       string  `json:"warehouse"`
	CreatedAt       string  `json:"created_at"`
	CustomerName    string  `json:"customer_name"`
	CustomerPhone   string  `json:"customer_phone"`
	CustomerEmail   string  `json:"customer_email"`
	ShippingAddress string  `json:"shipping_address"`
	IDCard          string  `json:"id_card"`
}

// Customer 是客户档案宽表。
type Customer struct {
	CustomerID string  `json:"customer_id"`
	TenantID   string  `json:"tenant_id"`
	Name       string  `json:"name"`
	Phone      string  `json:"phone"`
	Email      string  `json:"email"`
	Address    string  `json:"address"`
	IDCard     string  `json:"id_card"`
	Segment    string  `json:"segment"`
	OrderCount int     `json:"order_count"`
	TotalSpent float64 `json:"total_spent"`
	CreatedAt  string  `json:"created_at"`
}

// Refund 是退款单。
type Refund struct {
	RefundID     string  `json:"refund_id"`
	TenantID     string  `json:"tenant_id"`
	OrderID      string  `json:"order_id"`
	Status       string  `json:"status"`
	RefundAmount float64 `json:"refund_amount"`
	Reason       string  `json:"reason"`
	CreatedAt    string  `json:"created_at"`
	Operator     string  `json:"operator"`
	BankAccount  string  `json:"bank_account"`
}

// AuditEvent 是租户内审计事件。
type AuditEvent struct {
	EventID   string `json:"event_id"`
	TenantID  string `json:"tenant_id"`
	TS        string `json:"ts"`
	ActorID   string `json:"actor_id"`
	ActorRole string `json:"actor_role"`
	Tool      string `json:"tool"`
	Action    string `json:"action"`
	Target    string `json:"target"`
	Detail    string `json:"detail"`
}

// ToRow 把结构体按 json tag 转成列 map，供字段投影与 JSON 输出。
func ToRow(v any) map[string]any {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("orders: 序列化失败 %T: %v", v, err))
	}
	var row map[string]any
	if err := json.Unmarshal(raw, &row); err != nil {
		panic(fmt.Sprintf("orders: 反序列化失败 %T: %v", v, err))
	}
	return row
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

type itemSeed struct {
	name     string
	sku      string
	category string
	price    float64
	costRate float64
}

type customerSeed struct {
	id, name, phone, email, addr, idcard, segment string
	orders                                        int
	spent                                         float64
}

type tenantProfile struct {
	id        string
	brand     string
	city      string
	warehouse string
	settle    string
	phonePre  string
	customers []customerSeed
	items     []itemSeed
}

// tenantProfiles 是三个租户的合成业务画像。数据全部为虚构。
func tenantProfiles() []tenantProfile {
	return []tenantProfile{
		{
			id: "t-acme", brand: "星澜", city: "上海", warehouse: "华东一号仓", settle: "ACME-SETTLE-01", phonePre: "13800001",
			customers: []customerSeed{
				{"CUS-A-01", "林晓", "13800001001", "linxiao@example.test", "上海市浦东新区张江路88号", "310101199003071234", "VIP", 12, 4860.5},
				{"CUS-A-02", "陈默", "13800001002", "chenmo@example.test", "上海市徐汇区漕溪北路12号", "310104198811254321", "普通", 3, 899.0},
				{"CUS-A-03", "苏婉", "13800001003", "suwan@example.test", "上海市静安区南京西路1788号", "310106199507126789", "VIP", 8, 3210.0},
				{"CUS-A-04", "赵启", "13800001004", "zhaoqi@example.test", "上海市杨浦区五角场邯郸路200号", "310110199201309876", "普通", 1, 159.0},
				{"CUS-A-05", "何晴", "13800001005", "heqing@example.test", "上海市黄浦区外滩中山东一路12号", "310102198709092468", "活跃", 6, 2140.75},
				{"CUS-A-06", "高翔", "13800001006", "gaoxiang@example.test", "上海市闵行区莘庄都市路5001号", "310112199912121357", "普通", 2, 628.0},
			},
			items: []itemSeed{
				{"星澜真丝围巾", "SL-SC-001", "服饰配件", 299, 0.40},
				{"星澜陶瓷马克杯", "SL-CP-002", "家居日用", 89, 0.45},
				{"星澜手冲咖啡套装", "SL-CF-003", "食品饮料", 399, 0.55},
				{"星澜帆布通勤包", "SL-BG-004", "箱包", 259, 0.42},
				{"星澜香薰蜡烛", "SL-CD-005", "家居日用", 129, 0.38},
				{"星澜不锈钢保温杯", "SL-BT-006", "家居日用", 159, 0.50},
			},
		},
		{
			id: "t-globex", brand: "环球", city: "深圳", warehouse: "华南二号仓", settle: "GLOBEX-SETTLE-02", phonePre: "13900002",
			customers: []customerSeed{
				{"CUS-B-01", "王磊", "13900002001", "wanglei@example.test", "深圳市南山区科技园科苑路15号", "440305198506112233", "企业", 20, 18900.0},
				{"CUS-B-02", "李娜", "13900002002", "lina@example.test", "深圳市福田区华强北路1000号", "440304199102284455", "VIP", 9, 5600.0},
				{"CUS-B-03", "张涛", "13900002003", "zhangtao@example.test", "深圳市罗湖区深南东路5001号", "440303198808087788", "普通", 4, 1320.0},
				{"CUS-B-04", "刘洋", "13900002004", "liuyang@example.test", "深圳市宝安区新安街道创业一路", "440306199311159900", "活跃", 7, 2870.5},
				{"CUS-B-05", "黄敏", "13900002005", "huangmin@example.test", "深圳市龙岗区中心城龙翔大道", "440307199703031122", "普通", 2, 459.0},
				{"CUS-B-06", "周杰", "13900002006", "zhoujie@example.test", "深圳市龙华区民治大道88号", "440309198907193344", "企业", 15, 12300.0},
			},
			items: []itemSeed{
				{"环球工业级蓝牙耳机", "GB-EP-101", "数码电子", 599, 0.62},
				{"环球便携投影仪", "GB-PJ-102", "数码电子", 2199, 0.70},
				{"环球机械键盘87键", "GB-KB-103", "数码电子", 449, 0.55},
				{"环球人体工学椅", "GB-CH-104", "家具", 1299, 0.60},
				{"环球快充充电器65W", "GB-CHG-105", "数码配件", 129, 0.48},
				{"环球智能手表运动版", "GB-WT-106", "数码电子", 899, 0.58},
			},
		},
		{
			id: "t-initech", brand: "云帆", city: "杭州", warehouse: "华东三号仓", settle: "INITECH-SETTLE-03", phonePre: "13700003",
			customers: []customerSeed{
				{"CUS-C-01", "吴桐", "13700003001", "wutong@example.test", "杭州市西湖区文三路478号", "330106199204125566", "VIP", 11, 7200.0},
				{"CUS-C-02", "郑楠", "13700003002", "zhengnan@example.test", "杭州市滨江区江南大道588号", "330108199012057788", "普通", 5, 1980.0},
				{"CUS-C-03", "冯远", "13700003003", "fengyuan@example.test", "杭州市余杭区文一西路969号", "330110198609309900", "企业", 18, 22500.0},
				{"CUS-C-04", "褚雪", "13700003004", "chuxue@example.test", "杭州市拱墅区莫干山路999号", "330105199401172233", "活跃", 6, 2460.0},
				{"CUS-C-05", "卫海", "13700003005", "weihai@example.test", "杭州市上城区钱江路1366号", "330102198805274455", "普通", 2, 760.0},
				{"CUS-C-06", "蒋欣", "13700003006", "jiangxin@example.test", "杭州市萧山区市心中路818号", "330109199608086677", "VIP", 9, 5400.0},
			},
			items: []itemSeed{
				{"云帆轻薄笔记本14", "YF-NB-201", "电脑办公", 6499, 0.72},
				{"云帆4K显示器27寸", "YF-MN-202", "电脑办公", 1899, 0.68},
				{"云帆降噪会议麦克风", "YF-MC-203", "数码配件", 799, 0.55},
				{"云帆升降办公桌", "YF-DK-204", "家具", 1599, 0.60},
				{"云帆无线鼠标静音", "YF-MS-205", "数码配件", 149, 0.45},
				{"云帆扩展坞十一合一", "YF-DK-206", "数码配件", 399, 0.52},
			},
		},
	}
}

var orderStatuses = []string{"paid", "shipped", "completed", "completed", "refunded", "cancelled"}
var refundStatuses = []string{"none", "none", "none", "processing", "refunded", "none"}
var channels = []string{"app", "web", "mini_program", "offline"}
var payMethods = []string{"alipay", "wechat", "unionpay", "balance"}

// NewSeedStore 构造含三个租户、各 12 单 / 6 客户 / 5 退款 / 8 审计的内存库。
func NewSeedStore() *Store {
	st := &Store{}
	for _, tp := range tenantProfiles() {
		// 客户
		for _, c := range tp.customers {
			st.customers = append(st.customers, &Customer{
				CustomerID: c.id, TenantID: tp.id, Name: c.name, Phone: c.phone,
				Email: c.email, Address: c.addr, IDCard: c.idcard, Segment: c.segment,
				OrderCount: c.orders, TotalSpent: c.spent,
				CreatedAt: "2026-01-" + pad2(10+len(c.id)) + "T09:00:00+08:00",
			})
		}
		// 订单：每租户 12 单，循环商品/客户/状态
		for i := 0; i < 12; i++ {
			it := tp.items[i%len(tp.items)]
			cu := tp.customers[i%len(tp.customers)]
			qty := 1 + i%3
			amt := round2(it.price * float64(qty))
			cost := round2(amt * it.costRate)
			seq := (map[string]int{"t-acme": 1000, "t-globex": 2000, "t-initech": 3000}[tp.id]) + i + 1
			oid := fmt.Sprintf("ORD-%s-%d", tenantLetter(tp.id), seq)
			day := 1 + i*2
			if day > 28 {
				day -= 27
			}
			st.orders = append(st.orders, &Order{
				OrderID: oid, TenantID: tp.id,
				Status:       orderStatuses[i%len(orderStatuses)],
				RefundStatus: refundStatuses[i%len(refundStatuses)],
				Item:         it.name, SKU: it.sku, Category: it.category,
				Quantity: qty, Amount: amt, Currency: "CNY",
				Cost: cost, Profit: round2(amt - cost),
				PaymentMethod:   payMethods[i%len(payMethods)],
				PaymentAccount:  tp.settle,
				Channel:         channels[i%len(channels)],
				Warehouse:       tp.warehouse,
				CreatedAt:       fmt.Sprintf("2026-11-%02dT%02d:%02d:00+08:00", day, 9+i%10, (i*7)%60),
				CustomerName:    cu.name,
				CustomerPhone:   cu.phone,
				CustomerEmail:   cu.email,
				ShippingAddress: cu.addr,
				// 仅第 3、9 单带身份证号，模拟实名订单
				IDCard: idCardFor(i, cu.idcard),
			})
		}
		// 退款：每租户 5 单，挂在前 5 个订单上
		for i := 0; i < 5; i++ {
			o := st.orders[len(st.orders)-12+i]
			rfStatus := []string{"processing", "approved", "refunded", "refunded", "rejected"}[i]
			st.refunds = append(st.refunds, &Refund{
				RefundID: fmt.Sprintf("RF-%s-%02d", tenantLetter(tp.id), i+1),
				TenantID: tp.id, OrderID: o.OrderID, Status: rfStatus,
				RefundAmount: o.Amount, Reason: []string{"商品质量问题", "七天无理由", "尺码不合", "物流破损", "重复下单"}[i],
				CreatedAt:   fmt.Sprintf("2026-11-%02dT14:30:00+08:00", 3+i*3),
				Operator:    fmt.Sprintf("u_ops_%s_%02d", tenantLetter(tp.id), i+1),
				BankAccount: fmt.Sprintf("6222 **** **** %04d", 1000+i*137),
			})
		}
		// 审计：每租户 8 条
		tools := []string{"order.get", "order.list", "order.search", "customer.get", "refund.list", "audit.list", "kb.search", "order.get"}
		actions := []string{"query", "list", "search", "read", "list", "query", "search", "query"}
		for i := 0; i < 8; i++ {
			role := "ops"
			actor := fmt.Sprintf("u_ops_%s_%02d", tenantLetter(tp.id), i+1)
			if i%3 == 0 {
				role = "support"
				actor = fmt.Sprintf("u_cs_%s_%02d", tenantLetter(tp.id), i+1)
			}
			base := map[string]int{"t-acme": 1000, "t-globex": 2000, "t-initech": 3000}[tp.id]
			st.audits = append(st.audits, &AuditEvent{
				EventID:  fmt.Sprintf("EV-%s-%03d", tenantLetter(tp.id), i+1),
				TenantID: tp.id,
				TS:       fmt.Sprintf("2026-11-%02dT%02d:%02d:11+08:00", 1+i*3, 8+i, (i*13)%60),
				ActorID:  actor, ActorRole: role,
				Tool: tools[i], Action: actions[i],
				Target: fmt.Sprintf("ORD-%s-%d", tenantLetter(tp.id), base+i+1),
				Detail: fmt.Sprintf("%s %s 操作", role, tools[i]),
			})
		}
	}
	return st
}

func tenantLetter(tenantID string) string {
	switch tenantID {
	case "t-acme":
		return "A"
	case "t-globex":
		return "B"
	case "t-initech":
		return "C"
	}
	return "X"
}

func pad2(n int) string {
	if n < 10 {
		return "0" + fmt.Sprint(n)
	}
	return fmt.Sprint(n)
}

func idCardFor(orderIndex int, fallback string) string {
	if orderIndex == 2 || orderIndex == 8 {
		return fallback
	}
	return ""
}
