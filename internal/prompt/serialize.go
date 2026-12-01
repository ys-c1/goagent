package prompt

import (
	"encoding/json"
	"fmt"
	"strings"

	"goagent/internal/chunk"
)

// Scheme 是表格的线性化方案。
//
// Flat 不做任何边界标记；其余六个方案各用一种边界表示法，
// 与 BoundaryRepresentations 一一对应。
type Scheme string

const (
	SchemeFlat    Scheme = "flat"    // 基线：所有单元格按行优先用空格拼接，无换行
	SchemeTab     Scheme = "tab"     // 空白几何：制表符分列、换行分行
	SchemePipe    Scheme = "pipe"    // 标点分隔符：竖线分列、换行分行
	SchemeBracket Scheme = "bracket" // 成对定界符：每格方括号、换行分行
	SchemeLabeled Scheme = "labeled" // 显式索引标签：rIcJ=值、换行分行
	SchemeDims    Scheme = "dims"    // 维度声明：表头 R x C + 行优先顺序
	SchemeJSON    Scheme = "json"    // 结构化语法：JSON 嵌套数组
)

// AllSchemes 是实验臂全集：1 个无边界基线 + 6 个有边界方案。
var AllSchemes = []Scheme{
	SchemeFlat, SchemeTab, SchemePipe, SchemeBracket, SchemeLabeled, SchemeDims, SchemeJSON,
}

// BoundarySchemes 是保留行列边界的方案集合。
var BoundarySchemes = []Scheme{
	SchemeTab, SchemePipe, SchemeBracket, SchemeLabeled, SchemeDims, SchemeJSON,
}

// BoundaryRepresentation 是一种边界表示法：读者据以分辨行列的文本信号类别。
// 方案集合与它一一对应，因此方案数等于可用的边界表示法数。
type BoundaryRepresentation struct {
	ID     string
	Name   string
	Device string
	Scheme Scheme
}

// BoundaryRepresentations 是可用的六种边界表示法。
//
// 计入标准：必须是独立于单元格载荷的文本装置、能标记至少一个轴、
// 且不依赖渲染或代码执行。复合写法（Markdown 表格、HTML table、
// CSV 引号转义、坐标式单元格值）不是新表示法：它们是下列类别的组合
// 或把结构泄进载荷，故不增加表示法数量。
var BoundaryRepresentations = []BoundaryRepresentation{
	{ID: "R1", Name: "空白几何", Device: "制表符分列、换行分行", Scheme: SchemeTab},
	{ID: "R2", Name: "标点分隔符", Device: "竖线分列、换行分行", Scheme: SchemePipe},
	{ID: "R3", Name: "成对定界符", Device: "每格方括号、换行分行", Scheme: SchemeBracket},
	{ID: "R4", Name: "显式索引标签", Device: "rIcJ=值、换行分行", Scheme: SchemeLabeled},
	{ID: "R5", Name: "维度声明", Device: "表头 RxC + 行优先顺序", Scheme: SchemeDims},
	{ID: "R6", Name: "结构化语法", Device: "JSON 嵌套数组", Scheme: SchemeJSON},
}

// SchemeName 返回方案的中文名。
func SchemeName(s Scheme) string {
	switch s {
	case SchemeFlat:
		return "拼接(无边界)"
	case SchemeTab:
		return "制表符"
	case SchemePipe:
		return "竖线"
	case SchemeBracket:
		return "方括号"
	case SchemeLabeled:
		return "索引标签"
	case SchemeDims:
		return "维度声明"
	case SchemeJSON:
		return "JSON"
	}
	return string(s)
}

// Table 是一张矩形表。Rows[i][j] 是第 i 行第 j 列（均从 0 起）。
type Table struct {
	Rows [][]string
}

// Shape 返回行列数并检查是否为非空矩形表。
func (t Table) Shape() (rows, cols int, err error) {
	if len(t.Rows) == 0 {
		return 0, 0, fmt.Errorf("空表")
	}
	cols = len(t.Rows[0])
	if cols == 0 {
		return 0, 0, fmt.Errorf("空行")
	}
	for i, r := range t.Rows {
		if len(r) != cols {
			return 0, 0, fmt.Errorf("第 %d 行列数 %d，与首行 %d 不一致", i, len(r), cols)
		}
	}
	return len(t.Rows), cols, nil
}

func (t Table) flat() string {
	var b strings.Builder
	for _, row := range t.Rows {
		for _, cell := range row {
			b.WriteString(cell)
		}
	}
	return b.String()
}

// Serialize 按方案把表线性化。
//
// 所有有边界方案都以换行分行；差异在于列边界与结构标记的表示法。
func (t Table) Serialize(s Scheme) (string, error) {
	rows, cols, err := t.Shape()
	if err != nil {
		return "", err
	}
	switch s {
	case SchemeFlat:
		return t.flat(), nil
	case SchemeTab:
		lines := make([]string, rows)
		for i := range t.Rows {
			lines[i] = strings.Join(t.Rows[i], "\t")
		}
		return strings.Join(lines, "\n"), nil
	case SchemePipe:
		lines := make([]string, rows)
		for i := range t.Rows {
			lines[i] = strings.Join(t.Rows[i], " | ")
		}
		return strings.Join(lines, "\n"), nil
	case SchemeBracket:
		lines := make([]string, rows)
		for i, row := range t.Rows {
			var b strings.Builder
			for _, cell := range row {
				b.WriteString("[")
				b.WriteString(cell)
				b.WriteString("]")
			}
			lines[i] = b.String()
		}
		return strings.Join(lines, "\n"), nil
	case SchemeLabeled:
		lines := make([]string, rows)
		for i, row := range t.Rows {
			cells := make([]string, cols)
			for j, cell := range row {
				cells[j] = fmt.Sprintf("r%dc%d=%s", i+1, j+1, cell)
			}
			lines[i] = strings.Join(cells, "; ")
		}
		return strings.Join(lines, "\n"), nil
	case SchemeDims:
		return fmt.Sprintf("%dx%d: %s", rows, cols, t.flat()), nil
	case SchemeJSON:
		b, err := json.Marshal(t.Rows)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	return "", fmt.Errorf("未知方案 %q", s)
}

// ContentTokens 是单元格载荷本身的 token 数，不含任何分隔或标记。
// 按无分隔拼接后整体估算，避免逐格取整把边界开销算成负值。
func (t Table) ContentTokens() int {
	var b strings.Builder
	for _, row := range t.Rows {
		for _, cell := range row {
			b.WriteString(cell)
		}
	}
	return chunk.EstimateTokens(b.String())
}

// SerializedTokens 是整张表序列化后的 token 数。
func (t Table) SerializedTokens(s Scheme) (int, error) {
	str, err := t.Serialize(s)
	if err != nil {
		return 0, err
	}
	return chunk.EstimateTokens(str), nil
}

// OverheadTokens 是边界开销：序列化 token 数减去单元格载荷 token 数。
// 它包含列分隔符、行分隔符、包装符与表头，正是“边界预算”的来源。
func (t Table) OverheadTokens(s Scheme) (int, error) {
	total, err := t.SerializedTokens(s)
	if err != nil {
		return 0, err
	}
	return total - t.ContentTokens(), nil
}

// ChunkPrefix 模拟检索块编号前缀，所有方案相同，用于预算比较。
const ChunkPrefix = "[kb#0] "

// ChunkTokens 是一块（一张表）序列化后进入提示词的 token 数。
func (t Table) ChunkTokens(s Scheme) (int, error) {
	str, err := t.Serialize(s)
	if err != nil {
		return 0, err
	}
	return chunk.EstimateTokens(ChunkPrefix + str), nil
}

// BudgetLine 是一个方案在给定预算下能装多少块。
type BudgetLine struct {
	Scheme         Scheme
	PerChunkTokens int // 单块总 token（含前缀）
	ContentTokens  int // 单块载荷 token
	OverheadTokens int // 单块边界/分隔 token
	MaxChunks      int // budget / PerChunkTokens
	SeparatorShare float64
}

// Budget 计算整表逐块进入固定预算时的容量。
// 块之间不共享表头：每块独立序列化，因此标签/表头开销随块数重复。
func (t Table) Budget(s Scheme, budget int) BudgetLine {
	per, err := t.ChunkTokens(s)
	if err != nil || per == 0 {
		return BudgetLine{Scheme: s}
	}
	content := t.ContentTokens() + chunk.EstimateTokens(ChunkPrefix)
	overhead := per - content
	if overhead < 0 {
		overhead = 0
	}
	return BudgetLine{
		Scheme:         s,
		PerChunkTokens: per,
		ContentTokens:  content,
		OverheadTokens: overhead,
		MaxChunks:      budget / per,
		SeparatorShare: float64(overhead) / float64(per),
	}
}
