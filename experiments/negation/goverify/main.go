// Command goverify 用仓库真实的 internal/retrieve（未改动的生产代码路径）
// 对实验语料打分，输出：
//  1. 文档级 BM25 排名（复现“原始查询把旧版排最前”）；
//  2. 句子级全量分数，供 Python 移植版 bm25_port 逐项校验一致性。
//
// 用法: go run ./experiments/negation/goverify <go_input.json> <go_baseline.json>
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"goagent/internal/model"
	"goagent/internal/retrieve"
)

type DocIn struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Category string `json:"category"`
	Grade    int    `json:"grade"`
	Text     string `json:"text"`
}

type SentIn struct {
	SID string `json:"sid"`
	DID string `json:"did"`
	Text string `json:"text"`
}

type QueryIn struct {
	QID  string `json:"qid"`
	Text string `json:"text"`
}

type Input struct {
	Docs      []DocIn   `json:"docs"`
	Sentences []SentIn  `json:"sentences"`
	Queries   []QueryIn `json:"queries"`
}

type RankHit struct {
	ID       string  `json:"id"`
	Score    float64 `json:"score"`
	Category string  `json:"category,omitempty"`
	Grade    int     `json:"grade,omitempty"`
	Title    string  `json:"title,omitempty"`
}

type Output struct {
	DocRank   map[string][]RankHit  `json:"doc_rank"`
	SentScore map[string][]RankHit  `json:"sent_scores"`
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: goverify <go_input.json> <go_baseline.json>")
		os.Exit(2)
	}
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	var in Input
	if err := json.Unmarshal(raw, &in); err != nil {
		panic(err)
	}

	out := Output{DocRank: map[string][]RankHit{}, SentScore: map[string][]RankHit{}}

	// 1) 文档级索引：每篇文档一个 chunk（title + 正文），走真实 retrieve.NewIndex/Search
	docChunks := make([]model.Chunk, 0, len(in.Docs))
	docMeta := map[string]DocIn{}
	for _, d := range in.Docs {
		docChunks = append(docChunks, model.Chunk{ID: d.ID, DocID: d.ID, Text: d.Text})
		docMeta[d.ID] = d
	}
	docIx := retrieve.NewIndex(docChunks)
	for _, q := range in.Queries {
		hits := docIx.Search(q.Text, 10)
		rows := make([]RankHit, 0, len(hits))
		for _, h := range hits {
			m := docMeta[h.Chunk.DocID]
			rows = append(rows, RankHit{ID: h.Chunk.DocID, Score: h.BM25,
				Category: m.Category, Grade: m.Grade, Title: m.Title})
		}
		out.DocRank[q.QID] = rows
	}

	// 2) 句子级索引：全量分数（k=len 会返回所有正分命中并按分排序）
	sentChunks := make([]model.Chunk, 0, len(in.Sentences))
	for _, s := range in.Sentences {
		sentChunks = append(sentChunks, model.Chunk{ID: s.SID, DocID: s.DID, Text: s.Text})
	}
	sentIx := retrieve.NewIndex(sentChunks)
	for _, q := range in.Queries {
		hits := sentIx.Search(q.Text, len(sentChunks))
		rows := make([]RankHit, 0, len(hits))
		for _, h := range hits {
			rows = append(rows, RankHit{ID: h.Chunk.ID, Score: h.BM25})
		}
		out.SentScore[q.QID] = rows
	}

	buf, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(os.Args[2], buf, 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("goverify OK: %d docs, %d sentences, %d queries -> %s\n",
		len(in.Docs), len(in.Sentences), len(in.Queries), os.Args[2])
}
