// Package enumval 复现“枚举字段只写进提示词、解析后不校验”导致的写库失败，
// 并量化三条处置路径（不校验 / 严格校验 / 宽松映射）各自的代价。
package enumval

import (
	"math"
	"math/rand"
)

// Field 描述一个输出字段；Enum 非空表示闭集取值（必须校验），为空表示开放文本。
type Field struct {
	Name string
	Enum []string
}

// Closed 报告字段是否闭集取值。
func (f Field) Closed() bool { return len(f.Enum) > 0 }

// Schema 返回示例对照表：八个字段，其中五个闭集、每集四个枚举，三个开放文本。
func Schema() []Field {
	return []Field{
		{Name: "status", Enum: []string{"open", "in_progress", "resolved", "closed"}},
		{Name: "priority", Enum: []string{"low", "medium", "high", "urgent"}},
		{Name: "category", Enum: []string{"billing", "auth", "perf", "other"}},
		{Name: "assignee_team", Enum: []string{"core", "platform", "support", "none"}},
		{Name: "sentiment", Enum: []string{"positive", "neutral", "negative", "mixed"}},
		{Name: "summary"},
		{Name: "customer_name"},
		{Name: "repro_steps"},
	}
}

// ClosedCount 返回闭集字段数。
func ClosedCount(schema []Field) int {
	n := 0
	for _, f := range schema {
		if f.Closed() {
			n++
		}
	}
	return n
}

// MustValidate 返回必须先校验的字段集合：恰好等于全部闭集字段。
func MustValidate(schema []Field) []string {
	var out []string
	for _, f := range schema {
		if f.Closed() {
			out = append(out, f.Name)
		}
	}
	return out
}

// 越界值的三个类别。
const (
	Clean   = iota // 模型直接给出枚举值
	Synonym        // 同义改写：映射表能映回正确枚举（可挽救）
	Trap           // 歧义改写：模糊映射会落到错误枚举
	Garbage        // 映射表查不到的自由文本
)

// Sim 模拟一个“提示词里列了枚举、但没有强约束”的模型。
type Sim struct {
	rnd     *rand.Rand
	synonym map[string]map[string]string      // field -> 真值 -> 同义变体文本
	trap    map[string]map[string]trapVariant // field -> 真值 -> 歧义变体
	garbage []string
}

type trapVariant struct {
	text   string
	target string // 模糊映射会落到的（错误）枚举
}

// NewSim 构造模拟器并为每个闭集字段生成变体表。
func NewSim(seed int64, schema []Field) *Sim {
	s := &Sim{
		rnd:     rand.New(rand.NewSource(seed)),
		synonym: map[string]map[string]string{},
		trap:    map[string]map[string]trapVariant{},
		garbage: []string{"N/A", "unknown", "待定", "看情况", ""},
	}
	for _, f := range schema {
		if !f.Closed() {
			continue
		}
		s.synonym[f.Name] = map[string]string{}
		s.trap[f.Name] = map[string]trapVariant{}
		for i, v := range f.Enum {
			s.synonym[f.Name][v] = synonymText(f.Name, v)
			t := f.Enum[(i+1)%len(f.Enum)]
			s.trap[f.Name][v] = trapVariant{text: "介于" + v + "和" + t + "之间", target: t}
		}
	}
	return s
}

func synonymText(field, v string) string {
	if field == "status" {
		switch v {
		case "open":
			return "待处理"
		case "in_progress":
			return "处理中"
		case "resolved":
			return "已解决"
		case "closed":
			return "已关闭"
		}
	}
	return "「" + v + "」" // 模型给枚举值套上引号/修饰，仍是同义改写
}

// Record 是一条模型输出；Truth 是闭集字段真值（仅评测可见，线上不可见）。
type Record struct {
	Truth map[string]string
	Raw   map[string]string
	Kind  map[string]int // 仅闭集字段：Clean/Synonym/Trap/Garbage
}

// Record 生成一条输出：每个闭集字段以 pOOB 概率被改写成自由文本；
// 越界时按 60% 同义 / 25% 歧义 / 15% 不可映射分布。
func (s *Sim) Record(schema []Field, pOOB float64) Record {
	rec := Record{Truth: map[string]string{}, Raw: map[string]string{}, Kind: map[string]int{}}
	for _, f := range schema {
		if !f.Closed() {
			rec.Raw[f.Name] = "自由文本"
			continue
		}
		truth := f.Enum[s.rnd.Intn(len(f.Enum))]
		rec.Truth[f.Name] = truth
		if s.rnd.Float64() >= pOOB {
			rec.Raw[f.Name] = truth
			rec.Kind[f.Name] = Clean
			continue
		}
		switch r := s.rnd.Float64(); {
		case r < 0.60:
			rec.Raw[f.Name] = s.synonym[f.Name][truth]
			rec.Kind[f.Name] = Synonym
		case r < 0.85:
			rec.Raw[f.Name] = s.trap[f.Name][truth].text
			rec.Kind[f.Name] = Trap
		default:
			rec.Raw[f.Name] = s.garbage[s.rnd.Intn(len(s.garbage))]
			rec.Kind[f.Name] = Garbage
		}
	}
	return rec
}

// Mapper 是宽松路径的事后映射表：既含正确同义词，也含会映错的歧义项，
// 与真实运维里“越攒越杂”的归一化字典一致。
func (s *Sim) Mapper() map[string]map[string]string {
	m := map[string]map[string]string{}
	for f, syns := range s.synonym {
		m[f] = map[string]string{}
		for truth, text := range syns {
			m[f][text] = truth
		}
		for _, tv := range s.trap[f] {
			m[f][tv.text] = tv.target
		}
	}
	return m
}

// FailEntry 是一条写库失败日志。
type FailEntry struct {
	Group string
	Field string
	Value string
}

// DB 模拟带 CHECK 约束的库：闭集字段越界则整行拒绝，逐字段记日志。
type DB struct {
	enumSets map[string]map[string]bool
	closed   []string
	Written  int
	FailLog  []FailEntry
}

// NewDB 按 schema 建库。
func NewDB(schema []Field) *DB {
	db := &DB{enumSets: map[string]map[string]bool{}}
	for _, f := range schema {
		if !f.Closed() {
			continue
		}
		db.closed = append(db.closed, f.Name)
		set := map[string]bool{}
		for _, v := range f.Enum {
			set[v] = true
		}
		db.enumSets[f.Name] = set
	}
	return db
}

// Insert 写入一行；任一闭集字段越界则整行失败并逐字段记日志。
func (db *DB) Insert(group string, values map[string]string) bool {
	bad := false
	for _, f := range db.closed {
		if !db.enumSets[f][values[f]] {
			db.FailLog = append(db.FailLog, FailEntry{Group: group, Field: f, Value: values[f]})
			bad = true
		}
	}
	if bad {
		return false
	}
	db.Written++
	return true
}

// Group 是一档问题开放度；POOB 是该档下模型把单个闭集值改写成自由文本的概率。
type Group struct {
	Name string
	POOB float64
}

// DefaultGroups 返回四档开放度。
func DefaultGroups() []Group {
	return []Group{
		{Name: "G0-封闭提问", POOB: 0.02},
		{Name: "G1-低开放", POOB: 0.08},
		{Name: "G2-中开放", POOB: 0.20},
		{Name: "G3-高开放", POOB: 0.45},
	}
}

// Stats 是一档开放度下三条路径的汇总。
type Stats struct {
	Group Group
	N     int

	OOBValues  int            // 解析阶段越界的闭集字段值个数
	FailRows   int            // 路径A（不校验）：写库失败的行数
	FailEntries int           // 路径A：写库失败日志条数（按字段计）
	FieldFails map[string]int // 路径A：按字段的失败条数

	StrictRejected        int // 路径B（严格）：被整条拒绝的行数
	StrictSalvageableLost int // 路径B：被拒绝但越界值全部可正确映射的行数

	LenientRescuedRows  int // 路径C（宽松）：含越界值、映射后完全正确的行数
	LenientDirtyRows    int // 路径C：含错误映射却仍写库成功的行数（静默污染）
	LenientMismapped    int // 路径C：被映到错误枚举的值个数
	LenientRejectedRows int // 路径C：含不可映射值而被拒绝的行数
}

// OOBRate 返回越界率（按闭集字段值计）。
func (s Stats) OOBRate(schema []Field) float64 {
	return float64(s.OOBValues) / float64(s.N*ClosedCount(schema))
}

// Run 对每档开放度各生成 n 条记录，顺序跑三条路径。
func Run(schema []Field, groups []Group, n int, seed int64) []Stats {
	out := make([]Stats, len(groups))
	for gi, g := range groups {
		sim := NewSim(seed+int64(gi), schema)
		mapper := sim.Mapper()
		dbA, dbB, dbC := NewDB(schema), NewDB(schema), NewDB(schema)
		st := Stats{Group: g, N: n, FieldFails: map[string]int{}}
		for i := 0; i < n; i++ {
			rec := sim.Record(schema, g.POOB)

			oob := 0
			for _, f := range schema {
				if f.Closed() && rec.Kind[f.Name] != Clean {
					oob++
				}
			}
			st.OOBValues += oob

			// 路径A：不校验，直接写库，靠 CHECK 约束兜底
			if !dbA.Insert(g.Name, rec.Raw) {
				st.FailRows++
			}

			// 路径B：严格校验，任一闭集字段越界则整条拒绝
			if oob > 0 {
				st.StrictRejected++
				salvageable := true
				for _, k := range rec.Kind {
					if k == Trap || k == Garbage {
						salvageable = false
					}
				}
				if salvageable {
					st.StrictSalvageableLost++
				}
			} else if !dbB.Insert(g.Name, rec.Raw) {
				panic("严格校验通过却写库失败")
			}

			// 路径C：宽松映射，能映则映，映不了整条拒绝
			mapped := map[string]string{}
			rowHasTrap, rowHasGarbage := false, false
			for _, f := range schema {
				if !f.Closed() {
					mapped[f.Name] = rec.Raw[f.Name]
					continue
				}
				switch rec.Kind[f.Name] {
				case Clean:
					mapped[f.Name] = rec.Raw[f.Name]
				case Synonym, Trap:
					mv, ok := mapper[f.Name][rec.Raw[f.Name]]
					if !ok {
						panic("映射表缺项")
					}
					mapped[f.Name] = mv
					if mv != rec.Truth[f.Name] {
						rowHasTrap = true
						st.LenientMismapped++
					}
				default: // Garbage
					rowHasGarbage = true
				}
			}
			switch {
			case rowHasGarbage:
				st.LenientRejectedRows++
			default:
				if oob > 0 && !rowHasTrap {
					st.LenientRescuedRows++
				}
				if rowHasTrap {
					st.LenientDirtyRows++
				}
				if !dbC.Insert(g.Name, mapped) {
					panic("映射后仍越界")
				}
			}
		}
		st.FailEntries = len(dbA.FailLog)
		for _, e := range dbA.FailLog {
			st.FieldFails[e.Field]++
		}
		out[gi] = st
	}
	return out
}

// Inevitable 返回 values 个闭集值、单值越界概率 p 时至少一次越界的概率。
func Inevitable(p float64, values int) float64 {
	return 1 - math.Pow(1-p, float64(values))
}

// Pearson 返回两组等长数据的相关系数。
func Pearson(xs, ys []float64) float64 {
	n := float64(len(xs))
	var mx, my float64
	for i := range xs {
		mx += xs[i]
		my += ys[i]
	}
	mx /= n
	my /= n
	var sxy, sxx, syy float64
	for i := range xs {
		dx, dy := xs[i]-mx, ys[i]-my
		sxy += dx * dy
		sxx += dx * dx
		syy += dy * dy
	}
	return sxy / math.Sqrt(sxx*syy)
}
