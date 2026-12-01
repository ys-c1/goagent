// Command evalreport 运行召回配置 × 预算/TopK 四组的引用占比评测，
// 输出 eval/results/runs.json 供 eval/analyze.py 核对并生成评测报告。
//
//	go run ./cmd/evalreport -dump-chunks
//	go run ./cmd/evalreport -corpus eval/data/corpus.json \
//	    -questions eval/data/questions.json -out eval/results/runs.json
package main

import (
	"flag"
	"fmt"
	"os"

	"goagent/internal/evalkit"
)

func main() {
	corpusPath := flag.String("corpus", "eval/data/corpus.json", "语料 JSON 路径")
	questionsPath := flag.String("questions", "eval/data/questions.json", "问题与金标 JSON 路径")
	outPath := flag.String("out", "eval/results/runs.json", "结果 JSON 输出路径")
	chunkSize := flag.Int("chunk-size", 120, "切分窗口字符数（与 api.DefaultOptions 一致）")
	overlap := flag.Int("overlap", 24, "相邻窗口重叠字符数（与 api.DefaultOptions 一致）")
	dumpChunks := flag.Bool("dump-chunks", false, "只打印切分块快照（ID/ token / 文本）后退出")
	flag.Parse()

	docs, err := evalkit.LoadCorpus(*corpusPath)
	if err != nil {
		fatal("读取语料失败: %v", err)
	}

	if *dumpChunks {
		cs, err := evalkit.DumpChunks(docs, *chunkSize, *overlap)
		if err != nil {
			fatal("切分失败: %v", err)
		}
		for _, c := range cs {
			fmt.Printf("%s\ttokens=%d\t[%d:%d]\t%s\n", c.ID, c.Tokens, c.Start, c.End, c.Text)
		}
		fmt.Printf("共 %d 块\n", len(cs))
		return
	}

	qs, err := evalkit.LoadQuestions(*questionsPath)
	if err != nil {
		fatal("读取问题失败: %v", err)
	}

	configs := []evalkit.Config{
		{Name: "bm25", Label: "纯 BM25 排序（WBM25=1.0）", WBM25: 1.0},
		{Name: "fusion", Label: "BM25+长度惩罚融合（仓库默认 WBM25=0.7）", WBM25: 0.7},
		{Name: "length", Label: "长度先验重排（WBM25=0.0，查询信号仅用于候选过滤）", WBM25: 0.0},
	}
	groups := []evalkit.Group{
		{Name: "B200_K3", Budget: 200, TopK: 3},
		{Name: "B200_K8", Budget: 200, TopK: 8},
		{Name: "B800_K3", Budget: 800, TopK: 3},
		{Name: "B800_K8", Budget: 800, TopK: 8},
	}

	rep, err := evalkit.Run(docs, qs, configs, groups, *chunkSize, *overlap)
	if err != nil {
		fatal("评测运行失败: %v", err)
	}
	if err := evalkit.WriteJSON(*outPath, rep); err != nil {
		fatal("写结果失败: %v", err)
	}
	fmt.Printf("runs written: %s (rows=%d, chunks=%d, questions=%d)\n", *outPath, len(rep.Rows), len(rep.Chunks), len(rep.Questions))
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
