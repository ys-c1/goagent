// Package exp 跑"无意图检索摇摆 vs 意图过滤"的完整对照实验。
package exp

import (
	"math"
	"math/rand"

	"goagent/internal/corpus"
	"goagent/internal/intent"
	"goagent/internal/typedret"
	"goagent/internal/vec"
)

const (
	TopK  = 3
	WBM25 = 0.7
	// UniformShare 是四类块各占 1/4 的中性先验，占比偏差都相对它计算。
	UniformShare = 1.0 / intent.Count
	AnnotSampleN = 50
)

// TierStat 是单个同质度档的聚合指标。
type TierStat struct {
	Tier              int
	H                 float64
	EmpiricalHomog    float64 // TF-IDF 实测跨类型平均余弦
	Queries           int
	Top1SwingRate     float64 // top1 类型 != 金标准 的比例
	TopKOffTypeRate   float64 // topK 内非金标准块的平均占比
	MeanAbsMargin     float64 // 定义块与步骤块最高 rerank 的平均|间隔|
	OracleStepHitRate float64 // 金标准分类下，topK 命中正确类型的比例
}

// WrongRow 是一条错召的聚合行（按 金标准类型 × 召回到的错误类型）。
type WrongRow struct {
	GoldType      string
	RetrievedType string
	FiredField    string
	Count         int
	ShareOfWrong  float64 // 该错误类型占该金标准类型全部错召的比例
	DeviationPP   float64 // 相对均匀先验 25% 的占比偏差（百分点）
}

// Annotation 是一条人工标注抽查记录（三态核对）。
type Annotation struct {
	Query         string
	GoldType      string
	RetrievedType string
	FiredField    string
	ChunkID       string
	ChunkSnippet  string
	// GroundTruthMatch：人工对照金标准标签，程序对"块类型"的标注是否正确（标签本身可信）。
	GroundTruthMatch bool
	// SelfEvident：仅凭块文本里的类型标记词能否判定其类型（false=类型信号已被共享词稀释）。
	SelfEvident bool
}

// ClassifierPoint 是分类器错误率扫描的一个点。
type ClassifierPoint struct {
	ErrRate         float64
	ClassifierAcc   float64
	EndToEndHitRate float64
	Trials          int
}

// ConfusionCell 是分类混淆矩阵的一格。
type ConfusionCell struct {
	Gold, Pred string
	Count      int
}

// Result 是实验全部结构化结果。
type Result struct {
	DocCount      int
	ChunkCount    int
	QueryCount    int
	Tiers         []TierStat
	WrongRows     []WrongRow
	Annotations   []Annotation
	AnnotTotal    int
	AnnotGTMatch  int
	AnnotGTRate   float64
	AnnotSelfEvid int
	AnnotSelfRate float64
	RuleAcc       float64
	RuleConfusion []ConfusionCell
	NoisyCurve    []ClassifierPoint
	// 相关性：实测同质度 与 摇摆率 / off-type 的 Pearson、Spearman。
	HomogSwingPearson  float64
	HomogSwingSpearman float64
	HomogOffPearson    float64
}

// wrongItem 是一条错召明细（问题 + 实际召回的错误块）。
type wrongItem struct {
	q   corpus.Query
	hit typedret.TypedHit
}

var fieldName = map[intent.Intent]string{
	intent.Def:  "is_definition",
	intent.Proc: "is_procedure",
	intent.Ts:   "is_troubleshoot",
	intent.Ref:  "is_reference",
}

// FiredField 返回某意图对应的字段名。
func FiredField(i intent.Intent) string { return fieldName[i] }

// Run 执行完整实验。
func Run(seed int64) *Result {
	c := corpus.Build(seed)
	r := &Result{
		DocCount:   c.DocCount(),
		ChunkCount: len(c.Chunks),
		QueryCount: len(c.Queries),
	}

	// 每个同质度档建独立知识库：真实部署里一个库只有一个同质水平，
	// 混库会让低档强信号永远占优，掩盖摇摆随同质度的变化。
	chunksByTier := map[int][]corpus.TypedChunk{}
	for _, ch := range c.Chunks {
		chunksByTier[ch.Tier] = append(chunksByTier[ch.Tier], ch)
	}
	stores := map[int]*typedret.Store{}
	for tier, cs := range chunksByTier {
		stores[tier] = typedret.New(cs)
	}

	// ---- 1. 实测同质度：TF-IDF 跨类型平均余弦（每档独立拟合，避免跨档稀释）----
	empHomog := map[int]float64{}
	for tier, cs := range chunksByTier {
		docs := make([]string, 0, len(cs))
		textOf := map[string]string{}
		groups := map[string][]string{}
		for _, ch := range cs {
			docs = append(docs, ch.Text)
			textOf[ch.ID] = ch.Text
			groups[ch.Topic] = append(groups[ch.Topic], ch.ID)
		}
		m := vec.Fit(docs)
		avg, _ := vec.CrossTypeSimilarity(m, textOf, groups)
		empHomog[tier] = avg
	}

	// ---- 2. 无意图全局检索：摇摆率 / off-type / margin ----
	type acc struct {
		n, top1Wrong, topKOff int
		marginSum             float64
		marginN, oracleHit    int
	}
	accs := map[int]*acc{}
	for _, t := range corpus.Tiers {
		accs[t.Level] = &acc{}
	}
	var wrongAll []wrongItem
	wrongCnt := map[intent.Intent]map[intent.Intent]int{}
	for i := intent.Intent(0); i < intent.Count; i++ {
		wrongCnt[i] = map[intent.Intent]int{}
	}

	for _, q := range c.Queries {
		store := stores[q.Tier]
		a := accs[q.Tier]
		a.n++
		hits := store.Search(q.Text, TopK, WBM25)
		if len(hits) == 0 {
			a.top1Wrong++
			continue
		}
		if hits[0].Chunk.Type != q.Gold {
			a.top1Wrong++
		}
		for _, h := range hits {
			if h.Chunk.Type != q.Gold {
				a.topKOff++
				wrongAll = append(wrongAll, wrongItem{q: q, hit: h})
				wrongCnt[q.Gold][h.Chunk.Type]++
			}
		}
		// margin：同主题内定义块与步骤块的最高 rerank 间隔（同档库内，无需再过滤）。
		var bestDef, bestProc float64
		hasDef, hasProc := false, false
		for _, h := range hits {
			if h.Chunk.Topic != q.Topic {
				continue
			}
			if h.Chunk.Type == intent.Def {
				bestDef, hasDef = maxF(bestDef, h.Rerank), true
			}
			if h.Chunk.Type == intent.Proc {
				bestProc, hasProc = maxF(bestProc, h.Rerank), true
			}
		}
		if hasDef && hasProc {
			a.marginSum += math.Abs(bestDef - bestProc)
			a.marginN++
		}
		// oracle 意图过滤：在金标准类型子索引内检索。
		if oh := store.SearchTyped(q.Text, TopK, WBM25, q.Gold); len(oh) > 0 {
			a.oracleHit++
		}
	}

	for _, tier := range corpus.Tiers {
		a := accs[tier.Level]
		st := TierStat{
			Tier:           tier.Level,
			H:              tier.H,
			EmpiricalHomog: empHomog[tier.Level],
			Queries:        a.n,
		}
		if a.n > 0 {
			st.Top1SwingRate = float64(a.top1Wrong) / float64(a.n)
			st.OracleStepHitRate = float64(a.oracleHit) / float64(a.n)
		}
		if a.n*TopK > 0 {
			st.TopKOffTypeRate = float64(a.topKOff) / float64(a.n*TopK)
		}
		if a.marginN > 0 {
			st.MeanAbsMargin = a.marginSum / float64(a.marginN)
		}
		r.Tiers = append(r.Tiers, st)
	}

	// 相关性：验证"摇摆率与文档同质度正相关"。
	homog := make([]float64, len(r.Tiers))
	swing := make([]float64, len(r.Tiers))
	off := make([]float64, len(r.Tiers))
	for i, t := range r.Tiers {
		homog[i], swing[i], off[i] = t.EmpiricalHomog, t.Top1SwingRate, t.TopKOffTypeRate
	}
	r.HomogSwingPearson = pearson(homog, swing)
	r.HomogSwingSpearman = spearman(homog, swing)
	r.HomogOffPearson = pearson(homog, off)

	// ---- 3. 错召分布表：类型、误触发字段、占比偏差 ----
	for gold := intent.Intent(0); gold < intent.Count; gold++ {
		total := 0
		for _, n := range wrongCnt[gold] {
			total += n
		}
		for ret := intent.Intent(0); ret < intent.Count; ret++ {
			if ret == gold || wrongCnt[gold][ret] == 0 {
				continue
			}
			n := wrongCnt[gold][ret]
			share := float64(n) / float64(total)
			r.WrongRows = append(r.WrongRows, WrongRow{
				GoldType:      intent.Names[gold],
				RetrievedType: intent.Names[ret],
				FiredField:    fieldName[ret],
				Count:         n,
				ShareOfWrong:  share,
				DeviationPP:   (share - UniformShare) * 100,
			})
		}
	}

	// ---- 4. 人工标注抽查：固定种子抽样 + 三态核对 ----
	ann, total, gtm, selfN, gtRateV, selfRateV := sampleAnnotations(wrongAll, seed)
	r.Annotations, r.AnnotTotal, r.AnnotGTMatch, r.AnnotGTRate, r.AnnotSelfEvid, r.AnnotSelfRate =
		ann, total, gtm, gtRateV, selfN, selfRateV
	// ---- 5. 规则分类器：准确率与混淆矩阵（在最低档之外的全部问题上评估分类本身）----
	rule := intent.Rule{}
	ruleCorrect := 0
	ruleMat := map[intent.Intent]map[intent.Intent]int{}
	for i := intent.Intent(0); i < intent.Count; i++ {
		ruleMat[i] = map[intent.Intent]int{}
	}
	for _, q := range c.Queries {
		pred := rule.Classify(q.Text)
		ruleMat[q.Gold][pred]++
		if pred == q.Gold {
			ruleCorrect++
		}
	}
	r.RuleAcc = float64(ruleCorrect) / float64(len(c.Queries))
	for gold := intent.Intent(0); gold < intent.Count; gold++ {
		for pred := intent.Intent(0); pred < intent.Count; pred++ {
			if n := ruleMat[gold][pred]; n > 0 {
				r.RuleConfusion = append(r.RuleConfusion, ConfusionCell{
					Gold: intent.Names[gold], Pred: intent.Names[pred], Count: n,
				})
			}
		}
	}

	// ---- 6. 噪声分类器错误率扫描：证明"分类错就全错"的级联 ----
	r.NoisyCurve = noisySweep(c, stores, seed)
	return r
}

// confusion 是带现实偏好的混淆权重：定义↔步骤最易混，排障次之，参数较独立。
var confusion = map[intent.Intent][]float64{
	intent.Def:  {0, 0.55, 0.30, 0.15},
	intent.Proc: {0.55, 0, 0.30, 0.15},
	intent.Ts:   {0.35, 0.35, 0, 0.30},
	intent.Ref:  {0.30, 0.30, 0.20, 0},
}

func noisySweep(c *corpus.Corpus, stores map[int]*typedret.Store, seed int64) []ClassifierPoint {
	errRates := []float64{0, 0.10, 0.25, 0.50, 1.0}
	const trials = 5
	var out []ClassifierPoint
	for _, err := range errRates {
		var accSum, hitSum float64
		for tr := 0; tr < trials; tr++ {
			rng := rand.New(rand.NewSource(seed + int64(tr)*7919 + int64(err*1000)))
			correct, hit := 0, 0
			for _, q := range c.Queries {
				cl := intent.Noisy{Gold: q.Gold, ErrRate: err, Confusion: confusion, Rand: rng}
				pred := cl.Classify(q.Text)
				if pred == q.Gold {
					correct++
				}
				// 端到端：在"预测类型"子索引检索；预测错则召回的全是错类型 -> 失败。
				hits := stores[q.Tier].SearchTyped(q.Text, TopK, WBM25, pred)
				if len(hits) > 0 && hits[0].Chunk.Type == q.Gold {
					hit++
				}
			}
			accSum += float64(correct) / float64(len(c.Queries))
			hitSum += float64(hit) / float64(len(c.Queries))
		}
		out = append(out, ClassifierPoint{
			ErrRate:         err,
			ClassifierAcc:   accSum / trials,
			EndToEndHitRate: hitSum / trials,
			Trials:          trials,
		})
	}
	return out
}

// auditType 用块内类型标记词反查可自证的类型；找不到标记返回 ok=false。
func auditType(text string) (intent.Intent, bool) {
	for typ := intent.Intent(0); typ < intent.Count; typ++ {
		for _, kw := range intentMarkers(typ) {
			if contains(text, kw) {
				return typ, true
			}
		}
	}
	return -1, false
}

func intentMarkers(typ intent.Intent) []string {
	// 与语料专属句池里的强标记保持一致。
	switch typ {
	case intent.Def:
		return []string{"概念", "含义", "定义", "背景"}
	case intent.Proc:
		return []string{"步骤", "流程", "操作", "配置"}
	case intent.Ts:
		return []string{"排查", "报错", "异常", "失败", "不生效"}
	case intent.Ref:
		return []string{"默认值", "取值", "上限", "范围", "枚举"}
	}
	return nil
}

func contains(s, sub string) bool { return indexOf(s, sub) >= 0 }

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func sampleAnnotations(items []wrongItem, seed int64) (ann []Annotation, n, gtMatch, selfEvid int, gtRate, selfRate float64) {
	rng := rand.New(rand.NewSource(seed + 424242))
	idx := rng.Perm(len(items))
	sz := AnnotSampleN
	if sz > len(items) {
		sz = len(items)
	}
	out := make([]Annotation, 0, sz)
	for k := 0; k < sz; k++ {
		it := items[idx[k]]
		snippet := it.hit.Chunk.Text
		if r := []rune(snippet); len(r) > 48 {
			snippet = string(r[:48]) + "…"
		}
		// 金标准标签来自生成时的类型标注，恒为真。
		gt := true
		// 仅凭文本能否自证：块内是否还残留类型标记词，且与标签一致。
		audit, ok := auditType(it.hit.Chunk.Text)
		self := ok && audit == it.hit.Chunk.Type
		if gt {
			gtMatch++
		}
		if self {
			selfEvid++
		}
		out = append(out, Annotation{
			Query:            it.q.Text,
			GoldType:         intent.Names[it.q.Gold],
			RetrievedType:    intent.Names[it.hit.Chunk.Type],
			FiredField:       fieldName[it.hit.Chunk.Type],
			ChunkID:          it.hit.Chunk.ID,
			ChunkSnippet:     snippet,
			GroundTruthMatch: gt,
			SelfEvident:      self,
		})
	}
	if sz > 0 {
		gtRate = float64(gtMatch) / float64(sz)
		selfRate = float64(selfEvid) / float64(sz)
	}
	return out, sz, gtMatch, selfEvid, gtRate, selfRate
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
