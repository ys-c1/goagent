package tableguard

import (
	"encoding/json"
	"fmt"
	"strings"

	"goagent/internal/chunk"
	"goagent/internal/model"
)

// Block 是一次切分产出的评测/保护块。
type Block struct {
	ID           string `json:"id"`
	Text         string `json:"text"`
	Runes        int    `json:"runes"`
	HasHeader    bool   `json:"has_header"`     // 块内是否自带真值表头（或等价列键）
	HeaderLine   string `json:"header_line,omitempty"`
	Kind         string `json:"kind"`           // header | data | record
	RowSpan      [2]int `json:"row_span,omitempty"` // 覆盖的数据行下标（0-based，含端点）
}

// Strategy 是一种切分/保护手法。
type Strategy struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Rep         string `json:"representation"` // 对应的替代表示
	Protected   bool   `json:"protected"`
	Description string `json:"description"`
	// Split 把表切成块；B 为块长上限（rune）。
	Split func(t *Table, B int) []Block `json:"-"`
}

// AvailableRepresentations 列出管线实际可用、且满足保护三条件的表格替代表示。
//
// 三条件：
//  1. 无损：可由该表示唯一重建表头与全部行；
//  2. 可按原子单元（行/记录）在 B=120 内分组切分；
//  3. 自描述：每个产出块自带列名（重复表头或记录键），不依赖邻块。
//
// TSV 与 CSV 仅分隔符不同、语法同构，计为一种；转置列式表示在 50 行时
// 单列值列表自身就超过 B，会把同一问题搬进列内，不满足条件 2，故不计入。
func AvailableRepresentations() []string {
	return []string{
		"markdown-header-repeat", // 表示①：Markdown 网格 + 每块重复表头/分隔线
		"csv-header-repeat",      // 表示②：CSV 紧凑分隔值 + 每块重复表头行
		"kv-records",              // 表示③：逐行键值记录（列名=值）
		"jsonl-records",          // 表示④：JSON Lines 对象（键即列名）
	}
}

// Strategies 返回评测矩阵中的全部条件：
// 1 个无保护基线（现状字符窗口）+ 1 个原子整块理想参照 + K=4 种降级手法。
// 降级手法数 K 严格等于 AvailableRepresentations 的长度。
func Strategies(B int) []Strategy {
	return []Strategy{
		{
			Key:         "naive_window",
			Name:        "基线：字符窗口切分（无表格感知）",
			Rep:         "raw-character-window",
			Protected:   false,
			Description: "直接调用 internal/chunk.Split(120,24)，按字符窗口与句末回退切分；表格不是结构单元，表头只在首块。",
			Split:       splitNaive,
		},
		{
			Key:         "atomic_whole",
			Name:        "理想参照：整表原子不切",
			Rep:         "whole-markdown",
			Protected:   true,
			Description: "把整张 Markdown 表作为一个不可分割块；结构完整，但长度可能顶破 B（代价证据）。",
			Split:       splitAtomic,
		},
		{
			Key:         "t1_md_repeat",
			Name:        "降级手法 T1：Markdown 行组切分 + 表头重复",
			Rep:         AvailableRepresentations()[0],
			Protected:   true,
			Description: "以行为原子边界按 B 分组，每个行组前重复表头行与分隔线；每块都是完整表格片段。",
			Split:       splitMDRepeat,
		},
		{
			Key:         "t2_csv_repeat",
			Name:        "降级手法 T2：CSV 行组切分 + 表头重复",
			Rep:         AvailableRepresentations()[1],
			Protected:   true,
			Description: "改用紧凑 CSV 表示（去掉竖线/填充），按行分组并在每块重复 CSV 表头行。",
			Split:       splitCSVRepeat,
		},
		{
			Key:         "t3_kv_records",
			Name:        "降级手法 T3：逐行键值记录",
			Rep:         AvailableRepresentations()[2],
			Protected:   true,
			Description: "每行展开为 [行号] 列名=值; 列名=值 的自描述记录，按完整记录分组；列名随每行携带。",
			Split:       splitKVRecords,
		},
		{
			Key:         "t4_jsonl_records",
			Name:        "降级手法 T4：JSON Lines 记录",
			Rep:         AvailableRepresentations()[3],
			Protected:   true,
			Description: "每行序列化为一个 JSON 对象（键为列名），按完整记录分组；机器可读性最好。",
			Split:       splitJSONLRecords,
		},
	}
}

// DegradationCount 返回降级手法数（= 可用替代表示数）。
func DegradationCount() int { return len(AvailableRepresentations()) }

// splitNaive 复用仓库真实切分器；Overlap 取默认 24（step=96）。
func splitNaive(t *Table, B int) []Block {
	chunks, err := chunk.Split(model.Doc{ID: t.ID, Text: t.MarkdownCompact()}, B, DefaultOverlap)
	if err != nil {
		panic(fmt.Sprintf("naive split failed: %v", err))
	}
	hline := t.HeaderLine()
	out := make([]Block, 0, len(chunks))
	for i, c := range chunks {
		out = append(out, Block{
			ID:        fmt.Sprintf("%s-naive-%d", t.ID, i),
			Text:      c.Text,
			Runes:     RuneLen(c.Text),
			HasHeader: strings.Contains(c.Text, hline),
			Kind:      "window",
			RowSpan:   [2]int{-1, -1},
		})
	}
	return out
}

// splitAtomic 整表一块，不做长度约束。
func splitAtomic(t *Table, B int) []Block {
	text := t.MarkdownCompact()
	return []Block{{
		ID:        t.ID + "-atomic",
		Text:      text,
		Runes:     RuneLen(text),
		HasHeader: true,
		Kind:      "atomic",
		RowSpan:   [2]int{0, len(t.Rows) - 1},
	}}
}

// groupUnits 贪心把原子单元（每行一段文本，含结尾换行）装入块，
// 每块可带固定前缀 prefix（如表头）。返回每块文本与其覆盖行下标区间。
func groupUnits(t *Table, B int, prefix func() string, unit func(i int) string) []Block {
	var blocks []Block
	cur := prefix()
	curStart := 0
	flush := func(end int) {
		text := cur
		blocks = append(blocks, Block{
			ID:       "",
			Text:     text,
			Runes:    RuneLen(text),
			Kind:     "rowgroup",
			RowSpan:  [2]int{curStart, end},
		})
	}
	for i := 0; i < len(t.Rows); i++ {
		u := unit(i)
		if RuneLen(cur)+RuneLen(u) > B && RuneLen(cur) > RuneLen(prefix()) {
			flush(i - 1)
			cur = prefix()
			curStart = i
		}
		cur += u
	}
	if strings.TrimSpace(cur) != "" {
		flush(len(t.Rows) - 1)
	}
	for i := range blocks {
		blocks[i].ID = fmt.Sprintf("%s-g%d-%s-%d", t.ID, t.Group, "rg", i)
		blocks[i].HasHeader = true
	}
	return blocks
}

// splitMDRepeat T1：每块 = 表头行 + 分隔线 + 若干完整数据行。
func splitMDRepeat(t *Table, B int) []Block {
	h := t.HeaderLine() + "\n" + mdSepLine(len(t.Header)) + "\n"
	blocks := groupUnits(t, B, func() string { return h }, func(i int) string {
		return "|" + strings.Join(t.Rows[i], "|") + "|\n"
	})
	for i := range blocks {
		blocks[i].Kind = "md-repeat"
		blocks[i].HasHeader = strings.Contains(blocks[i].Text, t.HeaderLine())
		blocks[i].ID = fmt.Sprintf("%s-t1-%d", t.ID, i)
	}
	return blocks
}

func mdSepLine(n int) string {
	seps := make([]string, n)
	for i := range seps {
		seps[i] = "---"
	}
	return "|" + strings.Join(seps, "|") + "|"
}

// splitCSVRepeat T2：每块 = CSV 表头 + 若干 CSV 数据行。
func splitCSVRepeat(t *Table, B int) []Block {
	h := strings.Join(t.Header, ",") + "\n"
	blocks := groupUnits(t, B, func() string { return h }, func(i int) string {
		return strings.Join(t.Rows[i], ",") + "\n"
	})
	for i := range blocks {
		blocks[i].Kind = "csv-repeat"
		blocks[i].HasHeader = strings.HasPrefix(blocks[i].Text, h)
		blocks[i].ID = fmt.Sprintf("%s-t2-%d", t.ID, i)
	}
	return blocks
}

// kvRecord 把第 i 行渲染为自描述键值记录（不含换行）。
func kvRecord(t *Table, i int) string {
	parts := make([]string, 0, len(t.Header))
	for j, h := range t.Header {
		parts = append(parts, h+"="+t.Rows[i][j])
	}
	return fmt.Sprintf("[R%02d] %s", i+1, strings.Join(parts, "; "))
}

// splitKVRecords T3：按完整 KV 记录分组。
func splitKVRecords(t *Table, B int) []Block {
	var blocks []Block
	cur, curStart := "", 0
	flush := func(end int) {
		blocks = append(blocks, Block{
			Text: cur, Runes: RuneLen(cur), HasHeader: true, Kind: "kv",
			RowSpan: [2]int{curStart, end},
		})
	}
	for i := 0; i < len(t.Rows); i++ {
		u := kvRecord(t, i) + "\n"
		if RuneLen(cur)+RuneLen(u) > B && cur != "" {
			flush(i - 1)
			cur, curStart = "", i
		}
		cur += u
	}
	if cur != "" {
		flush(len(t.Rows) - 1)
	}
	for i := range blocks {
		blocks[i].ID = fmt.Sprintf("%s-t3-%d", t.ID, i)
		blocks[i].Kind = "kv-records"
	}
	return blocks
}

// jsonlRecord 把第 i 行渲染为紧凑 JSON 对象；键严格按表头顺序输出
// （不能用 map 序列化——Go 会把 map 键按字母序重排，破坏列位置）。
func jsonlRecord(t *Table, i int) string {
	var b strings.Builder
	b.WriteByte('{')
	for j, h := range t.Header {
		if j > 0 {
			b.WriteByte(',')
		}
		kh, err := json.Marshal(h)
		if err != nil {
			panic(err)
		}
		vv, err := json.Marshal(t.Rows[i][j])
		if err != nil {
			panic(err)
		}
		b.Write(kh)
		b.WriteByte(':')
		b.Write(vv)
	}
	b.WriteByte('}')
	return b.String()
}

// splitJSONLRecords T4：按完整 JSON 记录分组。
func splitJSONLRecords(t *Table, B int) []Block {
	var blocks []Block
	cur, curStart := "", 0
	flush := func(end int) {
		blocks = append(blocks, Block{
			Text: cur, Runes: RuneLen(cur), HasHeader: true, Kind: "jsonl",
			RowSpan: [2]int{curStart, end},
		})
	}
	for i := 0; i < len(t.Rows); i++ {
		u := jsonlRecord(t, i) + "\n"
		if RuneLen(cur)+RuneLen(u) > B && cur != "" {
			flush(i - 1)
			cur, curStart = "", i
		}
		cur += u
	}
	if cur != "" {
		flush(len(t.Rows) - 1)
	}
	for i := range blocks {
		blocks[i].ID = fmt.Sprintf("%s-t4-%d", t.ID, i)
		blocks[i].Kind = "jsonl-records"
	}
	return blocks
}

// BlocksFor 对一张表运行指定策略。
func BlocksFor(t *Table, key string, B int) []Block {
	for _, s := range Strategies(B) {
		if s.Key == key {
			return s.Split(t, B)
		}
	}
	panic("unknown strategy: " + key)
}
