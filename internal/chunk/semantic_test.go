package chunk

import (
	"strings"
	"testing"

	"goagent/internal/model"
)

// 与 artifacts/audit/chunk_audit.py 中 E30/E120 完全一致的锚点示例。
const (
	anchorE30 = "检索回来的文本块只截到半句时，模型往往无法确定动作的责任方。"
	anchorE120 = "当检索召回的文本块在固定长度窗口处被从句子中间截断时，" +
		"块首只能看到上一句的后半截而块尾只能留下本句的前半段，" +
		"模型即使读完整个上下文也难以还原主语、谓语与关键约束，" +
		"因此切分必须先按句末标点严格对齐，" +
		"再对超过上限的超长句单独成块并打上截断标记。"
)

func TestAnchorExampleLengths(t *testing.T) {
	if got := len([]rune(anchorE30)); got != 30 {
		t.Fatalf("E30 应为 30 rune，实为 %d", got)
	}
	if got := len([]rune(anchorE120)); got != 120 {
		t.Fatalf("E120 应为 120 rune，实为 %d", got)
	}
}

func TestSemanticSplitAnchor30(t *testing.T) {
	d := model.Doc{ID: "e30", Text: anchorE30}

	// cap=30：句子恰好等于上限，严格可行，单块、无标记。
	cs, err := SemanticSplit(d, SemanticOptions{MaxChars: 30, HardMax: 480})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("cap=30 应单块，实为 %d", len(cs))
	}
	c := cs[0]
	if c.Text != anchorE30 || c.Start != 0 || c.End != 30 {
		t.Fatalf("块区间/文本不符：%+v", c)
	}
	if c.Oversize || c.Truncated || c.Note != "" || c.Kind != KindNormal {
		t.Fatalf("等长边界不应带标记：%+v", c)
	}

	// cap=20：30 字句超过目标上限但远低于 HardMax → 整句单独成块 + 超长标记，不硬切。
	cs, err = SemanticSplit(d, SemanticOptions{MaxChars: 20, HardMax: 480})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("超长句应单独成块，实为 %d 块", len(cs))
	}
	c = cs[0]
	if c.Kind != KindOversizeSentence || !c.Oversize || c.Truncated {
		t.Fatalf("应为 oversize_sentence 且未硬截断：%+v", c)
	}
	if c.Text != anchorE30 {
		t.Fatal("超长句必须整句保留，不得切开")
	}
	if !strings.Contains(c.Note, "截断标记") {
		t.Fatalf("应打截断/超长标记，Note=%q", c.Note)
	}
	if got := RenderWithNote(c); !strings.HasPrefix(got, anchorE30) || !strings.Contains(got, c.Note) {
		t.Fatal("RenderWithNote 应在块文后追加标记")
	}
}

func TestSemanticSplitAnchor120(t *testing.T) {
	d := model.Doc{ID: "e120", Text: anchorE120}

	cs, err := SemanticSplit(d, DefaultSemanticOptions()) // MaxChars=120
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].Kind != KindNormal || cs[0].Oversize {
		t.Fatalf("cap=120 时 120 字句应严格单块：%+v", cs)
	}

	// cap=60：120 字句撑破目标上限 → 整句独立块并打标记（对齐优先于 cap）。
	cs, err = SemanticSplit(d, SemanticOptions{MaxChars: 60, HardMax: 480})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("应整句一块，实为 %d", len(cs))
	}
	c := cs[0]
	if len([]rune(c.Text)) != 120 || c.Kind != KindOversizeSentence || !c.Oversize {
		t.Fatalf("120 字句应作为 oversize_sentence 完整输出：kind=%s len=%d over=%v",
			c.Kind, len([]rune(c.Text)), c.Oversize)
	}
}

func TestSemanticSplitPackingPartitionAndEdges(t *testing.T) {
	text := "计费规则按租户隔离。租户超限返回429。重试必须带幂等键，否则可能重复扣费。日志保留三十天。"
	d := model.Doc{ID: "kb", Text: text}
	cs, err := SemanticSplit(d, SemanticOptions{MaxChars: 24, HardMax: 480})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) < 2 {
		t.Fatalf("cap=24 应切成多块，实为 %d", len(cs))
	}
	// 严格分区还原。
	var joined strings.Builder
	for i, c := range cs {
		joined.WriteString(c.Text)
		if i > 0 {
			if cs[i-1].End != c.Start {
				t.Fatalf("块 %d 与 %d 区间不相接：%+v %+v", i-1, i, cs[i-1], c)
			}
		}
		if c.ID == "" || c.DocID != "kb" {
			t.Fatalf("ID/DocID 缺失：%+v", c)
		}
	}
	if joined.String() != text {
		t.Fatal("所有块拼接必须严格还原原文")
	}
	if cs[0].Start != 0 || cs[len(cs)-1].End != len([]rune(text)) {
		t.Fatal("首尾区间越界")
	}
	// 普通块不得超过 cap，且边界必须落在句末标记之后（整句装箱）。
	for _, c := range cs {
		if c.Kind == KindNormal {
			if l := len([]rune(c.Text)); l > 24 {
				t.Fatalf("普通块超过 cap：len=%d %q", l, c.Text)
			}
			last := []rune(c.Text)[len([]rune(c.Text))-1]
			if !strings.ContainsRune(SentenceMarkers, last) {
				t.Fatalf("普通块尾不是句末标记：%q (last=%q)", c.Text, last)
			}
		}
	}
}

func TestSemanticSplitLongTailPaths(t *testing.T) {
	// 409 字的逗号链单句（≤ HardMax=480）：整句独立成块 + oversize 标记。
	longTail := strings.Repeat("系统在高并发下保证幂等，", 34) + "。"
	if l := len([]rune(longTail)); l != 409 {
		t.Fatalf("构造句长异常：%d", l)
	}
	cs, err := SemanticSplit(model.Doc{ID: "t", Text: longTail},
		SemanticOptions{MaxChars: 120, HardMax: 480})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].Kind != KindOversizeSentence || cs[0].Truncated {
		t.Fatalf("409 字句应走 oversize_sentence 且不硬切：%+v", cs)
	}
	if cs[0].Text != longTail {
		t.Fatal("超长句文本必须完整")
	}

	// 550 字、每 11 字一个逗号的单句（> HardMax）：降级到子句装箱，
	// 不产生硬截断片，所有普通块 ≤ MaxChars 且分区还原。
	commaLong := strings.Repeat("一二三四五六七八九十，", 50) // 50*11=550
	cs, err = SemanticSplit(model.Doc{ID: "c", Text: commaLong},
		SemanticOptions{MaxChars: 120, HardMax: 480})
	if err != nil {
		t.Fatal(err)
	}
	var joined strings.Builder
	hard := 0
	for _, c := range cs {
		joined.WriteString(c.Text)
		if c.Kind == KindHardTruncated {
			hard++
		}
		if c.Kind == KindClausePack && len([]rune(c.Text)) > 120 {
			t.Fatalf("子句装箱块超 cap：%d", len([]rune(c.Text)))
		}
	}
	if hard != 0 {
		t.Fatalf("逗号可对齐时不应出现硬截断片，实为 %d", hard)
	}
	if joined.String() != commaLong {
		t.Fatal("子句降级路径必须还原原文")
	}

	// 600 字无任何标点的原子（> HardMax）：只能定长硬切，逐片打 Truncated 标记。
	monster := strings.Repeat("甲", 600)
	cs, err = SemanticSplit(model.Doc{ID: "m", Text: monster},
		SemanticOptions{MaxChars: 120, HardMax: 480})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 {
		t.Fatalf("600 字无标点应硬切为 2 片，实为 %d", len(cs))
	}
	var j2 strings.Builder
	for _, c := range cs {
		j2.WriteString(c.Text)
		if c.Kind != KindHardTruncated || !c.Truncated || !c.Oversize || c.Note == "" {
			t.Fatalf("硬切片必须带 truncated 标记：%+v", c)
		}
		if l := len([]rune(c.Text)); l > 480 {
			t.Fatalf("硬切片超过 HardMax：%d", l)
		}
	}
	if j2.String() != monster {
		t.Fatal("硬切路径必须还原原文")
	}
}

func TestSemanticSplitBadOptions(t *testing.T) {
	if _, err := SemanticSplit(model.Doc{Text: "x"}, SemanticOptions{MaxChars: 0, HardMax: 10}); err == nil {
		t.Fatal("MaxChars<=0 应报错")
	}
	if _, err := SemanticSplit(model.Doc{Text: "x"}, SemanticOptions{MaxChars: 100, HardMax: 50}); err == nil {
		t.Fatal("HardMax<MaxChars 应报错")
	}
	cs, err := SemanticSplit(model.Doc{ID: "e", Text: ""}, DefaultSemanticOptions())
	if err != nil || cs != nil {
		t.Fatalf("空文档应返回 nil,nil：cs=%v err=%v", cs, err)
	}
}

// TestLegacyWindowSplitCutsMidSentence 刻画旧窗口实现的固有缺陷：
// 130 个“甲”加句末句号、size=120、overlap=0 时，两个块的边缘都落在句子内部。
func TestLegacyWindowSplitCutsMidSentence(t *testing.T) {
	text := strings.Repeat("甲", 130) + "。"
	cs, err := Split(model.Doc{ID: "legacy", Text: text}, 120, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 {
		t.Fatalf("应切 2 块，实为 %d", len(cs))
	}
	firstLast := []rune(cs[0].Text)[len([]rune(cs[0].Text))-1]
	secondFirst := []rune(cs[1].Text)[0]
	if strings.ContainsRune("。！？\n", firstLast) {
		t.Fatalf("第一块结尾不应是句末标记：%q", firstLast)
	}
	if strings.ContainsRune("。！？\n", secondFirst) {
		t.Fatalf("第二块开头不应是句末标记：%q", secondFirst)
	}
}
