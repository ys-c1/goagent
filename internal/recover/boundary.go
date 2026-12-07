// Package recover 解决流式回答中途断连后的片段回滚与锚点续传。
//
// 边界约定（必须回滚的片段边界）
//
// 一个“完整段”是从上个提交点到某个句末边界序列为止的文本。提交边界由
// 以下字符构成，且偏移一律按 UTF-8 字节计、永远落在 rune 边界上：
//
//   - 句末终止符：。！？!?…（连续重复的 …… 与 ！！ 视为同一边界序列）；
//   - 终止符后紧跟的闭合引号/括号：”’"’）)】]」』》；
//   - 换行 \n：当前段若尚未以句末终止符闭合（列表项、标题等），换行
//     本身构成段落边界；若已闭合，换行只是段落间隔，连续空行被跳过。
//
// 逗号、顿号、分号、冒号是句内停顿，不是提交边界——切点落在它们后面
// 仍属未完成片段，必须整体回滚到上一个完整段。
//
// 唯一性结论
//
// 设断连时已接收前缀 p（规范答案 A 的前缀），B = p 中最后一个完整段
// 边界的结束偏移，则：
//
//   - 回滚切点 c > B：p[B:c] 不含任何提交边界，是没有句末标点的残尾
//     （“半句话”），保留它就会让用户把残缺回答当成完整答案；
//   - c < B（取更早的边界）：至少有一个已完整显示的段被一并撤掉，
//     重试从 c 续接会重新播报这些段（锚点停在第一段时尤甚）；
//   - c 落在 B 之前的非边界：同时留下更早段的残尾并撤掉完整段。
//
// 因而 B 是唯一“既不残留半句、又不重复已显示内容”的回滚切点。
// Session 实现该规则，Anchor 随完整段单调前进；重试以 Anchor.End 为
// 续传游标，只生成锚点之后的文本。
package recover

import (
	"strings"
	"unicode/utf8"
)

// 句末终止符集合。与 internal/stream 字幕合并器的口径保持一致：
// 逗号、顿号、分号不算句末。
const sentenceTerminators = "。！？…!?"

// closerRunes 是句末终止符之后允许紧跟的闭合引号/括号。
const closerRunes = "”’\"'）)】]」』》"

// Unit 是一个已完整提交的段（句或未以标点结尾的段落行）。
type Unit struct {
	Seq   int    // 在全文中的序号，从 0 开始，单调递增
	Para  int    // 所在段落序号（按换行计数，从 0 开始）
	Start int    // 段首字节偏移（含）
	End   int    // 边界序列结束字节偏移（不含），即提交锚点
	Text  string // A[Start:End]
}

// Analysis 是对一段已接收文本的边界分析结果。
type Analysis struct {
	// BoundaryEnd 最后一个完整段边界的结束偏移 B；没有任何完整段时为 0。
	BoundaryEnd int
	// Units 按出现顺序列出全部完整段。
	Units []Unit
	// Last 最后一个完整段；无完整段时为 nil。
	Last *Unit
	// Residue 是 B 之后的未完成残尾（半句话），即 s[B:]。
	Residue string
}

// Analyze 扫描 s，给出最后提交边界与残尾。
func Analyze(s string) Analysis {
	units := ScanUnits(s)
	a := Analysis{Units: units, Residue: s}
	if len(units) > 0 {
		last := units[len(units)-1]
		a.Last = &last
		a.BoundaryEnd = last.End
		a.Residue = s[last.End:]
	}
	return a
}

// LastBoundaryEnd 返回 s 中最后一个完整段边界的结束偏移；无边界时为 0。
func LastBoundaryEnd(s string) int {
	return Analyze(s).BoundaryEnd
}

// ScanUnits 切出 s 中所有完整段。任意增量边界（哪怕标点被拆到两个帧）
// 都不影响结果：本函数只看完整字符串。
func ScanUnits(s string) []Unit {
	var units []Unit
	segStart := 0
	para := 0
	for i := 0; i < len(s); {
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && sz == 1 {
			i++
			continue
		}
		switch {
		case r == '\n':
			// 吃掉整段连续换行/回车，视为一次段落分隔。
			runEnd := i + sz
			for runEnd < len(s) {
				r2, sz2 := utf8.DecodeRuneInString(s[runEnd:])
				if r2 == '\n' || r2 == '\r' {
					runEnd += sz2
					continue
				}
				break
			}
			// 当前段已有文本且结尾不是句末终止序列时，换行本身构成段落边界
			// （列表项、标题等无标点行）；否则换行只是标点之后的段落间隔。
			if i > segStart && !endsWithTerminator(s[segStart:i]) {
				end := i + sz
				units = append(units, Unit{
					Seq: len(units), Para: para, Start: segStart, End: end,
					Text: s[segStart:end],
				})
				segStart = runEnd
			} else {
				segStart = runEnd
			}
			para++
			i = runEnd
		case isTerminator(r):
			end := consumeBoundaryTail(s, i+sz)
			units = append(units, Unit{
				Seq: len(units), Para: para, Start: segStart, End: end,
				Text: s[segStart:end],
			})
			segStart = end
			i = end
		default:
			i += sz
		}
	}
	return units
}

// consumeBoundaryTail 从 pos 起吞掉连续的同类句末重复符（……、！！）
// 与闭合引号/括号，返回边界序列结束偏移。
func consumeBoundaryTail(s string, pos int) int {
	for pos < len(s) {
		r, sz := utf8.DecodeRuneInString(s[pos:])
		if isTerminator(r) || isCloser(r) {
			pos += sz
			continue
		}
		break
	}
	return pos
}

// endsWithTerminator 报告 t 的末尾是否已是句末边界序列
// （终止符 + 可选闭合符）。
func endsWithTerminator(t string) bool {
	t = strings.TrimRight(t, closerRunes)
	if t == "" {
		return false
	}
	r, _ := lastRune(t)
	return isTerminator(r)
}

func isTerminator(r rune) bool { return strings.ContainsRune(sentenceTerminators, r) }

func isCloser(r rune) bool { return strings.ContainsRune(closerRunes, r) }

func lastRune(s string) (rune, int) {
	var last rune
	off := 0
	for i, r := range s {
		last, off = r, i
	}
	return last, off
}

// CutAnalysis 是对“规范答案 A 在字节偏移 cut 处断连”这一事件的完整
// 切点核算，供实验台与属性测试逐条核对唯一性结论。
type CutAnalysis struct {
	Cut          int    // 断连切点 k（已接收前缀 A[:k] 的长度）
	AnchorEnd    int    // B：必须回滚到的边界偏移
	AnchorSeq    int    // 锚点段序号（-1 表示此前没有任何完整段）
	AnchorPara   int    // 锚点段所在段落
	Residue      string // A[B:k]：不回滚时留在界面上的残尾
	ResidueRunes int
	// EarlierEnd 是 B 之前最近的完整边界偏移（没有则为 0），
	// 用于量化“回滚到更早边界”的过度回滚量。
	EarlierEnd int
	// EarlierSeq 是 EarlierEnd 对应段序号（-1 表示无）。
	EarlierSeq int
}

// AnalyzeCut 核算 A 在 cut 处断连的回滚边界。cut 必须是合法字节偏移。
func AnalyzeCut(a string, cut int) CutAnalysis {
	if cut < 0 {
		cut = 0
	}
	if cut > len(a) {
		cut = len(a)
	}
	prefix := a[:cut]
	an := Analyze(prefix)
	ca := CutAnalysis{Cut: cut, AnchorEnd: an.BoundaryEnd, Residue: an.Residue,
		ResidueRunes: utf8.RuneCountInString(an.Residue), AnchorSeq: -1, EarlierSeq: -1}
	if an.Last != nil {
		ca.AnchorSeq = an.Last.Seq
		ca.AnchorPara = an.Last.Para
	}
	// 找 B 之前的最后一个边界：重扫全部段，取 End < B 的最后一个。
	for _, u := range an.Units {
		if u.End < ca.AnchorEnd {
			ca.EarlierEnd = u.End
			ca.EarlierSeq = u.Seq
		}
	}
	return ca
}

// IsBoundaryEnd 报告偏移 off 是否恰好落在某个完整段边界的结束处
// （对全文 a 而言）。
func IsBoundaryEnd(a string, off int) bool {
	if off < 0 || off > len(a) {
		return false
	}
	return LastBoundaryEnd(a[:off]) == off
}
