// Package excerpt 是工具返回体的摘要层。
//
// 设计要点：
//   - 抽取式而非生成式：摘出来的每个字都是源文的逐字切片，因此"摘要"本身可证明，
//     不需要第二次模型调用，也不会引入幻觉。
//   - 预算硬约束：返回体（含摘要头、段标签、省略说明）的估算 token 绝不超过分配到的预算。
//   - 原文分段编号：源文按固定 rune 宽度切成稳定编号的段，摘要里每段带 [doc@第N段] 标签，
//     引用据此可以逐字回查到源文。
//   - 长文/短文分阈值：保留段数由源文长度决定，短文可以整篇保留，长文只保留限定段数，
//     两种长度可分别配置，且最终仍受预算约束。
package excerpt

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"goagent/internal/chunk"
	"goagent/internal/model"
)

const (
	// DefaultSegmentRunes 是默认分段宽度（rune）。
	DefaultSegmentRunes = 400
	// DefaultLongRunes 是默认长文阈值（rune）：达到此长度才套用长文段数。
	DefaultLongRunes = 8000
)

// Policy 是摘要层的可配置参数。
// ShortSegs/LongSegs <= 0 表示不按段数限制（由预算决定能留多少）。
type Policy struct {
	Budget       int // 可用 token 预算；<=0 表示不限预算
	SegmentRunes int // 分段宽度（rune）
	LongRunes    int // 长文阈值（rune）
	ShortSegs    int // 短文保留段数
	LongSegs     int // 长文保留段数
}

func (p Policy) normalize() Policy {
	if p.SegmentRunes <= 0 {
		p.SegmentRunes = DefaultSegmentRunes
	}
	if p.LongRunes <= 0 {
		p.LongRunes = DefaultLongRunes
	}
	return p
}

// SegLimit 返回该长度的源文允许保留的段数；<=0 表示不限。
func (p Policy) SegLimit(sourceRunes int) int {
	p = p.normalize()
	if sourceRunes >= p.LongRunes {
		return p.LongSegs
	}
	return p.ShortSegs
}

// Segmentize 把源文按 width 个 rune 一段切开，段号从 1 起、与内容无关地稳定不变。
func Segmentize(src string, width int) []model.Segment {
	if width <= 0 {
		width = DefaultSegmentRunes
	}
	r := []rune(src)
	n := (len(r) + width - 1) / width
	segs := make([]model.Segment, 0, n)
	for start := 0; start < len(r); start += width {
		end := start + width
		if end > len(r) {
			end = len(r)
		}
		segs = append(segs, model.Segment{Seg: len(segs) + 1, Start: start, End: end})
	}
	return segs
}

// Build 按预算与长短文策略裁剪 src，返回带定位信息的摘要体。
func Build(docID, src string, p Policy) (model.Exsource, error) {
	docID = strings.TrimSpace(docID)
	if docID == "" {
		return model.Exsource{}, fmt.Errorf("%w: 摘要缺少 docID", model.ErrBadOption)
	}
	p = p.normalize()
	r := []rune(src)
	segs := Segmentize(src, p.SegmentRunes)

	limit := p.SegLimit(len(r))
	if len(segs) == 0 {
		limit = 0
	} else if limit <= 0 || limit > len(segs) {
		limit = len(segs)
	}
	capRunes := SegmentRunes(segs, limit)

	cut := capRunes
	if p.Budget > 0 {
		// 预算内尽量按整段保留：段标签、换行与省略说明都只算一次，
		// 比按字符硬切更容易回查，也不会切出不可回查的半段。
		if fitsBudget(docID, r, segs, capRunes, p.Budget, p) {
			cut = capRunes
		} else {
			cut = 0
			for i := 0; i < len(segs); i++ {
				next := segs[i].End
				if fitsBudget(docID, r, segs, next, p.Budget, p) {
					cut = next
					continue
				}
				break
			}
			// 整段放不下而预算仍有富余时，允许第 kept+1 段截断保留，
			// 帮助模型至少看到下一段的开头；但摘要头与标签本身必须先放得下。
			if cut == 0 && len(segs) > 0 {
				lo, hi, best := 0, segs[0].End, -1
				for lo <= hi {
					mid := (lo + hi) / 2
					if fitsBudget(docID, r, segs, mid, p.Budget, p) {
						best = mid
						lo = mid + 1
					} else {
						hi = mid - 1
					}
				}
				if best > 0 {
					cut = best
				}
			}
		}
	}

	e := compose(docID, r, segs, cut, p)
	if p.Budget > 0 && chunk.EstimateTokens(Render(e)) > p.Budget {
		empty := Render(compose(docID, r, segs, 0, p))
		return model.Exsource{}, fmt.Errorf("%w: 预算 %d 至少需 %d token 才能放下摘要头（源文 %d 字）",
			model.ErrTooLarge, p.Budget, chunk.EstimateTokens(empty), len(r))
	}
	return e, nil
}

// SegmentRunes 返回前 n 段覆盖的 rune 长度；n <= 0 或超出段数时取全文长度。
func SegmentRunes(segs []model.Segment, n int) int {
	if n <= 0 || n > len(segs) {
		n = len(segs)
	}
	if n == 0 {
		return 0
	}
	return segs[n-1].End
}

// fitsBudget 判断按前缀 cut 渲染后是否落在预算内。
func fitsBudget(docID string, r []rune, segs []model.Segment, cut, budget int, p Policy) bool {
	return chunk.EstimateTokens(Render(compose(docID, r, segs, cut, p))) <= budget
}

// compose 由前缀长度 cut 推导摘要体的全部统计字段。
func compose(docID string, r []rune, segs []model.Segment, cut int, p Policy) model.Exsource {
	if cut < 0 {
		cut = 0
	}
	if cut > len(r) {
		cut = len(r)
	}
	kept := 0
	for kept < len(segs) && segs[kept].End <= cut {
		kept++
	}
	partial := cut > 0 && kept < len(segs) && segs[kept].Start < cut
	ratio := 0.0
	if len(r) > 0 {
		ratio = float64(len(r)-cut) / float64(len(r))
	}
	return model.Exsource{
		DocID:        docID,
		SourceRunes:  len(r),
		Source:       string(r),
		Segments:     segs,
		Excerpt:      string(r[:cut]),
		ExcerptRunes: cut,
		Kept:         kept,
		Partial:      partial,
		OmittedRunes: len(r) - cut,
		OmitRatio:    ratio,
		Budget:       p.Budget,
		Width:        p.SegmentRunes,
	}
}

// Label 生成可回查的分段引用标签，seg 从 1 起。
func Label(docID string, seg int) string {
	return fmt.Sprintf("[%s@第%d段]", docID, seg)
}

// Render 把摘要体渲染成进入上下文的文本：逐段带编号标签，末尾写明省略区间。
func Render(e model.Exsource) string {
	var b strings.Builder
	fmt.Fprintf(&b, "【摘要 %s：原文 %d 字，保留 %d 字，省略 %.2f%%】\n",
		e.DocID, e.SourceRunes, e.ExcerptRunes, e.OmitRatio*100)
	er := []rune(e.Excerpt)
	for i := 0; i < e.Kept && i < len(e.Segments); i++ {
		s := e.Segments[i]
		b.WriteString(Label(e.DocID, s.Seg))
		b.WriteString(" ")
		b.WriteString(string(er[s.Start:s.End]))
		b.WriteString("\n")
	}
	if e.Partial && e.Kept < len(e.Segments) {
		s := e.Segments[e.Kept]
		fmt.Fprintf(&b, "…第%d段（截断，不可整段回查）：%s…\n", s.Seg, string(er[s.Start:e.ExcerptRunes]))
	}
	if e.OmittedRunes > 0 {
		startSeg := e.Kept + 1
		if e.Partial {
			startSeg++
		}
		last := len(e.Segments)
		if startSeg <= last {
			fmt.Fprintf(&b, "…第%d段至第%d段（共 %d 段）已省略，%d 字（%.2f%%）不在上下文中…\n",
				startSeg, last, last-startSeg+1, e.OmittedRunes, e.OmitRatio*100)
		} else {
			fmt.Fprintf(&b, "…其余 %d 字（%.2f%%）已省略…\n", e.OmittedRunes, e.OmitRatio*100)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// Verify 校验摘要体与源文的一致性：分段覆盖、前缀切片、逐段逐字。
// 这是"可证明裁剪"的验收函数，测试里对每个构造出的摘要体都跑一遍。
func Verify(src string, e model.Exsource) error {
	r := []rune(src)
	if e.SourceRunes != len(r) {
		return fmt.Errorf("源文长度不符：声明 %d 实际 %d", e.SourceRunes, len(r))
	}
	want := Segmentize(src, e.Width)
	if len(e.Segments) != len(want) {
		return fmt.Errorf("分段数不符：声明 %d 实际 %d", len(e.Segments), len(want))
	}
	for i := range want {
		if e.Segments[i] != want[i] {
			return fmt.Errorf("第 %d 段定位不符：%+v != %+v", i+1, e.Segments[i], want[i])
		}
	}
	if e.ExcerptRunes < 0 || e.ExcerptRunes > len(r) {
		return fmt.Errorf("摘要长度越界：%d", e.ExcerptRunes)
	}
	if e.Excerpt != string(r[:e.ExcerptRunes]) {
		return fmt.Errorf("摘要不是源文前缀切片")
	}
	kept := 0
	for kept < len(want) && want[kept].End <= e.ExcerptRunes {
		kept++
	}
	partial := e.ExcerptRunes > 0 && kept < len(want) && want[kept].Start < e.ExcerptRunes
	if kept != e.Kept || partial != e.Partial {
		return fmt.Errorf("保留段统计不符：kept=%d/%d partial=%v/%v", e.Kept, kept, e.Partial, partial)
	}
	if e.OmittedRunes != len(r)-e.ExcerptRunes {
		return fmt.Errorf("省略字数不符：%d", e.OmittedRunes)
	}
	ratio := 0.0
	if len(r) > 0 {
		ratio = float64(e.OmittedRunes) / float64(len(r))
	}
	if e.OmitRatio != ratio {
		return fmt.Errorf("省略占比不符：%v != %v", e.OmitRatio, ratio)
	}
	er := []rune(e.Excerpt)
	for i := 0; i < e.Kept; i++ {
		s := want[i]
		if string(er[s.Start:s.End]) != string(r[s.Start:s.End]) {
			return fmt.Errorf("第 %d 段不与源文逐字一致", s.Seg)
		}
	}
	return nil
}

var citeRe = regexp.MustCompile(`\[([^\[\]@]+)@第\s*(\d+)\s*段\]`)

// Trace 把一条引用回查到源文：docID 匹配、段号在完整保留的区间内，
// 且摘要与源文在该段上逐字一致时才算可追溯；返回值是源文该段的原文。
// src 传空时用摘要体自带的 Source。
func Trace(src string, e model.Exsource, cite string) (string, bool) {
	if src == "" {
		src = e.Source
	}
	m := citeRe.FindStringSubmatch(cite)
	if m == nil || m[1] != e.DocID {
		return "", false
	}
	seg, err := strconv.Atoi(m[2])
	if err != nil || seg < 1 || seg > e.Kept || seg > len(e.Segments) {
		return "", false
	}
	s := e.Segments[seg-1]
	if s.Start >= e.ExcerptRunes || s.End > e.ExcerptRunes {
		return "", false
	}
	r := []rune(src)
	if s.End > len(r) || len([]rune(e.Excerpt)) < s.End {
		return "", false
	}
	got := string([]rune(e.Excerpt)[s.Start:s.End])
	if got != string(r[s.Start:s.End]) {
		return "", false
	}
	return got, true
}

// Verdict 是一次引用可追溯性核对的结果。
type Verdict struct {
	Total     int
	Traceable int
	Missing   []string // 无法回查的引用标签（去重）
}

// Ratio 返回可追溯比例；没有引用时记为 0 并应结合 Total 解读。
func (v Verdict) Ratio() float64 {
	if v.Total == 0 {
		return 0
	}
	return float64(v.Traceable) / float64(v.Total)
}

// Audit 扫描一段回答里的全部 [doc@第N段] 引用，逐条回查。
func Audit(src string, e model.Exsource, answer string) Verdict {
	var v Verdict
	seen := map[string]bool{}
	for _, m := range citeRe.FindAllStringSubmatch(answer, -1) {
		v.Total++
		if _, ok := Trace(src, e, m[0]); ok {
			v.Traceable++
			continue
		}
		if !seen[m[0]] {
			seen[m[0]] = true
			v.Missing = append(v.Missing, m[0])
		}
	}
	return v
}

// Fits 判断文本是否在预算内（预算 <= 0 视为不限）。
func Fits(s string, budget int) bool {
	return budget <= 0 || chunk.EstimateTokens(s) <= budget
}
