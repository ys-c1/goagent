// subtitlelab 是流式字幕合并实验台：
// 生成现场解说风格的字幕流，按增量到达回放，
// 对四组合并窗口测量断句率与首字延迟，并求窗口×延迟的可行搭配区间。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strings"

	"goagent/internal/stream"
)

// delta 是一次带到达时刻的增量。
type delta struct {
	Text string `json:"text"`
	AtMs int64  `json:"atMs"`
}

var lexicon = []string{
	"前场", "边路", "传中", "射门", "扑救", "反击", "越位", "角球",
	"门将", "后卫", "中场", "直塞", "突破", "犯规", "换人", "比分",
	"观众", "节奏", "防线", "空当", "补射", "横梁", "点球", "哨声",
}

// genText 生成一段解说词。density 是标点密度：平均每个句末标点承载的字符数（字/句）。
// 密度上升 = 句子更长、句末标点更稀疏。
func genText(rng *rand.Rand, density float64, sentences int) string {
	var b strings.Builder
	ends := []string{"。", "。", "。", "！", "？"}
	for s := 0; s < sentences; s++ {
		n := int(density*0.7 + rng.Float64()*density*0.6) // 句长围绕 density 波动
		if n < 6 {
			n = 6
		}
		nextComma := 4 + rng.Intn(5) // 逗号间距 4~8 字
		for i := 0; i < n; {
			w := lexicon[rng.Intn(len(lexicon))]
			b.WriteString(w)
			i += len([]rune(w))
			if i >= n {
				break
			}
			if i >= nextComma {
				b.WriteString("，")
				i++
				nextComma = i + 4 + rng.Intn(5)
			}
		}
		b.WriteString(ends[rng.Intn(len(ends))])
	}
	return b.String()
}

// arrive 把文本切成 1~4 字一批的增量，间隔 20~60ms 到达（约 60 字/秒）。
func arrive(rng *rand.Rand, text string) []delta {
	rs := []rune(text)
	out := make([]delta, 0, len(rs)/2)
	var t int64
	for i := 0; i < len(rs); {
		n := 1 + rng.Intn(4)
		if i+n > len(rs) {
			n = len(rs) - i
		}
		t += 20 + int64(rng.Intn(41))
		out = append(out, delta{Text: string(rs[i : i+n]), AtMs: t})
		i += n
	}
	return out
}

// metrics 是一组窗口下多次回放的汇总。
type metrics struct {
	WindowMs  int64   `json:"windowMs"`
	Runs      int     `json:"runs"`
	BrokenPct float64 `json:"brokenPct"` // 断句帧占比 %
	TTFCP50   int64   `json:"ttfcP50Ms"` // 首字延迟中位数
	TTFCP95   int64   `json:"ttfcP95Ms"`
	Frames    int     `json:"frames"`
}

// replay 用窗口 windowMs 回放一条流，返回断句帧数、总帧数、首字延迟。
func replay(ds []delta, windowMs int64) (broken, frames int, ttfcMs int64) {
	m := stream.NewMerger(windowMs)
	first := ds[0].AtMs
	seen := false
	consume := func(fs []stream.Frame) {
		for _, f := range fs {
			if !seen {
				ttfcMs = f.AtMs - first
				seen = true
			}
			frames++
			if f.Broken() {
				broken++
			}
		}
	}
	for _, d := range ds {
		consume(m.Push(d.Text, d.AtMs))
	}
	consume(m.Flush(ds[len(ds)-1].AtMs + 1))
	return
}

func percentile(v []int64, p float64) int64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]int64(nil), v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := int(p * float64(len(s)-1))
	return s[i]
}

// measure 对 density 语料跑 runs 次回放，汇总一组窗口的指标。
func measure(windowMs int64, density float64, runs int, seed int64) metrics {
	var broken, frames int
	ttfcs := make([]int64, 0, runs)
	for r := 0; r < runs; r++ {
		rng := rand.New(rand.NewSource(seed + int64(r)*7919))
		ds := arrive(rng, genText(rng, density, 40))
		b, f, t := replay(ds, windowMs)
		broken += b
		frames += f
		ttfcs = append(ttfcs, t)
	}
	return metrics{
		WindowMs:  windowMs,
		Runs:      runs,
		BrokenPct: 100 * float64(broken) / float64(frames),
		TTFCP50:   percentile(ttfcs, 0.50),
		TTFCP95:   percentile(ttfcs, 0.95),
		Frames:    frames,
	}
}

// interval 是某密度下窗口的可行搭配区间。
type interval struct {
	Density   float64 `json:"densityCharsPerSentence"`
	WindowMin int64   `json:"windowMinMs"` // 断句率 ≤20% 的最小窗口
	WindowMax int64   `json:"windowMaxMs"` // 首字延迟 p95 ≤1000ms 的最大窗口
	Feasible  bool    `json:"feasible"`
}

const (
	brokenLimit = 20.0 // 断句率上限 %
	ttfcCapMs   = 1000 // 首字延迟上限 ms
)

// sweep 在 0~1000ms 扫窗口，求同时满足两条约束的区间。
func sweep(density float64, runs int, seed int64) interval {
	minW, maxW := int64(-1), int64(-1)
	for w := int64(0); w <= ttfcCapMs; w += 20 {
		m := measure(w, density, runs, seed+w*31)
		if m.BrokenPct <= brokenLimit && minW < 0 {
			minW = w
		}
		if m.TTFCP95 <= ttfcCapMs {
			maxW = w
		}
	}
	return interval{
		Density:   density,
		WindowMin: minW,
		WindowMax: maxW,
		Feasible:  minW >= 0 && maxW >= minW,
	}
}

func main() {
	out := flag.String("out", "artifacts/subtitle_merge_report.md", "报告输出路径")
	rec := flag.String("rec", "artifacts/live_recording.jsonl", "录屏样本输出路径")
	runs := flag.Int("runs", 300, "每组窗口的回放次数")
	flag.Parse()

	// —— 现场录屏（合成替身：无真实录屏文件，固定种子生成，可复现）——
	recRng := rand.New(rand.NewSource(20261202))
	recStream := arrive(recRng, genText(recRng, 20, 60))
	b, f, _ := replay(recStream, 0) // 录屏是不合并的原始增量直出
	recBroken := 100 * float64(b) / float64(f)

	// —— 四组窗口（示例窗口 80ms 与 200ms 在内）——
	windows := []int64{0, 80, 200, 500}
	groups := make([]metrics, 0, len(windows))
	for _, w := range windows {
		groups = append(groups, measure(w, 20, *runs, 1000+w))
	}

	// —— 搭配区间：三档标点密度 ——
	densities := []float64{10, 20, 40, 60}
	ivs := make([]interval, 0, len(densities))
	for _, d := range densities {
		ivs = append(ivs, sweep(d, 150, 7000))
	}

	if err := dumpRecording(*rec, recStream); err != nil {
		fmt.Fprintln(os.Stderr, "写录屏样本失败:", err)
		os.Exit(1)
	}
	report := renderReport(recBroken, groups, ivs, *rec)
	if err := os.WriteFile(*out, []byte(report), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "写报告失败:", err)
		os.Exit(1)
	}
	fmt.Printf("录屏断句率 %.1f%%，报告已写入 %s\n", recBroken, *out)
	for _, g := range groups {
		fmt.Printf("  窗口 %3dms  断句率 %5.1f%%  首字延迟 p50=%dms p95=%dms\n",
			g.WindowMs, g.BrokenPct, g.TTFCP50, g.TTFCP95)
	}
	for _, iv := range ivs {
		fmt.Printf("  密度 %.0f 字/句  可行窗口 [%d, %d]ms  可行=%v\n",
			iv.Density, iv.WindowMin, iv.WindowMax, iv.Feasible)
	}
}

func dumpRecording(path string, ds []delta) error {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	for i, d := range ds {
		if err := enc.Encode(map[string]any{"seq": i, "atMs": d.AtMs, "text": d.Text}); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func renderReport(recBroken float64, groups []metrics, ivs []interval, recPath string) string {
	var b strings.Builder
	b.WriteString(`# 流式字幕：切分边界、标点合并与窗口×延迟搭配区间

## 1. 边界模型：可见边界只保证字节完整

把流式返回写成增量到达的边界序列：第 i 次到达形成边界
b_i = (到达序号 i, 字节偏移 off_i, 到达时刻 t_i)，off_i 严格单调且末值等于全文长度。

- **保证字节完整**：任意相邻边界间的字节拼接后与原流逐字节相等，边界不撕裂
  UTF-8 字符（「TestBoundaryByteIntegrity」 在 0/80/200/500ms 四档窗口下验证拼接还原）。
- **不保证语义完整**：切分点由到达时刻决定，与句子结构无关——边界可以落在句中、
  逗号处、词内部。现场录屏里"一句话被切成两半、前后半句断在逗号处"，
  就是语义不完整但字节完整的可见边界。

判定口径：可见帧结尾不是句末标点（。！？…）即为**断句帧**；断在逗号"，"处同样算断句。

## 2. 对撞实验：断句率与首字延迟方向相反

按标点合并（缓冲到句末标点再冲刷，窗口到期强制冲刷）在四组窗口下的实测
（语料密度 20 字/句，每组 300 次回放）：

| 合并窗口 | 断句率 | 首字延迟 p50 | 首字延迟 p95 |
|---:|---:|---:|---:|
`)
	for _, g := range groups {
		fmt.Fprintf(&b, "| %dms | %.1f%% | %dms | %dms |\n", g.WindowMs, g.BrokenPct, g.TTFCP50, g.TTFCP95)
	}
	b.WriteString(`
窗口越大，缓冲越有机会装到句末标点，断句率被压下去；代价是首字延迟等比变长
（不合并时首字延迟为 0，合并后下界就是窗口本身）。两个指标单调方向相反，
由 「TestMergeTradesLatencyForBrokenRate」 锁定，不存在"又大又快"的免费点。

## 3. 搭配区间：窗口 × 首字延迟，随标点密度收窄

约束：断句率 ≤ 20% 给出窗口下界 W_min；首字延迟上限取 1 秒（p95 ≤ 1000ms）
给出窗口上界 W_max。标点密度按"平均每个句末标点承载的字符数（字/句）"计，
密度上升 = 句子更长、句末标点更稀疏。

| 标点密度 | W_min（断句率≤20%） | W_max（延迟≤1s） | 可行区间宽度 |
|---:|---:|---:|---:|
`)
	for _, iv := range ivs {
		width := iv.WindowMax - iv.WindowMin
		if !iv.Feasible {
			lo := ">1000ms"
			if iv.WindowMin >= 0 {
				lo = fmt.Sprintf("%dms", iv.WindowMin)
			}
			fmt.Fprintf(&b, "| %.0f 字/句 | %s | %dms | **不可行（区间为空）** |\n",
				iv.Density, lo, iv.WindowMax)
			continue
		}
		fmt.Fprintf(&b, "| %.0f 字/句 | %dms | %dms | %dms |\n",
			iv.Density, iv.WindowMin, iv.WindowMax, width)
	}
	b.WriteString(`
密度上升时，句末标点到达的期望间隔变长，窗口必须更大才能装到一个完整的句子，
W_min 随之上移；而 W_max 被 1 秒延迟上限钉死，于是可行区间随密度上升而收窄，
密度足够大时区间闭合——此时任何窗口都无法同时满足两条约束，只能放宽其一。

## 4. 四组窗口 × 现场录屏对照

录屏基准（` + recPath + `，不合并原始增量直出）断句率：**` +
		fmt.Sprintf("%.1f%%", recBroken) + `**。
（当前仓库无真实录屏文件，该样本为固定种子生成的合成替身，接入真实录屏后重跑即可替换。）

| 合并窗口 | 断句率 | 与录屏占比偏差 | 首字延迟 p50 / p95 |
|---:|---:|---:|---:|
`)
	for _, g := range groups {
		dev := g.BrokenPct - recBroken
		fmt.Fprintf(&b, "| %dms | %.1f%% | %+.1fpp | %dms / %dms |\n",
			g.WindowMs, g.BrokenPct, dev, g.TTFCP50, g.TTFCP95)
	}
	b.WriteString("\n断句率超两成的组：\n\n")
	over := false
	for _, g := range groups {
		if g.BrokenPct > brokenLimit {
			over = true
			fmt.Fprintf(&b, "- 窗口 **%dms**：断句率 %.1f%%，首字延迟 p50=%dms / p95=%dms，与录屏占比偏差 %+.1fpp\n",
				g.WindowMs, g.BrokenPct, g.TTFCP50, g.TTFCP95, g.BrokenPct-recBroken)
		}
	}
	if !over {
		b.WriteString("- 无。\n")
	}
	b.WriteString(`
## 5. 复现

` + "```sh" + `
go test ./internal/stream/          # 字节完整性 + 断句率/延迟反向关系
go run ./cmd/subtitlelab            # 重新生成本报告与录屏样本
` + "```" + `
`)
	return b.String()
}
