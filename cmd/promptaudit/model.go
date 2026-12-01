// Package main 是提示词槽位注入问题的可复现审计器。
//
// 它做四件事：
//  1. 用与 d6ae6c4 中 internal/prompt.Fill 逐字相同的“顺序字符串替换”语义，
//     在显式拼装次序下复现“用户正文里的 {{槽位}} 被二次替换”的反例；
//  2. 对 4 个示例槽位、4 组输入（其中 2 条带槽位标记）统计异常条数、
//     渲染快照、变更位置与占比偏差（rune 级 LCS diff）；
//  3. 穷举“转义方案 × 转义位置 × 拼装次序”网格，解出两条路径
//     （拼装路径 / 展示快照路径）结果一致的搭配区域；
//  4. 同时调用仓库里真实的 prompt.Fill / prompt.Build 做随机次序实测，
//     修复前记录旧实现的随机 map 次序后果，修复后记录数据化渲染的稳定结果。
package main

import (
	"math"
	"strings"
)

// zwsp 是零宽空格 U+200B：插入两个花括号之间即可破坏字面 {{ 匹配。
const zwsp = "​" // U+200B

// ---------- 固定夹具：4 个示例槽位 + 4 组输入（2 条带标记） ----------

// auditTmpl 是 issue 模板的代表：四个槽位 role/context/question/format，
// 其中 question 槽位的契约是“用户问题原样填入”。
const auditTmpl = "角色：{{role}}\n" +
	"资料：\n" +
	"{{context}}\n" +
	"问题（用户问题须原样填入，不得改写）：{{question}}\n" +
	"格式：{{format}}\n"

// slotOrder 是四个槽位的规范次序基表，24 个排列由它生成。
var slotOrder = []string{"role", "context", "question", "format"}

const (
	roleValue   = "客服助手-计费域"
	contextVal  = "[kb#0] 计费按租户隔离；超限返回 429；重试必须带幂等键。"
	formatValue = `JSON {"answer": string, "cite": string[]}`
)

// buildTmpl / buildHits 复刻 internal/prompt.Build 的生产组装形态（2 槽位）。
const buildTmpl = "参考资料：\n{{context}}\n问题：{{question}}\n请给出结论并标注引用。"

const buildChunkText = "计费按租户隔离；超限返回 429；重试必须带幂等键。"
const buildContextBlock = "[kb#0] " + buildChunkText

// groupDef 是一组输入。Markers 由扫描问题中“四个已声明槽位”的标记得到。
type groupDef struct {
	ID       string
	Title    string
	Kind     string // plain | marker | noise
	Question string
}

var groups = []groupDef{
	{
		ID:       "g1_plain",
		Title:    "基线：无标记普通问题",
		Kind:     "plain",
		Question: "幂等键有什么用？请简要说明。",
	},
	{
		ID:       "g2_marker_context",
		Title:    "带标记输入①：正文回引 context 槽位（单标记）",
		Kind:     "marker",
		Question: "请对照资料回答：{{context}} 里的幂等键是什么？",
	},
	{
		ID:       "g3_marker_multi",
		Title:    "带标记输入②：正文回引 role/format 槽位（双标记）",
		Kind:     "marker",
		Question: "身份 {{role}}，请按 {{format}} 输出：幂等键怎么用？",
	},
	{
		ID:       "g4_brace_noise",
		Title:    "控制组：花括号噪声但无 {{槽位}} 标记",
		Kind:     "noise",
		Question: `日志里有 {"status": 429} 和 {a:b}，花括号要原样保留，怎么排查？`,
	},
}

// ---------- 标记扫描 ----------

type markerInfo struct {
	Name       string `json:"name"`
	Text       string `json:"text"`
	QRunestart int    `json:"questionRuneStart"`
	QRunEnd    int    `json:"questionRuneEnd"`
	QByteStart int    `json:"questionByteStart"`
}

// scanMarkers 找出问题文本中所有指向已声明槽位的 {{name}}。
func scanMarkers(q string, slots map[string]string) []markerInfo {
	r := []rune(q)
	var out []markerInfo
	for i := 0; i+1 < len(r); i++ {
		if r[i] != '{' || r[i+1] != '{' {
			continue
		}
		j := i + 2
		for j < len(r) && r[j] != '}' {
			j++
		}
		if j+1 >= len(r) || r[j] != '}' || r[j+1] != '}' {
			continue
		}
		name := string(r[i+2 : j])
		if _, ok := slots[name]; !ok {
			continue
		}
		text := string(r[i : j+2])
		out = append(out, markerInfo{
			Name:       name,
			Text:       text,
			QRunestart: i,
			QRunEnd:    j + 2,
			QByteStart: len(string(r[:i])),
		})
		i = j + 1 // 跳过已消费的 '}'，外层 for 再 +1
	}
	return out
}

// ---------- 参考实现：数据化单次扫描渲染（修复后的目标语义 / 快照基准） ----------

// renderData 单次扫描模板：只把模板里的 {{key}} 当语法，值原样写入、绝不回扫。
// 未提供的槽位原样保留——与 Fill 的既有契约一致。
func renderData(tmpl string, vars map[string]string) string {
	var b strings.Builder
	r := []rune(tmpl)
	for i := 0; i < len(r); {
		if i+1 < len(r) && r[i] == '{' && r[i+1] == '{' {
			if j, key, ok := readSlot(r, i); ok {
				if v, exists := vars[key]; exists {
					b.WriteString(v)
					i = j
					continue
				}
			}
		}
		b.WriteRune(r[i])
		i++
	}
	return b.String()
}

// readSlot 解析从 open 处开始的 {{key}}，返回 token 之后的 rune 下标。
func readSlot(r []rune, open int) (next int, key string, ok bool) {
	j := open + 2
	for j < len(r) && r[j] != '}' {
		j++
	}
	if j+1 >= len(r) || r[j] != '}' || r[j+1] != '}' {
		return 0, "", false
	}
	key = string(r[open+2 : j])
	if key == "" {
		return 0, "", false
	}
	return j + 2, key, true
}

// ---------- 旧实现语义复刻：顺序 strings.ReplaceAll，值会被后续轮次回扫 ----------

// legacyFillOrdered 逐字复刻 d6ae6c4 的 Fill 循环，只是把 map 随机次序换成显式 order。
// 旧代码：
//
//	for k, v := range vars {
//	    out = strings.ReplaceAll(out, "{{"+k+"}}", v)
//	}
func legacyFillOrdered(tmpl string, vars map[string]string, order []string) string {
	out := tmpl
	for _, k := range order {
		out = strings.ReplaceAll(out, "{{"+k+"}}", vars[k])
	}
	return out
}

// allPermutations 返回 items 的全部排列（n=4 时 24 个）。
func allPermutations(items []string) [][]string {
	var res [][]string
	var rec func(rest []string, cur []string)
	rec = func(rest []string, cur []string) {
		if len(rest) == 0 {
			cp := append([]string(nil), cur...)
			res = append(res, cp)
			return
		}
		for i := range rest {
			nr := append(append([]string(nil), rest[:i]...), rest[i+1:]...)
			rec(nr, append(cur, rest[i]))
		}
	}
	rec(items, nil)
	return res
}

func orderIndex(order []string, key string) int {
	for i, k := range order {
		if k == key {
			return i
		}
	}
	return -1
}

// ---------- rune 级 LCS diff 与变更块 ----------

type Hunk struct {
	GoldenStart int    `json:"goldenStartRune"`
	GoldenEnd   int    `json:"goldenEndRune"`
	ActualStart int    `json:"actualStartRune"`
	ActualEnd   int    `json:"actualEndRune"`
	GoldenText  string `json:"goldenText"`
	ActualText  string `json:"actualText"`
	Kind        string `json:"kind"` // replace | delete | insert
}

type editOp struct {
	typ int // 0 equal, 1 delete(golden), 2 insert(actual)
	ai  int
	bi  int
}

// diffHunks 计算 golden(a) -> actual(b) 的 LCS 对齐，并把相邻非等操作合并成变更块。
func diffHunks(golden, actual string) []Hunk {
	a := []rune(golden)
	b := []rune(actual)
	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var ops []editOp
	i, j := 0, 0
	for i < n && j < m {
		if a[i] == b[j] {
			ops = append(ops, editOp{0, i, j})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, editOp{1, i, j})
			i++
		} else {
			ops = append(ops, editOp{2, i, j})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, editOp{1, i, j})
	}
	for ; j < m; j++ {
		ops = append(ops, editOp{2, i, j})
	}

	var hunks []Hunk
	var cur *Hunk
	flush := func() {
		if cur != nil {
			cur.GoldenText = string(a[cur.GoldenStart:cur.GoldenEnd])
			cur.ActualText = string(b[cur.ActualStart:cur.ActualEnd])
			switch {
			case cur.GoldenEnd > cur.GoldenStart && cur.ActualEnd > cur.ActualStart:
				cur.Kind = "replace"
			case cur.GoldenEnd > cur.GoldenStart:
				cur.Kind = "delete"
			default:
				cur.Kind = "insert"
			}
			hunks = append(hunks, *cur)
			cur = nil
		}
	}
	// 连续的非相等操作合并为一个变更块；区间按所有操作坐标取并集，
	// 避免替换序列中 del/ins 交错时一侧区间被重置。
	for _, op := range ops {
		if op.typ == 0 {
			flush()
			continue
		}
		if cur == nil {
			cur = &Hunk{
				GoldenStart: op.ai, GoldenEnd: op.ai,
				ActualStart: op.bi, ActualEnd: op.bi,
			}
		}
		if op.typ == 1 { // golden 侧删除：a[ai] 不与 b 对齐
			if op.ai < cur.GoldenStart {
				cur.GoldenStart = op.ai
			}
			if op.ai+1 > cur.GoldenEnd {
				cur.GoldenEnd = op.ai + 1
			}
			// 纯删除时 actual 区间退化为边界点 op.bi
			if cur.ActualEnd == cur.ActualStart {
				cur.ActualStart, cur.ActualEnd = op.bi, op.bi
			}
		} else { // actual 侧插入：b[bi] 不与 a 对齐
			if op.bi < cur.ActualStart {
				cur.ActualStart = op.bi
			}
			if op.bi+1 > cur.ActualEnd {
				cur.ActualEnd = op.bi + 1
			}
			// 纯插入时 golden 区间退化为边界点 op.ai
			if cur.GoldenEnd == cur.GoldenStart {
				cur.GoldenStart, cur.GoldenEnd = op.ai, op.ai
			}
		}
	}
	flush()
	return hunks
}

func runeLen(s string) int { return len([]rune(s)) }

func pct(delta, base int) float64 {
	if base == 0 {
		return 0
	}
	return float64(delta) / float64(base) * 100
}

func round2(x float64) float64 {
	return math.Round(x*100) / 100
}

// ---------- 转义方案与位置模型（搭配区域枚举） ----------

const (
	escNone      = "none"
	escBackslash = "backslash"   // {{ -> \{{ （不改写匹配串本身）
	escZWSP      = "zwsp"        // {{ -> {​{ （插入零宽空格，破坏字面 {{）
	escEntity    = "entity"      // 每个 { } -> &#123; / &#125;
	escDoubleBr  = "doublebrace" // {{ -> {{{{ , }} -> }}}}（format 风格加倍）
	posSource    = "source"      // 在原始输入源头转义（展示路径共用同一字符串）
	posVars      = "vars"        // 构造 vars 时只对拼装副本转义
	posFillValue = "fill-value"  // 在 Fill 注入值时转义（与 vars 同效，位置在引擎内）
	posPostFill  = "post-fill"   // 拼装完成后再整体转义（为时已晚）
)

func encode(s, scheme string) string {
	switch scheme {
	case escBackslash:
		return strings.ReplaceAll(s, "{{", `\{{`)
	case escZWSP:
		return strings.ReplaceAll(s, "{{", "{"+zwsp+"{")
	case escEntity:
		s = strings.ReplaceAll(s, "{", "&#123;")
		s = strings.ReplaceAll(s, "}", "&#125;")
		return s
	case escDoubleBr:
		s = strings.ReplaceAll(s, "{{", "{{{{")
		s = strings.ReplaceAll(s, "}}", "}}}}")
		return s
	default:
		return s
	}
}

func decode(s, scheme string) string {
	switch scheme {
	case escBackslash:
		return strings.ReplaceAll(s, `\{{`, `{{`)
	case escZWSP:
		return strings.ReplaceAll(s, zwsp, "")
	case escEntity:
		s = strings.ReplaceAll(s, "&#123;", "{")
		s = strings.ReplaceAll(s, "&#125;", "}")
		return s
	case escDoubleBr:
		s = strings.ReplaceAll(s, "}}}}", "}}")
		s = strings.ReplaceAll(s, "{{{{", "{{")
		return s
	default:
		return s
	}
}

var escapeSchemes = []string{escNone, escBackslash, escZWSP, escEntity, escDoubleBr}
var escapePositions = []string{posSource, posVars, posFillValue, posPostFill}
