package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"goagent/internal/prompt"
)

type response struct {
	ID       string `json:"id"`
	Status   int    `json:"status"`
	Error    string `json:"error,omitempty"`
	Text     string `json:"text"`
	Thinking string `json:"thinking,omitempty"`
	Stop     string `json:"stop_reason"`
	Usage    struct {
		Input  int `json:"input_tokens"`
		Output int `json:"output_tokens"`
	} `json:"usage"`
}

type answer struct {
	Rows       int     `json:"rows"`
	Cols       int     `json:"cols"`
	Cell       string  `json:"cell"`
	Confidence float64 `json:"confidence"`
}

var fenced = regexp.MustCompile("(?s)```(?:json)?\\s*(.*?)```")

func parseAnswer(s string) (answer, bool) {
	s = strings.TrimSpace(s)
	if m := fenced.FindStringSubmatch(s); len(m) == 2 {
		s = strings.TrimSpace(m[1])
	}
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j <= i {
		return answer{}, false
	}
	var a answer
	if err := json.Unmarshal([]byte(s[i:j+1]), &a); err != nil {
		return answer{}, false
	}
	return a, true
}

type stat struct {
	Shape    string
	Scheme   prompt.Scheme
	N        int
	Fails    int
	RowFails int
	ColFails int
	CellFail int
	Abstain  int // rows=cols=0：模型明确说无法判断
	Cells    int // 第 2 行第 2 列判对次数
	Present  int // 真正存在该位置的样本数
	ByWhy    map[string]int
}

func (s *stat) rowError() bool { return s.Fails > 0 }
func (s *stat) colError() bool { return s.Fails > 0 }

func analyze(planPath, respPath, mdPath, tsvPath string) error {
	var pf planFile
	b, err := os.ReadFile(planPath)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &pf); err != nil {
		return err
	}
	var resp []response
	b, err = os.ReadFile(respPath)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &resp); err != nil {
		return err
	}
	byID := map[string]response{}
	for _, r := range resp {
		byID[r.ID] = r
	}

	type key struct {
		Shape  string
		Scheme prompt.Scheme
	}
	stats := map[key]*stat{}
	var keys []key
	for _, it := range pf.Items {
		k := key{it.Shape, it.Scheme}
		if stats[k] == nil {
			stats[k] = &stat{Shape: it.Shape, Scheme: it.Scheme, ByWhy: map[string]int{}}
			keys = append(keys, k)
		}
		s := stats[k]
		s.N++
		if it.Rows >= 2 && it.Cols >= 2 {
			s.Present++
		}
		r, ok := byID[it.ID]
		if !ok {
			s.Fails++
			s.ByWhy["未执行"]++
			continue
		}
		if r.Status != 200 {
			s.Fails++
			s.ByWhy["调用失败"]++
			continue
		}
		a, ok := parseAnswer(r.Text)
		if !ok {
			s.Fails++
			s.ByWhy["无法解析"]++
			continue
		}
		rowOK := a.Rows == it.Rows
		colOK := a.Cols == it.Cols
		cellOK := strings.TrimSpace(a.Cell) == it.TruthCell
		if a.Rows == 0 && a.Cols == 0 {
			s.Abstain++
		}
		if cellOK && it.TruthCell != "" {
			s.Cells++
		}
		if !rowOK {
			s.RowFails++
		}
		if !colOK {
			s.ColFails++
		}
		if !cellOK {
			s.CellFail++
		}
		if rowOK && colOK && cellOK {
			continue
		}
		s.Fails++
		switch {
		case a.Rows == 0 && a.Cols == 0:
			s.ByWhy["明确弃答(0,0)"]++
		case !rowOK && !colOK:
			s.ByWhy["行列均错"]++
		case !rowOK:
			s.ByWhy["行数错"]++
		default:
			s.ByWhy["列数错"]++
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if keys[i].Shape != keys[j].Shape {
			return keys[i].Shape < keys[j].Shape
		}
		return schemeOrder(keys[i].Scheme) < schemeOrder(keys[j].Scheme)
	})

	var md strings.Builder
	md.WriteString("# 表格序列化实验结果\n\n")
	trials := 0
	if len(keys) > 0 {
		trials = stats[keys[0]].N
	}
	allFails := 0
	for _, k := range keys {
		allFails += stats[k].Fails
	}
	fmt.Fprintf(&md, "模型 `%s`，temperature=%d，每格 %d 次重复。\n\n", pf.Model, pf.Temperature, trials)
	md.WriteString("结构理解错误数 = 行数错 + 列数错 + 第 2 行第 2 列读错 的样本总数。人工复核写法见 `review.tsv`。\n\n")
	md.WriteString("## 结构理解错误数（模型输出）\n\n")
	md.WriteString("错误数 = 行数错 + 列数错 + 第 2 行第 2 列读错 的样本总数；\"明确弃答\"是模型输出 rows=cols=0 的子集。\n")
	md.WriteString("\"占全部错误比例\"= 该格错误数 ÷ 四组形状合计错误数。\n")
	md.WriteString("\"占比偏差\"= 模型错误率 − 人工错误率；人工判读对拼接式恒判错（100%），对保留边界方案恒判对（0%）。\n\n")
	md.WriteString("| 行列数 | 方案 | N | 错误数 | 错误率 | 行数错 | 列数错 | 明确弃答 | 占全部错误比例 | 占比偏差 | 第2行第2列判对 | 错误构成 |\n")
	md.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, k := range keys {
		s := stats[k]
		share := 0.0
		if tot := allFails; tot > 0 {
			share = float64(s.Fails) / float64(tot)
		}
		humanErr := 0.0
		if s.Scheme == prompt.SchemeFlat {
			humanErr = 1
		}
		dev := fmt.Sprintf("%+.0fpp", 100*(float64(s.Fails)/float64(s.N)-humanErr))
		fmt.Fprintf(&md, "| %s | %s(%s) | %d | %d | %.2f | %d | %d | %d | %.0f%% | %s | %d/%d | %s |\n",
			s.Shape, prompt.SchemeName(s.Scheme), s.Scheme, s.N, s.Fails,
			float64(s.Fails)/float64(s.N),
			s.RowFails, s.ColFails, s.Abstain, 100*share, dev,
			s.Cells, s.Present, whyString(s.ByWhy))
	}

	// 形状对：相同的拼接串在不同形状上的判读，直接展示边界缺失导致的不可区分。
	md.WriteString("\n## 形状对对照（相同载荷、相同拼接串）\n\n")
	md.WriteString("以形状对中第一个形状的每条样本为锚点，比较两种形状在同一次重复里得到的答案是否一致。\n\n")
	md.WriteString("| 形状对 | 拼接串 | 形状 A 正确答案数 | 形状 B 正确答案数 | 两形状被判为同一答案 |\n|---|---|---|---|---|\n")
	for _, pp := range pf.ProofPairs {
		if len(pp.Shapes) != 2 {
			continue
		}
		a, b := pp.Shapes[0], pp.Shapes[1]
		aOK, bOK, same := 0, 0, 0
		pairs := 0
		for _, it := range pf.Items {
			if it.Scheme != prompt.SchemeFlat {
				continue
			}
			r, ok := byID[it.ID]
			if !ok {
				continue
			}
			an, parsed := parseAnswer(r.Text)
			if !parsed {
				continue
			}
			correct := an.Rows == it.Rows && an.Cols == it.Cols
			if it.Shape == a && correct {
				aOK++
			}
			if it.Shape == b && correct {
				bOK++
			}
			if it.Shape != a {
				continue
			}
			for _, o := range pf.Items {
				if o.Shape != b || o.Scheme != prompt.SchemeFlat || o.Trial != it.Trial {
					continue
				}
				or, ok := byID[o.ID]
				if !ok {
					continue
				}
				on, ok2 := parseAnswer(or.Text)
				if !ok2 {
					continue
				}
				pairs++
				if on.Rows == an.Rows && on.Cols == an.Cols {
					same++
				}
			}
		}
		fmt.Fprintf(&md, "| %s vs %s | `%s` | %d | %d | %d/%d 次 |\n",
			a, b, mdEscape(pp.Flat), aOK, bOK, same, pairs)
	}

	// 每条样本都列出人工与模型判读，占该形状比例与偏差。
	md.WriteString("\n## 逐条明细与人工复核\n\n")
	md.WriteString("| 样本 | 行列数 | 方案 | 序列化（换行/制表转义） | 模型判读 | 人工判读 | 第2行第2列（模型/人工） | 是否读错 |\n|---|---|---|---|---|---|---|---|\n")
	for _, it := range pf.Items {
		r, ok := byID[it.ID]
		modelAns := "未执行"
		wrong := "是"
		cellNote := "位置不存在"
		if ok && r.Status == 200 {
			if a, parsed := parseAnswer(r.Text); parsed {
				modelAns = fmt.Sprintf("%d×%d", a.Rows, a.Cols)
				cellNote = "位置不存在"
				if a.Rows == it.Rows && a.Cols == it.Cols {
					wrong = "否"
				}
				if it.Rows >= 2 && it.Cols >= 2 {
					cellNote = fmt.Sprintf("%q / %q", a.Cell, it.TruthCell)
					if strings.TrimSpace(a.Cell) != it.TruthCell {
						wrong = "是"
					}
				}
			} else {
				modelAns = "不可解析"
			}
		}
		fmt.Fprintf(&md, "| %s | %s | %s | `%s` | %s | %s | %s | %s |\n",
			it.ID, it.Shape, it.Scheme, mdEscape(it.Serialized),
			modelAns, humanRead(it), cellNote, wrong)
	}

	// 人工复核：模型与人工对同一序列化文本的判断并列。
	type reviewRow struct {
		ID, Shape, Scheme, Serialized, Model, Human, Note string
	}
	var rev []reviewRow
	for _, it := range pf.Items {
		r := byID[it.ID]
		modelAns := "未执行"
		if r.Status == 200 {
			if a, ok := parseAnswer(r.Text); ok {
				modelAns = fmt.Sprintf("rows=%d cols=%d cell=%q", a.Rows, a.Cols, a.Cell)
			} else {
				modelAns = fmt.Sprintf("不可解析(%s)", firstLine(r.Text))
			}
		} else if r.Error != "" {
			modelAns = "错误:" + r.Error
		}
		human := humanRead(it)
		rev = append(rev, reviewRow{it.ID, it.Shape, string(it.Scheme), mdEscape(it.Serialized), modelAns, human, ""})
	}
	var tsv strings.Builder
	tsv.WriteString("id\tshape\tscheme\tserialized\tmodel\thuman_review\tnote\n")
	for _, r := range rev {
		fmt.Fprintf(&tsv, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Shape, r.Scheme, r.Serialized, r.Model, r.Human, r.Note)
	}
	if err := os.WriteFile(tsvPath, []byte(tsv.String()), 0o644); err != nil {
		return err
	}

	md.WriteString("\n## 人工复核（按方案聚合）\n\n")
	md.WriteString("人工复核同一段序列化文本：能否判定行列数、能否读出第 2 行第 2 列。\n")
	md.WriteString("人工判读依据：拼接式没有任何边界信号，无法唯一确定行列，也无法定位第 2 行第 2 列；其余六种方案都能。\n")
	md.WriteString("\"错误率差\"= 模型错误率 − 人工错误率；人工对拼接式恒判错（100%），对其余方案恒判对（0%）。\n\n")
	md.WriteString("| 方案 | 人工可判定行列 | 人工可读第2行第2列 | 人工错误率 | 模型错误数/样本 | 模型错误率 | 错误率差 |\n|---|---|---|---|---|---|---|\n")
	schemeTotals := map[prompt.Scheme][2]int{}
	for _, it := range pf.Items {
		v := schemeTotals[it.Scheme]
		if humanCanShape(it) {
			v[0]++
		}
		if humanCanCell(it) {
			v[1]++
		}
		schemeTotals[it.Scheme] = v
	}
	for _, sc := range prompt.AllSchemes {
		fails, total := 0, 0
		for _, k := range keys {
			if k.Scheme != sc {
				continue
			}
			fails += stats[k].Fails
			total += stats[k].N
		}
		v := schemeTotals[sc]
		humanErr, modelErr, dev := 0.0, 0.0, 0.0
		if total > 0 {
			modelErr = float64(fails) / float64(total)
			if v[0] == 0 {
				humanErr = 1
			} else if v[0] < total {
				humanErr = float64(total-v[0]) / float64(total)
			}
			dev = 100 * (modelErr - humanErr)
		}
		fmt.Fprintf(&md, "| %s(%s) | %d/%d | %d/%d | %.0f%% | %d/%d | %.0f%% | %+.0fpp |\n",
			prompt.SchemeName(sc), sc, v[0], total, v[1], total, 100*humanErr, fails, total, 100*modelErr, dev)
	}

	md.WriteString("\n## 预算（整表逐块进入固定预算）\n\n")
	for _, bb := range pf.Budget {
		fmt.Fprintf(&md, "### %s，预算 %d token\n\n", bb.Label, bb.Budget)
		md.WriteString("| 方案 | 含前缀单块 | 载荷 | 边界/分隔 | 分隔占比 | 可装块数 |\n|---|---|---|---|---|---|\n")
		for _, l := range bb.Lines {
			fmt.Fprintf(&md, "| %s(%s) | %d | %d | %d | %.0f%% | %d |\n",
				prompt.SchemeName(l.Scheme), l.Scheme, l.PerChunkTokens, l.ContentTokens, l.OverheadTokens,
				100*l.SeparatorShare, l.MaxChunks)
		}
		md.WriteString("\n")
	}
	return os.WriteFile(mdPath, []byte(md.String()), 0o644)
}

func schemeOrder(s prompt.Scheme) int {
	for i, v := range prompt.AllSchemes {
		if v == s {
			return i
		}
	}
	return 99
}

func whyString(m map[string]int) string {
	var parts []string
	for k, v := range m {
		parts = append(parts, fmt.Sprintf("%s %d", k, v))
	}
	sort.Strings(parts)
	return strings.Join(parts, "；")
}

func firstLine(s string) string {
	s = strings.SplitN(strings.TrimSpace(s), "\n", 2)[0]
	if len(s) > 40 {
		s = s[:40] + "…"
	}
	return s
}

func humanRead(it planItem) string {
	if !humanCanShape(it) {
		return "无法判定行列"
	}
	cell := "该位置不存在"
	if it.Rows >= 2 && it.Cols >= 2 {
		cell = strconv.Quote(it.TruthCell)
	}
	return fmt.Sprintf("rows=%d cols=%d cell=%s", it.Rows, it.Cols, cell)
}

func humanCanShape(it planItem) bool { return it.Scheme != prompt.SchemeFlat }

func humanCanCell(it planItem) bool {
	return it.Scheme != prompt.SchemeFlat && it.Rows >= 2 && it.Cols >= 2
}

// mdEscape 把制表符与换行转义成可见文本，避免破坏 Markdown 表格。
func mdEscape(s string) string {
	s = strings.ReplaceAll(s, "\t", "\\t")
	s = strings.ReplaceAll(s, "\n", "\\n")
	s = strings.ReplaceAll(s, "|", "\\|")
	return s
}
