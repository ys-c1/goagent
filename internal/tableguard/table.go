// Package tableguard 把 Markdown 表格作为结构单元做切分保护的实验包。
//
// 基线策略 naive_window 直接调用线上同款 internal/chunk.Split（字符窗口 +
// 句末回退，默认 120/24），不具备表格语法感知；其余策略对应四种可用的
// 表格替代表示（见 AvailableRepresentations），每种表示导出一种降级手法。
package tableguard

import (
	"fmt"
	"strings"
)

// CanonicalHeader 是四组实验表共用的规范列名（真值）。
// 刻意设置两个类型相近的数值列“库存/单价”：表头丢失后，
// 仅凭单元格类型无法稳定区分二者，列认错因此可观测、可复核。
var CanonicalHeader = []string{"编号", "库存", "单价", "状态"}

// BlockCap 是题目给定的块长上限（字符/rune），与 api.DefaultOptions 的 ChunkSize 一致。
const BlockCap = 120

// DefaultOverlap 与 api.DefaultOptions 的 Overlap 一致。
const DefaultOverlap = 24

// Table 是一张关系表：表头 + 数据行。
type Table struct {
	ID     string     `json:"id"`
	Group  int        `json:"group_rows"` // 行数组别（6/12/25/50）
	Seed   int64      `json:"seed"`
	Title  string     `json:"title"`
	Header []string   `json:"header"`
	Rows   [][]string `json:"rows"`
	Note   string     `json:"note,omitempty"`
}

// RuneLen 返回字符串的字符（rune）数——与 chunk.Split 的计长口径一致。
func RuneLen(s string) int { return len([]rune(s)) }

// MarkdownCompact 渲染无填充、竖线紧贴单元格的紧凑 Markdown 表格：
//
//	|编号|库存|单价|状态|
//	|---|---|---|---|
//	|W1|120|39|在库|
//
// 这是基线切分器实际吃到的原文。
func (t *Table) MarkdownCompact() string {
	var b strings.Builder
	b.WriteString("|" + strings.Join(t.Header, "|") + "|\n")
	seps := make([]string, len(t.Header))
	for i := range seps {
		seps[i] = "---"
	}
	b.WriteString("|" + strings.Join(seps, "|") + "|\n")
	for _, r := range t.Rows {
		b.WriteString("|" + strings.Join(r, "|") + "|\n")
	}
	return b.String()
}

// MarkdownSpaced 渲染常见的带单空格形式（仅用于报告展示）。
func (t *Table) MarkdownSpaced() string {
	render := func(cells []string) string {
		out := make([]string, len(cells))
		for i, c := range cells {
			out[i] = " " + c + " "
		}
		return "|" + strings.Join(out, "|") + "|"
	}
	var b strings.Builder
	b.WriteString(render(t.Header) + "\n")
	seps := make([]string, len(t.Header))
	for i := range seps {
		seps[i] = " --- "
	}
	b.WriteString("|" + strings.Join(seps, "|") + "|\n")
	for _, r := range t.Rows {
		b.WriteString(render(r) + "\n")
	}
	return b.String()
}

// CSV 渲染为逗号分隔文本（本实验单元格无逗号/引号）。
func (t *Table) CSV() string {
	lines := []string{strings.Join(t.Header, ",")}
	for _, r := range t.Rows {
		lines = append(lines, strings.Join(r, ","))
	}
	return strings.Join(lines, "\n") + "\n"
}

// HeaderLine 返回紧凑 Markdown 的表头行（不含换行）。
func (t *Table) HeaderLine() string { return "|" + strings.Join(t.Header, "|") + "|" }

// Length 返回整表紧凑 Markdown 的 rune 数（含换行）。
func (t *Table) Length() int { return RuneLen(t.MarkdownCompact()) }

// CanonicalGroups 是题目指定的四组行数；6 与 50 为题目点名的示例表。
var CanonicalGroups = []int{6, 12, 25, 50}

// 确定性词表，保证实验可复现且列类型信号清晰。
var statusPool = []string{"在库", "在库", "在库", "紧缺", "补货", "冻结"}

// lcg 是确定性线性同余发生器，避免依赖随机种子的库行为。
type lcg struct{ state uint64 }

func newLCG(seed int64) *lcg { return &lcg{state: uint64(seed)*2862933555777941757 + 1} }

func (g *lcg) next() uint64 {
	g.state = g.state*6364136223846793005 + 1442695040888963407
	return g.state >> 33
}

func (g *lcg) Intn(n int) int { return int(g.next() % uint64(n)) }

// NewCanonicalTable 生成指定行数的规范实验表（仓储库存语义，4 列）。
// 同参数永远同表。6 行组采用短单元格：紧凑 Markdown 约 130 字符，
// 在 ChunkSize=120/Overlap=24（step=96）下恰好被切成两块，
// 复现题述“六行表切成两块、后块无表头、数值列被认错”的事故。
func NewCanonicalTable(rowCount int) *Table {
	t := &Table{
		ID:     fmt.Sprintf("tbl-g%d", rowCount),
		Group:  rowCount,
		Seed:   int64(rowCount * 7919),
		Title:  fmt.Sprintf("仓库库存表（%d 行示例）", rowCount),
		Header: append([]string(nil), CanonicalHeader...),
	}
	for i := 0; i < rowCount; i++ {
		stock := 20 + (i*53+rowCount*11)%480 // 20..499，2-3 位
		price := 5 + (i*37+rowCount*13)%260  // 5..264，1-3 位，与库存值域重叠
		status := statusPool[(i*5+rowCount)%len(statusPool)]
		t.Rows = append(t.Rows, []string{
			fmt.Sprintf("W%d", i+1),
			fmt.Sprintf("%d", stock),
			fmt.Sprintf("%d", price),
			status,
		})
	}
	t.Note = canonicalNote(rowCount)
	return t
}

func canonicalNote(n int) string {
	switch n {
	case 6:
		return "题述事故复现表：紧凑 Markdown 在 120/24 窗口下恰切两块，后块无表头"
	case 50:
		return "长表压力样例：整表远超 120 上限，必须切分并启用保护手法"
	default:
		return fmt.Sprintf("四组行数对照之一（%d 行）", n)
	}
}

// SmallFitWitness 是块长 120 下“整表不切即可容纳”的最小见证表：
// 4 行 × 3 列，紧凑渲染约 65 字符，用于证明原子保全的充分条件 L≤B。
func SmallFitWitness() *Table {
	return &Table{
		ID:     "tbl-fit4",
		Group:  4,
		Seed:   42,
		Title:  "整表可容纳见证表（4 行 3 列）",
		Header: []string{"姓名", "部门", "得分"},
		Rows: [][]string{
			{"甲", "研发", "91"},
			{"乙", "产品", "87"},
			{"丙", "研发", "95"},
			{"丁", "市场", "78"},
		},
		Note: "L≤120：原子整表块满足窗口契约且结构完整",
	}
}

// CorpusVariant 是证明用语料中的一张变体表。
type CorpusVariant struct {
	Table *Table `json:"table"`
	Kind  string `json:"kind"` // "group" | "fit"
}

// NewProofCorpus 构造丢表头比例恒等式的验证语料：
// 四个行数组各 10 个种子变体（40 张）+ 8 张可整块容纳的小表（3 列）。
func NewProofCorpus() []CorpusVariant {
	var out []CorpusVariant
	for _, n := range CanonicalGroups {
		for v := 0; v < 10; v++ {
			out = append(out, CorpusVariant{Table: NewVariantTable(n, int64(1000+n*31+v*17)), Kind: "group"})
		}
	}
	schemas := [][]string{
		{"姓名", "部门", "得分"},
		{"城市", "天气", "温度"},
		{"商品", "库存", "单价"},
	}
	vocab := map[string][]string{
		"姓名": {"甲", "乙", "丙", "丁", "戊"},
		"部门": {"研发", "产品", "市场", "运营"},
		"天气": {"晴", "雨", "多云", "雪"},
		"城市": {"北京", "上海", "广州", "成都"},
		"商品": {"铅笔", "笔记本", "订书机", "文件夹"},
		"状态": {"在库", "紧缺", "补货"},
	}
	for v := 0; v < 8; v++ {
		h := schemas[v%len(schemas)]
		t := &Table{ID: fmt.Sprintf("tbl-fit-v%d", v), Group: 3 + v%2, Seed: int64(9000 + v), Header: append([]string(nil), h...)}
		g := newLCG(t.Seed)
		nrows := 3 + v%2 // 3..4 行
		for i := 0; i < nrows; i++ {
			row := make([]string, len(h))
			for j, col := range h {
				switch col {
				case "得分", "温度", "库存", "单价":
					row[j] = fmt.Sprintf("%d", 5+g.Intn(95))
				default:
					pool := vocab[col]
					if pool == nil {
						pool = []string{"X", "Y"}
					}
					row[j] = pool[g.Intn(len(pool))]
				}
			}
			t.Rows = append(t.Rows, row)
		}
		out = append(out, CorpusVariant{Table: t, Kind: "fit"})
	}
	return out
}

// NewVariantTable 生成带宽度扰动的同构表（沿用 4 列语义 schema）：
// 编号样式 W/T 与补零变化、库存/单价值域扩大到 1..4 位、状态词扰动。
func NewVariantTable(rowCount int, seed int64) *Table {
	g := newLCG(seed)
	t := &Table{
		ID:     fmt.Sprintf("tbl-v-%d-%d", rowCount, seed),
		Group:  rowCount,
		Seed:   seed,
		Header: append([]string(nil), CanonicalHeader...),
	}
	statuses := []string{"在库", "紧缺", "补货", "冻结"}
	prefix := []string{"W", "T", "SKU"}[g.Intn(3)]
	pad := g.Intn(2) == 0
	for i := 0; i < rowCount; i++ {
		var id string
		if pad {
			id = fmt.Sprintf("%s%03d", prefix, i+1)
		} else {
			id = fmt.Sprintf("%s%d", prefix, i+1)
		}
		t.Rows = append(t.Rows, []string{
			id,
			fmt.Sprintf("%d", 1+g.Intn(9999)),
			fmt.Sprintf("%d", 1+g.Intn(9999)),
			statuses[g.Intn(len(statuses))],
		})
	}
	return t
}
