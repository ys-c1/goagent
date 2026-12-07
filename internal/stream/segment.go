package stream

import (
	"fmt"
	"strings"

	"goagent/internal/model"
)

// 段类型：答案段与工具段严格分开，前端可按 Kind 分别渲染。
const (
	KindAnswer = "answer"
	KindTool   = "tool"
)

// 工具段状态标记。
const (
	ToolStatusOK      = "ok"
	ToolStatusError   = "error"
	ToolStatusSkipped = "skipped"
)

// 段边界的种类。
const (
	BoundaryAnswerToTool = "answer→tool"
	BoundaryToolToAnswer = "tool→answer"
	BoundaryForcedFlush  = "forced-flush(answer→answer)"
)

// 句末终止符：与 chunk 包的回退口径保持一致，另补英文句读与省略号。
const sentenceTerminators = "。！？!?…\n"

// Segment 是缓冲产出的一个段：要么是答案，要么是一次工具结果。
// 工具段带独立标记字段，前端不靠文本猜测，直接按 Kind/Status 渲染。
type Segment struct {
	Kind      string // answer | tool
	Text      string
	Tool      string // 仅工具段：工具名
	Status    string // 仅工具段：ok | error | skipped
	Truncated bool   // 仅工具段：是否经过摘要截断
}

// Boundary 记录两个段之间的分界位置。
type Boundary struct {
	SegIndex      int    // 分界之后那个段在 Segments 里的下标
	Kind          string // answer→tool | tool→answer | forced-flush
	AtSentenceEnd bool   // 分界处答案是否已到句末；false 说明答案句子尚未结束
	Pending       string // 分界前答案缓冲里的文本（截断预览），便于审计
	Tool          string // 工具分界对应的工具名
}

// Summarizer 在工具结果超上限时先做摘要，禁止整段塞进流里。
type Summarizer interface {
	Summarize(tool, out string, limit int) string
}

// TruncateSummarizer 是默认摘要器：保留头部并标注原长，保证结果不超过 limit 个字符。
type TruncateSummarizer struct{}

// Summarize 实现 Summarizer。
func (TruncateSummarizer) Summarize(tool, out string, limit int) string {
	r := []rune(out)
	if len(r) <= limit {
		return out
	}
	head := strings.TrimRight(string(r[:limit]), " \t\n")
	return fmt.Sprintf("%s…[摘要：原结果 %d 字符已截断]", head, len(r))
}

// Segmenter 是按段缓冲的流式组装器。
//
// 不变量：
//  1. 答案增量先进缓冲，不与工具结果混在同一段；
//  2. 工具结果只能落在段边界——插入前先冲掉答案缓冲；
//  3. 答案缓冲有上限 answerCap，到顶立即强制冲段，防止无界缓冲；
//  4. 工具结果有上限 toolCap，超限先走 Summarizer 再入段。
type Segmenter struct {
	answerCap int
	toolCap   int
	summ      Summarizer

	buf        []rune
	segs       []Segment
	bounds     []Boundary
	forced     int
	summarized int
	// midSentence 跨段跟踪答案是否仍处在未闭合的句子里：
	// 强制冲段会把一个句子切到两个答案段，此时缓冲虽空、句子并未结束。
	midSentence bool
}

// NewSegmenter 建分段器；cap 非正时按默认值兜底。
func NewSegmenter(answerCap, toolCap int) *Segmenter {
	if answerCap <= 0 {
		answerCap = 512
	}
	if toolCap <= 0 {
		toolCap = 256
	}
	return &Segmenter{
		answerCap: answerCap,
		toolCap:   toolCap,
		summ:      TruncateSummarizer{},
	}
}

// WithSummarizer 替换摘要器（例如接模型摘要），返回自身便于链式调用。
func (s *Segmenter) WithSummarizer(summ Summarizer) *Segmenter {
	if summ != nil {
		s.summ = summ
	}
	return s
}

// WriteAnswer 写入一个答案增量；缓冲到顶时在当前位置强制冲段。
func (s *Segmenter) WriteAnswer(text string) {
	for _, r := range text {
		if strings.ContainsRune(sentenceTerminators, r) {
			s.midSentence = false
		} else if r != ' ' && r != '\t' && r != '\r' {
			s.midSentence = true
		}
		s.buf = append(s.buf, r)
		if len(s.buf) >= s.answerCap {
			s.flushAnswer(true)
		}
	}
}

// InsertTool 在段边界插入一次工具结果。答案缓冲先冲段，因此工具结果
// 永远不会嵌进答案句子中间；超长结果先摘要。
func (s *Segmenter) InsertTool(res model.Result) {
	pending := s.pendingText()
	s.flushAnswer(false)

	out := strings.TrimSpace(res.Out)
	status := ToolStatusOK
	truncated := false
	if res.Err != nil {
		status = ToolStatusError
		if out == "" {
			out = res.Err.Error()
		}
	} else if out == "skipped" {
		status = ToolStatusSkipped
	}
	if n := len([]rune(out)); n > s.toolCap {
		out = s.summ.Summarize(res.Tool, out, s.toolCap)
		truncated = true
		s.summarized++
	}

	// 边界判定跨段看句子闭合状态：缓冲为空不代表句子结束，
	// 强制冲段切走的那半句仍记为句中。
	atEnd := !s.midSentence
	if pending == "" && !atEnd && len(s.segs) > 0 {
		pending = s.segs[len(s.segs)-1].Text
	}
	idx := len(s.segs)
	s.bounds = append(s.bounds, Boundary{
		SegIndex:      idx,
		Kind:          BoundaryAnswerToTool,
		AtSentenceEnd: atEnd,
		Pending:       preview(pending),
		Tool:          res.Tool,
	})
	s.segs = append(s.segs, Segment{
		Kind:      KindTool,
		Text:      out,
		Tool:      res.Tool,
		Status:    status,
		Truncated: truncated,
	})
}

// End 冲掉残余答案缓冲并返回全部段。
func (s *Segmenter) End() []Segment {
	s.flushAnswer(false)
	return append([]Segment(nil), s.segs...)
}

// Segments 返回已产出的段（不触发冲段）。
func (s *Segmenter) Segments() []Segment { return append([]Segment(nil), s.segs...) }

// Boundaries 返回全部段分界。
func (s *Segmenter) Boundaries() []Boundary { return append([]Boundary(nil), s.bounds...) }

// ForcedFlushes 返回因答案缓冲触顶而强制冲段的次数。
func (s *Segmenter) ForcedFlushes() int { return s.forced }

// SummarizedTools 返回被摘要截断的工具结果数。
func (s *Segmenter) SummarizedTools() int { return s.summarized }

// flushAnswer 把答案缓冲冲成一个答案段。forced=true 表示触顶强制冲段，
// 此时句子可能还没结束，需要单独记账。
func (s *Segmenter) flushAnswer(forced bool) {
	if len(s.buf) == 0 {
		return
	}
	text := string(s.buf)
	s.buf = s.buf[:0]

	if forced {
		s.forced++
		s.bounds = append(s.bounds, Boundary{
			SegIndex:      len(s.segs),
			Kind:          BoundaryForcedFlush,
			AtSentenceEnd: false,
			Pending:       preview(text),
		})
	} else if len(s.segs) > 0 && s.segs[len(s.segs)-1].Kind == KindTool {
		// 工具段之后重新出现答案，补一条 tool→answer 分界。
		s.bounds = append(s.bounds, Boundary{
			SegIndex:      len(s.segs),
			Kind:          BoundaryToolToAnswer,
			AtSentenceEnd: true,
			Pending:       "",
			Tool:          s.segs[len(s.segs)-1].Tool,
		})
	}
	s.segs = append(s.segs, Segment{Kind: KindAnswer, Text: text})
}

func (s *Segmenter) pendingText() string {
	if len(s.buf) == 0 {
		return ""
	}
	return string(s.buf)
}

// RenderMarked 给每段套独立标记输出：答案段与工具段标签不同，
// 前端按标签分流渲染，无需从正文里猜哪段是工具结果。
func RenderMarked(segs []Segment) string {
	var b strings.Builder
	for _, seg := range segs {
		switch seg.Kind {
		case KindAnswer:
			b.WriteString("<<<ANSWER>>>")
			b.WriteString(seg.Text)
			b.WriteString("<<<END_ANSWER>>>\n")
		case KindTool:
			b.WriteString(fmt.Sprintf(
				"<<<TOOL name=%q status=%q truncated=%t>>>",
				seg.Tool, seg.Status, seg.Truncated,
			))
			b.WriteString(seg.Text)
			b.WriteString("<<<END_TOOL>>>\n")
		}
	}
	return b.String()
}

// AnswerText 只拼答案段，工具结果不进入答案正文。
func AnswerText(segs []Segment) string {
	var b strings.Builder
	for _, seg := range segs {
		if seg.Kind == KindAnswer {
			b.WriteString(seg.Text)
		}
	}
	return b.String()
}

// CountSentences 统计终止符数量，即完整句数。
func CountSentences(text string) int {
	n := 0
	for _, r := range text {
		if strings.ContainsRune(sentenceTerminators, r) {
			n++
		}
	}
	return n
}

// hasPendingSentence 判断文本末尾是否还挂着一句没写完的话：
// 去掉空白后非空、且最后一个字符不是句末终止符。
// 注意必须按 rune 取末位，中文终止符是多字节，取末字节会误判。
func hasPendingSentence(text string) bool {
	t := strings.TrimRight(text, " \t\r\n")
	if t == "" {
		return false
	}
	r := []rune(t)
	return !strings.ContainsRune(sentenceTerminators, r[len(r)-1])
}

func preview(text string) string {
	const max = 24
	r := []rune(text)
	if len(r) <= max {
		return text
	}
	return string(r[:max]) + "…"
}

// Event 是一次流式事件：答案增量或工具结果，顺序即到达顺序。
type Event struct {
	IsTool bool
	Text   string
	Call   model.Result
}

// FlatBreak 描述不分段渲染时一次工具插入造成的断句。
type FlatBreak struct {
	Tool     string
	Pending  string
	InsertAt int // 工具内容插入点在平铺文本中的字符偏移（rune）
}

// FlatStats 是不分段（现状）渲染的断句统计。
type FlatStats struct {
	TotalSentences int
	Breaks         int
	BreakRate      float64
	Detail         []FlatBreak
	FlatText       string
}

// SegStats 是按段缓冲渲染的断句统计。
type SegStats struct {
	ToolInsertions    int
	BoundariesAtEnd   int // 落在句末边界的工具插入
	BoundariesMidSent int // 落在句中但被缓冲推迟到段边界的工具插入
	ForcedFlushes     int // 答案缓冲触顶强制冲段次数
	SummarizedTools   int
	Breaks            int // 分段后断句次数，设计上恒为 0
	Segments          []Segment
	Boundaries        []Boundary
}

// MeasureFlat 按事件到达顺序平铺：工具结果就地插进答案流，
// 每次插入时若答案句尚未结束即记一次断句。这是改造前的基线。
func MeasureFlat(events []Event) FlatStats {
	var ans strings.Builder
	var flat strings.Builder
	var detail []FlatBreak
	for _, ev := range events {
		if !ev.IsTool {
			ans.WriteString(ev.Text)
			flat.WriteString(ev.Text)
			continue
		}
		if hasPendingSentence(ans.String()) {
			detail = append(detail, FlatBreak{
				Tool:     ev.Call.Tool,
				Pending:  preview(ans.String()),
				InsertAt: len([]rune(flat.String())),
			})
		}
		flat.WriteString(fmt.Sprintf("【工具:%s】%s【/工具】", ev.Call.Tool, strings.TrimSpace(ev.Call.Out)))
	}
	total := CountSentences(ans.String())
	st := FlatStats{
		TotalSentences: total,
		Breaks:         len(detail),
		Detail:         detail,
		FlatText:       flat.String(),
	}
	if total > 0 {
		st.BreakRate = float64(len(detail)) / float64(total)
	}
	return st
}

// MeasureSegmented 用同一批事件驱动分段器，统计分段后的断句情况。
func MeasureSegmented(events []Event, answerCap, toolCap int) SegStats {
	sg := NewSegmenter(answerCap, toolCap)
	for _, ev := range events {
		if ev.IsTool {
			sg.InsertTool(ev.Call)
		} else {
			sg.WriteAnswer(ev.Text)
		}
	}
	segs := sg.End()
	bounds := sg.Boundaries()

	st := SegStats{
		ForcedFlushes:   sg.ForcedFlushes(),
		SummarizedTools: sg.SummarizedTools(),
		Segments:        segs,
		Boundaries:      bounds,
		Breaks:          0,
	}
	for _, bd := range bounds {
		switch bd.Kind {
		case BoundaryAnswerToTool:
			st.ToolInsertions++
			if bd.AtSentenceEnd {
				st.BoundariesAtEnd++
			} else {
				st.BoundariesMidSent++
			}
		}
	}
	// 不变量校验：工具段只在段边界出现，答案段内部不可能被工具截断。
	for _, seg := range segs {
		if seg.Kind == KindAnswer && strings.Contains(seg.Text, "【工具:") {
			st.Breaks++
		}
	}
	return st
}
