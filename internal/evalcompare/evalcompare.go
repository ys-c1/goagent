// Package evalcompare 把“两次评测的指标能不能放在一起比”拆成可复算的三件事：
// 两套题的重合度、评分与汇总口径是否一致、固定题被反复调参后的选择偏差。
//
// 名词：
//   - 题集（Paper）：一次评测实际使用的题，题目由 Item 表示，题面哈希是判定
//     “同一道题”的唯一可判定维度（c1）。
//   - 口径（Rubric / Aggregate）：把单题结果变成分数的规则。本包只保留两个
//     会影响指标的口径维度：单题通过阈值（评分口径）与汇总加权（汇总口径），
//     加上题集本身，共三个维度。
//
// 模型是确定性的：每题有一个潜在正确度 sigmoid(6*(能力-难度))，阈值 0.50
// 下“是否通过”等价于“能力 >= 难度”。这使真值可解析计算，便于把观测指标
// 与研究问题（模型变差 vs 题目变难）分开。评分抖动只在过拟合实验中显式引入。
package evalcompare

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
)

// Scenario 是一个题类：Base 是难度中心，Spread 是难度离散度。
type Scenario struct {
	Key    string
	Name   string
	Base   float64
	Spread float64
}

// Scenarios 是固定的六个场景桶，难度中心从易到难拉开，便于观察题目混合
// 比例改变时指标如何移动。
var Scenarios = []Scenario{
	{"policy_qa", "政策问答", 0.30, 0.22},
	{"account_ops", "账户操作", 0.58, 0.22},
	{"billing", "计费账单", 0.60, 0.25},
	{"tech_support", "技术支持", 0.70, 0.20},
	{"product_compare", "产品对比", 0.45, 0.25},
	{"complaint", "投诉处理", 0.80, 0.15},
}

// 旧题集的场景配比：偏简单场景。
var OldMix = map[string]float64{
	"policy_qa": 0.30, "account_ops": 0.20, "billing": 0.15,
	"tech_support": 0.20, "product_compare": 0.10, "complaint": 0.05,
}

// 新题集的场景配比：大幅偏向难场景（技术支持/投诉），这是“题变难”的来源。
// 与 OldMix 在难度中心上拉开约 0.2 个能力单位，同能力下换题即可造成两位数回落。
var NewMix = map[string]float64{
	"policy_qa": 0.10, "account_ops": 0.10, "billing": 0.15,
	"tech_support": 0.30, "product_compare": 0.10, "complaint": 0.25,
}

// ScenarioKeys 返回固定顺序的场景键，避免依赖 map 迭代顺序。
func ScenarioKeys() []string {
	out := make([]string, len(Scenarios))
	for i, s := range Scenarios {
		out[i] = s.Key
	}
	return out
}

// Item 是一道题。Text 是题面，Hash 是对“同一道题”的唯一可判定判定。
type Item struct {
	ID         string  `json:"id"`
	Scenario   string  `json:"scenario"`
	Difficulty float64 `json:"difficulty"`
	Text       string  `json:"text"`
}

// Hash 是归一化题面的 SHA-256 前缀，对应去重条件 c1（题面文本）。
func (it Item) Hash() string {
	sum := sha256.Sum256([]byte(strings.Join(strings.Fields(it.Text), " ")))
	return hex.EncodeToString(sum[:8])
}

// Pool 是可供抽题的题库。
type Pool struct {
	Items []Item `json:"items"`
}

// NewPool 生成确定性题库：每场景 per 道题，难度服从场景难度分布。
func NewPool(per int, seed int64) Pool {
	var items []Item
	for si, sc := range Scenarios {
		rng := rand.New(rand.NewSource(seed + int64(si)*7919 + 1))
		for i := 0; i < per; i++ {
			d := sc.Base + sc.Spread*rng.NormFloat64()
			d = math.Max(0.05, math.Min(0.98, d))
			it := Item{
				ID:         fmt.Sprintf("%s-%03d", sc.Key, i),
				Scenario:   sc.Key,
				Difficulty: math.Round(d*1000) / 1000,
				Text: fmt.Sprintf("%s问题样本 %03d：请依据证据回答第 %d 条%s工单，种子 %d。",
					sc.Name, i, i, sc.Name, seed),
			}
			items = append(items, it)
		}
	}
	return Pool{Items: items}
}

// Paper 是一次评测实际使用的题集。
type Paper struct {
	Name  string `json:"name"`
	Items []Item `json:"items"`
}

func (p Paper) ids() map[string]bool {
	m := map[string]bool{}
	for _, it := range p.Items {
		m[it.ID] = true
	}
	return m
}

// Sample 按场景配比从题库抽一张题集，跳过 used 中的题。抽满 size 为止。
func (pl Pool) Sample(name string, size int, mix map[string]float64, seed int64, used map[string]bool) Paper {
	rng := rand.New(rand.NewSource(seed))
	avail := map[string][]Item{}
	for _, it := range pl.Items {
		if used[it.ID] {
			continue
		}
		avail[it.Scenario] = append(avail[it.Scenario], it)
	}
	keys := ScenarioKeys()
	paper := Paper{Name: name}
	for len(paper.Items) < size {
		var total float64
		for _, k := range keys {
			if len(avail[k]) > 0 {
				total += mix[k]
			}
		}
		if total <= 0 {
			break
		}
		r := rng.Float64() * total
		chosen := ""
		for _, k := range keys {
			if len(avail[k]) == 0 {
				continue
			}
			r -= mix[k]
			if r <= 0 {
				chosen = k
				break
			}
		}
		if chosen == "" {
			for _, k := range keys {
				if len(avail[k]) > 0 {
					chosen = k
				}
			}
		}
		list := avail[chosen]
		j := rng.Intn(len(list))
		it := list[j]
		paper.Items = append(paper.Items, it)
		avail[chosen] = append(list[:j], list[j+1:]...)
	}
	return paper
}

// PairedPapers 构造一对题集 A、B：|A|=|B|=size，A∩B 的大小为 round(rho*size)，
// 其余部分 B 按 NewMix 抽取。rho=1 时 B 就是 A。
func PairedPapers(pl Pool, size int, rho float64, seed int64) (Paper, Paper) {
	a := pl.Sample("A(旧题集)", size, OldMix, seed, map[string]bool{})
	k := int(math.Round(rho * float64(size)))
	if k > size {
		k = size
	}
	if k < 0 {
		k = 0
	}
	perm := rand.New(rand.NewSource(seed + 1)).Perm(size)
	// 先把整张 A 标为已用，再抽 B 的新题，最后把前 k 道“共用题”加回 B。
	// 这样 B 与 A 的交集严格等于这 k 道题，重合比受控为 ρ。
	used := map[string]bool{}
	for _, it := range a.Items {
		used[it.ID] = true
	}
	shared := make([]Item, 0, k)
	for i := 0; i < k; i++ {
		it := a.Items[perm[i]]
		shared = append(shared, it)
	}
	fresh := pl.Sample("新抽题", size-k, NewMix, seed+2, used)
	b := Paper{Name: fmt.Sprintf("B(ρ=%.2f)", rho)}
	b.Items = append(b.Items, shared...)
	b.Items = append(b.Items, fresh.Items...)
	return a, b
}

// Overlap 是两套题的重合统计。Ratio = |A∩B|/|B|，Kappa = 1/Ratio 即不可比程度。
type Overlap struct {
	Shared int     `json:"shared"`
	SizeA  int     `json:"size_a"`
	SizeB  int     `json:"size_b"`
	Ratio  float64 `json:"ratio"`
	Kappa  float64 `json:"kappa"`
	OnlyA  int     `json:"only_a"`
	OnlyB  int     `json:"only_b"`
}

// OverlapOf 按题面哈希（c1）计算重合度。比值以新题集 B 为分母。
func OverlapOf(a, b Paper) Overlap {
	ha := map[string]bool{}
	for _, it := range a.Items {
		ha[it.Hash()] = true
	}
	hb := map[string]bool{}
	for _, it := range b.Items {
		hb[it.Hash()] = true
	}
	var shared int
	for h := range ha {
		if hb[h] {
			shared++
		}
	}
	o := Overlap{Shared: shared, SizeA: len(a.Items), SizeB: len(b.Items),
		OnlyA: len(ha) - shared, OnlyB: len(hb) - shared}
	if len(b.Items) > 0 {
		o.Ratio = float64(shared) / float64(len(b.Items))
	}
	if o.Ratio > 0 {
		o.Kappa = 1 / o.Ratio
	} else {
		o.Kappa = math.Inf(1)
	}
	return o
}

// Only 返回属于 x 但不属于 y 的题目（按题面哈希）。
func Only(x, y Paper) Paper {
	hy := map[string]bool{}
	for _, it := range y.Items {
		hy[it.Hash()] = true
	}
	out := Paper{Name: x.Name + "\\" + y.Name}
	for _, it := range x.Items {
		if !hy[it.Hash()] {
			out.Items = append(out.Items, it)
		}
	}
	// 去重条件只按题面哈希算；两套题共用题库，去重后题目数对得上。
	return out
}

// Model 是确定性应答模型：能力值 + 场景偏移，潜在正确度 sigmoid(6*(能力-难度))。
type Model struct {
	Name    string             `json:"name"`
	Ability float64            `json:"ability"`
	Offsets map[string]float64 `json:"offsets,omitempty"`
}

// Eff 返回模型在某场景上的有效能力。
func (m Model) Eff(scenario string) float64 {
	return m.Ability + m.Offsets[scenario]
}

// Latent 返回模型对某题的潜在正确度。
func (m Model) Latent(it Item) float64 {
	return 1 / (1 + math.Exp(-6*(m.Eff(it.Scenario)-it.Difficulty)))
}

// Rubric 是评分口径：潜在正确度 >= Threshold 记 1，否则记 0。
type Rubric struct {
	Name      string  `json:"name"`
	Threshold float64 `json:"threshold"`
}

// Pass 返回单题得分。
func (r Rubric) Pass(m Model, it Item) float64 {
	if m.Latent(it) >= r.Threshold {
		return 1
	}
	return 0
}

// Aggregate 是汇总口径：Micro=false 为样本加权，Micro=true 为场景等权宏平均。
type Aggregate struct {
	Name  string `json:"name"`
	Macro bool   `json:"macro"`
}

// Scores 返回题集逐题得分。
func Scores(m Model, p Paper, r Rubric) []float64 {
	out := make([]float64, len(p.Items))
	for i, it := range p.Items {
		out[i] = r.Pass(m, it)
	}
	return out
}

// Score 把逐题得分汇总成试卷分。
func (a Aggregate) Score(p Paper, scores []float64) float64 {
	if len(scores) == 0 {
		return math.NaN()
	}
	if !a.Macro {
		var s float64
		for _, v := range scores {
			s += v
		}
		return s / float64(len(scores))
	}
	sum := map[string]float64{}
	cnt := map[string]int{}
	for i, it := range p.Items {
		sum[it.Scenario] += scores[i]
		cnt[it.Scenario]++
	}
	var total float64
	var n int
	for k, v := range sum {
		total += v / float64(cnt[k])
		n++
	}
	return total / float64(n)
}

// Metric 是模型在题集上的指标。
func Metric(m Model, p Paper, r Rubric, a Aggregate) float64 {
	return a.Score(p, Scores(m, p, r))
}

// JitteredMetric 在逐题潜在正确度上叠加评分抖动再判通过，模拟评分器的运行间噪声。
func JitteredMetric(m Model, p Paper, r Rubric, a Aggregate, jitter float64, rng *rand.Rand) float64 {
	scores := make([]float64, len(p.Items))
	for i, it := range p.Items {
		v := m.Latent(it) + jitter*rng.NormFloat64()
		if v >= r.Threshold {
			scores[i] = 1
		}
	}
	return a.Score(p, scores)
}

// CanonicalRubric 是两次评测共用的评分口径。
func CanonicalRubric() Rubric { return Rubric{Name: "严格阈值 0.50", Threshold: 0.50} }

// LenientRubric 是放宽后的评分口径（口径维度之一被改动）。
func LenientRubric() Rubric { return Rubric{Name: "宽松阈值 0.30", Threshold: 0.30} }

// CanonicalAggregate 是样本加权（micro），也是人工复核面板的天然汇总方式。
func CanonicalAggregate() Aggregate { return Aggregate{Name: "样本加权 micro", Macro: false} }

// MacroAggregate 是场景等权宏平均（口径维度之一被改动）。
func MacroAggregate() Aggregate { return Aggregate{Name: "场景等权 macro", Macro: true} }

// OldModel 与 NewModel 的能力值：新模型确实变弱了约 0.03 个能力单位。
// 工单的“掉 10 个点”里，只有一部分来自模型，其余来自换题与口径——
// 这正是本实验要拆开的东西。
func OldModel() Model { return Model{Name: "旧版模型", Ability: 0.80} }
func NewModel() Model { return Model{Name: "新版模型", Ability: 0.77} }

// Panel 按场景分层抽 per 道题，用作人工复核面板。
func Panel(p Paper, per int, seed int64) Paper {
	rng := rand.New(rand.NewSource(seed))
	byS := map[string][]Item{}
	for _, it := range p.Items {
		byS[it.Scenario] = append(byS[it.Scenario], it)
	}
	out := Paper{Name: "复核面板"}
	for _, k := range ScenarioKeys() {
		list := byS[k]
		if len(list) == 0 {
			continue
		}
		perm := rng.Perm(len(list))
		n := per
		if n > len(list) {
			n = len(list)
		}
		for i := 0; i < n; i++ {
			out.Items = append(out.Items, list[perm[i]])
		}
	}
	return out
}

// SortItems 让题目按 ID 稳定排序，便于输出与比较。
func SortItems(p *Paper) {
	sort.Slice(p.Items, func(i, j int) bool { return p.Items[i].ID < p.Items[j].ID })
}
