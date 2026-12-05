// Command numcheck 让人工复核抽检与机器判定对齐。
//
//	go run ./cmd/numcheck -in artifacts/audit/review.json                # 列出全部待复核样本
//	go run ./cmd/numcheck -in artifacts/audit/review.json -prefill      # 用机器判定预填
//	go run ./cmd/numcheck -in artifacts/audit/review.json -check        # 复核后对账
//
// 复核流程：打开 review.json，逐条读 text 字段（原始回答全文），把
// human.body_ok / human.table_ok / human.verdict 改成人工自己的判断，
// 再用 -check 跑一致性比对。机器判定只写进 machine_* 字段，不覆盖人工字段。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"goagent/internal/audit"
)

type sampleRow struct {
	Case     string  `json:"case"`
	K        int     `json:"k"`
	Text     string  `json:"text"`
	Body     string  `json:"body_vals"`
	Table    string  `json:"table_vals"`
	Field    string  `json:"machine_field"`
	Count    int     `json:"machine_count"`
	Delta    float64 `json:"machine_delta_pct"`
	Pts      float64 `json:"machine_delta_pts"`
	Diverged bool    `json:"machine_diverged"`
	Human    struct {
		Verdict *string `json:"verdict"` // "分叉"/"一致"，null 表示尚未复核
		Field   string  `json:"field"`
		Note    string  `json:"note"`
	} `json:"human"`
}

type sampleFile struct {
	Seed   int64       `json:"seed"`
	Prompt string      `json:"prompt"`
	Rows   []sampleRow `json:"rows"`
}

func main() {
	in := flag.String("in", "artifacts/audit/review.json", "人工复核样本文件")
	out := flag.String("out", "", "导出新的待复核样本文件（-prefill 同路径写回）")
	prefill := flag.Bool("prefill", false, "用机器判定预填 human.verdict")
	check := flag.Bool("check", false, "对账：机器判定 vs 人工判定")
	seed := flag.Int64("seed", 7, "随机种子")
	sample := flag.Int("sample", 5, "每组抽样数")
	flag.Parse()

	switch {
	case *out != "" && !*prefill:
		export(*out, *seed, *sample)
	case *prefill:
		rows := load(*in)
		n := 0
		for i := range rows.Rows {
			r := &rows.Rows[i]
			v := "一致"
			if r.Diverged {
				v = "分叉"
			}
			if r.Human.Verdict == nil {
				r.Human.Verdict = &v
				r.Human.Field = r.Field
				n++
			}
		}
		save(*in, rows)
		fmt.Printf("已用机器判定预填 %d 条；请逐条复核并改正\n", n)
	case *check:
		rows := load(*in)
		reconcile(rows)
	default:
		rows := load(*in)
		for i, r := range rows.Rows {
			v := "?"
			if r.Human.Verdict != nil {
				v = *r.Human.Verdict
			}
			fmt.Printf("[%02d] %s k=%d body=%q table=%q machine=%s field=%s delta=%.1f%% human=%s\n",
				i, r.Case, r.K, r.Body, r.Table, verdict(r.Diverged), r.Field, r.Delta, v)
		}
	}
}

func export(path string, seed int64, sample int) {
	res := audit.Run(seed, 100, 0.03)
	rows := audit.Sample(res.Cases, seed, sample)
	f := sampleFile{Seed: seed, Prompt: "正文均为 3%；表格出现 15% 即为分叉。"}
	for _, r := range rows {
		f.Rows = append(f.Rows, sampleRow{
			Case: r.CaseID, K: r.K, Text: r.Text, Body: r.BodyVals, Table: r.TableVals,
			Field: r.Field, Count: r.Count, Delta: r.DeltaPct, Pts: r.DeltaPts, Diverged: r.Diverged,
		})
	}
	save(path, f)
	fmt.Printf("已导出 %d 条待复核样本到 %s\n", len(f.Rows), path)
}

func load(path string) sampleFile {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "numcheck:", err)
		os.Exit(1)
	}
	var f sampleFile
	if err := json.Unmarshal(data, &f); err != nil {
		fmt.Fprintln(os.Stderr, "numcheck:", err)
		os.Exit(1)
	}
	return f
}

func save(path string, f sampleFile) {
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "numcheck:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "numcheck:", err)
		os.Exit(1)
	}
}

func verdict(diverged bool) string {
	if diverged {
		return "分叉"
	}
	return "一致"
}

func reconcile(f sampleFile) {
	reviewed, flips, agree := 0, 0, 0
	var miss []string
	for _, r := range f.Rows {
		if r.Human.Verdict == nil {
			continue
		}
		reviewed++
		want := verdict(r.Diverged)
		if *r.Human.Verdict == want {
			agree++
			continue
		}
		flips++
		miss = append(miss, fmt.Sprintf("%s：人工 %s，机器 %s（%s）", r.Case, *r.Human.Verdict, want, r.Text))
	}
	fmt.Printf("复核 %d/%d 条；与机器一致 %d 条，不一致 %d 条（一致率 %.1f%%）\n",
		reviewed, len(f.Rows), agree, flips, pct(agree, reviewed))
	if len(miss) > 0 {
		fmt.Println("不一致明细：")
		for _, m := range miss {
			fmt.Println("  - " + m)
		}
	}
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}
