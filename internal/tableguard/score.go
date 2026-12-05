package tableguard

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Case 是一条列识别评测用例（一个块 = 一次“模型看块认列”）。
type Case struct {
	CaseID        string   `json:"case_id"`
	GroupRows     int      `json:"group_rows"`
	TableID       string   `json:"table_id"`
	StrategyKey   string   `json:"strategy_key"`
	StrategyName  string   `json:"strategy_name"`
	Representation string  `json:"representation"`
	Protected     bool     `json:"protected"`
	Witness       bool     `json:"witness,omitempty"`
	BlockID       string   `json:"block_id"`
	BlockIndex    int      `json:"block_index"`
	BlockCount    int      `json:"block_count"`
	ChunkText     string   `json:"chunk_text"`
	TrueHeaders   []string `json:"true_headers"`
	HeaderPresent bool     `json:"header_present"`
	OfflineGuess  []string `json:"offline_guess,omitempty"`
}

// Verdict 是模型对一条用例的原始判定（由 tools/tablelab/model_eval.py 写入）。
type Verdict struct {
	CaseID        string         `json:"case_id"`
	OK            bool           `json:"ok"`
	Model         string         `json:"model"`
	RawText       string         `json:"raw_text"`
	ParsedColumns []string       `json:"parsed_columns"`
	HasHeader     *bool          `json:"has_header,omitempty"`
	Confidence    *float64       `json:"confidence,omitempty"`
	ParseError    string         `json:"parse_error,omitempty"`
	Usage         map[string]any `json:"usage,omitempty"`
	Error         string         `json:"error,omitempty"`
}

// PositionScore 是单列判定结果。
type PositionScore struct {
	Pos          int    `json:"pos"`
	TrueHeader   string `json:"true_header"`
	ModelAnswer  string `json:"model_answer"`
	AutoWrong    bool   `json:"auto_wrong"`
	ManualWrong  *bool  `json:"manual_wrong,omitempty"`
	AdjudReason  string `json:"adjudication_reason,omitempty"`
}

// CaseScore 是一条用例的评分。
type CaseScore struct {
	Case
	Verdict        Verdict        `json:"verdict"`
	Positions      []PositionScore `json:"positions"`
	AutoWrongCols  int            `json:"auto_wrong_cols"`
	ManualWrongCols int           `json:"manual_wrong_cols"`
	AutoBadCase    bool           `json:"auto_bad_case"`
	ManualBadCase  bool           `json:"manual_bad_case"`
	Scored         bool           `json:"scored"`
}

// Adjudication 是人工复核结论（由复核者逐行审阅后写入）。
type Adjudication struct {
	Positions    map[string]PositionAdjudication `json:"positions"`
	CaseNotes    map[string]string               `json:"case_notes"`
	SampleChecked []SampleCheck                  `json:"sample_checked"`
	Reviewer     string                          `json:"reviewer"`
	ReviewedAt   string                          `json:"reviewed_at"`
	Protocol     string                          `json:"protocol"`
}

type PositionAdjudication struct {
	ManualWrong bool   `json:"manual_wrong"`
	Reason      string `json:"reason"`
}

type SampleCheck struct {
	CaseID string `json:"case_id"`
	Result string `json:"result"` // correct | false_negative
	Note   string `json:"note"`
}

// normalizeAnswer 做保守归一化：去空白/标点符号、ASCII 小写。
func normalizeAnswer(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '*', '#', '`', '"', '\'', '：', ':', '，', ',', '。', '.', '（', '）', '(', ')', '【', '】', '[', ']', '　':
			continue
		}
		b.WriteRune(r)
	}
	return strings.ToLower(b.String())
}

// aliasToCanonical 把常见同义列名归一到规范真值列；表内同义集合互不相交。
var aliasToCanonical = func() map[string]string {
	m := map[string]string{}
	add := func(canon string, aliases ...string) {
		for _, a := range append([]string{canon}, aliases...) {
			m[normalizeAnswer(a)] = canon
		}
	}
	add("编号", "序号", "编码", "单号", "工单号", "代码", "id", "no", "code", "sku", "商品编号", "库存编号")
	add("库存", "库存量", "存货", "库存数量", "数量", "存量", "stock", "inventory", "qty", "quantity", "结余")
	add("单价", "价格", "售价", "单位价格", "单价元", "price", "unitprice", "报价")
	add("状态", "情况", "状态码", "status", "标识")
	add("姓名", "名字", "name")
	add("部门", "department", "dept")
	add("得分", "分数", "成绩", "score")
	add("城市", "city")
	add("天气", "weather")
	add("温度", "气温", "temperature")
	add("商品", "货物", "product")
	return m
}()

// AnswerMatchesTruth 判断模型在某位置的回答是否等于该位置真值
// （精确或命中该列的同义集合；交换两个数值列会落到对方的规范名，仍判错）。
func AnswerMatchesTruth(answer, truth string) bool {
	na, nt := normalizeAnswer(answer), normalizeAnswer(truth)
	if na == "" {
		return false
	}
	if na == nt {
		return true
	}
	if canon, ok := aliasToCanonical[na]; ok {
		return canon == truth
	}
	return false
}

// LoadCases 读 JSONL 用例。
func LoadCases(path string) ([]Case, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var cases []Case
	dec := json.NewDecoder(f)
	// JSONL：逐行解码
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var c Case
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return nil, fmt.Errorf("bad case line %q: %w", line[:min(40, len(line))], err)
		}
		cases = append(cases, c)
	}
	_ = dec
	return cases, nil
}

// LoadVerdicts 读 JSONL 判定，按 case_id 索引。
func LoadVerdicts(path string) (map[string]Verdict, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]Verdict{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var v Verdict
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			return nil, fmt.Errorf("bad verdict line: %w", err)
		}
		out[v.CaseID] = v
	}
	return out, nil
}

// LoadAdjudication 读人工复核结论（文件不存在时返回空结论）。
func LoadAdjudication(path string) (*Adjudication, error) {
	if path == "" {
		return &Adjudication{Positions: map[string]PositionAdjudication{}}, nil
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &Adjudication{Positions: map[string]PositionAdjudication{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var a Adjudication
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	if a.Positions == nil {
		a.Positions = map[string]PositionAdjudication{}
	}
	return &a, nil
}

// ScoreAll 把用例与模型判定合并评分，并叠加人工复核。
func ScoreAll(cases []Case, verdicts map[string]Verdict, adj *Adjudication) []CaseScore {
	scores := make([]CaseScore, 0, len(cases))
	for _, c := range cases {
		v, hasVerdict := verdicts[c.CaseID]
		cs := CaseScore{Case: c, Verdict: v, Scored: hasVerdict}
		if !hasVerdict {
			cs.Scored = false
		}
		ncol := len(c.TrueHeaders)
		for pos := 0; pos < ncol; pos++ {
			ans := ""
			if v.OK && pos < len(v.ParsedColumns) {
				ans = v.ParsedColumns[pos]
			}
			autoWrong := true
			if v.OK && AnswerMatchesTruth(ans, c.TrueHeaders[pos]) {
				autoWrong = false
			}
			ps := PositionScore{Pos: pos, TrueHeader: c.TrueHeaders[pos], ModelAnswer: ans, AutoWrong: autoWrong}
			key := c.CaseID + "#" + strconv.Itoa(pos)
			if ja, ok := adj.Positions[key]; ok {
				mw := ja.ManualWrong
				ps.ManualWrong = &mw
				ps.AdjudReason = ja.Reason
			}
			cs.Positions = append(cs.Positions, ps)
			if autoWrong {
				cs.AutoWrongCols++
			}
			mw := autoWrong
			if ps.ManualWrong != nil {
				mw = *ps.ManualWrong
			}
			if mw {
				cs.ManualWrongCols++
			}
		}
		cs.AutoBadCase = cs.AutoWrongCols > 0
		cs.ManualBadCase = cs.ManualWrongCols > 0
		scores = append(scores, cs)
	}
	return scores
}

// Cell 是 行数组×手法 单元的汇总。
type Cell struct {
	GroupRows        int     `json:"group_rows"`
	Witness          bool    `json:"witness"`
	StrategyKey      string  `json:"strategy_key"`
	StrategyName     string  `json:"strategy_name"`
	Representation  string  `json:"representation"`
	Protected        bool    `json:"protected"`
	Cases            int     `json:"cases"`
	ScoredCases      int     `json:"scored_cases"`
	JudgedColumns    int     `json:"judged_columns"`
	AutoWrongCols    int     `json:"auto_wrong_cols"`
	ManualWrongCols  int     `json:"manual_wrong_cols"`
	AutoBadCases     int     `json:"auto_bad_cases"`
	ManualBadCases   int     `json:"manual_bad_cases"`
	AutoErrRate      float64 `json:"auto_err_rate"`
	ManualErrRate    float64 `json:"manual_err_rate"`
	DeviationPP      float64 `json:"deviation_pp"` // |模型自动率-人工率|，百分点
	HeaderlessCases  int     `json:"headerless_cases"`
}

// Matrix 汇总全部单元。
type Matrix struct {
	BlockCap   int     `json:"block_cap"`
	Overlap    int     `json:"overlap"`
	Model      string  `json:"model"`
	TotalCases int     `json:"total_cases"`
	Cells      []Cell  `json:"cells"`
	ErrorRows  []LedgerRow `json:"error_rows"`
}

// LedgerRow 是一条人工确认的列认错台账记录（题目要求三要素：行数/手法/占比偏差）。
type LedgerRow struct {
	GroupRows       int    `csv:"行数" json:"group_rows"`
	Witness         bool   `csv:"-" json:"witness"`
	StrategyKey     string `csv:"手法key" json:"strategy_key"`
	StrategyName    string `csv:"手法" json:"strategy_name"`
	Representation  string `csv:"替代表示" json:"representation"`
	CaseID          string `csv:"case_id" json:"case_id"`
	BlockID         string `csv:"块id" json:"block_id"`
	BlockIndex      int    `csv:"块序号" json:"block_index"`
	BlockCount      int    `csv:"块总数" json:"block_count"`
	Pos             int    `csv:"列位" json:"pos"`
	TrueHeader      string `csv:"真列名" json:"true_header"`
	ModelAnswer     string `csv:"模型回答" json:"model_answer"`
	AutoWrong       bool   `csv:"自动判错" json:"auto_wrong"`
	ManualConfirmed bool   `csv:"人工确认认错" json:"manual_confirmed"`
	Reason          string `csv:"复核理由" json:"reason"`
	CellDeviationPP float64 `csv:"该单元占比偏差pp" json:"cell_deviation_pp"`
	ChunkExcerpt    string `csv:"块摘录" json:"chunk_excerpt"`
}

// BuildMatrix 聚合并生成台账。
func BuildMatrix(scores []CaseScore, B int, model string) *Matrix {
	mx := &Matrix{BlockCap: B, Overlap: DefaultOverlap, Model: model}
	type ck struct{ g int; w bool; s string }
	order := []ck{}
	cellMap := map[ck]*Cell{}
	for _, cs := range scores {
		k := ck{cs.GroupRows, cs.Witness, cs.StrategyKey}
		cell, ok := cellMap[k]
		if !ok {
			cell = &Cell{
				GroupRows: cs.GroupRows, Witness: cs.Witness,
				StrategyKey: cs.StrategyKey, StrategyName: cs.StrategyName,
				Representation: cs.Representation, Protected: cs.Protected,
			}
			cellMap[k] = cell
			order = append(order, k)
		}
		cell.Cases++
		if cs.Scored {
			cell.ScoredCases++
		}
		cell.JudgedColumns += len(cs.Positions)
		cell.AutoWrongCols += cs.AutoWrongCols
		cell.ManualWrongCols += cs.ManualWrongCols
		if cs.AutoBadCase {
			cell.AutoBadCases++
		}
		if cs.ManualBadCase {
			cell.ManualBadCases++
		}
		if !cs.HeaderPresent {
			cell.HeaderlessCases++
		}
	}
	// 固定排序：行数组升序（witness=4 排在 6 前？把 witness 放最后），策略按注册表顺序。
	stratOrder := map[string]int{}
	for i, s := range Strategies(B) {
		stratOrder[s.Key] = i
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].w != order[j].w {
			return !order[i].w // 非 witness 在前
		}
		if order[i].g != order[j].g {
			return order[i].g < order[j].g
		}
		return stratOrder[order[i].s] < stratOrder[order[j].s]
	})
	devByCell := map[ck]float64{}
	for _, k := range order {
		c := cellMap[k]
		if c.JudgedColumns > 0 {
			c.AutoErrRate = float64(c.AutoWrongCols) / float64(c.JudgedColumns)
			c.ManualErrRate = float64(c.ManualWrongCols) / float64(c.JudgedColumns)
			d := c.AutoErrRate - c.ManualErrRate
			if d < 0 {
				d = -d
			}
			c.DeviationPP = d * 100
		}
		devByCell[k] = c.DeviationPP
		mx.Cells = append(mx.Cells, *c)
		mx.TotalCases += c.Cases
	}
	// 台账：人工确认认错的位置。
	for _, cs := range scores {
		k := ck{cs.GroupRows, cs.Witness, cs.StrategyKey}
		dev := devByCell[k]
		for _, p := range cs.Positions {
			mw := p.AutoWrong
			if p.ManualWrong != nil {
				mw = *p.ManualWrong
			}
			if !mw {
				continue
			}
			excerpt := strings.ReplaceAll(cs.ChunkText, "\n", " ⏎ ")
			if r := []rune(excerpt); len(r) > 160 {
				excerpt = string(r[:160]) + "…"
			}
			mx.ErrorRows = append(mx.ErrorRows, LedgerRow{
				GroupRows: cs.GroupRows, Witness: cs.Witness,
				StrategyKey: cs.StrategyKey, StrategyName: cs.StrategyName,
				Representation: cs.Representation, CaseID: cs.CaseID,
				BlockID: cs.BlockID, BlockIndex: cs.BlockIndex, BlockCount: cs.BlockCount,
				Pos: p.Pos, TrueHeader: p.TrueHeader, ModelAnswer: p.ModelAnswer,
				AutoWrong: p.AutoWrong, ManualConfirmed: mw, Reason: p.AdjudReason,
				CellDeviationPP: round2(dev), ChunkExcerpt: excerpt,
			})
		}
	}
	return mx
}

func round2(x float64) float64 { return float64(int(x*100+0.5)) / 100 }

// WriteJSON 写缩进 JSON。
func WriteJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// WriteLedgerCSV 写认错台账 CSV（UTF-8 BOM 便于表格软件打开）。
func WriteLedgerCSV(path string, rows []LedgerRow) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString("\xef\xbb\xbf"); err != nil {
		return err
	}
	w := csv.NewWriter(f)
	header := []string{"行数", "手法key", "手法", "替代表示", "case_id", "块id", "块序号", "块总数", "列位", "真列名", "模型回答", "自动判错", "人工确认认错", "复核理由", "该单元占比偏差pp", "块摘录"}
	if err := w.Write(header); err != nil {
		return err
	}
	for _, r := range rows {
		rec := []string{
			strconv.Itoa(r.GroupRows), r.StrategyKey, r.StrategyName, r.Representation,
			r.CaseID, r.BlockID, strconv.Itoa(r.BlockIndex), strconv.Itoa(r.BlockCount),
			strconv.Itoa(r.Pos), r.TrueHeader, r.ModelAnswer, strconv.FormatBool(r.AutoWrong),
			strconv.FormatBool(r.ManualConfirmed), r.Reason, strconv.FormatFloat(r.CellDeviationPP, 'f', 2, 64),
			r.ChunkExcerpt,
		}
		if err := w.Write(rec); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

// WriteAutoFlagQueue 导出待人工复核的自动判错位置队列。
func WriteAutoFlagQueue(path string, scores []CaseScore) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString("\xef\xbb\xbf"); err != nil {
		return err
	}
	w := csv.NewWriter(f)
	_ = w.Write([]string{"case_id", "行数", "手法", "块序号", "列位", "真列名", "模型回答", "模型原始返回", "块文本"})
	for _, cs := range scores {
		for _, p := range cs.Positions {
			if !p.AutoWrong {
				continue
			}
			raw := strings.ReplaceAll(cs.Verdict.RawText, "\n", " ")
			if r := []rune(raw); len(r) > 500 {
				raw = string(r[:500]) + "…"
			}
			chunk := strings.ReplaceAll(cs.ChunkText, "\n", " ⏎ ")
			_ = w.Write([]string{
				cs.CaseID, strconv.Itoa(cs.GroupRows), cs.StrategyKey,
				strconv.Itoa(cs.BlockIndex), strconv.Itoa(p.Pos), p.TrueHeader, p.ModelAnswer,
				raw, chunk,
			})
		}
	}
	w.Flush()
	return w.Error()
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
