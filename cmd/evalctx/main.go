// Command evalctx 是角色边界实验的检索上下文探针：
// 复用 goagent 真实的切分、BM25、融合重排、预算裁剪与提示词组装，
// 从 stdin 读取 JSON 请求，向 stdout 输出组装好的提示词与命中块。
//
// 用法：
//
//	echo '{"docs":[...],"question":"..."}' | go run ./cmd/evalctx
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"goagent/internal/chunk"
	"goagent/internal/model"
	"goagent/internal/prompt"
	"goagent/internal/retrieve"
)

type optIn struct {
	ChunkSize int     `json:"chunk_size"`
	Overlap   int     `json:"overlap"`
	TopK      int     `json:"top_k"`
	WBM25     float64 `json:"w_bm25"`
	Budget    int     `json:"budget"`
	MaxSteps  int     `json:"max_steps"`
}

type docIn struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type reqIn struct {
	Docs     []docIn `json:"docs"`
	Question string  `json:"question"`
	Template string  `json:"template"`
	Opts     optIn   `json:"opts"`
}

type hitOut struct {
	ID     string  `json:"id"`
	DocID  string  `json:"doc_id"`
	Text   string  `json:"text"`
	BM25   float64 `json:"bm25"`
	Rerank float64 `json:"rerank"`
}

type respOut struct {
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	Prompt  string   `json:"prompt"`
	Hits    []hitOut `json:"hits"`
	Dropped int      `json:"dropped"`
	Tokens  int      `json:"tokens"`
}

func main() {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		writeErr(err)
		return
	}
	var req reqIn
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErr(fmt.Errorf("解析请求 JSON 失败: %w", err))
		return
	}
	if req.Question == "" {
		writeErr(fmt.Errorf("question 为空"))
		return
	}
	if req.Template == "" {
		req.Template = "参考资料：\n{{context}}\n问题：{{question}}\n请给出结论并标注引用。"
	}
	o := req.Opts
	if o.ChunkSize <= 0 {
		o.ChunkSize = 120
	}
	if o.Overlap < 0 || o.Overlap >= o.ChunkSize {
		o.Overlap = 24
	}
	if o.TopK <= 0 {
		o.TopK = 3
	}
	if o.WBM25 == 0 {
		o.WBM25 = 0.7
	}
	if o.Budget <= 0 {
		o.Budget = 400
	}

	var chunks []model.Chunk
	for _, d := range req.Docs {
		if d.ID == "" {
			d.ID = "doc"
		}
		cs, err := chunk.Split(model.Doc{ID: d.ID, Text: d.Text}, o.ChunkSize, o.Overlap)
		if err != nil {
			writeErr(err)
			return
		}
		chunks = append(chunks, cs...)
	}

	ix := retrieve.NewIndex(chunks)
	hits := retrieve.Rerank(ix.Search(req.Question, o.TopK*2), o.WBM25)
	if len(hits) > o.TopK {
		hits = hits[:o.TopK]
	}

	ctxs := make([]prompt.Context, 0, len(hits))
	for i, h := range hits {
		ctxs = append(ctxs, prompt.Context{Text: h.Chunk.Text, Priority: len(hits) - i})
	}
	kept, dropped := prompt.Trim(ctxs, o.Budget)
	top := make([]model.Hit, 0, len(kept))
	for _, k := range kept {
		for _, h := range hits {
			if h.Chunk.Text == k.Text {
				top = append(top, h)
				break
			}
		}
	}

	out := respOut{
		OK:      true,
		Prompt:  prompt.Build(req.Template, top, req.Question),
		Hits:    make([]hitOut, 0, len(top)),
		Dropped: dropped,
		Tokens:  chunk.EstimateTokens(prompt.Build(req.Template, top, req.Question)),
	}
	for _, h := range top {
		out.Hits = append(out.Hits, hitOut{
			ID: h.Chunk.ID, DocID: h.Chunk.DocID, Text: h.Chunk.Text,
			BM25: h.BM25, Rerank: h.Rerank,
		})
	}
	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, "encode:", err)
		os.Exit(1)
	}
}

func writeErr(err error) {
	_ = json.NewEncoder(os.Stdout).Encode(respOut{OK: false, Error: err.Error()})
	os.Exit(0) // 错误以 JSON 体返回，便于 Python 侧记录
}
