// Package alias 实现按语种分表的别名词典与实体归一解析。
//
// 设计约束（对应任务要求）：
//   - 中文、英文别名分别存放在 zh.json / en.json 两张分表，查询永远带语种，
//     不存在一张把中英文写法混在一起的映射；
//   - 每个词条有跨语种共享的 EntityID，中文表与英文表通过同一 ID 汇合，
//     而不是靠混表互查；
//   - 解析支持双向：正查 别名 -> 规范实体（forward）；正查未命中时用
//     反查 规范名 -> 词条（reverse fallback）兜底，保证规范写法本身也能
//     归到同一实体；
//   - 入图前必须经过 Resolve，调用方拿到的节点 ID 是规范实体 ID。
package alias

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode"
)

const (
	// LangZH 是中文分表标识。
	LangZH = "zh"
	// LangEN 是英文分表标识。
	LangEN = "en"

	// ViaForward 表示正查命中：输入是某条目的别名。
	ViaForward = "forward"
	// ViaReverseFallback 表示正查未命中、反查兜底命中：输入是某条目的规范名。
	ViaReverseFallback = "reverse"
	// ViaUnknown 表示词典中没有任何对应写法，调用方按归一化字面量自建节点。
	ViaUnknown = "unknown"
)

// Entry 是某一语种子表中的一个实体词条。
type Entry struct {
	// ID 是跨语种共享的规范实体标识，例如 ent.idempotency-key。
	ID string `json:"id"`
	// Canonical 是该语种下的规范写法。
	Canonical string `json:"canonical"`
	// Aliases 是该语种下的其他写法（别名）。
	Aliases []string `json:"aliases"`
}

// Table 是一张单语种别名词典分表。
type Table struct {
	Lang    string  `json:"lang"`
	Name    string  `json:"name"`
	Note    string  `json:"note"`
	Entries []Entry `json:"entries"`
}

// Resolution 是一次写法解析的结果。
type Resolution struct {
	// EntityID 是归一后的节点 ID：词典命中时为跨语种规范 ID；
	// 未命中时为归一化后的字面写法（新写法仍以自身入图，不会被丢弃）。
	EntityID string
	// Lang 是实际查询的分表语种。
	Lang string
	// Raw 是原始输入写法。
	Raw string
	// Canonical 是命中词条在该语种表中的规范写法。
	Canonical string
	// Via 是命中路径：forward / reverse / unknown。
	Via string
	// Known 表示是否在词典中命中。
	Known bool
}

// Mention 是从自由文本中 spotting 到的一个实体写法。
type Mention struct {
	Lang        string
	EntityID    string
	MatchedForm string
	Canonical   string
	Via         string
}

// Resolver 持有多张按语种隔离的分表及双向索引。
type Resolver struct {
	langs   []string
	tables  map[string]*Table
	forward map[string]map[string]int // lang -> 别名归一键 -> entry 下标（正查）
	reverse map[string]map[string]int // lang -> 规范名归一键 -> entry 下标（反查）
}

// Normalize 做轻量键归一：折叠空白并小写。不做标点/同义折叠——
// 像 Idempotency-Key 与 Idempotency Key 这种差异必须由词典显式合并，
// 而不是被字符串规则悄悄吃掉。
func Normalize(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// Key 返回某语种下的查表键。语种参数预留给未来的语种专属归一规则；
// 当前两张表使用同一套轻量归一，分表隔离体现在“只查指定 lang 的索引”。
func Key(lang, s string) string {
	_ = lang
	return Normalize(s)
}

// DetectLang 按文字系统判断语种：含汉字视为中文，否则含拉丁字母视为英文。
func DetectLang(s string) string {
	hasHan, hasLatin := false, false
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			hasHan = true
		case r <= unicode.MaxASCII && unicode.IsLetter(r):
			hasLatin = true
		case unicode.IsLetter(r) && r < 0x3000:
			hasLatin = true
		}
	}
	if hasHan {
		return LangZH
	}
	if hasLatin {
		return LangEN
	}
	return ""
}

// New 用若干张分表构造解析器并建立双向索引。
func New(tables ...*Table) (*Resolver, error) {
	r := &Resolver{
		tables:  map[string]*Table{},
		forward: map[string]map[string]int{},
		reverse: map[string]map[string]int{},
	}
	seenLang := map[string]bool{}
	for _, t := range tables {
		if t == nil {
			return nil, fmt.Errorf("%w: 别名词典表为空", ErrDict)
		}
		if t.Lang == "" {
			return nil, fmt.Errorf("%w: 分表缺少 lang", ErrDict)
		}
		if seenLang[t.Lang] {
			return nil, fmt.Errorf("%w: 语种 %s 的分表重复", ErrDict, t.Lang)
		}
		if len(t.Entries) == 0 {
			return nil, fmt.Errorf("%w: %s 分表没有任何词条", ErrDict, t.Lang)
		}
		seenLang[t.Lang] = true
		r.langs = append(r.langs, t.Lang)
		r.tables[t.Lang] = t
		r.forward[t.Lang] = map[string]int{}
		r.reverse[t.Lang] = map[string]int{}

		seenID := map[string]bool{}
		keys := map[string]string{} // 归一键 -> 角色，用于表内冲突检测
		for i, e := range t.Entries {
			if strings.TrimSpace(e.ID) == "" {
				return nil, fmt.Errorf("%w: %s 表第 %d 条缺少 id", ErrDict, t.Lang, i)
			}
			if strings.TrimSpace(e.Canonical) == "" {
				return nil, fmt.Errorf("%w: %s 表条目 %s 缺少 canonical", ErrDict, t.Lang, e.ID)
			}
			idKey := e.ID
			if seenID[idKey] {
				return nil, fmt.Errorf("%w: %s 表内实体 id 重复 %s", ErrDict, t.Lang, e.ID)
			}
			seenID[idKey] = true

			ck := Key(t.Lang, e.Canonical)
			if prev, ok := keys[ck]; ok {
				return nil, fmt.Errorf("%w: %s 表规范名键 %q 与 %s 冲突", ErrDict, t.Lang, ck, prev)
			}
			keys[ck] = "canonical:" + e.ID
			r.reverse[t.Lang][ck] = i

			for _, a := range e.Aliases {
				ak := Key(t.Lang, a)
				if ak == "" {
					return nil, fmt.Errorf("%w: %s 表条目 %s 有空别名", ErrDict, t.Lang, e.ID)
				}
				if prev, ok := keys[ak]; ok {
					return nil, fmt.Errorf("%w: %s 表别名键 %q 与 %s 冲突", ErrDict, t.Lang, ak, prev)
				}
				keys[ak] = "alias:" + e.ID
				r.forward[t.Lang][ak] = i
			}
		}
	}
	if len(r.langs) == 0 {
		return nil, fmt.Errorf("%w: 至少需要一张分表", ErrDict)
	}
	sort.Strings(r.langs)
	return r, nil
}

// LoadDir 加载目录下全部 *.json 分表（文件名不要求固定，但表内 lang 必须唯一）。
func LoadDir(dir string) (*Resolver, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var tables []*Table
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var t Table
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, fmt.Errorf("解析 %s 失败: %w", f, err)
		}
		tables = append(tables, &t)
	}
	if len(tables) == 0 {
		return nil, fmt.Errorf("%w: 目录 %s 下没有 JSON 分表", ErrDict, dir)
	}
	return New(tables...)
}

// RepoRoot 返回仓库根目录（依据本文件位置向上两级）。
func RepoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// DefaultDictDir 按 ALIAS_DICT_DIR、当前工作目录、源码位置的顺序寻找 data/aliases。
func DefaultDictDir() string {
	if d := os.Getenv("ALIAS_DICT_DIR"); d != "" {
		return d
	}
	candidates := []string{
		filepath.Join("data", "aliases"),
		filepath.Join(RepoRoot(), "data", "aliases"),
		filepath.Join(RepoRoot(), "internal", "alias", "..", "..", "data", "aliases"),
	}
	for _, c := range candidates {
		if fi, err := os.Stat(filepath.Join(c, "zh.json")); err == nil && !fi.IsDir() {
			return c
		}
	}
	return candidates[0]
}

// Languages 返回已加载分表的语种（有序）。
func (r *Resolver) Languages() []string {
	out := make([]string, len(r.langs))
	copy(out, r.langs)
	return out
}

// Table 返回指定语种分表，不存在返回 nil。
func (r *Resolver) Table(lang string) *Table { return r.tables[lang] }

// Resolve 是带反查兜底的双向解析入口：
// 先在指定语种分表做正查（别名键 -> 词条）；未命中且 allowReverse 时，
// 再用规范名反查索引兜底。lang 为空时自动检测语种。
func (r *Resolver) Resolve(lang, surface string) (Resolution, bool) {
	return r.resolve(lang, surface, true)
}

// ResolveForwardOnly 只做正查、不走反查兜底，用于消融对照。
func (r *Resolver) ResolveForwardOnly(lang, surface string) (Resolution, bool) {
	return r.resolve(lang, surface, false)
}

func (r *Resolver) resolve(lang, surface string, allowReverse bool) (Resolution, bool) {
	if strings.TrimSpace(surface) == "" {
		return Resolution{Via: ViaUnknown, Raw: surface}, false
	}
	if lang == "" {
		lang = DetectLang(surface)
	}
	key := Key(lang, surface)
	base := Resolution{EntityID: key, Lang: lang, Raw: surface, Via: ViaUnknown}
	tbl := r.tables[lang]
	if tbl == nil {
		// 该语种没有分表：不允许跨表混查，按字面量入图。
		return base, false
	}
	if idx, ok := r.forward[lang][key]; ok {
		e := tbl.Entries[idx]
		return Resolution{EntityID: e.ID, Lang: lang, Raw: surface, Canonical: e.Canonical, Via: ViaForward, Known: true}, true
	}
	if allowReverse {
		if idx, ok := r.reverse[lang][key]; ok {
			e := tbl.Entries[idx]
			return Resolution{EntityID: e.ID, Lang: lang, Raw: surface, Canonical: e.Canonical, Via: ViaReverseFallback, Known: true}, true
		}
	}
	return base, false
}

// Forms 返回某实体在指定语种分表中的全部写法（规范名在前，别名在后），
// 即“规范实体 -> 别名集合”的反查展开。
func (r *Resolver) Forms(lang, entityID string) []string {
	tbl := r.tables[lang]
	if tbl == nil {
		return nil
	}
	for _, e := range tbl.Entries {
		if e.ID == entityID {
			out := make([]string, 0, 1+len(e.Aliases))
			out = append(out, e.Canonical)
			out = append(out, e.Aliases...)
			return out
		}
	}
	return nil
}

// SiblingForms 按共享 EntityID 取所有语种分表中的写法，用于跨语种展开；
// 调用方是显式按 ID 会合，并不存在中英文混表查询。
func (r *Resolver) SiblingForms(entityID string) map[string][]string {
	out := map[string][]string{}
	for _, lang := range r.langs {
		if f := r.Forms(lang, entityID); f != nil {
			out[lang] = f
		}
	}
	return out
}

// MatchMentions 在自由文本中按各语种分表 spotting 实体写法。
// 每个词条只返回最长命中的写法；扫描严格分语种进行。
func (r *Resolver) MatchMentions(text string) []Mention {
	normText := Normalize(text)
	var out []Mention
	for _, lang := range r.langs {
		tbl := r.tables[lang]
		type cand struct {
			key, form string
			entryIdx  int
			isCanon   bool
		}
		var cands []cand
		for i, e := range tbl.Entries {
			cands = append(cands, cand{Key(lang, e.Canonical), e.Canonical, i, true})
			for _, a := range e.Aliases {
				cands = append(cands, cand{Key(lang, a), a, i, false})
			}
		}
		sort.SliceStable(cands, func(i, j int) bool { return len(cands[i].key) > len(cands[j].key) })
		claimed := map[int]bool{}
		for _, c := range cands {
			if claimed[c.entryIdx] {
				continue
			}
			if c.key != "" && strings.Contains(normText, c.key) {
				e := tbl.Entries[c.entryIdx]
				via := ViaForward
				if c.isCanon {
					via = ViaReverseFallback
				}
				out = append(out, Mention{
					Lang: lang, EntityID: e.ID, MatchedForm: c.form,
					Canonical: e.Canonical, Via: via,
				})
				claimed[c.entryIdx] = true
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].EntityID < out[j].EntityID })
	return out
}

// ExpandQuery 用别名词典扩展查询：先 spotting + 正/反查解析，
// 再沿反查方向把同一语种表内的全部写法补进查询。
// crossLingual 为真时，再经共享 ID 追加其他语种分表的写法。
func (r *Resolver) ExpandQuery(query string, crossLingual bool) string {
	mentions := r.MatchMentions(query)
	extra := []string{}
	seen := map[string]bool{Normalize(query): true}
	add := func(form string) {
		k := Normalize(form)
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		extra = append(extra, form)
	}
	for _, m := range mentions {
		for _, f := range r.Forms(m.Lang, m.EntityID) {
			add(f)
		}
		if crossLingual {
			for lang, forms := range r.SiblingForms(m.EntityID) {
				if lang == m.Lang {
					continue
				}
				for _, f := range forms {
					add(f)
				}
			}
		}
	}
	if len(extra) == 0 {
		return query
	}
	return query + " " + strings.Join(extra, " ")
}

// Stats 返回各表词条数与别名总数，供核对报告使用。
func (r *Resolver) Stats() map[string]map[string]int {
	out := map[string]map[string]int{}
	for _, lang := range r.langs {
		entries, aliases := len(r.tables[lang].Entries), 0
		for _, e := range r.tables[lang].Entries {
			aliases += len(e.Aliases)
		}
		out[lang] = map[string]int{"entries": entries, "aliases": aliases, "forms": entries + aliases}
	}
	return out
}
