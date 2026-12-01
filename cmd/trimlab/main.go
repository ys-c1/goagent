// Command trimlab 运行“八块上下文 / 预算六块”的四组裁剪方案对照实验，
// 把机器可读结果写入 artifacts/citation-budget/results.json 与 results.md。
//
//	go run ./cmd/trimlab
//	go run ./cmd/trimlab -out /tmp/results.json
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"goagent/internal/audit"
)

func main() {
	out := flag.String("out", "artifacts/citation-budget/results.json", "JSON 结果输出路径（同目录写 results.md）")
	flag.Parse()

	rep, err := audit.Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "trimlab 实验失败:", err)
		os.Exit(1)
	}

	fmt.Println(audit.RenderMarkdown(rep))

	dir := filepath.Dir(*out)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "创建输出目录失败:", err)
		os.Exit(1)
	}
	jf, err := os.Create(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "创建 JSON 失败:", err)
		os.Exit(1)
	}
	enc := json.NewEncoder(jf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rep); err != nil {
		jf.Close()
		fmt.Fprintln(os.Stderr, "写 JSON 失败:", err)
		os.Exit(1)
	}
	if err := jf.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "关闭 JSON 失败:", err)
		os.Exit(1)
	}

	mdPath := filepath.Join(dir, "results.md")
	if err := os.WriteFile(mdPath, []byte(audit.RenderMarkdown(rep)), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "写 Markdown 失败:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "已写出 %s 与 %s\n", *out, mdPath)
}
