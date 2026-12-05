// Package sanitizeaudit 是“工具富文本未经清洗进入答案”的审计实验。
//
// 实验只依赖 internal/sanitize 的识别结果，前端日志由一个独立的渲染模拟器
// （regexp 分词 + 标签配对栈）产生，二者在组级条数上对账。
package sanitizeaudit

import (
	"fmt"
	"math/rand"
	"regexp"
	"strings"

	"goagent/internal/sanitize"
)

// Source 是示例来源类型（三种）。
type Source string

const (
	SourceWeb Source = "web" // 网页抓取片段
	SourceCMS Source = "cms" // CMS 富文本字段
	SourceFAQ Source = "faq" // 纯文本 FAQ（无标记）
)

// Sources 是三种示例来源。
var Sources = []Source{SourceWeb, SourceCMS, SourceFAQ}

// Snippet 是一段工具返回文本。
type Snippet struct {
	ID     string
	Source Source
	Text   string
}

const snippetsPerSource = 24

// snippet 生成确定性的来源片段。web/cms 的标记骨架固定，便于解析计数；
// 两种富文本都带一处截断留下的不平衡标签（web 的 <b> 只有开始、cms 的
// </em> 只有结束），用来模拟抓取/编辑器导出被截断后导致的排版错乱。
func snippet(src Source, i int) Snippet {
	var text string
	switch src {
	case SourceWeb:
		text = fmt.Sprintf(`<div class="page">网页第%d段：计费按租户隔离&nbsp;超限返回 429&amp;重试须带幂等键<br><!-- 抓取标记 %d --><script>window.__seg=%d;</script></div><b>重点：抓取截断`, i, i, i)
	case SourceCMS:
		text = fmt.Sprintf(`<p>CMS 第%d条：日志保留三十天&amp;导出需审批<br><!-- 编辑批注 %d --></p>结束</em>`, i, i)
	default:
		text = fmt.Sprintf(`FAQ 第%d条：重试必须带幂等键，日志保留三十天。`, i)
	}
	return Snippet{ID: fmt.Sprintf("%s#%d", src, i), Source: src, Text: text}
}

// Pool 是每种来源的片段集合。
func Pool() map[Source][]Snippet {
	p := map[Source][]Snippet{}
	for _, s := range Sources {
		for i := 0; i < snippetsPerSource; i++ {
			p[s] = append(p[s], snippet(s, i))
		}
	}
	return p
}

// Group 是一组来源比例及其每答案的富文本构成。
type Group struct {
	Name  string
	P     float64 // 富文本来源（web+cms）占引用片段的比例
	Web   int     // 每个答案引用的 web 片段数
	CMS   int     // 每个答案引用的 cms 片段数
	Plain int     // 每个答案引用的 faq 片段数
}

// Groups 是四组来源比例（25/50/75/100%），富文本内部构成各不相同。
var Groups = []Group{
	{Name: "G1 抓取为主 25%", P: 0.25, Web: 2, CMS: 0, Plain: 6},
	{Name: "G2 均衡 50%", P: 0.50, Web: 2, CMS: 2, Plain: 4},
	{Name: "G3 CMS 为主 75%", P: 0.75, Web: 2, CMS: 4, Plain: 2},
	{Name: "G4 全富文本 100%", P: 1.00, Web: 4, CMS: 4, Plain: 0},
}

// Answer 是模型“原样引用”后的一段答案。
type Answer struct {
	Group   string
	Text    string
	Snippet []Snippet
}

const answersPerGroup = 200

// BuildAnswers 按组构造答案：模型逐字引用工具片段，不做清洗。
func BuildAnswers(g Group) []Answer {
	pool := Pool()
	rnd := rand.New(rand.NewSource(int64(g.Web*100 + g.CMS*10 + len(g.Name))))
	out := make([]Answer, 0, answersPerGroup)
	for a := 0; a < answersPerGroup; a++ {
		segs := make([]Snippet, 0, g.Web+g.CMS+g.Plain)
		for k := 0; k < g.Web; k++ {
			segs = append(segs, pool[SourceWeb][rnd.Intn(snippetsPerSource)])
		}
		for k := 0; k < g.CMS; k++ {
			segs = append(segs, pool[SourceCMS][rnd.Intn(snippetsPerSource)])
		}
		for k := 0; k < g.Plain; k++ {
			segs = append(segs, pool[SourceFAQ][rnd.Intn(snippetsPerSource)])
		}
		parts := make([]string, len(segs))
		for i, s := range segs {
			parts[i] = s.Text
		}
		out = append(out, Answer{
			Group:   g.Name,
			Text:    strings.Join(parts, "\n"),
			Snippet: segs,
		})
	}
	return out
}

// Entry 是一组答案的“标记进入”度量。
//
// EntryRate 定义为带标记的引用片段占全部引用片段的比例；
// 因为每个富文本片段至少带一处标记、每个纯文本片段零标记，
// 所以 EntryRate 恒等于富文本来源比例 P。RichSegs/MarkerSegs 用来核对。
type Entry struct {
	Group       string
	P           float64
	Segments    int
	RichSegs    int
	MarkerSegs  int
	EntryRate   float64
	AnswerDirty int // 至少含一处标记的答案数
}

// MeasureEntry 逐片段扫描，统计进入率。
func MeasureEntry(g Group, as []Answer) Entry {
	e := Entry{Group: g.Name, P: g.P}
	for _, a := range as {
		dirty := false
		for _, s := range a.Snippet {
			e.Segments++
			if s.Source == SourceWeb || s.Source == SourceCMS {
				e.RichSegs++
			}
			if len(sanitize.Scan(s.Text)) > 0 {
				e.MarkerSegs++
				dirty = true
			}
		}
		if dirty {
			e.AnswerDirty++
		}
	}
	if e.Segments > 0 {
		e.EntryRate = float64(e.MarkerSegs) / float64(e.Segments)
	}
	return e
}

// FrontendError 是前端渲染模拟器记的一条错误。
type FrontendError struct {
	Answer   int
	Category string // unmatched-tag / entity / script-block
	Text     string
}

var (
	blockRe   = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	commentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	entityRe  = regexp.MustCompile(`&(?:#x?[0-9A-Fa-f]+|[A-Za-z]{2,});`)
	tagRe     = regexp.MustCompile(`</?[A-Za-z][A-Za-z0-9:-]*(?:[^>"']|"[^"]*"|'[^']*')*>`)
	tagNameRe = regexp.MustCompile(`</?([A-Za-z][A-Za-z0-9:-]*)`)
)

var frontendVoid = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

// RenderErrors 是独立于 sanitize.Scan 的前端渲染模拟：
// 注释不可见不计错；空洞元素自平衡；script/style 块记 script-block；
// 实体记 entity（浏览器会替换为字符，原文消失）；其余标签按配对栈校验，
// 无法配对的开始/结束标签各记一条 unmatched-tag。
func RenderErrors(answerIdx int, s string) []FrontendError {
	var errs []FrontendError
	for _, m := range blockRe.FindAllString(s, -1) {
		errs = append(errs, FrontendError{answerIdx, "script-block", m})
	}
	s = blockRe.ReplaceAllString(s, "")
	s = commentRe.ReplaceAllString(s, "")
	for _, m := range entityRe.FindAllString(s, -1) {
		errs = append(errs, FrontendError{answerIdx, "entity", m})
	}
	s = entityRe.ReplaceAllString(s, "")
	stack := make([]string, 0, 8)
	for _, tok := range tagRe.FindAllString(s, -1) {
		nm := tagNameRe.FindStringSubmatch(tok)
		if nm == nil {
			continue
		}
		name := strings.ToLower(nm[1])
		closing := strings.HasPrefix(tok, "</")
		selfClose := strings.HasSuffix(strings.TrimSpace(tok), "/>")
		if closing {
			if len(stack) == 0 || stack[len(stack)-1] != name {
				errs = append(errs, FrontendError{answerIdx, "unmatched-tag", tok})
				continue
			}
			stack = stack[:len(stack)-1]
			continue
		}
		if frontendVoid[name] || selfClose {
			continue
		}
		stack = append(stack, name)
	}
	for _, name := range stack {
		errs = append(errs, FrontendError{answerIdx, "unmatched-tag", "<" + name + ">"})
	}
	return errs
}

// GroupLog 是一组答案的前端日志汇总。
type GroupLog struct {
	Group    string
	Total    int
	ByCat    map[string]int
	Sample   []FrontendError
	Answered int
}

// CollectLogs 渲染每组答案并汇总日志。
func CollectLogs(g Group, as []Answer) GroupLog {
	l := GroupLog{Group: g.Name, ByCat: map[string]int{}, Answered: len(as)}
	for i, a := range as {
		errs := RenderErrors(i, a.Text)
		l.Total += len(errs)
		for _, e := range errs {
			l.ByCat[e.Category]++
			if len(l.Sample) < 5 {
				l.Sample = append(l.Sample, e)
			}
		}
	}
	return l
}

// Reconcile 是一组“脏标签条数 vs 前端日志条数”的对账。
//
// Markers 是按五类标记扫描得到的脏标签条数；Logged 是前端日志错误条数。
// GapByRule 把两者的差额按规则分解：日志只记录会破坏渲染/改变文本的标记，
// 平衡成对标签、空洞标签与注释不上报。
type Reconcile struct {
	Group      string
	P          float64
	Markers    int
	ByType     map[sanitize.MarkerType]int
	ByRule     map[string]int
	Logged     int
	LogByCat   map[string]int
	GapByRule  map[string]int
	Gap        int
	Deviation  float64 // 日志错误条数/脏标签条数 − 1，单位 pp
	MarkersPer int
}

// ReconcileGroup 对账一组。
func ReconcileGroup(g Group, as []Answer, log GroupLog) Reconcile {
	r := Reconcile{
		Group: g.Name, P: g.P,
		ByType: map[sanitize.MarkerType]int{}, ByRule: map[string]int{},
		LogByCat: log.ByCat, GapByRule: map[string]int{},
	}
	// 日志类别 -> 规则：entity=R3、script-block=R5；unmatched 归 R1。
	catRule := map[string]string{"entity": "R3", "script-block": "R5", "unmatched-tag": "R1"}
	for _, a := range as {
		for _, s := range a.Snippet {
			for _, m := range sanitize.Scan(s.Text) {
				r.Markers++
				r.ByType[m.Type]++
				if rule, ok := sanitize.RuleFor(m.Type); ok {
					r.ByRule[rule.ID]++
					r.MarkersPer++
				}
			}
		}
	}
	r.Logged = log.Total
	r.Gap = r.Markers - r.Logged
	// 未被日志记录的条数：按规则从脏标签侧减去日志侧。
	for _, rule := range sanitize.Rules {
		r.GapByRule[rule.ID] = r.ByRule[rule.ID]
	}
	for cat, n := range log.ByCat {
		if rule, ok := catRule[cat]; ok {
			r.GapByRule[rule] -= n
		}
	}
	if r.Markers > 0 {
		r.Deviation = (float64(r.Logged)/float64(r.Markers) - 1) * 100
	}
	return r
}

// Cleaned 是一组全量清洗后的结果。
type Cleaned struct {
	Group             string
	MarkersAfterClean int
	ErrorsAfterClean  int
	SegmentsShrunk    int
	BytesBefore       int
	BytesAfter        int
}

// CleanGroup 用全部规则清洗每个片段后重新测量。
func CleanGroup(g Group, as []Answer) Cleaned {
	c := Cleaned{Group: g.Name}
	for i, a := range as {
		parts := make([]string, len(a.Snippet))
		for j, s := range a.Snippet {
			c.BytesBefore += len(s.Text)
			clean, _ := sanitize.Clean(s.Text)
			c.BytesAfter += len(clean)
			if clean != s.Text {
				c.SegmentsShrunk++
			}
			c.MarkersAfterClean += len(sanitize.Scan(clean))
			parts[j] = clean
		}
		c.ErrorsAfterClean += len(RenderErrors(i, strings.Join(parts, "\n")))
	}
	return c
}

// FPItem 是“看起来像标签的正常内容”标注项。
type FPItem struct {
	ID   string
	Text string
	// Intended 是用户希望前端显示的文字；空表示文本应原样显示。
	Intended string
}

// FPItems 是误删语料：泛型、比较式、实体原文、文档模板、代码示例。
var FPItems = []FPItem{
	{"F1", "泛型声明 List<String> 与 Map<K,V> 写法", ""},
	{"F2", "条件判断 a<b 且 b>0 时触发", ""},
	{"F3", "HTML 实体 &copy; 表示版权符号", ""},
	{"F4", "模板里的 <title> 应放在 head 内", ""},
	{"F5", "换行可以写 <br> 或 <br/>", ""},
	{"F6", "注释 <!--#include file=\"x\"--> 是模板指令", ""},
	{"F7", "正则 ^<a.*?>$ 匹配开始标签", ""},
	{"F8", "单独的小于号 < 不是标签", ""},
	{"F9", "C++ 的 vector<int> 容器", ""},
	{"F10", "SQL 条件 WHERE a < 10 AND b > 5", ""},
}

// FPResult 是误删语料的逐项结果。
type FPItemResult struct {
	ID       string
	Before   string
	After    string
	Changed  bool
	Rules    []string
	LostRune int
}

// FPEval 是一次误删评估。
type FPEval struct {
	Items        []FPItemResult
	Total        int
	Changed      int
	ChangedRate  float64
	LostRunes    int
	ByRule       map[string]int
	RealMarkers  int // 同一语料中被判为标记的处数（全部为误判）
	TruePos      int // 富文本语料中真实标记条数，用于精确率
	Precision    float64
	ChangedPlain int // 四组答案中纯文本片段被改动的条数
	PlainSegs    int
}

// EvalFP 清洗标注语料并统计误删。
func EvalFP() FPEval {
	e := FPEval{Items: make([]FPItemResult, 0, len(FPItems)), ByRule: map[string]int{}}
	for _, it := range FPItems {
		ms := sanitize.Scan(it.Text)
		out, _ := sanitize.Clean(it.Text)
		rr := FPItemResult{ID: it.ID, Before: it.Text, After: out, Changed: out != it.Text}
		for _, m := range ms {
			if rule, ok := sanitize.RuleFor(m.Type); ok {
				rr.Rules = append(rr.Rules, rule.ID)
				e.ByRule[rule.ID]++
				e.RealMarkers++
			}
		}
		if rr.Changed {
			e.Changed++
			rr.LostRune = len([]rune(it.Text)) - len([]rune(out))
			e.LostRunes += rr.LostRune
		}
		e.Items = append(e.Items, rr)
	}
	e.Total = len(FPItems)
	if e.Total > 0 {
		e.ChangedRate = float64(e.Changed) / float64(e.Total)
	}
	return e
}

// Adversarial 是全量清洗完整性的一批对抗样例。
var Adversarial = []string{
	`<div><span>甲</span><br>乙</div>`,
	`a&amp;b&#160;c&#xA0;d`,
	`<!-- 注释 --><!DOCTYPE html>正文`,
	`<script type="text/javascript">var x = "<p>";</script>后文`,
	`<STYLE>.x{content:"<i>"}</STYLE>尾`,
	`x &am<foo>p; y`, // 删除 <foo> 后 &am 与 p; 拼成实体
	`x &#1<div>60; y`,
	`<img src="a>b.png" alt="x">后文`,
	`<p title="未闭合>正文`,
}

// CleanCheck 是单条对抗样例的清洗结果。
type CleanCheck struct {
	Before  string
	After   string
	Markers int
	Clean   bool
}

// AuditClean 逐条验证“全量清洗后 Scan 为空”。
func AuditClean() []CleanCheck {
	out := make([]CleanCheck, 0, len(Adversarial))
	for _, s := range Adversarial {
		clean, _ := sanitize.Clean(s)
		left := len(sanitize.Scan(clean))
		out = append(out, CleanCheck{Before: s, After: clean, Markers: len(sanitize.Scan(s)), Clean: left == 0})
	}
	return out
}

// Matrix 是“三种来源 × 五类标记”的每片段条数。
func Matrix() map[Source]map[sanitize.MarkerType]int {
	m := map[Source]map[sanitize.MarkerType]int{}
	pool := Pool()
	for _, src := range Sources {
		row := map[sanitize.MarkerType]int{}
		for _, t := range sanitize.MarkerTypes {
			row[t] = 0
		}
		for _, s := range pool[src] {
			for _, mk := range sanitize.Scan(s.Text) {
				row[mk.Type]++
			}
		}
		m[src] = row
	}
	return m
}

// PerSnippet 是单条片段的标记条数（用于核对总量）。
func PerSnippet(src Source) map[sanitize.MarkerType]int {
	row := map[sanitize.MarkerType]int{}
	for _, t := range sanitize.MarkerTypes {
		row[t] = 0
	}
	for _, mk := range sanitize.Scan(snippet(src, 0).Text) {
		row[mk.Type]++
	}
	return row
}
