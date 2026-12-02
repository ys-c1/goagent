// Package numeric 是“数值条件在纯文本检索下失效”的对照实验。
//
// 链路复用生产代码 goagent/internal/retrieve 的 BM25-lite 与中文 bigram 切词，
// 本包只负责：合成语料、条件解析、结构化/非结构化两路过滤与评测。
package numeric

// Product 是一条商品记录。五个可比较数值字段即实验里“必须解析为过滤的字段集合”。
type Product struct {
	ID       string
	Name     string
	Category string
	Price    int     // 价格，元
	Stock    int     // 库存，件
	Weight   float64 // 重量，克
	Rating   float64 // 评分，1.0-5.0
	Sales    int     // 月销量，件
	// Para 是该商品的非结构化描述段落，数字以中文/阿拉伯两种写法混入，
	// 并带干扰句（提到阈值但不属于本商品）。
	Para string
	// Distractors 标记段落里出现的干扰数字（与本商品真实值无关）。
	Distractors []Distractor
}

// Distractor 是段落里的一处干扰数字。
type Distractor struct {
	Field string // price/stock/weight/rating/sales
	Text  string // 干扰句原文
}

// Field 是可比较数值字段的元信息。
type Field struct {
	Key   string
	Label string
	Unit  string
}

// Fields 返回五个可比较数值字段。字段集合大小 = 可比较数值字段数 = 5。
func Fields() []Field {
	return []Field{
		{Key: "price", Label: "价格", Unit: "元"},
		{Key: "stock", Label: "库存", Unit: "件"},
		{Key: "weight", Label: "重量", Unit: "克"},
		{Key: "rating", Label: "评分", Unit: "分"},
		{Key: "sales", Label: "月销量", Unit: "件"},
	}
}

// Num 返回该字段在商品上的数值，用于谓词判定。
func (p Product) Num(key string) float64 {
	switch key {
	case "price":
		return float64(p.Price)
	case "stock":
		return float64(p.Stock)
	case "weight":
		return p.Weight
	case "rating":
		return p.Rating
	case "sales":
		return float64(p.Sales)
	default:
		return 0
	}
}
