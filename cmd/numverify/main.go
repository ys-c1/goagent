// Command numverify 跑自洽校验的完整证据链：读语料里的每份回答，
// 逐字段检查正文与表格的数值，做统一核对，并把结果写进 artifacts/audit/。
//
//	go run ./cmd/numverify                # 默认目录与参数
//	go run ./cmd/numverify -seed 7 -n 100 # 与报告同参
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
	seed := flag.Int64("seed", 7, "随机种子")
	n := flag.Int("n", 100, "每组回答数")
	p := flag.Float64("p", 0.03, "表格单格漂移概率")
	dir := flag.String("dir", "artifacts/audit", "输出目录")
	flag.Parse()

	res := audit.Run(*seed, *n, *p)
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fatal(err)
	}

	// 1) 题面示例：两成 vs 18%。
	ex := audit.OpeningExample()
	exReport := map[string]any{
		"before_conflicts": len(ex.Before.Conflicts),
		"before":           ex.Before.Conflicts,
		"replaced":         ex.Replaced,
		"after_conflicts":  len(ex.After.Conflicts),
		"reconciled":       ex.Text,
	}
	writeJSON(filepath.Join(*dir, "opening-example.json"), exReport)

	// 2) 字段集合探针。
	probe, names := audit.FieldProbe()
	writeJSON(filepath.Join(*dir, "fields.json"), map[string]any{
		"fields": names,
		"probe":  probe,
	})

	// 3) 四组摘要，供报告引用。
	writeJSON(filepath.Join(*dir, "groups.json"), res.Groups)

	fmt.Printf("已写入 %s/opening-example.json、fields.json、groups.json（seed=%d n=%d p=%.2f）\n",
		*dir, *seed, *n, *p)
}

func writeJSON(path string, v any) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "numverify:", err)
	os.Exit(1)
}
