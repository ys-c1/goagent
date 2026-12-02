// Command evalcompare 把“两次评测的指标不可比”拆成可复算的读数。
//
// 用法：
//
//	go run ./cmd/evalcompare            # 全部表格
//	go run ./cmd/evalcompare -json      # 机读结果
//
// 模型是确定性合成题库上的应答器：每题有一个潜在正确度 sigmoid(6*(能力−难度))，
// 严格阈值 0.50 下“是否通过”等价于“能力 ≥ 难度”。因此真值可解析计算，
// 能把报告数字的移动拆成“模型变了”与“题目/口径变了”两半。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"reflect"

	"goagent/internal/evalcompare"
)

const (
	defaultSize  = 150
	defaultPanel = 10
	defaultSeed  = 2026
)

func main() {
	asJSON := flag.Bool("json", false, "以 JSON 输出")
	n := flag.Int("size", defaultSize, "每张题集的题数")
	panelPer := flag.Int("panel", defaultPanel, "复核面板每场景题数")
	seed := flag.Int64("seed", defaultSeed, "随机种子")
	flag.Parse()

	rep := evalcompare.Run(*n, *panelPer, *seed)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(jsonSafe(rep)); err != nil {
			fmt.Fprintln(os.Stderr, "encode:", err)
			os.Exit(1)
		}
		return
	}
	printReport(rep)
}

func pct(x float64) string {
	if math.IsNaN(x) {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", x*100)
}

func pp(x float64) string {
	if math.IsNaN(x) {
		return "—"
	}
	return fmt.Sprintf("%+.1fpp", x*100)
}

func kappa(x float64) string {
	if math.IsInf(x, 1) {
		return "∞"
	}
	return fmt.Sprintf("%.2f", x)
}

func printReport(rep evalcompare.Report) {
	fmt.Printf("题库：6 场景 × 120 题，题集 %d 题，种子 %d；复核面板每场景 %d 题\n\n",
		rep.Size, rep.Seed, 10)

	fmt.Println("表 1  只换题集（同一模型、同评分、同汇总）：差 = (1−ρ)×Δ")
	fmt.Printf("%-6s %-6s %-6s %-7s %-7s %-8s %-8s %-8s %-8s %-8s\n",
		"ρ", "公共", "κ", "只A", "只B", "A分", "B分", "实测差", "Δ", "(1−ρ)Δ")
	for _, s := range rep.Swaps {
		d, p := "—", "—"
		if s.OnlyA > 0 {
			d, p = pp(s.Delta), pp(s.Predicted)
		}
		fmt.Printf("%-6s %-6d %-6s %-7d %-7d %-8s %-8s %-8s %-8s %-8s\n",
			fmt.Sprintf("%.0f%%", s.Rho*100), s.Shared, kappa(s.Kappa), s.OnlyA, s.OnlyB,
			pct(s.OldScore), pct(s.NewScore), pp(s.Diff), d, p)
	}
	fmt.Println("  注：实测差逐位等于 (1−ρ)×Δ；ρ=100% 时差为 0，模型完全没动，读数却可以差出几个点。")

	fmt.Println("\n表 1b  跨 12 个种子重复“同一模型只换题”：差值的分布")
	fmt.Printf("%-6s %-6s %-8s %-10s %-10s %-8s\n", "ρ", "κ", "平均|差|", "最小差", "最大差", "新题集更高")
	for _, s := range rep.Sweep {
		fmt.Printf("%-6s %-6s %-8s %-10s %-10s %-8d\n",
			fmt.Sprintf("%.0f%%", s.Rho*100), kappa(s.Kappa), pp(s.MeanAbs),
			pp(s.MinDiff), pp(s.MaxDiff), s.SignFlip)
	}
	fmt.Println("  ρ=100% 时差恒为 0；ρ 越低，平均|差|越大、方向越不可预测，单次读数无从判断模型是否变了。")

	fmt.Println("\n表 2  可比性条件集合：三个可判定口径维度，每组相对 A 只动一个")
	fmt.Printf("%-24s %-8s %-8s %-10s %-6s %s\n", "组", "指标", "与A差", "缺口", "可比", "说明")
	for _, q := range rep.Quartet {
		comp := "否"
		if q.Compatible {
			comp = "是"
		}
		note := ""
		if q.Overlap.Kappa > 0 {
			note = fmt.Sprintf("ρ=%.0f%% κ=%s", q.Overlap.Ratio*100, kappa(q.Overlap.Kappa))
		}
		fmt.Printf("%-24s %-8s %-8s %-10s %-6s %s\n", q.Name, pct(q.Metric), pp(q.DiffA), q.Cond, comp, note)
	}
	fmt.Println("  条件数 = 3（c1 题集、c2 评分、c3 汇总）。任一维度不一致，差值就不能当作模型差异。")

	fmt.Println("\n表 3  报告差分解：raw = 模型项(ρ×公共题差) + 题集项((1−ρ)×独有题差)")
	fmt.Printf("%-14s %-8s %-8s %-9s %-9s %-8s %-8s %-9s\n",
		"ρ", "旧A", "新B", "公共题差", "独有题差", "模型项", "题集项", "真实模型变化")
	for _, row := range rep.Decomp {
		d := row.ByRho
		fmt.Printf("%-14s %-8s %-8s %-9s %-9s %-8s %-8s %-9s\n",
			fmt.Sprintf("%.0f%% (κ=%.2f)", d.Ratio*100, d.Kappa),
			pct(d.OldOnA), pct(d.NewOnB), pp(d.SharedModelDiff), pp(d.OnlyDiff),
			pp(d.ModelTerm), pp(d.DesignTerm), pp(d.TruthModelChange))
	}
	fmt.Println("  ρ=1 时题集项为 0，ρ=0 时模型项为 0；“真实模型变化”是全题库分差（真实评测不可得）。")

	fmt.Println("\n表 4  四组重合度 × 人工复核（同评分同汇总，只换题集）")
	fmt.Printf("%-10s %-6s %-6s %-8s %-8s %-8s %-6s %-8s %-6s %-10s\n",
		"组", "ρ", "κ", "旧分", "新分", "报告差", "公共n", "配对差", "复核n", "复核差±CI")
	for _, c := range rep.Overlap {
		rev := "—"
		if c.ReviewN > 0 {
			rev = fmt.Sprintf("%s±%.1f", pp(c.ReviewDiff), c.ReviewCI*100)
		}
		fmt.Printf("%-10s %-6s %-6s %-8s %-8s %-8s %-6d %-8s %-6d %-10s\n",
			c.Name, fmt.Sprintf("%.0f%%", c.Rho*100), kappa(c.Kappa),
			pct(c.OldOnFixed), pct(c.NewOnP), pp(c.Reported), c.SharedN,
			pp(c.SharedDiff), c.ReviewN, rev)
	}
	fmt.Println("  读法：ρ=100% 报告差≈配对差≈复核差；ρ 越低，公共题越少、复核 CI 越宽；")
	fmt.Println("        ρ=0 没有一道公共题，复核与配对估计一并失效——这组差值连“差多少”都说不清。")

	fmt.Println("\n表 4a  工单要求的示例核对（重合度取 30% 与 90%）")
	fmt.Printf("%-8s %-8s %-10s %-9s %-10s %-10s %-8s\n",
		"题集", "重合度", "不可比程度", "条件缺口", "报告差", "复核差", "判定")
	for _, c := range rep.Overlap {
		if math.Abs(c.Rho-0.30) > 0.02 && math.Abs(c.Rho-0.90) > 0.02 {
			continue
		}
		verdict := "不可比，差值需重算"
		fmt.Printf("%-8s %-8s %-10s %-9s %-10s %-10s %-8s\n",
			c.Name, fmt.Sprintf("%.0f%%", c.Rho*100),
			fmt.Sprintf("κ=%.2f", c.Kappa), c.Cond, pp(c.Reported),
			fmt.Sprintf("%s±%.1f", pp(c.ReviewDiff), c.ReviewCI*100), verdict)
	}
	fmt.Println("  不可比的两组：重合度、缺口条件、差值、复核差全部列出；报告差与复核差已经不在一个量级。")

	fmt.Println("\n表 5  配对差标准误：只用公共题（ρn 道）vs 全量（n 道）")
	fmt.Printf("%-6s %-8s %-8s %-8s %-8s\n", "ρ", "SE全量", "SE公共", "实测比", "理论 1/√ρ")
	for _, s := range rep.SE {
		fmt.Printf("%-6s %-8.4f %-8.4f %-8.2f %-8.2f\n",
			fmt.Sprintf("%.0f%%", s.Rho*100), s.SEFull, s.SEShared, s.Ratio, s.Theory)
	}

	fmt.Println("\n表 6  固定一份题反复调参：公开分 vs 未见题真实分")
	fmt.Printf("%-5s %-7s %-7s %-8s %-7s %-5s\n", "轮", "公开分", "真实分", "过拟合", "能力", "曝光")
	for _, t := range rep.Tune {
		fmt.Printf("%-5d %-7s %-7s %-8s %-7.3f %-5d\n",
			t.Round, pct(t.Public), pct(t.True), pp(t.Overfit), t.Ability, t.Exposure)
	}
	if len(rep.Tune) > 0 {
		f, l := rep.Tune[0], rep.Tune[len(rep.Tune)-1]
		fmt.Printf("  过拟合 %s → %s：%d 轮 × %d 候选的 argmax 把公开分抬了上去，真实分基本不动。\n",
			pp(f.Overfit), pp(l.Overfit), l.Round, 61)
	}

	if len(rep.Search) > 0 {
		fmt.Println("\n搜索区间：旧题集 80~85%、新题集 70~75% 的组合（按真实变化绝对值排序，前 5）")
		fmt.Printf("%-7s %-7s %-8s %-8s %-8s\n", "M1旧", "M2新", "A分", "B分", "真实变化")
		for i := 0; i < len(rep.Search) && i < 5; i++ {
			p := rep.Search[i]
			fmt.Printf("%-7.3f %-7.3f %-8s %-8s %-8s\n", p.M1, p.M2, pct(p.OldA), pct(p.NewB), pp(p.ModelChg))
		}
	}

	if rep.TaintOK {
		fmt.Printf("\n门槛：ρ ≤ %.2f（κ ≥ %.1f）时，报告差里的题集项已足以制造 ≥%.0fpp 的移动；\n",
			rep.TaintHi, 1/rep.TaintHi, rep.TaintTh*100)
		fmt.Println("      低于这条线，任何“八成掉到七成”的读数都必须先报重合度，再谈模型。")
	}
}

// jsonSafe 把报告转成可编码的通用结构：NaN/Inf 这些“无锚点/无公共题”的
// 读数序列化成 null，比编造一个数字诚实。
func jsonSafe(v any) any { return cleanJSON(reflect.ValueOf(v)) }

func cleanJSON(v reflect.Value) any {
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface:
		if v.IsNil() {
			return nil
		}
		return cleanJSON(v.Elem())
	case reflect.Struct:
		m := map[string]any{}
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" || f.Tag.Get("json") == "-" {
				continue
			}
			name := f.Name
			if tag := f.Tag.Get("json"); tag != "" {
				name = tag
			}
			m[name] = cleanJSON(v.Field(i))
		}
		return m
	case reflect.Map:
		if v.IsNil() {
			return nil
		}
		m := map[string]any{}
		for _, k := range v.MapKeys() {
			m[fmt.Sprint(k.Interface())] = cleanJSON(v.MapIndex(k))
		}
		return m
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			return nil
		}
		out := make([]any, v.Len())
		for i := 0; i < v.Len(); i++ {
			out[i] = cleanJSON(v.Index(i))
		}
		return out
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil
		}
		return f
	default:
		return v.Interface()
	}
}
