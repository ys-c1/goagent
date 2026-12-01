// Command evalreport 跑固定语料的对照实验，输出 Markdown 报告与 JSON 明细。
// 用法：go run ./cmd/evalreport [-md report.md] [-json detail.json]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"goagent/internal/eval"
)

func pct(x float64) string { return fmt.Sprintf("%.0f%%", x*100) }

func main() {
	jsonOut := flag.String("json", "", "JSON 明细输出路径")
	mdOut := flag.String("md", "", "Markdown 报告输出路径")
	flag.Parse()

	res := eval.Run()
	noise := eval.RunNoise()
	base := eval.ArmByName(res, eval.ArmBaseline)
	exp := eval.ArmByName(res, eval.ArmExpanded)
	baseNoise, expNoise := noise[0], noise[1]

	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# 词面召回的改写损失与同义扩展的代价\n\n")
	w("固定语料 %d 块，%d 个意图，每个意图 4 档改写、每档 1 问，共 %d 个查询。\n",
		len(eval.Corpus), len(eval.Topics), len(eval.Topics)*4)
	w("召回率与精确率按 `K=%d`（等于默认 TopK）统计；召回的分母是人工标注的答案块，\n", res.K)
	w("`recall = |命中∩标注| / |标注|`，`precision = |命中∩标注| / 返回条数`（返回为空记 0）。\n")
	w("噪声单独用 `K=%d` 统计每条查询带回的无关块数，把扩展的副作用放大到可比较。\n", eval.TopKForNoise)
	w("标注口径：只有直接回答该意图的块才算相关，同主题但不答题的块不算。\n")
	w("评测直接调用 BM25 检索，不含 `Rerank` 的长度惩罚，以隔离\"字面是否命中\"这一单一变量。\n\n")

	w("## 一、词面基线：字面不同则无法命中，损失随改写加深\n\n")
	w("| 档位 | 做法 | 召回率 | 精确率 | 相对原问损失 |\n|---|---|---|---|---|\n")
	for _, l := range base.Levels {
		loss := (base.Levels[0].Recall - l.Recall) * 100
		w("| %s | %s | %s | %s | %+.0f pp |\n",
			l.LevelName, levelMethod(l.Level), pct(l.Recall), pct(l.Precision), -loss)
	}
	w("\n档位与召回率的相关：逐问 Pearson r=%.2f，Spearman ρ=%.2f（均为负，越改写越低）。\n",
		res.Correlation, res.Spearman)
	w("注意 L0 是设计为复用文档术语的锚点，不是自然查询分布；结论应看 L1→L3 的单调下降。\n\n")

	w("## 二、同义扩展：填空召回，同时引入无关块\n\n")
	w("召回方向（K=%d）：\n\n", res.K)
	w("| 档位 | 基线召回 | 扩展召回 | 召回增益 |\n|---|---|---|---|\n")
	for i := range base.Levels {
		bl, el := base.Levels[i], exp.Levels[i]
		w("| %s | %s | %s | %+.0f pp |\n", el.LevelName, pct(bl.Recall), pct(el.Recall), (el.Recall-bl.Recall)*100)
	}
	w("\n精确率方向（K=%d，越高越干净）：\n\n", res.K)
	w("| 档位 | 基线精确率 | 扩展精确率 | 增益 |\n|---|---|---|---|\n")
	for i := range base.Levels {
		bl, el := base.Levels[i], exp.Levels[i]
		w("| %s | %s | %s | %+.0f pp |\n", el.LevelName, pct(bl.Precision), pct(el.Precision), (el.Precision-bl.Precision)*100)
	}
	w("\n上面两表方向相反：扩展把字面缺口补回来，同时把同义但无关的块带进前 K。\n")
	w("重度档召回 +%.0f pp、精确率 +%.0f pp 是「原本返回为空、扩展后有命中」带来的；\n",
		(exp.Levels[3].Recall-base.Levels[3].Recall)*100, (exp.Levels[3].Precision-base.Levels[3].Precision)*100)
	w("净代价看原问与轻度档的精确率负增益。\n\n")

	w("深度噪声方向（K=%d，每条查询平均带回的无关块数）：\n\n", eval.TopKForNoise)
	w("| 档位 | 基线无关块 | 扩展无关块 | 增量 |\n|---|---|---|---|\n")
	for i := range baseNoise.Levels {
		bl, el := baseNoise.Levels[i], expNoise.Levels[i]
		w("| %s | %.1f | %.1f | %+.1f |\n", el.LevelName, bl.MeanUnrel, el.MeanUnrel, el.MeanUnrel-bl.MeanUnrel)
	}
	w("\n全档平均：`K=%d` 下扩展把召回从 %s 提到 %s（%+.0f pp），\n",
		res.K, pct(base.Recall), pct(exp.Recall), (exp.Recall-base.Recall)*100)
	w("`K=%d` 下每条查询的无关块从 %.1f 增到 %.1f（%+.1f）。两个方向同时成立。\n\n",
		eval.TopKForNoise, baseNoise.MeanUnrel, expNoise.MeanUnrel, expNoise.MeanUnrel-baseNoise.MeanUnrel)

	w("## 三、扩展来源的可选范围（规模 = 来源数，当前 %d 个）\n\n", len(res.Sources))
	w("来源是 `eval.ExpansionSources` 的键，可选范围就是这张表的键集合；\n")
	w("规模由来源数决定：n 个来源有 n 个单来源方案与 1 个并集方案，共 n+1 种接入方式，\n")
	w("若做全子集消融则为 2^n 种。下文逐个来源单独接入，并集在第二节。\n\n")
	for _, s := range eval.SourceOrder {
		rows := eval.ExpansionSources[s]
		w("- **%s**（%d 条规则）：", s, len(rows))
		parts := make([]string, 0, len(rows))
		for _, r := range rows {
			parts = append(parts, r.From+"→"+strings.Join(r.To, "/"))
		}
		w("%s\n", strings.Join(parts, "；"))
	}
	w("\n单来源接入、相对基线新增进入前 K 的块（`K=%d`）：\n\n", res.K)
	w("| 来源 | 新增块次 | 其中相关 | 其中无关 | 带来新增的查询数 |\n|---|---|---|---|---|\n")
	effects := eval.RunSourceEffects()
	for _, e := range effects {
		w("| %s | %d | %d | %d | %d |\n", e.Source, e.Added, e.Relevant, e.Unrelated, e.Queries)
	}
	var eAdd, eRel, eUnrel int
	for _, e := range effects {
		eAdd += e.Added
		eRel += e.Relevant
		eUnrel += e.Unrelated
	}
	w("\n合计新增 %d 块次，相关 %d、无关 %d：同义扩展救回的相关块和拉进来的无关块是同一批规则的产物。\n", eAdd, eRel, eUnrel)
	w("实测例子：`aliases` 的「会话→凭证/令牌」把 quota-5（令牌桶限流）带进会话续期；\n")
	w("`glossary` 的「过期→到期/失效」把 log-1（日志默认保留三十天）带进同一意图。\n")
	w("扩展按字面同义触发，不区分同义词落在哪个领域。\n\n")

	w("## 四、逐个核对：召回较同意图原问掉超两成的问法\n\n")
	w("判定阈值：`同意图原问召回 − 本问召回 > %d pp`。\n", eval.DropThresholdPP)
	w("占比偏差 = 本问召回 − 同档五问平均召回（百分点，负数表示比同档更差）。\n\n")
	w("| 意图 | 档位 | 问法 | 做法 | 命中 | 标注 | 召回 | 精确率 | 较原问 | 占比偏差 |\n|---|---|---|---|---|---|---|---|---|---|\n")
	levelAvg := map[int]float64{}
	for _, l := range base.Levels {
		levelAvg[l.Level] = l.Recall
	}
	origRecall := map[string]float64{}
	for _, c := range base.Cases {
		if c.Level == int(eval.LevelOriginal) {
			origRecall[c.Topic] = c.Recall
		}
	}
	for _, c := range base.Cases {
		w("| %s | %s | %s | %s | %s | %s | %s | %s | %+.0f pp | %+.0f pp |\n",
			c.Topic, c.LevelName, c.Query, c.Method,
			hitList(c.Hits), strings.Join(c.Relevant, ","), pct(c.Recall), pct(c.Precision),
			(c.Recall-origRecall[c.Topic])*100, (c.Recall-levelAvg[c.Level])*100)
	}
	w("\n掉超两成的共 %d 条：\n\n", len(res.Drops))
	for _, d := range res.Drops {
		w("- **%s / %s**：「%s」\n  - 程度：%s（第 %d 档）\n  - 做法：%s\n  - 召回 %s，同意图原问 %s，损失 %.0f pp；占比偏差 %+.0f pp。\n",
			d.Topic, d.Level, d.Query, d.Level, d.LevelNum, d.Method,
			pct(d.Recall), pct(d.Original), d.LossPP, d.LevelDevPP)
	}
	w("\n")

	w("## 五、示例：三档改写 × 两种扩展来源并集\n\n")
	w("每条给出基线命中与扩展命中，用 * 包住的是人工标注块（Markdown 渲染为斜体）。扩展侧为 aliases ∪ glossary。\n\n")
	for i, t := range eval.Topics {
		if i >= 3 {
			break
		}
		w("### %s（标注：%s）\n\n", t.Name, strings.Join(t.Relevant, "、"))
		w("| 档位 | 问法 | 改写做法 | 基线命中 | 扩展命中 |\n|---|---|---|---|---|\n")
		for _, v := range t.Variants[1:] {
			bh := eval.HitIDs(base, t.ID, v.Level)
			eh := eval.HitIDs(exp, t.ID, v.Level)
			w("| %s | %s | %s | %s | %s |\n", v.Level, v.Query, v.Method,
				marked(bh, t.Relevant), marked(eh, t.Relevant))
		}
		w("\n")
	}

	out := b.String()
	fmt.Print(out)
	if *mdOut != "" {
		if err := os.WriteFile(*mdOut, []byte(out), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "write md:", err)
			os.Exit(1)
		}
	}
	if *jsonOut != "" {
		payload := struct {
			Retrieval eval.Result        `json:"retrieval"`
			Noise     []eval.NoiseReport `json:"noise"`
		}{res, noise}
		data, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, "marshal:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(*jsonOut, data, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "write json:", err)
			os.Exit(1)
		}
	}
}

func hitList(ids []string) string {
	if len(ids) == 0 {
		return "（空）"
	}
	return strings.Join(ids, ",")
}

func marked(ids, rel []string) string {
	if len(ids) == 0 {
		return "（空）"
	}
	m := map[string]bool{}
	for _, id := range rel {
		m[id] = true
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		if m[id] {
			out[i] = "*" + id + "*"
		} else {
			out[i] = id
		}
	}
	return strings.Join(out, ",")
}

func levelMethod(l int) string {
	switch eval.Level(l) {
	case eval.LevelOriginal:
		return "原样使用文档术语"
	case eval.LevelLight:
		return "保留核心词，替换虚词句式"
	case eval.LevelMedium:
		return "换主语与术语，保留少量字面"
	case eval.LevelHeavy:
		return "整体口语化，术语全替换"
	}
	return ""
}
