// Package dedup 处理多版本文档的时效排序与同源去重。
// 检索结果默认按 BM25 排序，同源文档的不同版本被当成独立文档；
// 这里在排序之后叠加“按来源保留最新”的去重，并允许把时效当排序键。
package dedup

import (
	"sort"
	"strings"
	"unicode"

	"goagent/internal/model"
)

// Key 是文档的同源标识集合，按优先级从强到弱排列。
// 集合大小等于可识别的同源标识数：四个。
// 注意 hash 只对正文完全相同的副本有效；修订版正文变了，hash 无法合并版本。
var Key = []string{
	"doc_id", // 显式文档编号
	"url",    // 规范化 URL（去跟踪参数与锚点）
	"title",  // 规范化标题
	"hash",   // 规范化正文（仅同文副本）
}

// Meta 是一篇检索结果可带的元数据。零值字段视为不可识别。
type Meta struct {
	DocID     string
	URL       string
	Title     string
	Text      string
	Published int64 // 发布时间，Unix 秒
}

// KeysOf 返回该元数据在当前 Key 集合上可识别的同源标识值，按强到弱。
func KeysOf(m Meta) []string {
	var out []string
	if s := strings.TrimSpace(m.DocID); s != "" {
		out = append(out, "doc_id:"+s)
	}
	if s := normalizeURL(m.URL); s != "" {
		out = append(out, "url:"+s)
	}
	if s := normalizeTitle(m.Title); s != "" {
		out = append(out, "title:"+s)
	}
	if s := normalizeText(m.Text); s != "" {
		out = append(out, "hash:"+s)
	}
	return out
}

// SourceKey 取可识别标识里最强的一个作为同源键；全部不可识别时返回空串，
// 表示该文档不参与去重（保留，避免误删）。
func SourceKey(m Meta) string {
	ks := KeysOf(m)
	if len(ks) == 0 {
		return ""
	}
	return ks[0]
}

// keyOf 只取指定的某一个同源标识；不可识别时返回空串。
func keyOf(m Meta, key string) string {
	for _, k := range KeysOf(m) {
		if strings.HasPrefix(k, key+":") {
			return k
		}
	}
	return ""
}

func normalizeURL(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if i := strings.IndexByte(s, '#'); i >= 0 {
		s = s[:i]
	}
	q := ""
	if i := strings.IndexByte(s, '?'); i >= 0 {
		s, q = s[:i], s[i+1:]
	}
	var keep []string
	for _, kv := range strings.Split(q, "&") {
		if kv == "" {
			continue
		}
		k := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			k = kv[:i]
		}
		switch strings.ToLower(k) {
		case "utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content", "spm", "from", "ref":
			continue
		}
		keep = append(keep, kv)
	}
	s = strings.ToLower(strings.TrimRight(s, "/"))
	if len(keep) > 0 {
		s += "?" + strings.Join(keep, "&")
	}
	return s
}

func normalizeTitle(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

func normalizeText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsSpace(r) {
			continue
		}
		if unicode.IsPunct(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ByTimeDesc 按发布时间倒序稳定排序。时间相同的保持原有相对次序。
func ByTimeDesc(hits []model.Hit, meta func(model.Hit) Meta) []model.Hit {
	cp := append([]model.Hit(nil), hits...)
	sort.SliceStable(cp, func(a, b int) bool {
		return meta(cp[a]).Published > meta(cp[b]).Published
	})
	return cp
}

// LatestBySource 在已按时间倒序的序列上按来源去重，每组只留首条（最新版）。
// 返回保留集与被丢弃的历史版本条数。无法识别来源的条目一律保留。
func LatestBySource(hits []model.Hit, meta func(model.Hit) Meta) ([]model.Hit, int) {
	seen := make(map[string]bool, len(hits))
	kept := make([]model.Hit, 0, len(hits))
	dropped := 0
	for _, h := range hits {
		key := SourceKey(meta(h))
		if key == "" {
			kept = append(kept, h)
			continue
		}
		if seen[key] {
			dropped++
			continue
		}
		seen[key] = true
		kept = append(kept, h)
	}
	return kept, dropped
}

// DedupByKey 只用指定的一个标识去重，用于比较不同键的消重能力。
// 缺少该标识的条目保留；返回保留集与丢弃数。
func DedupByKey(hits []model.Hit, key string, meta func(model.Hit) Meta) ([]model.Hit, int) {
	seen := make(map[string]bool, len(hits))
	kept := make([]model.Hit, 0, len(hits))
	dropped := 0
	for _, h := range hits {
		k := keyOf(meta(h), key)
		if k == "" {
			kept = append(kept, h)
			continue
		}
		if seen[k] {
			dropped++
			continue
		}
		seen[k] = true
		kept = append(kept, h)
	}
	return kept, dropped
}

// OverlapTimeAndDedup 按时间倒序后再去重，返回去重后的最新版结果与丢弃数。
func OverlapTimeAndDedup(hits []model.Hit, meta func(model.Hit) Meta) ([]model.Hit, int) {
	return LatestBySource(ByTimeDesc(hits, meta), meta)
}

// Stats 是同一来源重复条目的统计：N 条、G 个来源、Dup = N-G 条重复。
type Stats struct {
	N, G, Dup int
}

// Rate 是重复条数占全部条目的比例。
func (s Stats) Rate() float64 {
	if s.N == 0 {
		return 0
	}
	return float64(s.Dup) / float64(s.N)
}

// Measure 按最强同源键统计重复条数。空键条目不并入任何来源。
func Measure(hits []model.Hit, meta func(model.Hit) Meta) Stats {
	groups := make(map[string]int, len(hits))
	st := Stats{N: len(hits)}
	for _, h := range hits {
		k := SourceKey(meta(h))
		if k == "" {
			continue
		}
		groups[k]++
	}
	st.G = len(groups)
	for _, n := range groups {
		st.Dup += n - 1
	}
	return st
}
