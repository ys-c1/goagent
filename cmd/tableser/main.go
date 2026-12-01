// Command tableser 生成表格序列化实验的计划、证明与预算数据，
// 并在网关返回后做人工复核口径的统计。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"goagent/internal/prompt"
)

type planItem struct {
	ID         string        `json:"id"`
	Shape      string        `json:"shape"`
	Rows       int           `json:"rows"`
	Cols       int           `json:"cols"`
	Scheme     prompt.Scheme `json:"scheme"`
	Serialized string        `json:"serialized"`
	Prompt     string        `json:"prompt"`
	TruthCell  string        `json:"truth_cell"`
	Pair       string        `json:"pair"`
	Trial      int           `json:"trial"`
}

type planFile struct {
	Model       string                `json:"model"`
	MaxTokens   int                   `json:"max_tokens"`
	Temperature int                   `json:"temperature"`
	Proof       prompt.AmbiguityProof `json:"proof"`
	ProofPairs  []pairProof           `json:"proof_pairs"`
	Budget      []budgetBlock         `json:"budget"`
	Items       []planItem            `json:"items"`
}

type pairProof struct {
	Label  string   `json:"label"`
	Cells  int      `json:"cells"`
	Flat   string   `json:"flat"`
	Shapes []string `json:"shapes"`
	Shared bool     `json:"shared"`
	Branch string   `json:"branchings"`
}

type budgetBlock struct {
	Label  string              `json:"label"`
	Rows   int                 `json:"rows"`
	Cols   int                 `json:"cols"`
	Budget int                 `json:"budget"`
	Lines  []prompt.BudgetLine `json:"lines"`
	Raw    []string            `json:"raw"`
}

const userTemplate = `下面 <<< 与 >>> 之间是一段表格资料的序列化文本，原样给出，未做改写：
<<<
%s
>>>
它由同一张矩形表按某种方案线性化得到。请只依据这段文本判断这张表有几行几列，
并读出第 2 行第 2 列的内容（该位置不存在就填空字符串）。不要猜测表外信息。
只输出一个 JSON 对象，不要 Markdown 围栏，不要解释：
{"rows":0,"cols":0,"cell":"","confidence":0.0}`

const systemPrompt = "你是严谨的表格结构解析器。只输出一个 JSON 对象，不要 Markdown 围栏，不要解释。"

func words(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s%02d", prefix, i+1)
	}
	return out
}

// cellNums 生成短单元格；超过 9 时用单个字母+数字，避免两位数被估成两个 token。
func cellNums(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%c%d", 'a'+i/10, i%10)
	}
	return out
}

func buildItems(trials int) ([]planItem, error) {
	type group struct {
		pair string
		w    []string
		s    prompt.Shape
	}
	// 两个形状对必须共享同一载荷，形成 1×6 vs 6×1（不含第 2 行第 2 列）
	// 与 2×3 vs 3×2（含第 2 行第 2 列）的对照。
	w := words("甲", 6)
	groups := []group{
		{"甲", w, prompt.Shape{Rows: 1, Cols: 6}},
		{"甲", w, prompt.Shape{Rows: 6, Cols: 1}},
		{"乙", w[:6], prompt.Shape{Rows: 2, Cols: 3}},
		{"乙", w[:6], prompt.Shape{Rows: 3, Cols: 2}},
	}
	var items []planItem
	for _, g := range groups {
		t, err := prompt.TableForShape(g.w, g.s)
		if err != nil {
			return nil, err
		}
		for _, sc := range prompt.AllSchemes {
			text, err := t.Serialize(sc)
			if err != nil {
				return nil, err
			}
			for k := 0; k < trials; k++ {
				items = append(items, planItem{
					ID:         fmt.Sprintf("%s-%s-%d", g.s, sc, k+1),
					Shape:      g.s.String(),
					Rows:       g.s.Rows,
					Cols:       g.s.Cols,
					Scheme:     sc,
					Serialized: text,
					Prompt:     fmt.Sprintf(userTemplate, text),
					TruthCell:  truthCell(g.w, g.s),
					Pair:       g.pair,
					Trial:      k + 1,
				})
			}
		}
	}
	return items, nil
}

func truthCell(w []string, s prompt.Shape) string {
	if s.Rows < 2 || s.Cols < 2 {
		return ""
	}
	return w[(2-1)*s.Cols+(2-1)]
}

func provePair(label string, w []string, shapes []prompt.Shape) (pairProof, error) {
	p := pairProof{Label: label, Cells: len(w)}
	tables := make([]prompt.Table, len(shapes))
	for i, s := range shapes {
		t, err := prompt.TableForShape(w, s)
		if err != nil {
			return p, err
		}
		tables[i] = t
		p.Shapes = append(p.Shapes, s.String())
	}
	flat, err := tables[0].Serialize(prompt.SchemeFlat)
	if err != nil {
		return p, err
	}
	p.Flat = flat
	p.Shared = true
	for i := 1; i < len(tables); i++ {
		other, err := tables[i].Serialize(prompt.SchemeFlat)
		if err != nil {
			return p, err
		}
		if other != flat {
			p.Shared = false
		}
	}
	a, err := prompt.ProveFlatAmbiguity(w)
	if err != nil {
		return p, err
	}
	p.Branch = a.Branchings.String()
	return p, nil
}

func budgetBlockFor(label string, w []string, s prompt.Shape, budget int) (budgetBlock, error) {
	t, err := prompt.TableForShape(w, s)
	if err != nil {
		return budgetBlock{}, err
	}
	b := budgetBlock{Label: label, Rows: s.Rows, Cols: s.Cols, Budget: budget}
	for _, sc := range prompt.AllSchemes {
		bl := t.Budget(sc, budget)
		b.Lines = append(b.Lines, bl)
		raw, err := t.Serialize(sc)
		if err != nil {
			return b, err
		}
		b.Raw = append(b.Raw, raw)
	}
	return b, nil
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: tableser plan|analyze [flags]")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "plan":
		fs := flag.NewFlagSet("plan", flag.ExitOnError)
		out := fs.String("out", "artifacts/tableser/plan.json", "输出计划文件")
		model := fs.String("model", "auto_model/urm", "网关模型名")
		maxTokens := fs.Int("max-tokens", 4000, "每次调用输出上限")
		trials := fs.Int("trials", 3, "每种形状×方案重复次数")
		budget := fs.Int("budget", 400, "上下文预算 token")
		_ = fs.Parse(os.Args[2:])

		items, err := buildItems(*trials)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		w := words("甲", 6)
		pA, err := provePair("甲 1×6 VS 6×1", w, []prompt.Shape{{Rows: 1, Cols: 6}, {Rows: 6, Cols: 1}})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		pB, err := provePair("乙 2×3 VS 3×2", w, []prompt.Shape{{Rows: 2, Cols: 3}, {Rows: 3, Cols: 2}})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		b32, err := budgetBlockFor("示例 3×2", w, prompt.Shape{Rows: 3, Cols: 2}, *budget)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		b105, err := budgetBlockFor("示例 10×5（短单元格）", cellNums(50), prompt.Shape{Rows: 10, Cols: 5}, *budget)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		b105tight, err := budgetBlockFor("示例 10×5（短单元格，紧预算）", cellNums(50), prompt.Shape{Rows: 10, Cols: 5}, *budget/3)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		pf := planFile{
			Model: *model, MaxTokens: *maxTokens, Temperature: 0,
			ProofPairs: []pairProof{pA, pB},
			Budget:     []budgetBlock{b32, b105, b105tight},
			Items:      items,
		}
		if err := writeJSON(*out, pf); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("wrote %s: %d items, %d pairs, %d budget blocks\n", *out, len(items), len(pf.ProofPairs), len(pf.Budget))

	case "analyze":
		fs := flag.NewFlagSet("analyze", flag.ExitOnError)
		planPath := fs.String("plan", "artifacts/tableser/plan.json", "计划文件")
		respPath := fs.String("resp", "artifacts/tableser/responses.json", "应答文件")
		mdOut := fs.String("md", "artifacts/tableser/results.md", "Markdown 报告")
		tsvOut := fs.String("tsv", "artifacts/tableser/review.tsv", "人工复核明细")
		_ = fs.Parse(os.Args[2:])
		if err := analyze(*planPath, *respPath, *mdOut, *tsvOut); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("wrote %s and %s\n", *mdOut, *tsvOut)
	default:
		fmt.Fprintln(os.Stderr, "unknown subcommand")
		os.Exit(2)
	}
}
