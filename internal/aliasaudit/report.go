package aliasaudit

import (
	"fmt"
	"strings"
)

// RenderMarkdown 把核对结果渲染成中文 Markdown 报告。
func RenderMarkdown(rep *Report) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	w("# 别名归一化核对报告")
	w("")
	w("生成时间：%s", rep.GeneratedAt.Format("2006-01-02 15:04:05"))
	w("")
	w("数据：`%s`；词典：`%s`", rep.KBDir, rep.DictDir)
	w("")
	w("## 1. 结论")
	w("")
	w("- 基线（不归一化）：%d 条链接中断链 **%d 条**，断链占比 **%.0f%%**（%d/%d）。",
		rep.Broken.Total, rep.Broken.RawBroken, rep.Broken.RawRatio*100, rep.Broken.RawBroken, rep.Broken.Total)
	w("- 按语种分表词典 + 双向解析（正查未命中走反查兜底）归一后再入图：断链 **%d 条**（%.0f%%）；",
		rep.Broken.NormalizedBroken, rep.Broken.NormalizedRatio*100)
	w("  另有 %d 条同实体别名等价链接被词典折叠（%s），%d 条变体链接收敛为同一条规范边去重。",
		len(rep.Broken.CollapsedIdentityLinks), strings.Join(rep.Broken.CollapsedIdentityLinks, "、"), rep.Broken.DedupCanonicalEdges)
	if len(rep.Stages) == 3 {
		w("- 连通分量（弱连通）：不归一化 **%d** 个分量 / %d 节点；仅正查（无反查兜底）**%d** 个 / %d 节点；双向归一 **%d** 个 / %d 节点。",
			rep.Stages[0].WeakComponents, rep.Stages[0].Nodes,
			rep.Stages[1].WeakComponents, rep.Stages[1].Nodes,
			rep.Stages[2].WeakComponents, rep.Stages[2].Nodes)
	}
	if len(rep.Retrieval) == 3 {
		w("- 检索命中（TopK=%d，按 gold 块计）：原始查询 **%d/%d**；同语种双向扩展 **%d/%d**；跨语种共享 ID 扩展 **%d/%d**。",
			rep.Retrieval[0].TopK, rep.Retrieval[0].GoldHits, rep.Retrieval[0].GoldSlots,
			rep.Retrieval[1].GoldHits, rep.Retrieval[1].GoldSlots,
			rep.Retrieval[2].GoldHits, rep.Retrieval[2].GoldSlots)
	}
	w("- 最小词典核对：%d 个跨语种实体、%d 张语种分表行、%d 条别名；多余写法 %d 个、金标漏覆盖 %d 个；最小性核对 **%s**。",
		rep.Minimal.LogicalEntityCount, rep.Minimal.TableRowCount, rep.Minimal.AliasFormCount,
		len(rep.Minimal.UnusedDictionaryForms), len(rep.Minimal.MissingGoldWritings), okText(rep.Minimal.OK))
	w("")

	w("## 2. 别名词典的最小条目集")
	w("")
	w("词典按语种分表：`data/aliases/zh.json`（中文）与 `data/aliases/en.json`（英文）。")
	w("每张表只在本语种内查表；两表用共享 `id` 汇合，绝不混在一张映射里。")
	w("最小性口径：每个在链接语料中出现过 ≥2 种写法的可证明实体，每个涉及语种恰需 1 行；")
	w("行内只收录语料中实际出现的规范名与别名，不添加投机条目。")
	w("")
	w("| 实体 ID | 语种 | 规范写法 | 别名 | 吸收的实测写法数 |")
	w("| --- | --- | --- | --- | --- |")
	for _, e := range rep.Minimal.Entries {
		aliases := strings.Join(e.Aliases, "、")
		if aliases == "" {
			aliases = "—（该语种仅规范写法，仍需分表行以绑定共享 ID）"
		}
		w("| `%s` | %s | %s | %s | %d |", e.EntityID, e.Lang, e.Canonical, aliases, e.WriterCount)
	}
	w("")
	w("> 旗舰实体 `ent.idempotency-key` 的三种写法 `幂等键` / `幂等 Key` / `Idempotency-Key`")
	w("> 分别落在中文表（规范名 + 别名）与英文表（规范名），经共享 ID 归一为同一节点。")
	w("")

	w("## 3. 两版（含消融）图谱结构核对")
	w("")
	w("| 版本 | 节点数 | 存储边数 | 弱连通分量 | 最大分量 | 分量规模 |")
	w("| --- | --- | --- | --- | --- | --- |")
	for _, s := range rep.Stages {
		sizes := intsToString(s.ComponentSizes)
		if len(s.ComponentSizes) > 12 {
			sizes = strings.Join(append(intsToStrings(s.ComponentSizes[:12]), "…"), ",")
		}
		w("| %s | %d | %d | %d | %d | %s |", stageCN(s.Stage), s.Nodes, s.StoredEdges, s.WeakComponents, s.LargestComponent, sizes)
	}
	w("")
	w("端点解析路径统计（双向归一流水线）：正查命中 %d 个端点，反查兜底命中 %d 个端点，词典外字面量 %d 个。",
		rep.Broken.ForwardEndpointHits, rep.Broken.ReverseEndpointHits, rep.Broken.UnknownEndpoints)
	w("")

	w("## 4. 断链占比：归一化 vs 不归一化")
	w("")
	w("审计口径：以中文分表规范写法为每个实体的主语言锚点；逐条链接检查端点字面查表键")
	w("是否等于其规范实体在锚点语种下的规范键。不一致即该链接挂在别名/外文分裂副本上，记为断链。")
	w("")
	w("| 版本 | 链接总数 | 断链数 | 断链占比 |")
	w("| --- | --- | --- | --- |")
	w("| 不归一化（字面建图） | %d | %d | %.2f%% |", rep.Broken.Total, rep.Broken.RawBroken, rep.Broken.RawRatio*100)
	w("| 双向归一后入图 | %d | %d | %.2f%% |", rep.Broken.Total, rep.Broken.NormalizedBroken, rep.Broken.NormalizedRatio*100)
	w("")
	w("基线断链链接 ID（%d 条）：%s", rep.Broken.RawBroken, strings.Join(rep.Broken.RawBrokenIDs, "、"))
	w("")
	w("逐条明细：")
	w("")
	w("| 链接 | 基线是否断链 | 原因 |")
	w("| --- | --- | --- |")
	for _, row := range rep.Broken.Rows {
		status := "否"
		reason := ""
		if row.RawBroken {
			status = "**是**"
			reason = strings.Join(row.Reasons, "；")
		}
		w("| %s | %s | %s |", row.Link, status, reason)
	}
	w("")

	w("## 5. 旗舰实体三写法汇合核对")
	w("")
	f := rep.Flagship
	w("- 金标三种写法在字面图中实际存在的节点：%s（共 %d 个，即同一实体被拆成三份）。",
		strings.Join(quoteAll(f.RawLiteralNodes), "、"), f.RawNodeCount)
	w("- 解析路径：")
	for _, rv := range f.Resolutions {
		w("  - `%s`（%s）→ `%s`，路径 %s", rv.Surface, rv.Lang, rv.EntityID, viaCN(rv.Via))
	}
	w("- 消融：若只做正查、关闭反查兜底，三种写法落到的节点 ID 为 %s，仍为 %d 个不同节点（`ForwardOnlySplit=%v`）；",
		strings.Join(quoteAll(f.ForwardOnlyNodeIDs), "、"), len(uniqueReportStrings(f.ForwardOnlyNodeIDs)), f.ForwardOnlySplit)
	w("  这正是“正查不到时必须用反查兜底，否则规范写法永远进不了同一实体”的直接证据。")
	w("- 字面图中从规范节点 `幂等键` 出发：能否到 `Idempotency-Key`：%v；能否到 `幂等 Key`：%v。",
		f.RawAnchorToEnNode, f.RawAnchorToAliasNode)
	w("- 字面图 3 跳闭包：%s", strings.Join(f.RawClosure, "、"))
	w("- 归一图中 `%s` 节点存在：%v；三个原始写法标签均不再作为节点：%v。",
		f.EntityID, f.NormMergedNodeExists, f.RawLabelsAbsentNorm)
	w("- 归一图 3 跳闭包：%s", strings.Join(f.NormClosure, "、"))
	w("- 原先只有英文副本 `Retry` 能到达的下游节点 `队列`：字面图可达=%v，归一图可达=%v。",
		f.RawReachQueue, f.NormReachQueue)
	w("")

	topK := 5
	if len(rep.Retrieval) > 0 {
		topK = rep.Retrieval[0].TopK
	}
	w("## 6. 检索命中数变化（BM25-lite + 重排，TopK=%d）", topK)
	w("")
	w("同一个切块索引、同一套 BM25/重排参数，只改变查询侧的别名使用档位：")
	w("raw 为原查询；same_language 用本分表双向扩展（正查解析后沿规范名→别名反查补词）；")
	w("cross_language 再经共享 EntityID 追加其它语种分表写法。")
	w("")
	w("| 模式 | 有命中的查询数 | gold 块命中 | gold 召回率 |")
	w("| --- | --- | --- | --- |")
	for _, s := range rep.Retrieval {
		w("| %s | %d/%d | %d/%d | %.1f%% |", modeCN(s.Mode), s.QueriesWithHit, s.QueriesTotal,
			s.GoldHits, s.GoldSlots, s.GoldRecall*100)
	}
	w("")
	// 矩阵：每个查询三模式的 gold 命中数。
	byMode := map[string]map[string]RetrievalRow{}
	var queryOrder []string
	for _, s := range rep.Retrieval {
		byMode[s.Mode] = map[string]RetrievalRow{}
		for _, row := range s.Rows {
			byMode[s.Mode][row.QueryID] = row
			if len(queryOrder) < len(s.Rows) {
				queryOrder = append(queryOrder, row.QueryID)
			}
		}
	}
	w("| 查询 | gold 块数 | raw 命中 | 同语种扩展 | 跨语种扩展 |")
	w("| --- | --- | --- | --- | --- |")
	if len(rep.Retrieval) == 3 {
		rawM := byMode[rep.Retrieval[0].Mode]
		sameM := byMode[rep.Retrieval[1].Mode]
		crossM := byMode[rep.Retrieval[2].Mode]
		for _, qid := range queryOrder {
			gold := rawM[qid].GoldTotal
			w("| %s | %d | %d | %d | %d |", qid, gold, rawM[qid].GoldHits, sameM[qid].GoldHits, crossM[qid].GoldHits)
		}
	}
	w("")
	w("## 7. 复现方式")
	w("")
	w("```bash")
	w("make test            # 全量单测（含断链 0.42 与命中提升的回归断言）")
	w("make alias-check     # 运行核对工具，重新生成 artifacts/alias_metrics.json 与本报告")
	w("go run ./cmd/aliasverify")
	w("```")
	w("")
	return b.String()
}

func okText(ok bool) string {
	if ok {
		return "通过（词典即最小投影，无多余/缺失条目）"
	}
	return "未通过（见 JSON 中 unused/missing 字段）"
}

func stageCN(s string) string {
	switch s {
	case "raw_unnormalized":
		return "不归一化（字面建图）"
	case "forward_only_no_reverse_fallback":
		return "仅正查（关闭反查兜底，消融）"
	case "normalized_bidirectional":
		return "双向归一（正查+反查兜底）"
	default:
		return s
	}
}

func modeCN(m string) string {
	switch m {
	case "raw":
		return "raw 原始查询"
	case "same_language_bidirectional":
		return "同语种双向扩展"
	case "cross_language_via_shared_id":
		return "跨语种共享 ID 扩展"
	default:
		return m
	}
}

func viaCN(v string) string {
	switch v {
	case "forward":
		return "正查（别名→规范实体）"
	case "reverse":
		return "反查兜底（规范名→词条）"
	case "unknown":
		return "未收录（字面量入图）"
	default:
		return v
	}
}

func intsToString(xs []int) string {
	return strings.Join(intsToStrings(xs), ",")
}

func intsToStrings(xs []int) []string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprintf("%d", x)
	}
	return parts
}

func quoteAll(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = "`" + x + "`"
	}
	return out
}

func uniqueReportStrings(xs []string) []string {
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
