// Command overlap-exp 量化“窗口/重叠”对切块数与召回率的影响。
//
// 用法：
//
//	go run ./cmd/overlap-exp [-n 10000] [-seed 7] [-full] [-json]
//
// 语料是确定性合成的约一万字中文文档。文档由“事实 + 桥接”单元组成：
//
//	唯一词（3 字） + “的处置是” + 结论短语（约 15 字）
//
// 其后跟一段 40~220 字的桥接说明。查询只用唯一词，命中的块若同时也包含
// 结论短语，才算“完整召回”。块边界落在唯一词与结论之间时，单个块装不下
// 完整证据，除非重叠覆盖这段跨度——这正是重叠要解决的问题。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"runtime"
	"sort"
	"strings"

	"goagent/api"
	"goagent/internal/model"
)

// budgetKiB 是单文档索引的内存预算，取值理由见 docs/overlap-experiment.md。
const budgetKiB = 640

type fact struct {
	key    string // 唯一词
	answer string // 结论短语
}

type caseResult struct {
	Size       int     `json:"size"`
	Overlap    int     `json:"overlap"`
	Ratio      float64 `json:"ratio"`
	Step       int     `json:"step"`
	Chunks     int     `json:"chunks"`
	Formula    int     `json:"formula_chunks"`
	Cover      int     `json:"chunks_times_step"`
	ChunkRatio float64 `json:"chunk_ratio"`
	IndexKiB   float64 `json:"index_kib"`
	PerChunkB  float64 `json:"bytes_per_chunk"`
	OverKiB    float64 `json:"over_budget_kib"`
	LocRecall  float64 `json:"locate_recall"`
	FullRecall float64 `json:"complete_recall"`
	Facts      int     `json:"facts"`
	FullHit    int     `json:"complete_hits"`
	Uncovered  int     `json:"uncovered_facts"`
	Split      int     `json:"split_facts"`
	Coverage   float64 `json:"text_coverage"`
}

func main() {
	n := flag.Int("n", 10000, "文档字符数")
	seed := flag.Int64("seed", 7, "随机种子")
	asJSON := flag.Bool("json", false, "以 JSON 输出")
	full := flag.Bool("full", false, "附加表 1、表 3、表 4 与拟合")
	flag.Parse()

	doc, facts := buildCorpus(*n, *seed)
	runes := len([]rune(doc.Text))
	if !*asJSON {
		fmt.Printf("文档：%d 字（长段、段内仅逗号），事实 %d 条，TopK=3，索引预算 %d KiB\n\n",
			runes, len(facts), budgetKiB)
	}

	ratios := []float64{0, 0.10, 0.25, 0.50}
	var all []caseResult
	for _, size := range []int{120, 240} {
		base := 0
		for _, ratio := range ratios {
			ov := int(math.Round(ratio * float64(size)))
			r := runCase(doc, facts, size, ov, ratio)
			if base == 0 {
				base = r.Chunks
			}
			r.ChunkRatio = float64(r.Chunks) / float64(base)
			all = append(all, r)
		}
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(all)
		return
	}

	if *full {
		fmt.Println("表 1  块数 = ceil(N / step)，块数随重叠按 1/(1-占比) 上升")
		fmt.Printf("%-7s %-6s %-5s %-5s %-6s %-8s %-8s %-8s %-7s\n",
			"窗口", "重叠", "占比", "步长", "实际块", "公式块", "块×步长", "块数倍率", "1/(1-r)")
		for _, r := range all {
			delta := ""
			if r.Chunks != r.Formula {
				delta = fmt.Sprintf("(%+d)", r.Chunks-r.Formula)
			}
			fmt.Printf("%-7d %-6d %-5.2f %-5d %-6s %-8d %-8d %-8.2f %-7.2f\n",
				r.Size, r.Overlap, r.Ratio, r.Step, fmt.Sprintf("%d%s", r.Chunks, delta),
				r.Formula, r.Cover, r.ChunkRatio, 1/(1-r.Ratio))
		}
		fmt.Println()
	}

	fmt.Println("表 2  块数、索引内存与召回")
	fmt.Printf("%-7s %-6s %-5s %-6s %-9s %-9s %-8s %-9s %-9s\n",
		"窗口", "重叠", "占比", "块数", "索引 KiB", "每块 B", "超预算", "定位召回", "完整召回")
	for _, r := range all {
		mark := ""
		if r.OverKiB > 0 {
			mark = "  ←超支"
		}
		fmt.Printf("%-7d %-6d %-5.2f %-6d %-9.1f %-9.0f %-8s %-9.1f %-9.1f%s\n",
			r.Size, r.Overlap, r.Ratio, r.Chunks, r.IndexKiB, r.PerChunkB,
			fmt.Sprintf("%.0f", r.OverKiB), r.LocRecall, r.FullRecall, mark)
	}

	if *full {
		fmt.Println("\n表 3  召回率：定位召回 vs 完整证据召回")
		fmt.Printf("%-7s %-6s %-5s %-6s %-11s %-11s %-7s\n",
			"窗口", "重叠", "占比", "块数", "定位召回%", "完整召回%", "完整命中")
		for _, r := range all {
			fmt.Printf("%-7d %-6d %-5.2f %-6d %-11.1f %-11.1f %-7s\n",
				r.Size, r.Overlap, r.Ratio, r.Chunks, r.LocRecall, r.FullRecall,
				fmt.Sprintf("%d/%d", r.FullHit, r.Facts))
		}

		fmt.Println("\n表 4  失因分解：覆盖率 / 遗漏事实 / 跨块拆散")
		fmt.Printf("%-7s %-6s %-7s %-9s %-9s\n",
			"窗口", "重叠", "覆盖率%", "遗漏事实", "跨块拆散")
		for _, r := range all {
			fmt.Printf("%-7d %-6d %-7.1f %-9d %-9d\n",
				r.Size, r.Overlap, r.Coverage, r.Uncovered, r.Split)
		}

		fmt.Println("\n表 5  内存-块数线性拟合（同窗口内，按每块字节数）")
		for _, size := range []int{120, 240} {
			slope, intercept, r2 := fitLine(all, size)
			fmt.Printf("  窗口 %d：索引 KiB ≈ %.0f B × 块数 %+.1f KiB，R²=%.4f\n",
				size, slope*1024, intercept, r2)
		}
	}

	// 超预算项的完整账：重叠、块数、占比偏差。
	fmt.Println("\n超预算项（重叠 / 块数 / 占比偏差）")
	any := false
	for _, r := range all {
		if r.OverKiB <= 0 {
			continue
		}
		any = true
		b := usableBounds(all, r.Size, 0)
		excessChunks := (float64(r.Chunks) - float64(b.maxChunks)) / float64(b.maxChunks) * 100
		fmt.Printf("  窗口 %d 重叠 %d（占比 %.0f%%，预算内上界 %.0f%%，偏高 %.0f 个百分点）：块数 %d，预算内 %d 块，块数偏差 +%.1f%%\n",
			r.Size, r.Overlap, r.Ratio*100, b.hi, r.Ratio*100-b.hi,
			r.Chunks, b.maxChunks, excessChunks)
		fmt.Printf("      索引 %.1f KiB，超出 %.1f KiB（+%.1f%%）；每块 %.0f B 与预算内各档一致，超支全部来自块数\n",
			r.IndexKiB, r.OverKiB, r.OverKiB/float64(budgetKiB)*100, r.PerChunkB)
	}
	if !any {
		fmt.Println("  无")
	}

	// 可用区间：下界由跨块语义压住，上界由内存预算压住。
	fmt.Println("\n可用占比区间（下界=跨块语义，上界=内存预算）")
	maxSpan := maxFactSpan(facts)
	for _, size := range []int{120, 240} {
		b := usableBounds(all, size, maxSpan)
		hint := fmt.Sprintf("，取整到 5%% 记为 [%.0f%%, %.0f%%]", math.Ceil(b.lo/5)*5, math.Floor(b.hi/5)*5)
		fmt.Printf("  窗口 %d：证据跨度 %d 字 = 窗口的 %.1f%% → 下界 %.0f%%；预算 %d KiB ≈ %d 块 → 上界 %.0f%%%s\n",
			size, maxSpan, b.lo, b.lo, budgetKiB, b.maxChunks, b.hi, hint)
	}
}

type bounds struct {
	lo, hi    float64
	maxChunks int
}

// usableBounds 用两端的硬约束圈出占比区间：
//   - 下界：证据跨度 / 窗口。重叠小于它，块边界切在唯一词与结论之间时，
//     没有块能同时装下两者。
//   - 上界：由 0 重叠档的实测数据反解。0 重叠时文本总量 chunks*step，
//     重叠 r 时块数 ≈ chunks0*step/(size(1-r))；令其等于预算容纳的块数。
func usableBounds(all []caseResult, size, maxSpan int) bounds {
	var zero caseResult
	for _, r := range all {
		if r.Size == size && r.Overlap == 0 {
			zero = r
		}
	}
	perChunkKiB := zero.IndexKiB / float64(zero.Chunks)
	maxChunks := int(float64(budgetKiB) / perChunkKiB)
	hi := 100 * (1 - float64(zero.Cover)/(float64(maxChunks)*float64(size)))
	lo := 100 * float64(maxSpan) / float64(size)
	return bounds{lo: lo, hi: hi, maxChunks: maxChunks}
}

// fitLine 对同窗口各档做“索引 KiB ~ 块数”的最小二乘拟合，返回斜率、截距、R²。
func fitLine(all []caseResult, size int) (slope, intercept, r2 float64) {
	var xs, ys []float64
	for _, r := range all {
		if r.Size == size {
			xs = append(xs, float64(r.Chunks))
			ys = append(ys, r.IndexKiB)
		}
	}
	n := float64(len(xs))
	if n == 0 {
		return 0, 0, 0
	}
	var mx, my float64
	for i := range xs {
		mx += xs[i]
		my += ys[i]
	}
	mx, my = mx/n, my/n
	var sxy, sxx, ssTot float64
	for i := range xs {
		sxy += (xs[i] - mx) * (ys[i] - my)
		sxx += (xs[i] - mx) * (xs[i] - mx)
		ssTot += (ys[i] - my) * (ys[i] - my)
	}
	slope = sxy / sxx
	intercept = my - slope*mx
	var ssRes float64
	for i := range xs {
		d := ys[i] - (slope*xs[i] + intercept)
		ssRes += d * d
	}
	if ssTot > 0 {
		r2 = 1 - ssRes/ssTot
	}
	return
}

// measureIndexKiB 实测建索引的堆增量：两轮 GC 后读数，重复三次取最小值。
// 语料在测量前已分配，不计入增量；块文本是切分时复制的，属于索引的一部分。
func measureIndexKiB(doc api.Doc, opt api.Options) float64 {
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	best := ^uint64(0)
	for i := 0; i < 3; i++ {
		before := heap()
		ix, _, err := api.NewIndex(doc, opt)
		if err != nil {
			panic(err)
		}
		after := heap()
		runtime.KeepAlive(ix)
		if after > before && after-before < best {
			best = after - before
		}
	}
	if best == ^uint64(0) {
		return 0
	}
	return float64(best) / 1024
}

// maxFactSpan 返回事实“唯一词首字到结论末字”的字符数。
func maxFactSpan(facts []fact) int {
	m := 0
	for _, f := range facts {
		if n := len([]rune(f.key)) + len([]rune("的处置是")) + len([]rune(f.answer)); n > m {
			m = n
		}
	}
	return m
}

// buildCorpus 生成长段文档并返回事实表。
func buildCorpus(n int, seed int64) (api.Doc, []fact) {
	rng := rand.New(rand.NewSource(seed))
	subjects := []string{"计费网关", "审计服务", "同步任务", "限流组件", "会话缓存", "调度中心"}
	actions := []string{"改为异步重试并记录审计事件", "直接拒绝并返回结构化错误码", "降级到本地队列稍后补偿",
		"按租户维度暂停并告警值班", "切换备用集群并回放增量日志", "标记为待人工复核不再自动推进"}
	verbs := []string{"复核", "登记", "归档", "抽检", "回放", "对账"}
	objects := []string{"告警工单", "审计事件", "增量日志", "租户配额", "重试队列", "会话票据"}
	var b strings.Builder
	var facts []fact
	for unit := 0; len([]rune(b.String())) < n; unit++ {
		f := fact{key: uniqueToken(unit), answer: actions[unit%len(actions)]}
		facts = append(facts, f)
		b.WriteString(f.key + "的处置是" + f.answer + "，")
		var bridge strings.Builder
		target := 40 + rng.Intn(181)
		for len([]rune(bridge.String())) < target {
			bridge.WriteString(subjects[rng.Intn(len(subjects))])
			bridge.WriteString(verbs[rng.Intn(len(verbs))])
			bridge.WriteString(objects[rng.Intn(len(objects))])
			bridge.WriteString("，")
		}
		b.WriteString(bridge.String())
		if unit%8 == 7 {
			b.WriteString("。")
		} else {
			b.WriteString("，")
		}
	}
	return api.Doc{ID: "kb", Text: b.String()}, facts
}

// uniqueToken 生成三字唯一词，形如“符甲七”，全库仅出现一次。
func uniqueToken(i int) string {
	first := []rune("甲乙丙丁戊己庚辛壬癸子丑寅卯辰巳午未申酉戌亥")
	second := []rune("一二三四五六七八九十")
	return string([]rune{'符', first[i/10%len(first)], second[i%len(second)]})
}

func runCase(doc api.Doc, facts []fact, size, overlap int, ratio float64) caseResult {
	opt := api.DefaultOptions()
	opt.ChunkSize = size
	opt.Overlap = overlap
	opt.TopK = 3
	ix, cs, err := api.NewIndex(doc, opt)
	if err != nil {
		panic(err)
	}
	step := size - overlap
	indexKiB := measureIndexKiB(doc, opt)

	locHit, fullHit, uncovered, split := 0, 0, 0, 0
	for _, f := range facts {
		inCorpus := false
		for _, c := range cs {
			if strings.Contains(c.Text, f.key) {
				inCorpus = true
				break
			}
		}
		if !inCorpus {
			uncovered++
			continue
		}
		hits := ix.Search(f.key, opt.TopK)
		loc, full := false, false
		for _, h := range hits {
			hasKey := strings.Contains(h.Chunk.Text, f.key)
			loc = loc || hasKey
			full = full || (hasKey && strings.Contains(h.Chunk.Text, f.answer))
		}
		if loc {
			locHit++
		}
		if full {
			fullHit++
		} else if loc {
			split++
		}
	}

	// 文本覆盖率：所有块覆盖的字符并集占全文比例。
	covered, prev := 0, 0
	sorted := append([]model.Chunk(nil), cs...)
	sort.Slice(sorted, func(a, b int) bool { return sorted[a].Start < sorted[b].Start })
	for _, c := range sorted {
		if c.End > prev {
			if c.Start > prev {
				covered += c.End - c.Start
			} else {
				covered += c.End - prev
			}
			prev = c.End
		}
	}

	runes := len([]rune(doc.Text))
	over := indexKiB - budgetKiB
	if over < 0 {
		over = 0
	}
	return caseResult{
		Size:       size,
		Overlap:    overlap,
		Ratio:      ratio,
		Step:       step,
		Chunks:     len(cs),
		Formula:    (runes + step - 1) / step,
		Cover:      len(cs) * step,
		IndexKiB:   indexKiB,
		PerChunkB:  indexKiB * 1024 / float64(len(cs)),
		OverKiB:    over,
		LocRecall:  100 * float64(locHit) / float64(len(facts)-uncovered),
		FullRecall: 100 * float64(fullHit) / float64(len(facts)),
		Facts:      len(facts),
		FullHit:    fullHit,
		Uncovered:  uncovered,
		Split:      split,
		Coverage:   100 * float64(covered) / float64(runes),
	}
}
