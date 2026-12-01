// Package evalkit 是召回—预算—引用评测的驱动层。
//
// 它不重新实现检索或裁剪，而是直接调用仓库的真实链路：
// chunk.Split -> retrieve.NewIndex/Search -> retrieve.Rerank ->
// prompt.Trim，并用一个确定性的 grounded mock 应答器产出带引用标记的答案。
// 所有中间漏斗（候选、重排、TopK、预算保留、丢弃）都原样落盘，
// 供 Python 侧计算引用占比并与人工标注逐项核对。
package evalkit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"goagent/internal/chunk"
	"goagent/internal/model"
	"goagent/internal/prompt"
	"goagent/internal/retrieve"
)

// CorpusDoc 是评测语料中的一篇文档。
type CorpusDoc struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Question 是一条评测问题与人工金标。
// AnswerTemplate 是模拟 grounded LLM 的确定性答案模板，
// 用 {cite} 占位金块 ID（模板内写成 [{cite}] 即渲染为 [doc#i] 引用标记）。
// 仅当 GoldChunkIDs 中至少一个金块真正进入预算保留集时才渲染该模板；
// 否则应答器输出无引用的拒答，模拟"上下文里没有证据"的模型行为。
type Question struct {
	ID             string   `json:"id"`
	Text           string   `json:"text"`
	GoldChunkIDs   []string `json:"gold_chunk_ids"`
	AnswerTemplate string   `json:"answer_template"`
	Expect         string   `json:"expect,omitempty"` // 人工设计意图：easy/budget/miss/...
}

// Group 是一组预算 × TopK 实验条件。
type Group struct {
	Name   string `json:"name"`
	Budget int    `json:"budget"`
	TopK   int    `json:"topk"`
}

// Config 是一种召回/重排配置，WBM25 直接透传给 retrieve.Rerank。
type Config struct {
	Name  string  `json:"name"`
	Label string  `json:"label"`
	WBM25 float64 `json:"wbm25"`
}

// ChunkInfo 是落盘用的块快照。
type ChunkInfo struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Tokens int    `json:"tokens"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
}

// HitInfo 是一条命中快照，Rank 从 1 开始。
type HitInfo struct {
	ChunkID string  `json:"chunk_id"`
	Rank    int     `json:"rank"`
	BM25    float64 `json:"bm25"`
	Rerank  float64 `json:"rerank"`
}

// Row 是一次 配置 × 组 × 问题 的完整漏斗记录。
type Row struct {
	ConfigName string  `json:"config"`
	ConfigW    float64 `json:"config_wbm25"`
	GroupName  string  `json:"group"`
	Budget     int     `json:"budget"`
	TopK       int     `json:"topk"`

	QID      string `json:"qid"`
	Question string `json:"question"`

	ChunkSize int `json:"chunk_size"`
	Overlap   int `json:"overlap"`
	NumChunks int `json:"num_chunks"`

	Candidates []HitInfo `json:"candidates"` // Search(TopK*2) 原始 BM25 序
	Reranked   []HitInfo `json:"reranked"`   // Rerank 后全序
	TopKHits   []HitInfo `json:"topk_hits"`  // 截断 TopK（预算裁剪前）

	Kept       []ChunkInfo `json:"kept"` // 预算裁剪后真正进入提示词的块
	Dropped    int         `json:"dropped"`
	UsedTokens int         `json:"used_tokens"`

	GoldInCandidates bool     `json:"gold_in_candidates"`
	GoldInTopK       bool     `json:"gold_in_topk"`
	GoldRankTopK     int      `json:"gold_rank_topk"` // 0 表示不在 TopK
	GoldInKept       bool     `json:"gold_in_kept"`
	GoldKeptIDs      []string `json:"gold_kept_ids"`

	Answer     string   `json:"answer"`
	AnswerMode string   `json:"answer_mode"` // scripted=金块可见并作答；abstain=无证据拒答
	Markers    []string `json:"markers"`
}

// Report 是整个评测的落盘结构。
type Report struct {
	GeneratedAt string      `json:"generated_at"`
	ChunkSize   int         `json:"chunk_size"`
	Overlap     int         `json:"overlap"`
	TokenEstim  string      `json:"token_estimator"`
	Configs     []Config    `json:"configs"`
	Groups      []Group     `json:"groups"`
	Chunks      []ChunkInfo `json:"chunks"`
	Questions   []Question  `json:"questions"`
	Rows        []Row       `json:"rows"`
}

var markerRe = regexp.MustCompile(`\[([A-Za-z0-9_-]+#\d+)\]`)

// LoadCorpus 读取语料 JSON。
func LoadCorpus(path string) ([]CorpusDoc, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var docs []CorpusDoc
	if err := json.Unmarshal(b, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

// LoadQuestions 读取问题与人工金标。
func LoadQuestions(path string) ([]Question, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var qs []Question
	if err := json.Unmarshal(b, &qs); err != nil {
		return nil, err
	}
	return qs, nil
}

// DumpChunks 只跑切分并返回块快照，用于核对金块 ID 与长度。
func DumpChunks(docs []CorpusDoc, size, overlap int) ([]ChunkInfo, error) {
	var all []model.Chunk
	for _, d := range docs {
		cs, err := chunk.Split(model.Doc{ID: d.ID, Text: d.Text}, size, overlap)
		if err != nil {
			return nil, err
		}
		all = append(all, cs...)
	}
	out := make([]ChunkInfo, 0, len(all))
	for _, c := range all {
		out = append(out, ChunkInfo{
			ID: c.ID, Text: c.Text, Tokens: chunk.EstimateTokens(c.Text),
			Start: c.Start, End: c.End,
		})
	}
	return out, nil
}

func hitInfo(h model.Hit, rank int) HitInfo {
	return HitInfo{ChunkID: h.Chunk.ID, Rank: rank, BM25: h.BM25, Rerank: h.Rerank}
}

// Run 执行完整笛卡尔评测：configs × groups × questions。
func Run(docs []CorpusDoc, qs []Question, cfgs []Config, groups []Group, size, overlap int) (*Report, error) {
	chunks, err := DumpChunks(docs, size, overlap)
	if err != nil {
		return nil, err
	}
	var modelChunks []model.Chunk
	for _, c := range chunks {
		modelChunks = append(modelChunks, model.Chunk{ID: c.ID, Text: c.Text})
	}
	ix := retrieve.NewIndex(modelChunks)

	rep := &Report{
		GeneratedAt: time.Now().Format(time.RFC3339),
		ChunkSize:   size, Overlap: overlap,
		TokenEstim: "chunk.EstimateTokens: CJK 1 字≈1 token，ASCII 4 字符≈1 token",
		Configs:    cfgs, Groups: groups, Chunks: chunks, Questions: qs,
	}

	for _, cfg := range cfgs {
		for _, g := range groups {
			for _, q := range qs {
				row := Row{
					ConfigName: cfg.Name, ConfigW: cfg.WBM25,
					GroupName: g.Name, Budget: g.Budget, TopK: g.TopK,
					QID: q.ID, Question: q.Text,
					ChunkSize: size, Overlap: overlap, NumChunks: len(chunks),
				}

				// 1) 召回候选池：与 api.Ask 一致取 TopK*2，Search 内部按 BM25 排序并过滤 0 分。
				cand := ix.Search(q.Text, g.TopK*2)
				row.Candidates = make([]HitInfo, 0, len(cand))
				for i, h := range cand {
					row.Candidates = append(row.Candidates, hitInfo(h, i+1))
				}
				candIDs := map[string]bool{}
				for _, h := range cand {
					candIDs[h.Chunk.ID] = true
				}

				// 2) 融合重排（直接调用生产代码 retrieve.Rerank）。
				reranked := retrieve.Rerank(append([]model.Hit(nil), cand...), cfg.WBM25)
				row.Reranked = make([]HitInfo, 0, len(reranked))
				for i, h := range reranked {
					row.Reranked = append(row.Reranked, hitInfo(h, i+1))
				}

				// 3) TopK 截断（预算裁剪之前）。
				top := reranked
				if len(top) > g.TopK {
					top = top[:g.TopK]
				}
				row.TopKHits = make([]HitInfo, 0, len(top))
				topIDs := map[string]int{}
				for i, h := range top {
					row.TopKHits = append(row.TopKHits, hitInfo(h, i+1))
					topIDs[h.Chunk.ID] = i + 1
				}

				// 4) 优先级 = 排名倒数（与 api.Ask 相同：rank1 优先级最高），再做预算裁剪。
				ctxs := make([]prompt.Context, 0, len(top))
				for i, h := range top {
					ctxs = append(ctxs, prompt.Context{Text: h.Chunk.Text, Priority: len(top) - i})
				}
				keptCtx, dropped := prompt.Trim(ctxs, g.Budget)
				row.Dropped = dropped

				// Trim 按 Text 回映到 Hit（与 api.Ask 的回映逻辑一致）。
				keptIDs := map[string]bool{}
				row.Kept = make([]ChunkInfo, 0, len(keptCtx))
				for _, k := range keptCtx {
					for _, h := range top {
						if h.Chunk.Text == k.Text {
							ci := ChunkInfo{ID: h.Chunk.ID, Text: h.Chunk.Text, Tokens: chunk.EstimateTokens(h.Chunk.Text)}
							row.Kept = append(row.Kept, ci)
							row.UsedTokens += ci.Tokens
							keptIDs[h.Chunk.ID] = true
							break
						}
					}
				}

				// 5) 金标漏斗定位。
				goldSet := map[string]bool{}
				for _, gid := range q.GoldChunkIDs {
					goldSet[gid] = true
				}
				for gid := range goldSet {
					if candIDs[gid] {
						row.GoldInCandidates = true
					}
					if rank, ok := topIDs[gid]; ok {
						row.GoldInTopK = true
						if row.GoldRankTopK == 0 || rank < row.GoldRankTopK {
							row.GoldRankTopK = rank
						}
					}
					if keptIDs[gid] {
						row.GoldInKept = true
						row.GoldKeptIDs = append(row.GoldKeptIDs, gid)
					}
				}

				// 6) 确定性 grounded 应答：金块可见才作答，否则拒答。
				answer := ""
				mode := "abstain"
				for _, gid := range q.GoldChunkIDs {
					if keptIDs[gid] {
						answer = strings.ReplaceAll(q.AnswerTemplate, "{cite}", gid)
						mode = "scripted"
						break
					}
				}
				if mode == "abstain" {
					answer = "未在当前召回并进入提示词的资料中找到与该问题相关的内容，无法给出有引用支撑的回答。"
				}
				row.Answer = answer
				row.AnswerMode = mode
				row.Markers = markerRe.FindAllString(answer, -1)

				rep.Rows = append(rep.Rows, row)
			}
		}
	}
	return rep, nil
}

// WriteJSON 以缩进 JSON 落盘，自动创建父目录。
func WriteJSON(path string, v any) error {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
