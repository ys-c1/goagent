// Package length 实现输出长度约束的分层落实规则。
//
// 背景：长度约束只写在自然语言提示词里时，模型遵守率随生成深度下降；
// 单纯硬截断虽能守住上限，却会切掉结尾结论。本包把长度约束拆成五个
// 可施加的约束层次，每层一条规则（规则数 == 层次数）：
//
//	R1 提示层   PromptRule：在提示词中给出明确数字与计数口径
//	R2 解码层   DecodeCap：把目标字数映射为 max_tokens 硬上限
//	R3 校验层   Check：生成后按显式口径计量并判定超限/偏差
//	R4 修复层   Enforce + Rewriter：超限先带实测偏差压缩重写，再校验
//	R5 兜底层   TruncateSentence：仍超限则按句界截断（首句超长才句内硬切）
//
// R1/R2 在请求构造处使用；R3-R5 由 Enforce 串成生成后流水线。
package length

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"

	"goagent/internal/chunk"
)

// conclusionMarkers 是结尾结论句的常见标志词，用于判断被切掉的尾部是否含结论。
var conclusionMarkers = []string{
	"综上所述", "综上", "总而言之", "总的来说", "总体而言", "整体而言", "整体来看",
	"由此可见", "可见", "归根结底", "归根到底", "简言之", "简而言之", "概言之",
	"最终", "总之", "因此", "所以",
}

var latinWordRe = regexp.MustCompile(`[A-Za-z0-9]+(?:[.\-][A-Za-z0-9]+)*`)

// CountAuto 是 R3 主口径：非空白字符数（含标点与 Markdown 符号），
// 与实验脚本 lab/common.py 的 count_auto 保持一致。
func CountAuto(s string) int {
	n := 0
	for _, r := range s {
		if !unicode.IsSpace(r) {
			n++
		}
	}
	return n
}

// CountHuman 是人工复核口径（Word 式中文字数）：每个 CJK 字/全角标点计 1，
// 每个连续拉丁字母或数字串计 1，不计空白与 ASCII 标点。
func CountHuman(s string) int {
	n := 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			n++
		case r >= 0x3000 && r <= 0x303F: // CJK 标点
			n++
		case r >= 0xFF00 && r <= 0xFFEF: // 全角形式
			n++
		}
	}
	n += len(latinWordRe.FindAllString(s, -1))
	return n
}

// CountTokens 复用 chunk 的粗估 token 口径（CJK 一字一 token，英文四字符一 token）。
func CountTokens(s string) int { return chunk.EstimateTokens(s) }

// Report 是 R3 的校验结果。
type Report struct {
	Target       int     `json:"target"`
	AutoChars    int     `json:"auto_chars"`
	HumanChars   int     `json:"human_chars"`
	Runes        int     `json:"runes"`
	EstTokens    int     `json:"est_tokens"`
	Over         bool    `json:"over"`
	DeviationPct float64 `json:"deviation_pct"` // (实际-目标)/目标*100
	Ratio        float64 `json:"ratio"`        // 实际/目标
}

// Check 按目标字数校验文本。target 必须为正。
func Check(text string, target int) Report {
	a := CountAuto(text)
	rep := Report{
		Target:     target,
		AutoChars:  a,
		HumanChars: CountHuman(text),
		Runes:      len([]rune(text)),
		EstTokens:  CountTokens(text),
		Over:       a > target,
	}
	if target > 0 {
		rep.DeviationPct = math.Round(float64(a-target)/float64(target)*1000) / 10
		rep.Ratio = math.Round(float64(a)/float64(target)*1000) / 1000
	}
	return rep
}

// PromptRule 生成 R1 提示层的约束片段：明确数字、计数口径与收尾时机。
func PromptRule(target int) string {
	return fmt.Sprintf(
		"【长度要求】全文不超过 %d 字（按非空白字符计，含标点）；写到约 %d 字时必须开始收尾，"+
			"最后一句必须是完整的结论句；只输出正文，不要标题与解释。",
		target, int(float64(target)*0.85))
}

// DecodeCap 是 R2 解码层：把目标字数映射为 max_tokens。
// tokensPerChar 来自实测 output_tokens/非空白字符 比值（如 0.6）；
// 传 <=0 时退化为仓库的保守口径（CJK 约一字一 token），另加 32 token 余量。
func DecodeCap(target int, tokensPerChar float64) int {
	if target <= 0 {
		return 0
	}
	per := tokensPerChar
	if per <= 0 {
		per = 1.0
	}
	cap := int(math.Round(float64(target)*per)) + 32
	if cap < 48 {
		cap = 48
	}
	return cap
}

type span struct {
	start int // rune 偏移（含）
	end   int // rune 偏移（不含）
	text  string
}

// sentenceSpans 按句末标点（。！？!?…）与换行切句，保留标点，偏移按 rune 计。
func sentenceSpans(s string) []span {
	rs := []rune(s)
	var spans []span
	start := 0
	for i, r := range rs {
		switch r {
		case '。', '！', '？', '!', '?', '…', '\n':
			end := i + 1
			// 吸收紧随其后的闭合引号/括号
			for end < len(rs) {
				c := rs[end]
				if strings.ContainsRune("”’\"')]）】」』", c) {
					end++
				} else {
					break
				}
			}
			seg := strings.TrimSpace(string(rs[start:end]))
			if seg != "" {
				spans = append(spans, span{start: start, end: end, text: seg})
			}
			start = end
		}
	}
	if start < len(rs) {
		seg := strings.TrimSpace(string(rs[start:]))
		if seg != "" {
			spans = append(spans, span{start: start, end: len(rs), text: seg})
		}
	}
	return spans
}

func lastSentence(s string) span {
	sp := sentenceSpans(s)
	if len(sp) == 0 {
		rs := []rune(s)
		return span{0, len(rs), s}
	}
	return sp[len(sp)-1]
}

func hasConclusionMarker(tail string) bool {
	for _, m := range conclusionMarkers {
		if strings.Contains(tail, m) {
			return true
		}
	}
	return false
}

func endsAtBoundary(s string) bool {
	t := strings.TrimRightFunc(s, unicode.IsSpace)
	if t == "" {
		return false
	}
	r := []rune(t)[len([]rune(t))-1]
	return strings.ContainsRune("。！？!?…”’\"')]）】」』", r)
}

// CutResult 描述一次截断的位置与结论损伤情况。
type CutResult struct {
	Text                  string `json:"text"`
	Mode                  string `json:"mode"` // full / hard / sentence / hard_fallback
	CutAt                 int    `json:"cut_at"`
	FinalSentenceStart    int    `json:"final_sentence_start"`
	FinalSentenceEnd      int    `json:"final_sentence_end"`
	ConclusionCut         bool   `json:"conclusion_cut"`          // 结尾句未被完整保留
	MarkerInRemovedTail   bool   `json:"marker_in_removed_tail"`  // 被删尾部含结论标志词
	EndsAtBoundary        bool   `json:"ends_at_boundary"`        // 截后文本落在句界
}

func cutWalk(s string, n int) (string, int) {
	rs := []rune(s)
	used, cutAt := 0, len(rs)
	for i, r := range rs {
		if !unicode.IsSpace(r) {
			used++
			if used >= n {
				cutAt = i + 1
				break
			}
		}
	}
	prefix := strings.TrimRightFunc(string(rs[:cutAt]), unicode.IsSpace)
	return prefix, cutAt
}

// TruncateHard 是对照用的硬截断：在第 target 个非空白字符处直接切，不看句界。
// 保证 CountAuto(结果) <= target，但几乎必然切断结尾结论。
func TruncateHard(s string, target int) CutResult {
	fs := lastSentence(s)
	if CountAuto(s) <= target {
		return CutResult{Text: strings.TrimRightFunc(s, unicode.IsSpace), Mode: "full", CutAt: len([]rune(s)),
			FinalSentenceStart: fs.start, FinalSentenceEnd: fs.end, EndsAtBoundary: endsAtBoundary(s)}
	}
	txt, cutAt := cutWalk(s, target)
	removed := string([]rune(s)[cutAt:])
	return CutResult{
		Text: txt, Mode: "hard", CutAt: cutAt,
		FinalSentenceStart: fs.start, FinalSentenceEnd: fs.end,
		ConclusionCut:       cutAt < fs.end,
		MarkerInRemovedTail: hasConclusionMarker(removed),
		EndsAtBoundary:      endsAtBoundary(txt),
	}
}

// TruncateSentence 是 R5 兜底：按完整句子累积，保留所有放得下的句子；
// 若第一句自身就超预算，退化为句内硬切（hard_fallback）。
func TruncateSentence(s string, target int) CutResult {
	fs := lastSentence(s)
	if CountAuto(s) <= target {
		return CutResult{Text: strings.TrimRightFunc(s, unicode.IsSpace), Mode: "full", CutAt: len([]rune(s)),
			FinalSentenceStart: fs.start, FinalSentenceEnd: fs.end, EndsAtBoundary: endsAtBoundary(s)}
	}
	spans := sentenceSpans(s)
	kept := ""
	used := 0
	for _, sp := range spans {
		nseg := CountAuto(sp.text)
		if used+nseg <= target {
			kept += sp.text
			used += nseg
			continue
		}
		if kept == "" {
			txt, cutAt := cutWalk(s, target)
			removed := string([]rune(s)[cutAt:])
			return CutResult{
				Text: txt, Mode: "hard_fallback", CutAt: cutAt,
				FinalSentenceStart: fs.start, FinalSentenceEnd: fs.end,
				ConclusionCut:       cutAt < fs.end,
				MarkerInRemovedTail: hasConclusionMarker(removed),
				EndsAtBoundary:      endsAtBoundary(txt),
			}
		}
		cutAt := len([]rune(kept))
		remRs := []rune(s)[cutAt:]
		return CutResult{
			Text: strings.TrimRightFunc(kept, unicode.IsSpace), Mode: "sentence", CutAt: cutAt,
			FinalSentenceStart: fs.start, FinalSentenceEnd: fs.end,
			ConclusionCut:       cutAt < fs.end,
			MarkerInRemovedTail: hasConclusionMarker(string(remRs)),
			EndsAtBoundary:      endsAtBoundary(kept),
		}
	}
	return CutResult{Text: strings.TrimRightFunc(kept, unicode.IsSpace), Mode: "sentence", CutAt: len([]rune(kept)),
		FinalSentenceStart: fs.start, FinalSentenceEnd: fs.end, ConclusionCut: false,
		EndsAtBoundary: endsAtBoundary(kept)}
}

// Rewriter 是 R4 修复层的模型回调：输入原文、目标字数、当前字数，返回压缩重写稿。
type Rewriter func(text string, target, current int) (string, error)

// Result 是规则栈执行结果。
type Result struct {
	Final      string     `json:"final"`
	Report     Report     `json:"report"`
	Path       []string   `json:"path"`        // 规则动作链
	ResolvedBy string     `json:"resolved_by"` // R1_compliant / R4_repair / R5_sentence / R5_hard_fallback
	Repaired   bool       `json:"repaired"`
	Cut        *CutResult `json:"cut,omitempty"`
	RepairErr  string     `json:"repair_error,omitempty"`
}

// Enforce 执行 R3 校验 ->（超限）R4 修复重写 -> 再校验 -> R5 句界兜底。
// rw 为 nil 时跳过 R4，直接 R5。
func Enforce(text string, target int, rw Rewriter) Result {
	rep := Check(text, target)
	if !rep.Over {
		return Result{Final: text, Report: rep, Path: []string{"R3_pass"}, ResolvedBy: "R1_compliant"}
	}
	path := []string{"R3_flag"}
	cur := rep.AutoChars
	base := text
	if rw != nil {
		repaired, err := rw(text, target, cur)
		if err == nil {
			rp := Check(repaired, target)
			path = append(path, fmt.Sprintf("R4_repair(%d_chars)", rp.AutoChars))
			if !rp.Over {
				path = append(path, "R3_recheck_pass")
				return Result{Final: repaired, Report: rp, Path: path, ResolvedBy: "R4_repair", Repaired: true}
			}
			path = append(path, "R3_recheck_still_over")
			base = repaired
		} else {
			path = append(path, "R4_error:"+err.Error())
		}
	}
	cut := TruncateSentence(base, target)
	path = append(path, "R5_"+cut.Mode)
	finalRep := Check(cut.Text, target)
	return Result{Final: cut.Text, Report: finalRep, Path: path, ResolvedBy: "R5_" + cut.Mode, Cut: &cut}
}
