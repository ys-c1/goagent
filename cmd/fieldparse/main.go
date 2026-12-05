// Command fieldparse 复算“按位置 vs 按名字”解析在字段顺序变动下的全部结论，
// 并把解析日志与核对结果写到 -out 目录。
//
// 用法（在仓库根目录）：
//
//	go run ./cmd/fieldparse                 # 打印全部表格，产物写入 artifacts/fieldparse
//	go run ./cmd/fieldparse -json           #  stdout 输出机读 Report JSON
//	go run ./cmd/fieldparse -out cmd/fieldparse -walk-large
//	                                        # 把 parse_log.jsonl/reconciliation.json/results.json
//	                                        # 写到跟踪目录，并对 n=12 枚举全部 12! 排列
//
// 所有数字由 internal/fieldorder 确定性计算，无外部数据、无网络。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"goagent/internal/fieldorder"
)

func main() {
	asJSON := flag.Bool("json", false, "向 stdout 输出机读 Report JSON")
	outDir := flag.String("out", "artifacts/fieldparse", "产物目录（parse_log.jsonl / reconciliation.json / results.json）")
	seed := flag.Int64("seed", 20261206, "抽样随机种子")
	samples := flag.Int("samples", 1000, "G3/G4 每组每解析器的抽样排列数")
	walkLarge := flag.Bool("walk-large", true, "对 n=12 也逐一枚举全部 12! 排列（约 4.79 亿次，本机约 4 秒；-walk-large=false 改用闭式普查）")
	flag.Parse()

	cfg := fieldorder.Config{Seed: *seed, Samples: *samples, WalkLarge: *walkLarge}
	bundle := fieldorder.Build(cfg)
	rep := bundle.Report

	logPath := filepath.Join(*outDir, "parse_log.jsonl")
	if err := fieldorder.WriteJSONL(logPath, bundle.Log); err != nil {
		fatal("写解析日志", err)
	}
	recon, err := fieldorder.ReconcileLogFile(logPath, fieldorder.DefaultGroups())
	if err != nil {
		fatal("回读核对日志", err)
	}
	rep.Reconciliation = recon
	if err := fieldorder.WriteJSON(filepath.Join(*outDir, "reconciliation.json"),
		map[string]any{"rows": recon, "log": "parse_log.jsonl 回读汇总 vs CensusOf 闭式普查"}); err != nil {
		fatal("写核对结果", err)
	}
	if err := fieldorder.WriteJSON(filepath.Join(*outDir, "results.json"), rep); err != nil {
		fatal("写 results.json", err)
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fatal("编码 JSON", err)
		}
		return
	}

	printText(rep, logPath, *outDir)
}

func fatal(step string, err error) {
	fmt.Fprintf(os.Stderr, "%s失败: %v\n", step, err)
	os.Exit(1)
}

func pp(x float64) string {
	return fmt.Sprintf("%+.2fpp", x)
}

func pct(x float64) string {
	return fmt.Sprintf("%.2f%%", x*100)
}

func intComma(n int64) string {
	s := fmt.Sprintf("%d", n)
	if n < 0 {
		return s
	}
	out := make([]byte, 0, len(s)+len(s)/3)
	pre := len(s) % 3
	if pre == 0 {
		pre = 3
	}
	out = append(out, s[:pre]...)
	for i := pre; i < len(s); i += 3 {
		out = append(out, ',')
		out = append(out, s[i:i+3]...)
	}
	return string(out)
}

func printText(rep *fieldorder.Report, logPath, outDir string) {
	fmt.Println("==============================================================")
	fmt.Println(" 字段顺序审计：按位置解析 vs 按名字解析（四组 n=4/6/8/12）")
	fmt.Println("==============================================================")

	fmt.Println("\n【0】事故回放：模型把结论字段写到最前面（结论先行的循环移位）")
	for _, inc := range rep.Incidents {
		flag := ""
		if inc.GroupID == "G1" || inc.GroupID == "G4" {
			flag = "  <- 工单示例"
		}
		fmt.Printf("  %s n=%-2d 排列=%v%s\n", inc.GroupID, inc.N, inc.Perm, flag)
		fmt.Printf("    位置解析：正确 %d/%d，错配 %d，整条记录错误=%v\n",
			inc.Positional.Correct, inc.N, inc.Positional.Mismatch, inc.Positional.RecordWrong)
		fmt.Printf("    名字解析：正确 %d/%d，错配 %d，整条记录错误=%v\n",
			inc.Named.Correct, inc.N, inc.Named.Mismatch, inc.Named.RecordWrong)
	}
	fmt.Println("  n=4 逐槽对照（G1，位置解析器把每个槽的值绑到同名规范位）：")
	for _, inc := range rep.Incidents {
		if inc.GroupID != "G1" {
			continue
		}
		fmt.Println("    槽 解析键(假定)      实际发射字段   取到的值(被绑入)                 判定")
		for _, a := range inc.Assignments {
			mark := "错"
			if a.OK {
				mark = "对"
			}
			fmt.Printf("    %d   %-16s %-14s %-32s %s\n",
				a.Slot, a.ParserKey, a.EmittedKey, truncate(a.GotValue, 30), mark)
		}
	}

	fmt.Println("\n【1】命题一核对：全排列普查（错配条数 = 排列错配比例的计数）")
	fmt.Printf("  %-4s %-4s %-14s %-16s %-18s %-14s %-10s\n",
		"组", "n", "n! 排列数", "记录错配条数(n!-1)", "字段错配槽位((n-1)n!)", "全错排列(!n)", "平均字段错配率")
	for _, g := range rep.Groups {
		c := g.Census
		basis := g.CensusBasis
		if g.Walk != nil {
			basis = "walk"
		}
		fmt.Printf("  %-4s %-4d %-14s %-16s %-18s %-14s %-10s [%s]\n",
			g.ID, g.N, intComma(c.Perms), intComma(c.WrongRecords),
			intComma(c.TotalMismatchSlots), intComma(c.AllWrongRecords), pct(c.MeanFieldRate), basis)
	}
	fmt.Println("  恒等式：Σπ 不动点 = n! ⇒ 平均每条排列错配 n-1 个字段 ⇒ 平均字段错配率 = 1−1/n；")
	fmt.Println("  仅恒等排列整条全对 ⇒ 记录级出错率 = 1−1/n!；循环移位是 n-循环错位排列 ⇒ 事故条 q=100%。")

	fmt.Println("\n【2】日志回读核对：parse_log.jsonl 汇总 vs 理论普查")
	fmt.Printf("  %-4s %-4s %-14s %-14s %-10s %-12s %-10s %-12s\n",
		"组", "n", "日志记录错配", "理论 n!-1", "条数差", "普查占比偏差", "试次行数", "试次占比偏差")
	for _, r := range rep.Reconciliation {
		fmt.Printf("  %-4s %-4d %-14s %-14s %+d %-12s %-10d %s (%s)\n",
			r.GroupID, r.N, intComma(r.LogRecordsWrong), intComma(r.TheoryRecordsWrong),
			r.CountDeltaRecords, pp(r.RateDeltaPP), r.PosTrialRows,
			pp(r.TrialRateDeltaPP), r.TrialStatus)
	}
	fmt.Println("  名字解析试次错配总数（四组抽样/全量）：")
	for _, r := range rep.Reconciliation {
		fmt.Printf("    %s n=%-2d named 试次 %d 行，错配 %d\n", r.GroupID, r.N, r.NamedTrialRows, r.NamedTrialMismatch)
	}

	fmt.Println("\n【3】错误口径偏差（错的口径：字段数 / 组号 / 占比偏差 δ）")
	fmt.Printf("  %-4s %-4s %-28s %-10s %-10s %-10s\n", "组", "n", "错误口径", "声称率", "正确率", "δ")
	for _, c := range rep.Claims {
		fmt.Printf("  %-4s G%d/%-2d %-28s %-10s %-10s %s\n",
			c.GroupID, c.GroupIndex, c.N, truncate(c.ClaimID+" "+c.Claim, 26),
			pct(c.ClaimRate), pct(c.CorrectRate), pp(c.DeltaPP))
	}

	fmt.Println("\n【4】命题二核对：按名字解析免疫顺序，体积代价随字段数线性增长")
	fmt.Printf("  %-4s %-4s %-16s %-16s %-16s %-12s\n",
		"组", "n", "位置线字节", "名字线字节", "名字开销Δ", "Δ/字段")
	for _, s := range rep.Sizes {
		fmt.Printf("  %-4s %-4d %-16d %-16d %-16d %.2f B\n",
			s.GroupID, s.N, s.PositionalBytes, s.NamedBytes, s.NameOverheadBytes, s.OverheadPerField)
	}
	curve := rep.SizeCurve
	fmt.Printf("  线性曲线（键长 10B、值 20B 假设）：n=4 开销 %dB（斜率 13B/字段），n=12 开销 %dB\n",
		curve[3].OverheadBytes, curve[11].OverheadBytes)
	fmt.Println("  解析不变性：名字解析以 key 为键，π 任意时 Grade 全对（见事故表、TestN4AllPermutationsParserSemantics、TestIncidentPositionalFailsNamedSurvives）。")

	fmt.Println("\n【5】约束求解与删除实验：最小保序字段组")
	fmt.Println("  约束 C1 顺序无关正确性：∀π∈S_n 解析正确；C2 体积预算：名字开销 Σ(len(key)+3)=O(n)。")
	for _, k := range rep.Constraint.Kernel {
		fmt.Printf("  保序核 %s (n=%d)：最小保序组 = 1 个，键序=%v\n", k.GroupID, k.N, k.Keys)
	}
	fmt.Println("  删除任一组保序约束后（G1..G4 实测）：")
	fmt.Printf("  %-4s %-4s %-18s %-18s %-16s %-16s\n", "组", "n", "保序时Pos正确", "删除后Pos错配", "普查记录错(n!-1)", "删除后Named正确")
	for _, d := range rep.Deletion {
		fmt.Printf("  %-4s %-4d %-18d %-18d %-16s %d/%d\n",
			d.GroupID, d.N, d.OrderKeptPosCorrect, d.PosWrongFieldsAfterDrop,
			intComma(d.CensusWrongRecords), d.NamedCorrectAfterDrop, d.N)
	}
	fmt.Println("  => 删掉任一组的保序约束，按位置解析器类必然失效（事故排列 n/n 全错）；")
	fmt.Println("     按名字解析器类不受影响，代价是逐字段带名的线性体积。")

	fmt.Println("\n【6】产物")
	fmt.Printf("  解析日志：%s（%d 行 JSONL）\n", logPath, rep.LogRows)
	fmt.Printf("  核对表：  %s\n", filepath.Join(outDir, "reconciliation.json"))
	fmt.Printf("  机读报告：%s\n", filepath.Join(outDir, "results.json"))
	fmt.Println("  复现：go test ./internal/fieldorder/ && go run ./cmd/fieldparse")
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
