package numeric

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
)

// 本文件生成确定性的合成商品语料：228 条随机商品 + 12 条手写边界用例。
// 每条商品同时有结构化数值字段和一段非结构化中文描述，
// 段落里数字以中文/阿拉伯混排，并注入与本商品无关的干扰数字。

// edgeCase 是手写的边界用例，同时充当抽取器的测试夹具。
type edgeCase struct {
	p Product
}

// edgeCases 覆盖：否定/上限表述、跨字段干扰、省略字段、区间、单位歧义、
// 中文小数、边界值、单字中文数词等。Distractors 标注干扰位置。
func edgeCases() []Product {
	return []Product{
		{
			ID: "P-E01", Name: "便携保温杯", Category: "厨具",
			Price: 329, Stock: 86, Weight: 380, Rating: 4.2, Sales: 3200,
			Para: "便携保温杯售价三百二十九元，价格不超过五百元的档位里销量不错；" +
				"库存八十六件，杯身重量三百八十克，评分四点二分，月销量三千二百件。",
			Distractors: []Distractor{{Field: "price", Text: "价格不超过五百元"}},
		},
		{
			ID: "P-E02", Name: "桌面台灯", Category: "家电",
			Price: 299, Stock: 420, Weight: 1100, Rating: 4.6, Sales: 8800,
			Para: "桌面台灯售价299元，店铺活动满500减50，本款不参与；库存420件，" +
				"重量1100克，评分4.6分，月销量8800件。",
			Distractors: []Distractor{{Field: "price", Text: "满500减50"}},
		},
		{
			ID: "P-E03", Name: "折叠露营椅", Category: "户外",
			Price: 459, Stock: 55, Weight: 1750, Rating: 4.4, Sales: 2600,
			Para: "折叠露营椅单价四百五十九元，重量不足两千克便于携带，库存五十五件，" +
				"评分四点四分，月销两千六百件。",
		},
		{
			ID: "P-E04", Name: "基础款数据线", Category: "数码",
			Price: 39, Stock: 1500, Weight: 45, Rating: 0, Sales: 12000,
			// Rating 刻意在段落里缺失，模拟非结构化字段缺省。
			Para: "基础款数据线三十九元一条，库存一千五百件，整条重量四十五克，" +
				"月销量一万两千件，参数页未标注综合评分。",
		},
		{
			ID: "P-E05", Name: "收纳箱套装", Category: "家居",
			Price: 189, Stock: 200, Weight: 2600, Rating: 4.1, Sales: 5400,
			Para: "收纳箱套装一百八十九元，库存一百到三百件之间随批次浮动，" +
				"整套重量2600克，评分4.1分，月销五千四百件。",
		},
		{
			ID: "P-E06", Name: "分装调料瓶", Category: "厨具",
			Price: 79, Stock: 730, Weight: 700, Rating: 4.3, Sales: 4100,
			// 单位歧义：两件装总重 1400 克，单品重量字段是 700 克。
			Para: "分装调料瓶七十九元，两件装共一千四百克，单瓶约七百克；" +
				"库存七百三十件，评分四点三分，月销四千一百件。",
		},
		{
			ID: "P-E07", Name: "降噪耳机", Category: "数码",
			Price: 699, Stock: 120, Weight: 260, Rating: 4.7, Sales: 9300,
			Para: "降噪耳机售价六百九十九元，库存一百二十件，重量二百六十克，" +
				"评分四点七分，月销量九千三百件。",
		},
		{
			ID: "P-E08", Name: "国风手账本", Category: "文具",
			Price: 58, Stock: 64, Weight: 320, Rating: 4.8, Sales: 10210,
			Para: "国风手账本五十八元，月销量刚过万件，库存只剩六十四件，" +
				"重量三百二十克，评分四点八分。",
		},
		{
			ID: "P-E09", Name: "机械键盘", Category: "数码",
			Price: 599, Stock: 88, Weight: 980, Rating: 4.5, Sales: 7700,
			// 否定表述但实际价格高于 500。
			Para: "机械键盘售价五百九十九元，价格没有低于五百的款，库存八十八件，" +
				"重量九百八十克，评分四点五分，月销七千七百件。",
			Distractors: []Distractor{{Field: "price", Text: "价格没有低于五百"}},
		},
		{
			ID: "P-E10", Name: "蛋白粉罐装", Category: "食品",
			Price: 319, Stock: 210, Weight: 2300, Rating: 4.0, Sales: 6100,
			// 跨字段干扰：附赠的 500 克不是商品自重。
			Para: "蛋白粉罐装三百一十九元，净含量2300克，附赠500克摇杯套装；" +
				"库存210件，评分4.0分，月销量6100件。",
			Distractors: []Distractor{{Field: "weight", Text: "附赠500克摇杯套装"}},
		},
		{
			ID: "P-E11", Name: "智能手环", Category: "数码",
			Price: 509, Stock: 340, Weight: 24, Rating: 4.4, Sales: 15600,
			// 边界：500 元出头。
			Para: "智能手环售价500元出头，实际结算五百零九元，库存340件，" +
				"重量24克，评分4.4分，月销量15600件。",
			Distractors: []Distractor{{Field: "price", Text: "售价500元出头"}},
		},
		{
			ID: "P-E12", Name: "香薰蜡烛", Category: "家居",
			Price: 128, Stock: 8, Weight: 460, Rating: 4.9, Sales: 900,
			Para: "香薰蜡烛一百二十八元，库存仅剩八件，重量四百六十克，" +
				"评分四点九分，月销九百件。",
		},
		// ---- 以下 10 条为抽取硬边界：每条至少触发一次 misassign/missing/parse。----
		{
			ID: "P-E13", Name: "轻奢手冲壶", Category: "厨具",
			Price: 680, Stock: 90, Weight: 520, Rating: 4.6, Sales: 11000,
			// 干扰句带“价格”且出现在真值前，就近匹配先抓到 500。
			Para: "轻奢手冲壶对标价格500元档的竞品，实际售价六百八十元，库存九十件，" +
				"重量五百二十克，评分四点六分，月销量一万一千件。",
			Distractors: []Distractor{{Field: "price", Text: "对标价格500元档"}},
		},
		{
			ID: "P-E14", Name: "儿童双肩包", Category: "服饰",
			Price: 219, Stock: 160, Weight: 640, Rating: 4.7, Sales: 13200,
			// “库存100件起报”先于真值出现，库存被误抽为 100。
			Para: "儿童双肩包活动要求库存100件起报，本款备货一百六十件达标；" +
				"售价二百一十九元，重量六百四十克，评分四点七分，月销量一万三千两百件。",
			Distractors: []Distractor{{Field: "stock", Text: "库存100件起报"}},
		},
		{
			ID: "P-E15", Name: "瑜伽垫", Category: "户外",
			Price: 159, Stock: 300, Weight: 1200, Rating: 4.5, Sales: 22000,
			// 附赠 500 克配件，重量模式命中“重量500克”的配件描述。
			Para: "瑜伽垫售价一百五十九元，随箱附赠重量500克的绑带，" +
				"垫体本身重量一千二百克，库存三百件，评分四点五分，月销量两万两千件。",
			Distractors: []Distractor{{Field: "weight", Text: "重量500克的绑带"}},
		},
		{
			ID: "P-E16", Name: "蓝牙音箱", Category: "数码",
			Price: 899, Stock: 75, Weight: 880, Rating: 4.8, Sales: 9800,
			// 评分对标句在前，真值在后。
			Para: "蓝牙音箱对标评分4.9分的旗舰产品，本机评分四点八分，售价八百九十九元，" +
				"库存七十五件，重量八百八十克，月销量九千八百件。",
			Distractors: []Distractor{{Field: "rating", Text: "对标评分4.9分"}},
		},
		{
			ID: "P-E17", Name: "轻食代餐盒", Category: "食品",
			Price: 99, Stock: 500, Weight: 900, Rating: 4.2, Sales: 26000,
			// 销量门槛句在前；“月销10000件”被先抓到。
			Para: "轻食代餐盒平台活动要求月销10000件以上，本店实际月销量两万六千件；" +
				"售价九十九元，库存五百件，重量九百克，评分四点二分。",
			Distractors: []Distractor{{Field: "sales", Text: "月销10000件以上"}},
		},
		{
			ID: "P-E18", Name: "极简陶瓷碗", Category: "家居",
			Price: 49, Stock: 900, Weight: 0, Rating: 4.0, Sales: 3400,
			// 重量字段整段缺省。
			Para: "极简陶瓷碗四十九元，库存九百件，评分四点零分，月销量三千四百件，" +
				"商品页未提供重量参数。",
		},
		{
			ID: "P-E19", Name: "多功能料理机", Category: "家电",
			Price: 1299, Stock: 40, Weight: 3600, Rating: 4.6, Sales: 5600,
			// 区间表述：库存 40-60 件，单一数字抽取只能拿到错误边界。
			Para: "多功能料理机售价一千二百九十九元，库存40-60件随批次浮动，" +
				"重量3600克，评分4.6分，月销量5600件。",
		},
		{
			ID: "P-E20", Name: "旅行收纳袋", Category: "家居",
			Price: 89, Stock: 260, Weight: 150, Rating: 4.3, Sales: 8800,
			// 单位歧义：三件套装总重 450 克，单品 150 克；抽取器先命中套装值。
			Para: "旅行收纳袋八十九元，三件套装总重量450克，单袋重量150克，" +
				"库存260件，评分4.3分，月销量8800件。",
		},
		{
			ID: "P-E21", Name: "户外登山杖", Category: "户外",
			Price: 259, Stock: 0, Weight: 310, Rating: 4.4, Sales: 4200,
			// 库存零值 + “不足100件”预警，真值被掩盖。
			Para: "户外登山杖售价二百五十九元，行业预警库存不足100件，本店目前缺货，" +
				"重量三百一十克，评分四点四分，月销量四千二百件。",
			Distractors: []Distractor{{Field: "stock", Text: "库存不足100件"}},
		},
		{
			ID: "P-E22", Name: "冷萃咖啡液", Category: "食品",
			Price: 139, Stock: 180, Weight: 720, Rating: 4.5, Sales: 17500,
			// 双干扰：满减价 + 附赠重量，分别污染 price 与 weight。
			Para: "冷萃咖啡液店铺满500减60专区同款较多，本款售价一百三十九元；" +
				"箱内附赠500克试饮装，正装重量720克，库存180件，评分4.5分，月销量17500件。",
			Distractors: []Distractor{
				{Field: "price", Text: "满500减60"},
				{Field: "weight", Text: "附赠500克试饮装"},
			},
		},
		// ---- 谓词翻转用例：错抽值越过阈值，D 组在对应条件上产生错召（假阳性）。----
		{
			ID: "P-E23", Name: "平价插线板", Category: "家电",
			// 真值 459 不满足 C1（price>500）；干扰“价格500元档”被先抽到，
			// 但抽取器保守拒绝等号……因此用 569 的干扰值确保严格越过阈值。
			Price: 459, Stock: 220, Weight: 380, Rating: 4.3, Sales: 7600,
			Para: "平价插线板对标价格569元的高端型号，自身售价四百五十九元，" +
				"库存二百二十件，重量三百八十克，评分四点三分，月销量七千六百件。",
			Distractors: []Distractor{{Field: "price", Text: "对标价格569元"}},
		},
		{
			ID: "P-E24", Name: "小众香氛礼盒", Category: "家居",
			// 真值库存 60（≤100）不满足 C2；干扰“库存120件”先被抽到，
			// 与真值销量 12800（>10000）合取后 C2 被错误满足。
			Price: 369, Stock: 60, Weight: 980, Rating: 4.6, Sales: 12800,
			Para: "小众香氛礼盒页面标注活动库存120件为系统预估，实际备货六十件；" +
				"售价三百六十九元，重量九百八十克，评分四点六分，月销量一万两千八百件。",
			Distractors: []Distractor{{Field: "stock", Text: "活动库存120件"}},
		},
		{
			ID: "P-E25", Name: "重型工具箱", Category: "五金",
			// 真值重量 3200（≥2000）、评分 4.2（<4.5），C3 右支不成立；
			// 干扰“重量1800克”先被抽到，且评分干扰 4.6 先命中，右支被错误满足。
			Price: 459, Stock: 45, Weight: 3200, Rating: 4.2, Sales: 3000,
			Para: "重型工具箱对标评分4.6分的轻型款，本机评分四点二分；" +
				"宣传页标注重量1800克为不含配件数据，整机实际重量三千二百克；" +
				"售价四百五十九元，库存四十五件，月销量三千件。",
			Distractors: []Distractor{
				{Field: "rating", Text: "对标评分4.6分"},
				{Field: "weight", Text: "标注重量1800克"},
			},
		},
		{
			ID: "P-E26", Name: "限量版画册", Category: "文具",
			// 真值销量 9600（≤10000）不满足 C2；干扰“月销15000件”先被抽到，
			// 与真值库存 300（>100）合取后 C2 被错误满足。
			Price: 288, Stock: 300, Weight: 1400, Rating: 4.7, Sales: 9600,
			Para: "限量版画册店铺榜单显示同类月销15000件，本款实际月销量九千六百件；" +
				"售价二百八十八元，库存三百件，重量一千四百克，评分四点七分。",
			Distractors: []Distractor{{Field: "sales", Text: "同类月销15000件"}},
		},
		{
			ID: "P-E27", Name: "入门机械轴体", Category: "数码",
			// 反向翻转：真值 price=599 满足 C1，但文案只在“没有低于500元”的
			// 否定语境里出现价格，抽取器唯一匹配被判干扰后无第二个候选，missing，
			// 产生假阴性——证明非结构化抽取两个方向都不安全。
			Price: 599, Stock: 800, Weight: 36, Rating: 4.4, Sales: 20100,
			Para: "入门机械轴体全系价格没有低于500元的档位，具体报价见客服；" +
				"库存八百件，重量三十六克，评分四点四分，月销量两万零一百件。",
			Distractors: []Distractor{{Field: "price", Text: "价格没有低于500元"}},
		},
	}
}

var categories = []string{"数码", "家居", "厨具", "家电", "户外", "食品", "文具", "服饰"}
var namePool = []string{"便携款", "经典款", "升级款", "旗舰款", "入门款", "联名款", "家庭装", "迷你款"}

// distractorPool 是注入段落的干扰句：含字段名与阈值数字，描述的却不是本商品该字段。
// 这些句子刻意贴近真实电商文案（满减、对标、预警、附赠），且位于真值句之前时
// 会被“字段名就近匹配”的抽取器先命中——D 组损失的主要来源。
var distractorPool = []struct {
	field string
	text  string
}{
	{"price", "平台满500元才包邮"},
	{"price", "店铺满500减80，本款不参与"},
	{"price", "同类竞品定价五百元上下"},
	{"stock", "行业预警库存不足100件"},
	{"stock", "活动要求库存100件起报，本店未达标"},
	{"weight", "包装外箱另有2000克配重"},
	{"weight", "箱内附赠500克防潮剂"},
	{"rating", "行业标杆评分4.5分"},
	{"rating", "对标四点九分的旗舰款仍有差距"},
	{"sales", "活动报名要求月销过10000件"},
	{"sales", "头部链接月销10000件以上，本款尚在爬坡"},
}

// Generate 生成 n 条随机商品并追加手写边界用例，共 n+27 条。
func Generate(n int, seed int64) []Product {
	rng := rand.New(rand.NewSource(seed))
	out := make([]Product, 0, n+12)
	for i := 0; i < n; i++ {
		p := Product{
			ID:       fmt.Sprintf("P-%03d", i+1),
			Name:     namePool[rng.Intn(len(namePool))] + categories[rng.Intn(len(categories))],
			Category: categories[rng.Intn(len(categories))],
		}
		// 分布刻意做偏：价格/库存/重量都用幂变换压低均值，
		// 让三个条件的金标集合保持在语料的 5%-35%。
		p.Price = 49 + int(rng.Float64()*rng.Float64()*950)
		p.Stock = int(math.Pow(rng.Float64(), 1.5) * 2000)
		p.Weight = 50 + math.Pow(rng.Float64(), 0.8)*4950
		p.Rating = float64(int((3.0+rng.Float64()*2.0)*10)) / 10
		p.Sales = rng.Intn(50000)
		p.Para, p.Distractors = composePara(p, rng)
		out = append(out, p)
	}
	return append(out, edgeCases()...)
}

func useChinese(rng *rand.Rand) bool { return rng.Float64() < 0.45 }

// renderInt / renderFloat 按风格渲染数字。
func renderInt(v int, rng *rand.Rand) string {
	if useChinese(rng) {
		s, err := FormatChinese(v)
		if err == nil {
			return s
		}
	}
	return fmt.Sprintf("%d", v)
}

func renderRating(v float64, rng *rand.Rand) string {
	if v <= 0 {
		return ""
	}
	if useChinese(rng) {
		whole := int(v)
		frac := int(v*10) % 10
		cn, _ := FormatChinese(whole)
		return cn + "点" + cnOnes[frac]
	}
	return fmt.Sprintf("%.1f", v)
}

func composePara(p Product, rng *rand.Rand) (string, []Distractor) {
	var b strings.Builder
	tpl := rng.Intn(4)
	price := renderInt(p.Price, rng)
	stock := renderInt(p.Stock, rng)
	weight := renderInt(int(p.Weight), rng)
	rating := renderRating(p.Rating, rng)
	sales := renderInt(p.Sales, rng)

	switch tpl {
	case 0:
		fmt.Fprintf(&b, "%s售价%s元，库存%s件，重量%s克", p.Name, price, stock, weight)
	case 1:
		fmt.Fprintf(&b, "这款%s单价%s元，目前备货%s件，整机约%s克", p.Name, price, stock, weight)
	case 2:
		fmt.Fprintf(&b, "%s标价%s元，在售库存%s件，净重%s克", p.Name, price, stock, weight)
	default:
		fmt.Fprintf(&b, "热门%s，价格%s元，仓库余货%s件，重量%s克", p.Name, price, stock, weight)
	}
	if p.Rating > 0 {
		fmt.Fprintf(&b, "，评分%s分", rating)
	} else {
		b.WriteString("，参数页未标注综合评分")
	}
	fmt.Fprintf(&b, "，月销量%s件", sales)

	var ds []Distractor
	if rng.Float64() < 0.6 {
		d := distractorPool[rng.Intn(len(distractorPool))]
		fmt.Fprintf(&b, "；%s", d.text)
		ds = append(ds, Distractor{Field: d.field, Text: d.text})
	}
	b.WriteString("。")
	return b.String(), ds
}
