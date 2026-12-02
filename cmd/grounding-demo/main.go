// Command grounding-demo 复现“格式完美但不存在的实体参数”实验：
// 强度阶梯扫描、调用日志四组对账、检索优先链路代价，并把全部产物落盘。
//
//	go run ./cmd/grounding-demo [outDir]
//
// 默认输出目录 artifacts/grounding（相对当前工作目录，通常为仓库根）。
package main

import (
	"fmt"
	"os"

	"goagent/internal/grounding"
)

func main() {
	outDir := "artifacts/grounding"
	if len(os.Args) > 1 {
		outDir = os.Args[1]
	}
	exp := grounding.Build()
	if err := exp.WriteArtifacts(outDir); err != nil {
		fmt.Fprintln(os.Stderr, "write artifacts failed:", err)
		os.Exit(1)
	}
	fmt.Print(exp.RenderText())
	fmt.Printf("\n[grounding-demo] 产物已写入 %s\n", outDir)
}
