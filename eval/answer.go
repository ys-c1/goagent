package eval

import (
	"regexp"
	"strings"

	"goagent/internal/model"
	"goagent/internal/retrieve"
)

// AnswerResult 是确定性应答器对一条样本的作答过程与产物。
type AnswerResult struct {
	Text          string            // 渲染后的系统答案
	Resolved      map[string]string // 各槽位实际抽取到的值（未获取为空串）
	EvidenceIDs   []string          // 命中的证据块 ID
	EvidenceTexts []string          // 命中的证据块文本（按 BM25 序）
}

// Answerer 是受控沙盘里的“RAG 作答步骤”的确定性替身：
//   - 全局索引 = 六个场景的公共知识页（所有切分协议下不变）；
//   - 用户记忆索引 = 仅由本次切分训练侧样本的问答构成，且按 user_id 隔离。
//
// 于是划分键决定了评测侧用户在训练侧是否存在兄弟样本证据：
// 键越细（sample/session/conversation），同一用户的样本越容易跨侧，
// 用户私有槽位越能从兄弟问答中被 BM25 召回并填充——这正是要审计的泄漏通道。
type Answerer struct {
	global      *retrieve.Index
	userIndexes map[string]*retrieve.Index
	topKGlobal  int
	topKUser    int
	regexCache  map[string]*regexp.Regexp
}

// NewAnswerer 用全局知识页构建应答器。
func NewAnswerer(pages []KBPage, cfg AuditConfig) *Answerer {
	chunks := make([]model.Chunk, 0, len(pages))
	for _, p := range pages {
		chunks = append(chunks, model.Chunk{ID: p.ID, DocID: p.ID, Text: p.Text})
	}
	a := &Answerer{
		global:      retrieve.NewIndex(chunks),
		userIndexes: map[string]*retrieve.Index{},
		topKGlobal:  cfg.TopKGlobal,
		topKUser:    cfg.TopKUser,
		regexCache:  map[string]*regexp.Regexp{},
	}
	return a
}

// BuildUserMemory 用训练侧样本构建“按用户隔离”的记忆索引。
// 每条训练样本成为一个记忆块（问 + 封存参考答案文本）。
func (a *Answerer) BuildUserMemory(train []Sample) {
	byUser := map[string][]model.Chunk{}
	for _, s := range train {
		text := "问：" + s.Query + "\n答：" + s.Reference
		byUser[s.UserID] = append(byUser[s.UserID], model.Chunk{
			ID:    "mem-" + s.ID,
			DocID: "mem-" + s.ID,
			Text:  text,
		})
	}
	a.userIndexes = make(map[string]*retrieve.Index, len(byUser))
	for u, chunks := range byUser {
		a.userIndexes[u] = retrieve.NewIndex(chunks)
	}
}

func (a *Answerer) compile(pattern string) *regexp.Regexp {
	if re, ok := a.regexCache[pattern]; ok {
		return re
	}
	re := regexp.MustCompile(pattern)
	a.regexCache[pattern] = re
	return re
}

// evidenceFromHits 按 BM25 顺序取出证据块文本与 ID。
func evidenceFromHits(hits []model.Hit) (ids, texts []string) {
	for _, h := range hits {
		ids = append(ids, h.Chunk.ID)
		texts = append(texts, h.Chunk.Text)
	}
	return
}

// resolveSlot 在证据文本中按槽位规约抽取值；抽不到返回空串。
func (a *Answerer) resolveSlot(sd slotDef, evidence []string) string {
	switch sd.Kind {
	case kindRegex:
		re := a.compile(sd.Regex)
		for _, text := range evidence {
			m := re.FindStringSubmatch(text)
			if len(m) > 1 && m[1] != "" {
				return m[1]
			}
			if m != nil && m[0] != "" {
				return m[0]
			}
		}
	case kindEnum:
		parts := make([]string, 0, len(sd.Enum))
		for _, v := range sd.Enum {
			parts = append(parts, regexp.QuoteMeta(v))
		}
		re := a.compile("(?:" + strings.Join(parts, "|") + ")")
		for _, text := range evidence {
			if m := re.FindString(text); m != "" {
				return m
			}
		}
	}
	return ""
}

// Answer 对一条样本执行检索 + 槽位填充 + 模板化作答。
func (a *Answerer) Answer(s Sample) AnswerResult {
	def := intentCatalog[s.Intent]

	globalHits := a.global.Search(s.Query, a.topKGlobal)
	gIDs, gTexts := evidenceFromHits(globalHits)

	var uIDs, uTexts []string
	if uix := a.userIndexes[s.UserID]; uix != nil {
		uHits := uix.Search(s.Query, a.topKUser)
		uIDs, uTexts = evidenceFromHits(uHits)
	}

	resolved := map[string]string{}
	var evidenceIDs, evidenceTexts []string
	for _, sd := range def.Slots {
		var pool []string
		var ids []string
		if sd.Scope == ScopeUser {
			pool, ids = uTexts, uIDs
		} else {
			pool, ids = gTexts, gIDs
		}
		val := a.resolveSlot(sd, pool)
		resolved[sd.Name] = val
		if val != "" {
			evidenceIDs = append(evidenceIDs, ids...)
			evidenceTexts = append(evidenceTexts, pool...)
		}
	}
	// 证据去重并保持顺序。
	evidenceIDs = uniqStrings(evidenceIDs)
	evidenceTexts = uniqStrings(evidenceTexts)

	text := renderTemplate(def.Template, resolved, "【未获取】")
	return AnswerResult{Text: text, Resolved: resolved, EvidenceIDs: evidenceIDs, EvidenceTexts: evidenceTexts}
}

func uniqStrings(xs []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		if seen[x] {
			continue
		}
		seen[x] = true
		out = append(out, x)
	}
	return out
}
