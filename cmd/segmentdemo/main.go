// Command segmentdemo 用一条固定的流式事件流对比「不分段平铺」与
// 「按段缓冲」两种渲染，标出答案段/工具段分界并统计句子断裂次数。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"goagent/internal/model"
	"goagent/internal/stream"
)

// 25 个完整句，句末均带终止符，口径与 stream.CountSentences 一致。
var sentences = []string{
	"计费规则按租户隔离。", // 0  工具
	"租户超限时接口返回 429。",
	"客户端重试必须携带幂等键。", // 2
	"缺少幂等键会造成重复扣费。", // 3  工具
	"账单按自然月切片出账。",
	"离线队列承接大批量回填任务。", // 5  工具
	"回填失败自动进入死信表。",
	"图谱遍历受最大跳数约束。",
	"实体之间的自环在建图时拒绝。", // 8  工具
	"审计日志只追加且不可改写。",
	"数据版本号单调递增可回滚。", // 10 工具
	"SSR 渲染下沉到边缘节点。",
	"边缘节点定期回源拉取模板。",
	"检索先做 BM25 粗排。", // 13 工具
	"粗排结果再交给融合重排。",
	"提示词组装受上下文预算约束。", // 15 工具
	"预算不足时按优先级裁剪。",
	"窗口切分支持相邻块重叠。",
	"窗口末端向最近句末回退。", // 18 工具
	"流式解析逐行读取 data 帧。",
	"终止帧 [DONE] 标记流结束。",
	"工具编排有最大步数限制。", // 21 工具
	"需要确认的工具可被人工跳过。",
	"错误结果与正常结果分开标记。",
	"分段缓冲保证答案句子不被截断。",
}

// 9 次工具插入，均发生在对应句子写到一半时（句中）。
var toolPlan = map[int]model.Result{
	0:  {Tool: "query_billing", Out: "billing#7 计费隔离策略，租户维度强隔离"},
	3:  {Tool: "search_docs", Out: "kb#12 幂等键缺失导致重复扣费的事故复盘"},
	5:  {Tool: "enqueue_backfill", Out: "job=bf-20261208 已入离线队列，优先级 normal"},
	8:  {Tool: "graph_walk", Out: "节点 tenant-a → contract → invoice，2 跳可达"},
	10: {Tool: "version_rollback", Out: "当前版本 v42，可回滚至 v41，差量 3 个块"},
	13: {Tool: "bm25_search", Out: strings.Repeat("噪声数据", 40)}, // 超长，触发摘要
	15: {Tool: "budget_trim", Out: "budget=400，丢弃低优先级引用 2 条"},
	18: {Tool: "chunk_split", Out: "", Err: fmt.Errorf("切分服务超时")}, // 错误标记
	21: {Tool: "confirm_step", Out: "skipped"},                    // 人工跳过
}

const (
	answerCap = 40 // 答案缓冲上限（rune）
	toolCap   = 48 // 工具结果上限（rune），超限先摘要
)

func buildEvents() []stream.Event {
	var events []stream.Event
	for i, s := range sentences {
		r := []rune(s)
		half := len(r) / 2
		events = append(events, stream.Event{Text: string(r[:half])})
		if res, ok := toolPlan[i]; ok {
			events = append(events, stream.Event{IsTool: true, Call: res})
		}
		events = append(events, stream.Event{Text: string(r[half:])})
	}
	return events
}

func main() {
	outPath := flag.String("out", "artifacts/segment-report.md", "报告输出路径")
	flag.Parse()

	events := buildEvents()
	flat := stream.MeasureFlat(events)
	seg := stream.MeasureSegmented(events, answerCap, toolCap)

	var md strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&md, format, args...) }

	w("# 流式分段缓冲：答案段 / 工具段对照报告\n\n")
	w("## 1. 实验设置\n\n")
	w("- 事件流：%d 个答案句，%d 次工具调用，工具结果均在句子写到一半时到达（句中插入）\n",
		flat.TotalSentences, seg.ToolInsertions)
	w("- 答案缓冲上限 answerCap=%d 字符；工具结果上限 toolCap=%d 字符，超限先走摘要器\n", answerCap, toolCap)
	w("- 句末判定字符：`%s`\n\n", "。！？!?…\\n")

	w("## 2. 不分段（现状基线）\n\n")
	w("工具结果就地插进答案流，不做任何缓冲：\n\n")
	w("| 指标 | 值 |\n|---|---|\n")
	w("| 总句数 | %d |\n", flat.TotalSentences)
	w("| 句子断裂次数 | **%d** |\n", flat.Breaks)
	w("| 断裂占比 | **%.1f%%** |\n", flat.BreakRate*100)
	w("\n平铺文本（工具标记嵌在句中）：\n\n```\n%s\n```\n\n", truncate(flat.FlatText, 220))

	w("## 3. 按段缓冲（改造后）\n\n")
	w("| 指标 | 值 |\n|---|---|\n")
	w("| 工具插入总数 | %d |\n", seg.ToolInsertions)
	w("| 落在句末边界 | %d |\n", seg.BoundariesAtEnd)
	w("| 句中到达、被缓冲推迟到段边界 | %d |\n", seg.BoundariesMidSent)
	w("| 答案缓冲触顶强制冲段 | %d 次（单独记账，不产生断句）|\n", seg.ForcedFlushes)
	w("| 超长工具结果摘要截断 | %d 次 |\n", seg.SummarizedTools)
	w("| **分段后句子断裂次数** | **%d** |\n\n", seg.Breaks)

	w("## 4. 答案段 / 工具段分界位置\n\n")
	w("| # | 段下标 | 分界类型 | 工具 | 边界位置 | 分界前缓冲预览 |\n")
	w("|---|---|---|---|---|---|\n")
	for i, bd := range seg.Boundaries {
		tool := bd.Tool
		if tool == "" {
			tool = "—"
		}
		var pos, pending string
		switch bd.Kind {
		case stream.BoundaryAnswerToTool:
			if bd.AtSentenceEnd {
				pos = "句末（自然段边界）"
			} else {
				pos = "句中 → 缓冲推迟到段边界"
			}
			pending = "`" + bd.Pending + "`"
		case stream.BoundaryToolToAnswer:
			pos = "工具段结束，恢复答案"
			pending = "—"
		case stream.BoundaryForcedFlush:
			pos = "答案缓冲触顶，强制冲段（句子跨段不断裂）"
			pending = "`" + bd.Pending + "`"
		}
		w("| %d | %d | %s | %s | %s | %s |\n", i+1, bd.SegIndex, bd.Kind, tool, pos, pending)
	}

	w("\n## 5. 带独立标记的分段渲染\n\n")
	w("前端按 `<<<ANSWER>>>` / `<<<TOOL>>>` 标签分流渲染，工具结果不与答案同段：\n\n")
	w("```\n%s```\n\n", stream.RenderMarked(seg.Segments))

	w("## 6. 上限与摘要行为\n\n")
	for _, sg := range seg.Segments {
		if sg.Kind != stream.KindTool {
			continue
		}
		flag := "全文插入"
		if sg.Truncated {
			flag = "超 toolCap → 已摘要再插入"
		}
		w("- 工具 `%s`（status=%s）：%s，入段长度 %d 字符\n",
			sg.Tool, sg.Status, flag, len([]rune(sg.Text)))
	}
	w("\n## 7. 结论\n\n")
	w("- 不分段时 %d/%d = %.0f%% 的句子被工具结果拦腰截断；按段缓冲后断裂 %d 次。\n",
		flat.Breaks, flat.TotalSentences, flat.BreakRate*100, seg.Breaks)
	w("- 工具在句中到达时，答案先留在缓冲里，工具段只在段边界落地，答案句完整闭合后再继续。\n")
	w("- 两类上限都生效：答案缓冲触顶强制冲段（%d 次），超长工具结果先摘要（%d 次），均有独立标记可审计。\n",
		seg.ForcedFlushes, seg.SummarizedTools)

	if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "mkdir:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*outPath, []byte(md.String()), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write report:", err)
		os.Exit(1)
	}

	fmt.Printf("不分段：总句 %d，断裂 %d 次，占比 %.1f%%\n",
		flat.TotalSentences, flat.Breaks, flat.BreakRate*100)
	fmt.Printf("分段后：工具插入 %d（句末 %d / 句中推迟 %d），强制冲段 %d，摘要 %d，断裂 %d 次\n",
		seg.ToolInsertions, seg.BoundariesAtEnd, seg.BoundariesMidSent,
		seg.ForcedFlushes, seg.SummarizedTools, seg.Breaks)
	fmt.Println("报告已写入", *outPath)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + " …(截断)"
}
