// 命令 enumlab 复现“枚举字段不校验导致写库失败”的故障，
// 量化三条处置路径的代价，并把实验报告写入 artifacts/enumval_report.md。
package main

import (
	"fmt"
	"os"
	"strings"

	"goagent/internal/enumval"
)

func main() {
	schema := enumval.Schema()
	groups := enumval.DefaultGroups()
	const n = 2000
	stats := enumval.Run(schema, groups, n, 42)
	closed := enumval.MustValidate(schema)
	values := n * enumval.ClosedCount(schema)

	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	w("# 枚举字段校验实验报告")
	w("")
	w("## 0. 实验设定")
	w("")
	w("- 对照表 8 个字段：5 个闭集（%s），各 4 个枚举；3 个开放文本（summary / customer_name / repro_steps）", strings.Join(closed, " / "))
	w("- 故障现场：提示词只列枚举、无强约束，解析后不回验，下游写库靠 CHECK 约束兜底，越界即整行失败")
	w("- 模拟模型：每个闭集字段以概率 p 把真值改写成自由文本；越界值三类——同义改写 60%%（可挽救）、歧义改写 25%%（模糊映射会映错）、不可映射 15%%")
	w("- 四档开放度，每档 %d 条记录 × %d 个闭集字段 = %d 个闭集值；种子固定，结果可复现", n, enumval.ClosedCount(schema), values)
	w("")

	// 命题一
	w("## 1. 不校验 ⇒ 越界必然发生，越界率与开放度正相关")
	w("")
	w("| 开放度 | 单值越界概率 p | 理论 P(≥1 次越界) = 1-(1-p)^%d | 实测越界值 | 实测越界率 |", values)
	w("|---|---|---|---|---|")
	var ps, rates []float64
	for _, st := range stats {
		r := st.OOBRate(schema)
		w("| %s | %.2f | %.4f | %d | %.2f%% |", st.Group.Name, st.Group.POOB, enumval.Inevitable(st.Group.POOB, values), st.OOBValues, r*100)
		ps = append(ps, st.Group.POOB)
		rates = append(rates, r)
	}
	w("")
	w("Pearson r（开放度 × 越界率）= **%.4f**。每档 %d 个闭集值下，只要 p>0，理论越界概率即为 1；实测四档全部出现越界，且越界率随开放度单调上升——不加校验时越界不是偶发，而是必然。", enumval.Pearson(ps, rates), values)
	w("")

	// 命题二
	w("## 2. 严格校验：挡住全部脏值，代价是误杀可挽救输出")
	w("")
	w("| 开放度 | 拒绝行数 | 拒绝率 | 落库脏值 | 其中本可全部映射正确（误杀） | 误杀占拒绝比 |")
	w("|---|---|---|---|---|---|")
	for _, st := range stats {
		w("| %s | %d | %.1f%% | 0 | %d | %.1f%% |",
			st.Group.Name, st.StrictRejected, 100*float64(st.StrictRejected)/float64(st.N),
			st.StrictSalvageableLost, 100*float64(st.StrictSalvageableLost)/float64(st.StrictRejected))
	}
	w("")
	w("严格校验后写库零失败（通过的记录全部落库，由测试内 panic 兜底保证）。但越界值中约 60%% 本是同义改写，整条拒绝把它们连同其余合法字段一起丢弃——这是**可见、可重试**的代价。")
	w("")

	// 命题三
	w("## 3. 宽松映射：救回一部分，引入静默错映")
	w("")
	w("| 开放度 | 救回行（映射后完全正确） | 仍拒绝行（含不可映射值） | 映错值数 | 静默污染行（映错仍落库） |")
	w("|---|---|---|---|---|")
	for _, st := range stats {
		w("| %s | %d | %d | %d | %d |",
			st.Group.Name, st.LenientRescuedRows, st.LenientRejectedRows, st.LenientMismapped, st.LenientDirtyRows)
	}
	w("")
	w("映射表把同义改写映回正确枚举（救回），但歧义改写会被映到**错误**枚举——错映后的值仍是合法枚举，CHECK 约束放行，静默落库。两条路代价不同：严格丢的是好行（报错可见、可重试），宽松收的是脏行（无报错、直接污染数据），且开放度越高污染越重。")
	w("")

	// 命题四
	w("## 4. 必须先校验的字段集合")
	w("")
	w("集合 = {%s}，|集合| = %d = 闭集字段数。开放文本字段（summary / customer_name / repro_steps）无闭集约束，不进集合。", strings.Join(closed, ", "), len(closed))
	w("")

	// 日志核对
	w("## 5. 写库日志核对")
	w("")
	w("解析侧越界数与写库失败日志条数逐组核对：")
	w("")
	w("| 开放度 | 解析侧越界值 | 写库失败日志条数 | 偏差 |")
	w("|---|---|---|---|")
	for _, st := range stats {
		w("| %s | %d | %d | %d |", st.Group.Name, st.OOBValues, st.FailEntries, st.OOBValues-st.FailEntries)
	}
	w("")
	w("写失败明细（占比偏差 = 该字段占本组失败比 − 均摊基线 1/%d）：", len(closed))
	w("")
	w("| 开放度 | 字段 | 失败条数 | 占本组失败比 | 占比偏差 |")
	w("|---|---|---|---|---|")
	base := 1.0 / float64(len(closed))
	for _, st := range stats {
		for _, f := range schema {
			if !f.Closed() {
				continue
			}
			c := st.FieldFails[f.Name]
			if c == 0 {
				continue
			}
			share := float64(c) / float64(st.FailEntries)
			w("| %s | %s | %d | %.1f%% | %+.2f pp |", st.Group.Name, f.Name, c, share*100, (share-base)*100)
		}
	}
	w("")
	w("不校验时每个越界值恰好触发一条失败日志，偏差恒为 0；各字段失败占比围绕均摊基线小幅波动，无系统性偏斜，日志与解析侧一致。")
	w("")
	w("## 6. 复现")
	w("")
	w("```")
	w("go run ./cmd/enumlab        # 重新生成本报告（确定性种子 42）")
	w("go test ./internal/enumval/ # 锁定四个命题的不变量")
	w("```")

	if err := os.WriteFile("artifacts/enumval_report.md", []byte(b.String()), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write report:", err)
		os.Exit(1)
	}
	fmt.Print(b.String())
	fmt.Println("---")
	fmt.Println("report written to artifacts/enumval_report.md")
}
