// Package typedret 在现有 BM25 检索之上加一层类型标签，支持
// 不带意图的全局检索与带意图过滤的分类型检索两种模式。
package typedret

import (
	"goagent/internal/corpus"
	"goagent/internal/intent"
	"goagent/internal/model"
	"goagent/internal/retrieve"
)

// Store 持有全局索引与按意图划分的子索引。
type Store struct {
	global *retrieve.Index
	byType map[intent.Intent]*retrieve.Index
	meta   map[string]corpus.TypedChunk
	all    []corpus.TypedChunk
}

// New 用带类型标签的块建索引。
func New(chunks []corpus.TypedChunk) *Store {
	s := &Store{
		byType: map[intent.Intent]*retrieve.Index{},
		meta:   map[string]corpus.TypedChunk{},
		all:    chunks,
	}
	globalModels := make([]model.Chunk, 0, len(chunks))
	typeModels := map[intent.Intent][]model.Chunk{}
	for _, c := range chunks {
		mc := model.Chunk{ID: c.ID, DocID: c.DocID, Text: c.Text}
		globalModels = append(globalModels, mc)
		typeModels[c.Type] = append(typeModels[c.Type], mc)
		s.meta[c.ID] = c
	}
	s.global = retrieve.NewIndex(globalModels)
	for t := intent.Intent(0); t < intent.Count; t++ {
		s.byType[t] = retrieve.NewIndex(typeModels[t])
	}
	return s
}

// TypedHit 是带类型标签的命中。
type TypedHit struct {
	Chunk  corpus.TypedChunk
	BM25   float64
	Rerank float64
}

// Search 无意图全局检索：在全部块上召回并重排（复现线上行为）。
func (s *Store) Search(query string, k int, wBM25 float64) []TypedHit {
	hits := retrieve.Rerank(s.global.Search(query, k*2), wBM25)
	if len(hits) > k {
		hits = hits[:k]
	}
	return s.wrap(hits)
}

// SearchTyped 意图过滤检索：只在指定类型的子索引内召回重排。
// 若该类型下没有任何块（分类落到不存在的类型不会发生，但防御性处理），返回空。
func (s *Store) SearchTyped(query string, k int, wBM25 float64, typ intent.Intent) []TypedHit {
	ix, ok := s.byType[typ]
	if !ok {
		return nil
	}
	hits := retrieve.Rerank(ix.Search(query, k*2), wBM25)
	if len(hits) > k {
		hits = hits[:k]
	}
	return s.wrap(hits)
}

func (s *Store) wrap(hits []model.Hit) []TypedHit {
	out := make([]TypedHit, 0, len(hits))
	for _, h := range hits {
		out = append(out, TypedHit{
			Chunk:  s.meta[h.Chunk.ID],
			BM25:   h.BM25,
			Rerank: h.Rerank,
		})
	}
	return out
}

// All 暴露原始块，供向量同质度计算使用。
func (s *Store) All() []corpus.TypedChunk { return s.all }
