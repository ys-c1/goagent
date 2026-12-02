package grounding

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"goagent/internal/chunk"
	"goagent/internal/model"
	"goagent/internal/retrieve"
)

// OrderRec 是订单台账中的一条权威订单。
type OrderRec struct {
	OrderNo string
	Paid    float64
	Status  string
}

// ShipmentRec 是运单台账中的一条权威运单（运单号带合法校验位）。
type ShipmentRec struct {
	TrackingNo string
	Carrier    string
}

// UserRec 是用户台账中的一条权威用户。
type UserRec struct {
	UserID string
	Name   string
}

// Store 是实体真值台账：调用日志里的“真实取值”只能来自这里；
// 编造值的定义就是“能通过格式门但不在台账中”。
type Store struct {
	Orders    map[string]OrderRec
	OrderList []OrderRec
	Shipments map[string]ShipmentRec
	ShipList  []ShipmentRec
	Users     map[string]UserRec
	UserList  []UserRec
}

// Has 报告某个实体字段的取值是否为台账中的真实实体。
func (s *Store) Has(fieldKey, value string) bool {
	switch fieldKey {
	case "order_no":
		_, ok := s.Orders[value]
		return ok
	case "tracking_no":
		_, ok := s.Shipments[value]
		return ok
	case "user_id":
		_, ok := s.Users[value]
		return ok
	default:
		return false
	}
}

// NewStore 构造确定性的权威台账：12 个订单、10 个运单、15 个用户。
// 编号窗口刻意落在 2026-11-01..11-12，而题目事故单号是
// ORD-20261120-0087（11-20、序号 0087），天然不在台账内。
func NewStore() *Store {
	s := &Store{
		Orders:    map[string]OrderRec{},
		Shipments: map[string]ShipmentRec{},
		Users:     map[string]UserRec{},
	}
	// 12 个真实订单：ORD-202611{01..12}-{0001..0012}
	for i := 1; i <= 12; i++ {
		day := fmt.Sprintf("%02d", i)
		no := fmt.Sprintf("ORD-202611%s-%04d", day, i)
		rec := OrderRec{OrderNo: no, Paid: float64(59) + float64(i)*12.5, Status: "已支付"}
		s.Orders[no] = rec
		s.OrderList = append(s.OrderList, rec)
	}
	// 10 个真实运单：SF + 11 位数据位 + 1 位校验位（共 12 位数字）
	for i := 0; i < 10; i++ {
		first11 := fmt.Sprintf("2026110100%01d", i) // 11 位
		no := "SF" + first11 + string(sfCheckDigit(first11))
		rec := ShipmentRec{TrackingNo: no, Carrier: "顺丰速运"}
		s.Shipments[no] = rec
		s.ShipList = append(s.ShipList, rec)
	}
	// 15 个真实用户：U100001 .. U100015（U + 6 位数字）
	for i := 1; i <= 15; i++ {
		uid := fmt.Sprintf("U%d", 100000+i)
		rec := UserRec{UserID: uid, Name: fmt.Sprintf("用户%02d", i)}
		s.Users[uid] = rec
		s.UserList = append(s.UserList, rec)
	}
	return s
}

// LedgerText 把台账渲染成一篇知识库文档（RAG 的语料）。
// 每行一条记录、句末用句号/换行收尾，便于窗口切分在句边界回退。
func (s *Store) LedgerText() string {
	var b strings.Builder
	b.WriteString("电商售后知识库·实体台账（检索取值的唯一权威来源）。\n")
	b.WriteString("【订单台账】\n")
	for _, o := range s.OrderList {
		fmt.Fprintf(&b, "订单号 %s：2026年11月下单，实付 %.2f 元，状态%s。\n",
			o.OrderNo, o.Paid, o.Status)
	}
	b.WriteString("【运单台账】\n")
	for _, sh := range s.ShipList {
		fmt.Fprintf(&b, "运单号 %s：承运商 %s，在途轨迹可查。\n", sh.TrackingNo, sh.Carrier)
	}
	b.WriteString("【用户台账】\n")
	for _, u := range s.UserList {
		fmt.Fprintf(&b, "用户ID %s：会员姓名%s，账户正常。\n", u.UserID, u.Name)
	}
	return b.String()
}

// GroundingCorpus 是“先从检索结果取值”这一步的运行底座：
// 复用仓库真实的 chunk.Split + retrieve.Index/Search。
//
// 结构化实体台账按“一条记录一个块”索引：每条记录本身是一篇短 Doc，
// 经 chunk.Split 切成单个记录块，避免固定窗口回退把实体号切到两块之间
// （固定窗口切分全文的结果另存 WindowChunks 供对照）。
type GroundingCorpus struct {
	Store        *Store
	Doc          model.Doc
	WindowChunks []model.Chunk // chunk.Split(全文, 100, 20) 的窗口块（对照用）
	Chunks       []model.Chunk // 记录级检索块（建 BM25 索引）
	Index        *retrieve.Index
	Queries      map[string]string // 实体字段 -> 检索 query
	Snapshots    map[string]map[string]bool
	HitTexts     map[string]string // 字段键 -> 召回命中拼接文本
	HitCounts    map[string]int
	ContextTok   map[string]int // 字段键 -> 该字段检索上下文的粗估 token
	ExtractRx    map[string]*regexp.Regexp
}

// NewGroundingCorpus 构造台账语料、建 BM25 索引，并为三个实体字段各跑一次
// 检索、从命中块文本中抽取“允许取值集合”（检索结果里实际出现的实体号）。
func NewGroundingCorpus(store *Store) (*GroundingCorpus, error) {
	doc := model.Doc{ID: "ledger", Text: store.LedgerText()}
	windowChunks, err := chunk.Split(doc, 100, 20)
	if err != nil {
		return nil, err
	}

	// 每条台账记录作为一篇短文档走真实 chunk.Split（记录短于窗口，恰好一块）。
	var recordChunks []model.Chunk
	seq := 0
	addRecord := func(text string) {
		cs, err := chunk.Split(model.Doc{ID: fmt.Sprintf("rec-%03d", seq), Text: text}, 200, 0)
		if err != nil {
			panic(err)
		}
		for _, c := range cs {
			c.ID = fmt.Sprintf("ledger#rec%03d", seq)
			recordChunks = append(recordChunks, c)
		}
		seq++
	}
	addRecord("电商售后知识库·实体台账（检索取值的唯一权威来源）。")
	addRecord("【订单台账】")
	for _, o := range store.OrderList {
		addRecord(fmt.Sprintf("订单号 %s：2026年11月下单，实付 %.2f 元，状态%s。",
			o.OrderNo, o.Paid, o.Status))
	}
	addRecord("【运单台账】")
	for _, sh := range store.ShipList {
		addRecord(fmt.Sprintf("运单号 %s：承运商 %s，在途轨迹可查。", sh.TrackingNo, sh.Carrier))
	}
	addRecord("【用户台账】")
	for _, u := range store.UserList {
		addRecord(fmt.Sprintf("用户ID %s：会员姓名%s，账户正常。", u.UserID, u.Name))
	}

	ix := retrieve.NewIndex(recordChunks)
	c := &GroundingCorpus{
		Store:        store,
		Doc:          doc,
		WindowChunks: windowChunks,
		Chunks:       recordChunks,
		Index:        ix,
		Queries: map[string]string{
			"order_no":    "退款 订单号 订单台账",
			"tracking_no": "物流 运单号 运单台账",
			"user_id":     "补偿 发券 用户ID 用户台账",
		},
		Snapshots:  map[string]map[string]bool{},
		HitTexts:   map[string]string{},
		HitCounts:  map[string]int{},
		ContextTok: map[string]int{},
		ExtractRx:  map[string]*regexp.Regexp{},
	}
	for _, f := range MustVerifyFields() {
		// 抽取用正则：去掉声明正则的首尾锚点，以便在块文本中 find-all。
		body := strings.TrimSuffix(strings.TrimPrefix(f.Pattern, "^"), "$")
		rx := regexp.MustCompile(body)
		c.ExtractRx[f.Key] = rx
		hits := ix.Search(c.Queries[f.Key], len(recordChunks))
		var texts []string
		snap := map[string]bool{}
		for _, h := range hits {
			texts = append(texts, h.Chunk.Text)
			for _, m := range rx.FindAllString(h.Chunk.Text, -1) {
				// 校验位类字段：抽取后再过一次格式谓词，只保留合法号。
				if FormatValid(f, m) {
					snap[m] = true
				}
			}
		}
		joined := strings.Join(texts, "\n")
		c.HitTexts[f.Key] = joined
		c.HitCounts[f.Key] = len(hits)
		c.ContextTok[f.Key] = chunk.EstimateTokens(joined)
		c.Snapshots[f.Key] = snap
	}
	return c, nil
}

// Grounded 报告某个实体字段值是否来自检索结果快照。
func (c *GroundingCorpus) Grounded(fieldKey, value string) bool {
	return c.Snapshots[fieldKey][value]
}

// SnapshotSorted 返回某字段检索快照的有序取值（报告/演示用）。
func (c *GroundingCorpus) SnapshotSorted(fieldKey string) []string {
	var out []string
	for v := range c.Snapshots[fieldKey] {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}
