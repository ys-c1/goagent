package chunk

import (
	"fmt"
	"strings"

	"goagent/internal/model"
)

// 语义切分使用的边界标记集。
const (
	// SentenceMarkers 是句末强标记：按它切出的原子是完整句子。
	SentenceMarkers = "。！？"
	// ClauseMarkers 是句内降级标记：超长句超过 HardMax 时按子句对齐。
	ClauseMarkers = "。！？，；、"
)

// Chunk.Kind 取值。
const (
	KindNormal           = "normal"            // 整句贪心装箱的普通块
	KindClausePack       = "clause_pack"       // 超长句降级后，子句装箱块
	KindOversizeSentence = "oversize_sentence" // 超长句单独成块（超过 MaxChars 但 ≤ HardMax）
	KindOversizeClause   = "oversize_clause"   // 超长子句单独成块
	KindHardTruncated    = "hard_truncated"    // 无标点原子按 HardMax 硬切的片段
)

// 截断/超长标记文案：结构化存于 Chunk.Note，需要时由 RenderWithNote 追加给模型。
const (
	NoteOversizeSentence = "〔截断标记〕本块为超过块长上限的超长句，已整句单独成块、未按长度硬切；若语义仍不完整，请检索相邻块获取上下文。"
	NoteOversizeClause   = "〔截断标记〕本块为超过块长上限的超长子句，已单独成块、未从句中硬劈。"
	NoteHardTruncated    = "〔截断标记〕本块来自无标点超长片段的定长硬切，主语或谓语可能不完整，请检索相邻块获取上下文。"
)

// SemanticOptions 控制语义对齐切分。
type SemanticOptions struct {
	MaxChars      int    // 目标块长上限（rune），默认 120；整句装箱不超过它
	HardMax       int    // 硬上限（rune），默认 480；超过它才降级到子句对齐/硬切
	Markers       string // 句界标记集，默认 SentenceMarkers
	ClauseMarkers string // 句内降级标记集，默认 ClauseMarkers
}

// DefaultSemanticOptions 返回与 api.Options.ChunkSize=120 对齐的默认参数。
func DefaultSemanticOptions() SemanticOptions {
	return SemanticOptions{
		MaxChars:      120,
		HardMax:       480,
		Markers:       SentenceMarkers,
		ClauseMarkers: ClauseMarkers,
	}
}

type runeSpan struct{ start, end int }

// markerSpans 按标记集切原子：每个原子结束于（含）一个标记 rune；
// 尾部没有标记的残余文本自成一个原子。坐标均为 rune 下标。
func markerSpans(r []rune, markers string) []runeSpan {
	spans := make([]runeSpan, 0)
	start := 0
	for i, ch := range r {
		if strings.ContainsRune(markers, ch) {
			spans = append(spans, runeSpan{start, i + 1})
			start = i + 1
		}
	}
	if start < len(r) {
		spans = append(spans, runeSpan{start, len(r)})
	}
	return spans
}

// SemanticSplit 是“句界对齐 + 超长句单独成块 + 截断标记”的切分器，
// 用以修复 Split 定长硬切/末端回退导致的半句问题：
//
//  1. 按 Markers（默认句末标记）切句，贪心把整句装入不超过 MaxChars 的块；
//  2. 单句长度在 (MaxChars, HardMax]：冲刷当前块后整句单独成块，
//     置 Oversize=true 并写入 NoteOversizeSentence——对齐优先于块长上限，
//     因为此时严格可行域为空，只能显式放行超长块并打标记；
//  3. 单句长度 > HardMax：先按 ClauseMarkers 切子句并装箱；
//     仍超过 HardMax 的无标点原子才按 HardMax 定长硬切，
//     每片置 Truncated=true 并写入 NoteHardTruncated。
//
// 输出块的 Start/End 按 rune 偏移首尾相接，拼接 Text 严格还原原文；
// 标记只放在 Note 元数据中，不污染被索引/检索的 Text。
func SemanticSplit(d model.Doc, opt SemanticOptions) ([]model.Chunk, error) {
	if opt.MaxChars <= 0 {
		return nil, fmt.Errorf("%w: MaxChars=%d", model.ErrBadOption, opt.MaxChars)
	}
	if opt.HardMax < opt.MaxChars {
		return nil, fmt.Errorf("%w: HardMax=%d < MaxChars=%d", model.ErrBadOption, opt.HardMax, opt.MaxChars)
	}
	if opt.Markers == "" {
		opt.Markers = SentenceMarkers
	}
	if opt.ClauseMarkers == "" {
		opt.ClauseMarkers = ClauseMarkers
	}
	r := []rune(d.Text)
	if len(r) == 0 {
		return nil, nil
	}

	type rawChunk struct {
		s, e       int
		kind       string
		oversize   bool
		truncated  bool
		note       string
	}
	var raw []rawChunk

	// flushPack 输出一个普通装箱区间。
	flushPack := func(cur *runeSpan, kind string) {
		if cur == nil {
			return
		}
		raw = append(raw, rawChunk{s: cur.start, e: cur.end, kind: kind})
	}

	var pack *runeSpan // 当前正在装箱的整句块
	flushCur := func() {
		flushPack(pack, KindNormal)
		pack = nil
	}

	for _, snt := range markerSpans(r, opt.Markers) {
		l := snt.end - snt.start
		switch {
		case l <= opt.MaxChars:
			if pack != nil && pack.end-pack.start+l > opt.MaxChars {
				flushCur()
			}
			if pack == nil {
				pack = &runeSpan{start: snt.start, end: snt.end}
			} else {
				pack.end = snt.end
			}
		case l <= opt.HardMax:
			// 超长句：整句单独成块 + 超长标记，绝不从句中切开。
			flushCur()
			raw = append(raw, rawChunk{
				s: snt.start, e: snt.end, kind: KindOversizeSentence,
				oversize: true, note: NoteOversizeSentence,
			})
		default:
			// 超过硬上限：降级到句内标点对齐。
			flushCur()
			var clausePack *runeSpan
			flushClause := func() {
				flushPack(clausePack, KindClausePack)
				clausePack = nil
			}
			for _, sub := range markerSpans(r[snt.start:snt.end], opt.ClauseMarkers) {
				A, B := snt.start+sub.start, snt.start+sub.end
				cl := B - A
				switch {
				case cl <= opt.MaxChars:
					if clausePack != nil && clausePack.end-clausePack.start+cl > opt.MaxChars {
						flushClause()
					}
					if clausePack == nil {
						clausePack = &runeSpan{start: A, end: B}
					} else {
						clausePack.end = B
					}
				case cl <= opt.HardMax:
					flushClause()
					raw = append(raw, rawChunk{
						s: A, e: B, kind: KindOversizeClause,
						oversize: true, note: NoteOversizeClause,
					})
				default:
					// 无标点超长原子：定长硬切，逐片打截断标记。
					flushClause()
					for p := A; p < B; {
						q := p + opt.HardMax
						if q > B {
							q = B
						}
						raw = append(raw, rawChunk{
							s: p, e: q, kind: KindHardTruncated,
							oversize: true, truncated: true, note: NoteHardTruncated,
						})
						p = q
					}
				}
			}
			flushClause()
		}
	}
	flushCur()

	out := make([]model.Chunk, 0, len(raw))
	for i, c := range raw {
		out = append(out, model.Chunk{
			ID:        fmt.Sprintf("%s#%d", d.ID, i),
			DocID:     d.ID,
			Text:      string(r[c.s:c.e]),
			Start:     c.s,
			End:       c.e,
			Kind:      c.kind,
			Oversize:  c.oversize,
			Truncated: c.truncated,
			Note:      c.note,
		})
	}
	return out, nil
}

// RenderWithNote 返回送入提示词的块文本：有标记文案时追加一行 Note，
// 使模型明确知道该块是超长整句或硬切片段；无 Note 时等价于 Chunk.Text。
func RenderWithNote(c model.Chunk) string {
	if c.Note == "" {
		return c.Text
	}
	return c.Text + "\n" + c.Note
}
