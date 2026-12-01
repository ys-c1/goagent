package cite

import (
	"fmt"
	"strings"
)

// Group 是一组重排实验。Order[p-1] 是渲染到位置 p 的块号。
type Group struct {
	Name  string
	Order []int
}

// Groups 是四组重排位移。每组都恰好移动三块，但位移幅度和跨度不同。
var Groups = []Group{
	{"A 相邻三块循环", []int{2, 3, 1, 4, 5, 6, 7, 8}},
	{"B 首位三块置换", []int{4, 1, 3, 2, 5, 6, 7, 8}},
	{"C 中段三块置换", []int{3, 2, 6, 4, 5, 1, 7, 8}},
	{"D 两端三块置换", []int{8, 1, 3, 4, 5, 6, 7, 2}},
}

// Sample 是八个示例块。块号在切分时固定为下标+1，索引 i 的块号就是 i+1。
var Sample = []string{
	"计费按租户隔离，超限请求返回 429。",
	"重试必须带幂等键，否则可能重复扣费。",
	"日志保留三十天，审计可按租户检索。",
	"召回先做 BM25 粗排，再按融合分重排。",
	"上下文按 token 预算裁剪，超预算的块丢弃。",
	"流式响应按 SSE 增量拼接，终止帧不算正文。",
	"工具调用超过步数上限立即失败。",
	"需要确认的工具在人工拒绝时记为 skipped。",
}

// Display 按 order 把示例块排成渲染列表。
func Display(order []int) []Ref {
	out := make([]Ref, 0, len(order))
	for _, no := range order {
		out = append(out, Ref{No: no, Text: Sample[no-1]})
	}
	return out
}

// WrongCitesWith 用给定的 {块号:位置} 映射回查引用，返回取错原文的块号。
// 位置越界、或该位置上的块号与引用编号不符，都算错。
func WrongCitesWith(pos map[int]int, display []Ref, cites []int) []int {
	var out []int
	for _, no := range cites {
		p, ok := pos[no]
		if !ok || p < 1 || p > len(display) || display[p-1].No != no {
			out = append(out, no)
		}
	}
	return out
}

// Row 是一组重排的实测结果。引用覆盖全部八块，
// 因此“按编号直查错引”的条数必等于被移动的块数。
type Row struct {
	Group     Group
	Moved     map[int]int // 块号 → 位移 p(b)-b
	MovedNos  []int       // 被移动的块号，升序
	Naive     []int       // 把块号当位置直接回查的错引
	OneShot   []int       // 渲染前一次性建映射后的错引（应为空）
	PerItem   []int       // 逐条重建后的错引
	IncMap    map[int]int // 逐条重建得到的 {块号:位置}
	Deviation int         // 逐条重建错引数 − 一次性重建错引数
	Review    Manual      // 对首条错引的人工复核
	OnePos    map[int]int // 一次性映射：块号→位置
	Display   []Ref       // 该组的渲染顺序
}

// Manual 是一条人工复核记录：引用块号 cite 时，按编号直查取到的是 got 块，
// 正确答案是 want 块；位移是 p(cite)-cite。
type Manual struct {
	Cite    int
	Got     int
	Want    int
	Shift   int
	GotTxt  string
	WantTxt string
}

// Evaluate 对一组重排跑三种回查，cites 为引用的块号。
func Evaluate(g Group, cites []int) Row {
	display := Display(g.Order)
	one := Build(display)
	per := Incremental(display)
	naive := WrongCitesWith(identityPos(len(Sample)), display, cites)
	oneShot := WrongCitesWith(one.pos, display, cites)
	perItem := WrongCitesWith(per, display, cites)
	r := Row{
		Group:     g,
		Moved:     one.MovedSet(),
		MovedNos:  one.Moved(),
		Naive:     naive,
		OneShot:   oneShot,
		PerItem:   perItem,
		IncMap:    per,
		Deviation: len(perItem) - len(oneShot),
		OnePos:    one.pos,
		Display:   display,
	}
	if len(naive) > 0 {
		c := naive[0]
		got := display[c-1] // 按编号直查：把 c 当位置
		want, _ := one.Ref(c)
		r.Review = Manual{
			Cite: c, Got: got.No, Want: want.No,
			Shift:  one.MovedPosition(c) - c,
			GotTxt: got.Text, WantTxt: want.Text,
		}
	}
	return r
}

// AllCites 返回 1..n 的引用列表：八块各引用一次。
func AllCites(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i + 1
	}
	return out
}

// Report 把四组结果排成可人工复核的文本。
func Report() string {
	cites := AllCites(len(Sample))
	var b strings.Builder
	fmt.Fprintf(&b, "示例块 %d 个，每块引用一次，共 %d 条；每组重排移动 3 块\n", len(Sample), len(cites))
	for _, g := range Groups {
		r := Evaluate(g, cites)
		fmt.Fprintf(&b, "\n%s  渲染顺序=%v\n", g.Name, g.Order)
		b.WriteString("  块号→位移: ")
		for i, no := range r.MovedNos {
			if i > 0 {
				b.WriteString("，")
			}
			fmt.Fprintf(&b, "块%d %+d", no, r.Moved[no])
		}
		fmt.Fprintf(&b, "（移动 %d 块）\n", len(r.MovedNos))
		fmt.Fprintf(&b, "  按编号直查错引 %d 条 %v\n", len(r.Naive), r.Naive)
		for _, c := range r.Naive {
			want, _ := r.oneRef(c)
			got := r.Display[c-1]
			fmt.Fprintf(&b, "    错引 块%d 位移%+d：第%d位取到块%d「%s」，应为块%d「%s」\n",
				c, r.Moved[c], c, got.No, got.Text, want.No, want.Text)
		}
		fmt.Fprintf(&b, "  一次性映射错引 %d 条 %v\n", len(r.OneShot), r.OneShot)
		fmt.Fprintf(&b, "  逐条重建错引 %d 条 %v，偏差 %+d\n", len(r.PerItem), r.PerItem, r.Deviation)
		b.WriteString("  逐条重建错位表: ")
		wrote := false
		for no := 1; no <= len(Sample); no++ {
			if r.IncMap[no] != no {
				fmt.Fprintf(&b, "块%d→位置%d ", no, r.IncMap[no])
				wrote = true
			}
		}
		if !wrote {
			b.WriteString("无")
		}
		b.WriteString("\n")
		for _, no := range r.PerItem {
			fmt.Fprintf(&b, "    二次错位 块%d（未移动）：逐条表给位置%d，实际位置%d\n",
				no, r.IncMap[no], r.OnePos[no])
		}
		if r.Review.Cite != 0 {
			fmt.Fprintf(&b, "  人工复核: 引用块%d，位移 %+d；直查取到块%d「%s」，正确是块%d「%s」\n",
				r.Review.Cite, r.Review.Shift, r.Review.Got, r.Review.GotTxt,
				r.Review.Want, r.Review.WantTxt)
		}
	}
	return b.String()
}

// oneRef 按一次性映射取回块 no 的原文。
func (r Row) oneRef(no int) (Ref, bool) {
	p, ok := r.OnePos[no]
	if !ok || p < 1 || p > len(r.Display) {
		return Ref{}, false
	}
	return r.Display[p-1], true
}

func identityPos(n int) map[int]int {
	m := make(map[int]int, n)
	for i := 1; i <= n; i++ {
		m[i] = i
	}
	return m
}
