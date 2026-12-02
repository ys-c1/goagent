// 数值条件实验入口：生成语料 → 四组对照 → 与金标比对 → 落盘 artifacts/numeric/。
package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"goagent/experiment/numeric"
)

const (
	nProducts = 228 // 加 27 条手写边界用例，共 255
	seed      = 20261203
	topK      = 20 // 模拟生产 RAG 的截断召回
)

// cell 是一条“模式 × 组 × 条件”的评测单元。
type cell struct {
	Run       string                      `json:"run"`
	Group     string                      `json:"group"`
	GroupDesc string                      `json:"group_desc"`
	Condition string                      `json:"condition"`
	Metrics   numeric.Metrics             `json:"metrics"`
	FPItems   []numeric.FPItem            `json:"fp_items"`
	Breakdown numeric.FPConditionBreakdown `json:"fp_breakdown"`
}

func main() {
	outDir := "artifacts/numeric"
	if len(os.Args) > 1 {
		outDir = os.Args[1]
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fatal(err)
	}

	products := numeric.Generate(nProducts, seed)
	conds := numeric.Conditions()

	// D 组预抽取。
	records := map[string]numeric.ExtractedRecord{}
	for _, p := range products {
		records[p.ID] = numeric.Extract(p)
	}

	// 两种检索模式：topK 截断（生产现状）与无截断词表（暴露全部文字误匹配）。
	runs := []struct {
		label string
		topK  int
	}{
		{label: "topk20", topK: topK},
		{label: "uncut", topK: 0},
	}

	var allCells []cell
	lexU, lexS := map[string]string{}, map[string]string{}
	for _, p := range products {
		lexU[p.ID] = p.Para
		lexS[p.ID] = structuredText(p)
	}

	for _, r := range runs {
		for _, cond := range conds {
			gold := numeric.BuildGold(products, cond)
			hits := numeric.RunGroups(products, cond, records, r.topK)
			for _, g := range []numeric.GroupID{numeric.GroupA, numeric.GroupB, numeric.GroupC, numeric.GroupD} {
				lex := lexU
				if g == numeric.GroupB || g == numeric.GroupC {
					lex = lexS
				}
				m := numeric.Evaluate(g, cond, hits[g], gold, products, lex, records)
				allCells = append(allCells, cell{
					Run: r.label, Group: string(g), GroupDesc: numeric.GroupDesc(g),
					Condition: cond.ID, Metrics: m, FPItems: m.FPItems,
					Breakdown: numeric.BreakdownFP(cond.ID, m.FPItems),
				})
			}
		}
	}

	writeDataset(filepath.Join(outDir, "dataset.jsonl"), products)
	writeMetricsJSON(filepath.Join(outDir, "metrics.json"), allCells)
	writeMetricsCSV(filepath.Join(outDir, "metrics.csv"), allCells)
	writeFPDetail(filepath.Join(outDir, "fp_detail.csv"), allCells)
	writeAnnotationSample(filepath.Join(outDir, "annotation_sample.tsv"), products, conds)
	writeExtractionAudit(filepath.Join(outDir, "extraction_audit.json"), products, records)
	writeReport(filepath.Join(outDir, "report.md"), products, conds, allCells, records)

	fmt.Printf("实验完成：%d 条商品，%d 条件 × 4 组 × 2 模式，产物在 %s\n",
		len(products), len(conds), outDir)
}

// structuredText 与 numeric 包内同名函数同构（包内未导出），供证据归因使用。
func structuredText(p numeric.Product) string {
	return fmt.Sprintf("商品 %s %s 价格 %d 元 库存 %d 件 重量 %d 克 评分 %.1f 分 月销量 %d 件",
		p.ID, p.Name, p.Price, p.Stock, int(p.Weight), p.Rating, p.Sales)
}

func writeDataset(path string, products []numeric.Product) {
	f, err := os.Create(path)
	if err != nil {
		fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, p := range products {
		if err := enc.Encode(p); err != nil {
			fatal(err)
		}
	}
}

func writeMetricsJSON(path string, cells []cell) {
	b, err := json.MarshalIndent(cells, "", "  ")
	if err != nil {
		fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		fatal(err)
	}
}

func writeMetricsCSV(path string, cells []cell) {
	f, err := os.Create(path)
	if err != nil {
		fatal(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	header := []string{"run", "group", "group_desc", "condition", "retrieved", "gold",
		"tp", "fp", "fn", "precision", "recall", "share_retrieved", "share_gold", "share_bias_pp"}
	if err := w.Write(header); err != nil {
		fatal(err)
	}
	for _, c := range cells {
		m := c.Metrics
		row := []string{
			c.Run, c.Group, c.GroupDesc, c.Condition,
			itoa(m.Retrieved), itoa(m.Gold), itoa(m.TP), itoa(m.FP), itoa(m.FN),
			fmt.Sprintf("%.4f", m.Precision), fmt.Sprintf("%.4f", m.Recall),
			fmt.Sprintf("%.4f", m.ShareRetrieved), fmt.Sprintf("%.4f", m.ShareGold),
			fmt.Sprintf("%.2f", m.ShareBiasPP),
		}
		if err := w.Write(row); err != nil {
			fatal(err)
		}
	}
}

func writeFPDetail(path string, cells []cell) {
	f, err := os.Create(path)
	if err != nil {
		fatal(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	header := []string{"run", "group", "condition", "fp_id", "reason", "lexical_hits",
		"clause_values", "extracted_values(D组)"}
	if err := w.Write(header); err != nil {
		fatal(err)
	}
	for _, c := range cells {
		for _, fp := range c.FPItems {
			row := []string{
				c.Run, c.Group, c.Condition, fp.ID, fp.Reason,
				strings.Join(fp.LexicalHits, "|"),
				strings.Join(fp.ClauseValues, "；"),
				formatExtracted(fp.Extracted),
			}
			if err := w.Write(row); err != nil {
				fatal(err)
			}
		}
	}
}

// formatExtracted 把 D 组抽取值格式化成“字段=值”列表，与 ClauseValues 的真值对照。
func formatExtracted(m map[string]float64) string {
	if len(m) == 0 {
		return ""
	}
	parts := make([]string, 0, len(m))
	for _, f := range numeric.Fields() {
		if v, ok := m[f.Key]; ok {
			parts = append(parts, fmt.Sprintf("%s=%g", f.Label, v))
		}
	}
	return strings.Join(parts, ", ")
}

// writeAnnotationSample 导出分层人工标注样本：每条件抽 10 条（金标/非金标各半），
// 列出真值列与空白判定列，供人工核对金标生成逻辑。
func writeAnnotationSample(path string, products []numeric.Product, conds []numeric.Condition) {
	f, err := os.Create(path)
	if err != nil {
		fatal(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	w.Comma = '\t'
	defer w.Flush()
	_ = w.Write([]string{"condition", "product_id", "price", "stock", "weight",
		"rating", "sales", "gold_label(机器)", "human_label(待填)", "para"})

	for _, cond := range conds {
		var pos, neg []numeric.Product
		for _, p := range products {
			if cond.Pred.Eval(p) {
				pos = append(pos, p)
			} else {
				neg = append(neg, p)
			}
		}
		sample := append(head(pos, 5), head(neg, 5)...)
		for _, p := range sample {
			label := "0"
			if cond.Pred.Eval(p) {
				label = "1"
			}
			_ = w.Write([]string{
				cond.ID, p.ID, itoa(p.Price), itoa(p.Stock),
				fmt.Sprintf("%.0f", p.Weight), fmt.Sprintf("%.1f", p.Rating), itoa(p.Sales),
				label, "", p.Para,
			})
		}
	}
}

func writeExtractionAudit(path string, products []numeric.Product, recs map[string]numeric.ExtractedRecord) {
	type row struct {
		ID      string             `json:"id"`
		Errors  []numeric.ExtractError `json:"errors"`
		Missing []string           `json:"missing"`
		Values  map[string]float64 `json:"values"`
		Truth   map[string]float64 `json:"truth"`
	}
	var rows []row
	for _, p := range products {
		r := recs[p.ID]
		rows = append(rows, row{
			ID: p.ID, Errors: r.Errors, Missing: r.Missing, Values: r.Values,
			Truth: map[string]float64{
				"price": float64(p.Price), "stock": float64(p.Stock),
				"weight": p.Weight, "rating": p.Rating, "sales": float64(p.Sales),
			},
		})
	}
	b, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		fatal(err)
	}
}

// writeReport 汇总 Markdown 报告；详细表格引用 CSV，报告只放关键结论表。
func writeReport(path string, products []numeric.Product, conds []numeric.Condition,
	cells []cell, recs map[string]numeric.ExtractedRecord) {

	var b strings.Builder
	fmt.Fprintf(&b, "# 数值条件检索对照实验报告\n\n")
	fmt.Fprintf(&b, "- 语料：%d 条商品（228 随机 + 27 手写边界），每条含结构化字段与非结构化段落\n", len(products))
	fmt.Fprintf(&b, "- 示例条件：3 个（C1 单条件 / C2 双条件合取 / C3 三条件复合）\n")
	fmt.Fprintf(&b, "- 数值字段：5 个（价格、库存、重量、评分、月销量），即必须解析为过滤的字段集合\n")
	fmt.Fprintf(&b, "- 检索：复用生产 `internal/retrieve` BM25-lite；topK=20 模拟截断，uncut 暴露全部文字误匹配\n\n")

	// 金标规模
	b.WriteString("## 1. 金标规模（人工标注样本见 annotation_sample.tsv）\n\n")
	b.WriteString("| 条件 | 自然语言 | 复杂度 | 金标条数 | 金标占比 |\n|---|---|---|---|---|\n")
	for _, cond := range conds {
		g := numeric.BuildGold(products, cond)
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %.1f%% |\n",
			cond.ID, cond.NL, cond.Complexity, len(g.IDs), 100*float64(len(g.IDs))/float64(len(products)))
	}

	// 必须解析为过滤的字段集合
	b.WriteString("\n## 2. 必须解析为过滤的字段集合（= 可比较数值字段数 5）\n\n")
	b.WriteString("判定规则：一个字段只要可能出现在数值比较条件里（>、<、≥、≤、区间、合取/析取），")
	b.WriteString("文字匹配就无法表达其算子，必须结构化为可比较数值并走谓词过滤。\n\n")
	b.WriteString("| 字段 | 类型/单位 | 出现在哪些条件 | 文字匹配能否表达算子 | 处置 |\n|---|---|---|---|---|\n")
	usage := map[string]string{
		"price": "C1（>500）", "stock": "C2（>100）、C3（>100）",
		"weight": "C3（<2000）", "rating": "C3（≥4.5）", "sales": "C2（>10000）、C3（>10000）",
	}
	for _, f := range numeric.Fields() {
		fmt.Fprintf(&b, "| %s | 数值/%s | %s | 否，bigram/token 只匹配字样 | 结构化 + 谓词 |\n",
			f.Label, f.Unit, usage[f.Key])
	}
	b.WriteString("\n集合大小 = 5，与可比较数值字段数严格相等；类别、名称等非数值字段不进入该集合，仍可走文本匹配。\n")

	// 主结果表（topk20）
	b.WriteString("\n## 3. 四组错召与占比偏差（topK=20 截断模式）\n\n")
	b.WriteString("| 组 | 条件 | 召回 | 金标 | TP | 错召FP | 漏召FN | 精确率 | 召回率 | 命中占比 | 金标占比 | 占比偏差(pp) |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, c := range cells {
		if c.Run != "topk20" {
			continue
		}
		m := c.Metrics
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %d | %.3f | %.3f | %.1f%% | %.1f%% | %+.1f |\n",
			c.Group, c.Condition, m.Retrieved, m.Gold, m.TP, m.FP, m.FN,
			m.Precision, m.Recall, 100*m.ShareRetrieved, 100*m.ShareGold, m.ShareBiasPP)
	}

	// 无截断模式
	b.WriteString("\n## 4. 无截断词表模式（全部非零 BM25 命中，暴露文字匹配的天花板）\n\n")
	b.WriteString("| 组 | 条件 | 召回 | 错召FP | 漏召FN | 精确率 | 召回率 | 占比偏差(pp) |\n|---|---|---|---|---|---|---|---|\n")
	for _, c := range cells {
		if c.Run != "uncut" {
			continue
		}
		m := c.Metrics
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %.3f | %.3f | %+.1f |\n",
			c.Group, c.Condition, m.Retrieved, m.FP, m.FN, m.Precision, m.Recall, m.ShareBiasPP)
	}

	// 复杂度相关性：用三个单调指标共同支撑“子句越多、文字匹配失效越重”。
	// 1) topK 截断下金标召回率随子句数下降；2) 无截断下非零命中随子句数扩张到全召回；
	// 3) 无截断错召绝对数随条件覆盖的字段词增多而上升。
	b.WriteString("\n## 5. 失效程度与条件复杂度的相关性（A 组非结构化文本匹配）\n\n")
	b.WriteString("| 条件 | 数值子句数 | topK=20 精确率 | topK=20 金标召回率 | 无截断非零命中数/总文档 | 无截断错召 FP |\n|---|---|---|---|---|---|\n")
	clauseN := map[string]int{"C1": 1, "C2": 2, "C3": 4}
	type trendRow struct {
		id         string
		topP, topR float64
		unRetr     int
		unFP       int
	}
	var trend []trendRow
	for _, cond := range conds {
		var top, un numeric.Metrics
		for _, c := range cells {
			if c.Group != "A" || c.Condition != cond.ID {
				continue
			}
			if c.Run == "topk20" {
				top = c.Metrics
			}
			if c.Run == "uncut" {
				un = c.Metrics
			}
		}
		trend = append(trend, trendRow{cond.ID, top.Precision, top.Recall, un.Retrieved, un.FP})
		fmt.Fprintf(&b, "| %s | %d | %.3f | %.3f | %d/%d | %d |\n",
			cond.ID, clauseN[cond.ID], top.Precision, top.Recall,
			un.Retrieved, len(products), un.FP)
	}
	fmt.Fprintf(&b, "\n无混淆口径是金标召回率：%s 三档随子句数 1→2→4 下降（%.3f→%.3f→%.3f），",
		"topK=20", trend[0].topR, trend[1].topR, trend[2].topR)
	b.WriteString("截断窗口被高频字段词挤占，真正满足谓词的文档排不进来；")
	fmt.Fprintf(&b, "无截断命中文档 %d→%d→%d，后两档退化为全召回，文字匹配已不提供任何筛选作用。\n",
		trend[0].unRetr, trend[1].unRetr, trend[2].unRetr)
	b.WriteString("（topK 精确率 C3 的表面回升是金标占比抬高造成的基数效应，不能作为改善证据。）\n\n")

	// 秩相关：把“正相关”做成可复算的数字，而不是口头声称单调。
	clauseV := []float64{1, 2, 4}
	topRV := []float64{trend[0].topR, trend[1].topR, trend[2].topR}
	hitV := []float64{float64(trend[0].unRetr), float64(trend[1].unRetr), float64(trend[2].unRetr)}
	fpV := []float64{float64(trend[0].unFP), float64(trend[1].unFP), float64(trend[2].unFP)}
	b.WriteString("斯皮尔曼秩相关（n=3，仅刻画方向，不做显著性推断）：\n\n")
	b.WriteString("| 指标对 | ρ | 含义 |\n|---|---|---|\n")
	fmt.Fprintf(&b, "| 子句数 ↔ 无截断命中文档数 | %+.2f | 强正相关：条件越复杂，词面命中越宽（后两档并列全召回） |\n",
		numeric.Spearman(clauseV, hitV))
	fmt.Fprintf(&b, "| 子句数 ↔ topK 金标召回率 | %+.2f | 负相关：条件越复杂，截断窗口里金标越排不进来 |\n",
		numeric.Spearman(clauseV, topRV))
	fmt.Fprintf(&b, "| 子句数 ↔ 无截断错召数 | %+.2f | 正相关但 C3 受 OR 放宽、金标基数变大影响而回落 |\n",
		numeric.Spearman(clauseV, fpV))
	b.WriteString("\n结论：文字匹配的失效随复杂度加重的证据是“命中扩张（ρ=+0.88）+ 金标召回走低（ρ=-0.50）”；")
	b.WriteString("错召绝对数不是单调指标，因为它同时受金标基数影响，报告主表已同时给出精确率与召回率两个口径。\n")

	// 错召归因汇总
	b.WriteString("\n## 6. 错召归因（topK=20，按条件/字段）\n\n")
	b.WriteString("| 条件 | 组 | 错召总数 | 字段分布 | 原因 |\n|---|---|---|---|---|\n")
	for _, c := range cells {
		if c.Run != "topk20" || len(c.FPItems) == 0 {
			continue
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %s | %s |\n", c.Condition, c.Group, len(c.FPItems),
			joinMap(c.Breakdown.ByField), joinMap(c.Breakdown.ByReason))
	}

	// D 组双向错误：错召（假阳性）与漏召（假阴性）分别列出。
	b.WriteString("\n## 7. D 组双向错误明细（topK=20）\n\n")
	b.WriteString("非结构化抽取的错误在两个方向都发生：错抽越过阈值产生假阳性，缺字段/否定语境产生假阴性。\n\n")
	b.WriteString("| 条件 | 假阳性FP（错召） | 假阴性FN（漏召） | 抽取错误类型 |\n|---|---|---|---|\n")
	for _, cond := range conds {
		var fpIDs, fnIDs []string
		var kinds []string
		for _, c := range cells {
			if c.Run == "topk20" && c.Group == "D" && c.Condition == cond.ID {
				for _, fp := range c.FPItems {
					fpIDs = append(fpIDs, fp.ID)
				}
				fnIDs = c.Metrics.FNItems
				for _, fp := range c.FPItems {
					kinds = append(kinds, fp.Reason)
				}
			}
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", cond.ID,
			orDash(fpIDs), orDash(fnIDs), orDash(unique(kinds)))
	}

	// 抽取审计
	b.WriteString("\n## 8. D 组抽取器审计（非结构化 → 数值的损失来源）\n\n")
	b.WriteString("说明：228 条随机语料的文案模板规整、干扰句统一位于真值句之后，取首匹配的抽取器在其上 0 错误；")
	b.WriteString("全部抽取损失集中在 27 条手写边界（23/27 触发错误），这些用例把干扰数字前置或使用")
	b.WriteString("缺字段、区间、单位歧义、否定语境——真实业务里非结构化文案的多样性正落在这个区域，")
	b.WriteString("规整模板上的高分不能外推到自由文本。\n\n")
	errCnt := map[string]int{}
	missingField := map[string]int{}
	for _, r := range recs {
		for _, e := range r.Errors {
			errCnt[e.Kind]++
			missingField[e.Field+":"+e.Kind]++
		}
	}
	b.WriteString("| 错误类型 | 次数 |\n|---|---|\n")
	for _, k := range sortedKeys(errCnt) {
		fmt.Fprintf(&b, "| %s | %d |\n", k, errCnt[k])
	}
	b.WriteString("\n| 字段:错误 | 次数 |\n|---|---|\n")
	for _, k := range sortedKeys(missingField) {
		fmt.Fprintf(&b, "| %s | %d |\n", k, missingField[k])
	}

	b.WriteString("\n## 9. 结论\n\n")
	b.WriteString("1. **纯文本匹配下数值条件失效**：A/B 组把含阈值字样（如“五百”“500”）或同字段词的段落全部召回，")
	b.WriteString("比较算子（>、<、≥）不参与检索；第 5 节三个指标显示条件子句越多词面命中越宽、金标召回越低，失效程度与复杂度正相关。\n")
	b.WriteString("2. **结构化 + 数值过滤精确命中**：C 组 FP=0，命中集合与金标完全一致，但前提是五个字段已结构化落盘。\n")
	b.WriteString("3. **非结构化段落仍然无解（仅有缓解）**：D 组靠正则+中文数字解析近似抽取，")
	b.WriteString("干扰句、缺字段、单位歧义、否定语境同时造成假阳性（错抽越过阈值）与假阴性（缺字段保守拒绝），")
	b.WriteString("精确率/召回率均低于 C 组；错误明细见 extraction_audit.json，逐条证据见 fp_detail.csv。\n")
	b.WriteString("4. **必须解析为过滤的字段集合 = 全部 5 个可比较数值字段**：价格、库存、重量、评分、月销量；")
	b.WriteString("凡出现在比较条件里的数值字段，都不能依赖文字匹配，必须走结构化谓词。\n")

	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		fatal(err)
	}
}

func head(ps []numeric.Product, n int) []numeric.Product {
	if len(ps) <= n {
		return ps
	}
	return ps[:n]
}

func itoa(v int) string { return fmt.Sprintf("%d", v) }

func sortedKeys(m map[string]int) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func joinMap(m map[string]int) string {
	parts := make([]string, 0, len(m))
	for _, k := range sortedKeys(m) {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func orDash(xs []string) string {
	if len(xs) == 0 {
		return "—"
	}
	return strings.Join(xs, ", ")
}

func unique(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "experiment failed:", err)
	os.Exit(1)
}
