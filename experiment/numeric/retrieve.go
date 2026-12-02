package numeric

import (
	"fmt"

	"goagent/internal/model"
	"goagent/internal/retrieve"
)

// 本文件搭四组对照：
//   A 非结构化 + 纯文本 BM25   （现状：只做文字匹配）
//   B 结构化   + 纯文本 BM25   （字段落盘但仍只做文字匹配）
//   C 结构化   + 数值过滤       （解析成谓词，精确命中）
//   D 非结构化 + 数值过滤       （先从段落抽数，再过滤；量化无结构的损失）

// GroupID 标识四组。
type GroupID string

const (
	GroupA GroupID = "A"
	GroupB GroupID = "B"
	GroupC GroupID = "C"
	GroupD GroupID = "D"
)

// GroupDesc 返回各组的人类可读描述。
func GroupDesc(g GroupID) string {
	switch g {
	case GroupA:
		return "非结构化段落 + 纯文本 BM25（文字匹配）"
	case GroupB:
		return "结构化字段文本 + 纯文本 BM25（文字匹配）"
	case GroupC:
		return "结构化字段 + 解析为数值过滤"
	case GroupD:
		return "非结构化段落 + 抽取后数值过滤"
	}
	return ""
}

// 结构化记录的文本序列化：字段名与值都进 BM25 索引，
// 但值只是文本 token，比较算子不会生效。
func structuredText(p Product) string {
	return fmt.Sprintf("商品 %s %s 价格 %d 元 库存 %d 件 重量 %d 克 评分 %.1f 分 月销量 %d 件",
		p.ID, p.Name, p.Price, p.Stock, int(p.Weight), p.Rating, p.Sales)
}

func buildIndex(texts map[string]string) *retrieve.Index {
	chunks := make([]model.Chunk, 0, len(texts))
	for id, t := range texts {
		chunks = append(chunks, model.Chunk{ID: id, DocID: id, Text: t})
	}
	return retrieve.NewIndex(chunks)
}

func hitIDs(hits []model.Hit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.Chunk.DocID)
	}
	return out
}

// textMatch 在指定索引上跑 BM25。topK<=0 表示取全部非零命中（无截断词表模式）。
func textMatch(ix *retrieve.Index, query string, topK int) []string {
	if topK <= 0 {
		return hitIDs(ix.Search(query, ix.ChunkCount()))
	}
	return hitIDs(ix.Search(query, topK))
}

// RunGroups 对一个条件跑四组，返回每组命中文档 ID。
// records 是 D 组的抽取结果，在调用方统一预计算。
func RunGroups(products []Product, cond Condition, records map[string]ExtractedRecord, topK int) map[GroupID][]string {
	unstructured := make(map[string]string, len(products))
	structured := make(map[string]string, len(products))
	for _, p := range products {
		unstructured[p.ID] = p.Para
		structured[p.ID] = structuredText(p)
	}
	ixU := buildIndex(unstructured)
	ixS := buildIndex(structured)

	out := map[GroupID][]string{}
	out[GroupA] = textMatch(ixU, cond.NL, topK)
	out[GroupB] = textMatch(ixS, cond.NL, topK)

	// C 组：结构化谓词全表过滤，精确命中，与排序/截断无关。
	var cIDs []string
	for _, p := range products {
		if cond.Pred.Eval(p) {
			cIDs = append(cIDs, p.ID)
		}
	}
	out[GroupC] = cIDs

	// D 组：对抽取记录执行同一谓词。
	var dIDs []string
	for _, p := range products {
		rec := records[p.ID]
		ok, _ := EvalExtracted(rec, cond.Pred)
		if ok {
			dIDs = append(dIDs, p.ID)
		}
	}
	out[GroupD] = dIDs
	return out
}
