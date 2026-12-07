package stream

import (
	"errors"
	"strings"
	"testing"

	"goagent/internal/model"
)

var errForTest = errors.New("工具执行失败")

// buildEvents 造一批事件：10 个完整句，第 2/4/6/8 句句中插入工具，
// 其余句不插。工具到达时答案句必然还没结束。
func buildEvents() []Event {
	sentences := []string{
		"计费规则按租户隔离。",
		"租户超限时返回 429。",
		"重试必须携带幂等键。",
		"否则可能发生重复扣费。",
		"日志默认保留三十天。",
		"回填任务走离线队列。",
		"图谱遍历有跳数上限。",
		"审计日志不可被改写。",
		"数据版本支持回滚。",
		"SSR 渲染在边缘节点完成。",
	}
	toolAt := map[int]bool{1: true, 3: true, 5: true, 7: true}
	var events []Event
	for i, s := range sentences {
		r := []rune(s)
		half := len(r) / 2
		events = append(events, Event{Text: string(r[:half])})
		if toolAt[i] {
			events = append(events, Event{
				IsTool: true,
				Call:   model.Result{Tool: "lookup", Out: "命中片段内容"},
			})
		}
		events = append(events, Event{Text: string(r[half:])})
	}
	return events
}

func TestFlatBaselineBreaksMidSentence(t *testing.T) {
	st := MeasureFlat(buildEvents())
	if st.TotalSentences != 10 {
		t.Fatalf("总句数应为 10，实为 %d", st.TotalSentences)
	}
	if st.Breaks != 4 {
		t.Fatalf("不分段应有 4 次断句，实为 %d", st.Breaks)
	}
	if st.BreakRate != 0.4 {
		t.Fatalf("断裂占比应为 0.4，实为 %f", st.BreakRate)
	}
	// 平铺文本里工具标记必须出现在句中（前面紧跟的不是句末符）。
	if !strings.Contains(st.FlatText, "【工具:lookup】") {
		t.Fatal("平铺文本缺少工具标记")
	}
}

func TestSegmentedZeroBreaksAndBoundaryMarks(t *testing.T) {
	st := MeasureSegmented(buildEvents(), 512, 256)
	if st.Breaks != 0 {
		t.Fatalf("分段后断句应为 0，实为 %d", st.Breaks)
	}
	if st.ToolInsertions != 4 || st.BoundariesAtEnd != 0 || st.BoundariesMidSent != 4 {
		t.Fatalf("4 次工具插入均发生在句中：%+v", st)
	}
	// 答案正文重组后必须与原始答案逐字一致，工具段不污染答案。
	var want strings.Builder
	for _, ev := range buildEvents() {
		if !ev.IsTool {
			want.WriteString(ev.Text)
		}
	}
	if got := AnswerText(st.Segments); got != want.String() {
		t.Fatalf("答案重组不一致：\n got=%q\nwant=%q", got, want.String())
	}
	// 段类型交替出现，且每段类型独立可辨。
	for _, seg := range st.Segments {
		if seg.Kind != KindAnswer && seg.Kind != KindTool {
			t.Fatalf("非法段类型 %q", seg.Kind)
		}
	}
	marked := RenderMarked(st.Segments)
	if strings.Count(marked, "<<<TOOL ") != 4 || strings.Count(marked, "<<<ANSWER>>>") == 0 {
		t.Fatalf("独立标记数量不对：%s", marked)
	}
}

func TestToolCapSummarizesLongResult(t *testing.T) {
	sg := NewSegmenter(128, 10)
	sg.WriteAnswer("先说半句")
	long := strings.Repeat("超长返回", 20) // 80 字符
	sg.InsertTool(model.Result{Tool: "search", Out: long})
	segs := sg.End()

	var toolSeg *Segment
	for i := range segs {
		if segs[i].Kind == KindTool {
			toolSeg = &segs[i]
		}
	}
	if toolSeg == nil {
		t.Fatal("应产出工具段")
	}
	if !toolSeg.Truncated || !strings.Contains(toolSeg.Text, "摘要") {
		t.Fatalf("超长结果应先摘要再插入：%+v", toolSeg)
	}
	if n := len([]rune(toolSeg.Text)); n > 10+32 { // 摘要后缀留余量
		t.Fatalf("摘要后仍超长：%d 字符", n)
	}
	if sg.SummarizedTools() != 1 {
		t.Fatalf("摘要计数应为 1，实为 %d", sg.SummarizedTools())
	}
}

func TestAnswerCapForcesFlush(t *testing.T) {
	sg := NewSegmenter(4, 256) // 极小答案缓冲
	sg.WriteAnswer("一二三四五六。")  // 7 个字符，触顶一次后再收尾
	segs := sg.End()
	if sg.ForcedFlushes() < 1 {
		t.Fatalf("触顶应强制冲段，实为 %d", sg.ForcedFlushes())
	}
	var joined strings.Builder
	for _, seg := range segs {
		joined.WriteString(seg.Text)
	}
	if joined.String() != "一二三四五六。" {
		t.Fatalf("强制冲段不能丢字：%q", joined.String())
	}
	// 强制冲段要在边界表里留痕。
	var sawFlush bool
	for _, bd := range sg.Boundaries() {
		if bd.Kind == BoundaryForcedFlush && !bd.AtSentenceEnd {
			sawFlush = true
		}
	}
	if !sawFlush {
		t.Fatal("强制冲段边界未记录")
	}
}

func TestToolAtSentenceEndIsNotABreak(t *testing.T) {
	// 工具在中文句末符之后到达：两种渲染都不应记为断句。
	events := []Event{
		{Text: "第一句已经闭合。"},
		{IsTool: true, Call: model.Result{Tool: "t1", Out: "ok"}},
		{Text: "第二句。"},
	}
	flat := MeasureFlat(events)
	if flat.Breaks != 0 {
		t.Fatalf("句末到达不应断句，平铺却记了 %d 次", flat.Breaks)
	}
	seg := MeasureSegmented(events, 512, 256)
	if seg.Breaks != 0 || seg.BoundariesAtEnd != 1 || seg.BoundariesMidSent != 0 {
		t.Fatalf("句末工具应落在自然段边界：%+v", seg)
	}
}

func TestMixedEndAndMidSentenceBoundaries(t *testing.T) {
	events := []Event{
		{Text: "完整句。"},
		{IsTool: true, Call: model.Result{Tool: "atEnd", Out: "x"}},
		{Text: "半句"},
		{IsTool: true, Call: model.Result{Tool: "midSent", Out: "y"}},
		{Text: "收尾。"},
	}
	flat := MeasureFlat(events)
	if flat.Breaks != 1 {
		t.Fatalf("平铺应只有 1 次断句（句中那次），实为 %d", flat.Breaks)
	}
	seg := MeasureSegmented(events, 512, 256)
	if seg.ToolInsertions != 2 || seg.BoundariesAtEnd != 1 || seg.BoundariesMidSent != 1 {
		t.Fatalf("应 1 次句末 + 1 次句中推迟：%+v", seg)
	}
	if seg.Breaks != 0 {
		t.Fatalf("分段后必须 0 断句，实为 %d", seg.Breaks)
	}
}

func TestToolStatusMarkers(t *testing.T) {
	sg := NewSegmenter(128, 256)
	sg.WriteAnswer("开头。")
	sg.InsertTool(model.Result{Tool: "bad", Out: "", Err: errForTest})
	sg.WriteAnswer("继续。")
	sg.InsertTool(model.Result{Tool: "confirm", Out: "skipped"})
	segs := sg.End()

	statuses := map[string]string{}
	for _, seg := range segs {
		if seg.Kind == KindTool {
			statuses[seg.Tool] = seg.Status
		}
	}
	if statuses["bad"] != ToolStatusError {
		t.Fatalf("错误工具应标 error：%v", statuses)
	}
	if statuses["confirm"] != ToolStatusSkipped {
		t.Fatalf("跳过工具应标 skipped：%v", statuses)
	}
}
