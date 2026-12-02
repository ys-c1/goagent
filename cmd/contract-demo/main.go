// 命令 contract-demo 复现“工具字段改名后，宽松解析把缺字段当零值、
// 强制契约校验在解析期报错”的完整实验，并把调用日志落盘供对账。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"goagent/internal/contract"
)

func main() {
	recs := contract.BuildRecords()
	outDir := "artifacts/contract"
	if len(os.Args) > 1 {
		outDir = os.Args[1]
	}

	// 1. 改名字段占比与必填集合。
	ratio := contract.RenameRatio()
	req := contract.RequiredSet()
	fmt.Println("=== 契约基线 ===")
	fmt.Printf("参与计算字段数=%d 改名字段数=3 改名字段占比=%.4f\n", len(contract.ComputedFields), ratio)
	fmt.Printf("强制契约必填集合(%d个)=%v（%s 不参与计算，不入集合）\n\n", len(req), req, contract.NonComputedKey)

	// 2. 单条调用的静默错误演示：老工具 + 宽松解析。
	demo := recs[0]
	rawV1 := demo.Emit(contract.ToolV1)
	lenient := contract.ParseLenient(rawV1)
	fmt.Println("=== 单条静默错误演示（v1 老工具 + 宽松解析）===")
	fmt.Printf("调用 %s 原始载荷: %s\n", demo.CallID, jsonLine(rawV1))
	fmt.Printf("缺失字段被补零: %v\n", lenient.Missing)
	fmt.Printf("真值结算总额=%.2f 宽松解析结算总额=%.2f 差额=%.2f（无任何错误返回）\n\n",
		contract.Settle(demo.Values).Total,
		contract.Settle(lenient.Values).Total,
		contract.Settle(demo.Values).Total-contract.Settle(lenient.Values).Total)

	// 3. 强制契约校验在解析期报错：老工具版本直接不可用。
	_, err := contract.ParseStrict(rawV1)
	fmt.Println("=== 强制契约校验（v1 老工具 + strict）===")
	fmt.Printf("解析期报错: %v\n\n", err)

	// 4. 四组 2×2 实验。
	groups := []struct{ version, mode string }{
		{contract.ToolV1, contract.ModeLenient}, // G1
		{contract.ToolV1, contract.ModeStrict},  // G2
		{contract.ToolV2, contract.ModeLenient}, // G3
		{contract.ToolV2, contract.ModeStrict},  // G4
	}
	var log []contract.LogEntry
	results := make([]contract.GroupResult, 0, 4)
	for _, g := range groups {
		results = append(results, contract.RunGroup(recs, g.version, g.mode, &log))
	}

	fmt.Println("=== 四组实验汇总（每组 N=20，调用日志为真值）===")
	fmt.Println("组 | 工具版本 | 解析模式 | 调用数 | 日志真值缺失字段次 | 解析期报错调用 | 静默错误字段次 | 错总额调用 | 隐藏率")
	for i, r := range results {
		fmt.Printf("G%d | %s | %s | %d | %d | %d | %d | %d | %.4f\n",
			i+1, r.Version, r.Mode, r.Calls, r.TruthMissing, r.ParseErrors, r.SilentFields, r.WrongTotals, r.HiddenRate)
	}
	fmt.Println()

	// 5. 示例两版（v1/v2）× 六个计算字段的隐藏明细与占比偏差（均取宽松解析，暴露隐藏行为）。
	for _, gi := range []int{0, 2} { // G1=v1/lenient，G3=v2/lenient
		r := results[gi]
		fmt.Printf("=== 字段级对账：%s/%s（与调用日志比对）===\n", r.Version, r.Mode)
		fmt.Println("契约字段 | 中文字段 | 是否改名 | 日志缺失次数 | 被隐藏次数 | 占比偏差(日志占比-观测占比)")
		for _, f := range r.FieldDetail {
			fmt.Printf("%s | %s | %v | %d | %d | %.4f\n",
				f.ContractKey, f.FieldName, f.Renamed, f.Missing, f.Hidden, f.Deviation)
		}
		fmt.Println()
	}

	// 6. 落盘：调用日志 + 组统计，供独立复核。
	must(contract.WriteLog(filepath.Join(outDir, "call_log.json"), log))
	sum, _ := json.MarshalIndent(results, "", "  ")
	must(os.WriteFile(filepath.Join(outDir, "group_summary.json"), sum, 0o644))
	fmt.Printf("调用日志已写入 %s/call_log.json（%d 条），组统计见 group_summary.json\n", outDir, len(log))
}

func jsonLine(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}
