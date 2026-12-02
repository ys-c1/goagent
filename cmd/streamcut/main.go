// streamcut 是流式 JSON 切点实验驱动：
// 枚举载荷的全部切点，按结构层次分四组，核对“逐块即解析”与
// “缓冲到括号闭合再解析”两种策略的解析失败次数，并输出调用日志。
//
// 用法：go run ./cmd/streamcut <日志目录>
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"goagent/internal/stream"
)

// payload 三层结构：L1 根对象 / L2 args / L3 opts，
// L3 的字符串里带一个转义引号，用于制造 G4（转义中间）切点。
const payload = `{"tool":"search","args":{"q":"429","opts":{"tenant":"t\"1"}}}`

// 结构层次（层数决定分组数量：每层的括号、分隔符、字符串、转义各有自己的拼接规则）。
var layers = []struct {
	name      string
	depthAt   int // 该层内部切点处的括号深度
	ruleBrace string
	ruleSep   string
	ruleStr   string
}{
	{name: "L1 根对象", depthAt: 1, ruleBrace: "根层 { } 必须同块闭合或进缓冲", ruleSep: "顶层 , : 两侧可切，键值不得跨块解释", ruleStr: "顶层字符串引号必须配对，切点落在引号中间时该块不可解析"},
	{name: "L2 args", depthAt: 2, ruleBrace: "args 的 { 与其 } 跨块时 depth 不得归零", ruleSep: "args 内 , : 仅在缓冲内有效", ruleStr: "args 字符串闭合引号缺失时保持 inString=true"},
	{name: "L3 opts", depthAt: 3, ruleBrace: "opts 的 { } 是最深括号，先于 L2/L1 闭合", ruleSep: "opts 内分隔符不触发对象吐出", ruleStr: "opts 字符串中的 \\ 转义必须成对消费，悬空 \\ 单独成组 G4"},
}

// 切点位置四组（组数 = 结构拼接规则的种类数）。
var groups = []string{"G1", "G2", "G3", "G4"}

var groupRule = map[string]string{
	"G1": "括号边界：切点紧邻 { 或 }，前缀 depth>0 未闭合",
	"G2": "分隔符边界：切点紧邻 , 或 :，前缀处于键/值之间的不完整状态",
	"G3": "字符串内部：扫描器 inString=true，前缀引号未配对（跨块引号）",
	"G4": "转义内部：扫描器 escaped=true，块以悬空反斜杠结尾",
}

type scanState struct {
	inString bool
	escaped  bool
	depth    int
}

// scanAt 返回载荷前 k 字节处的扫描器状态。
func scanAt(s string, k int) scanState {
	var st scanState
	for i := 0; i < k; i++ {
		c := s[i]
		if st.inString {
			switch {
			case st.escaped:
				st.escaped = false
			case c == '\\':
				st.escaped = true
			case c == '"':
				st.inString = false
			}
			continue
		}
		switch c {
		case '"':
			st.inString = true
		case '{':
			st.depth++
		case '}':
			st.depth--
		}
	}
	return st
}

// classify 按结构规则把切点 k 归入四组之一。
func classify(s string, k int) string {
	st := scanAt(s, k)
	if st.escaped {
		return "G4"
	}
	if st.inString {
		return "G3"
	}
	prev, next := byte(0), byte(0)
	if k > 0 {
		prev = s[k-1]
	}
	if k < len(s) {
		next = s[k]
	}
	if prev == '{' || prev == '}' || next == '{' || next == '}' {
		return "G1"
	}
	if prev == ',' || prev == ':' || next == ',' || next == ':' {
		return "G2"
	}
	return "G?"
}

func errClass(err error) string {
	if err == nil {
		return "ok"
	}
	switch msg := err.Error(); {
	case strings.Contains(msg, "end of JSON input"):
		return "EOF"
	case strings.Contains(msg, "string escape"):
		return "ESCAPE"
	default:
		return msg
	}
}

// Attempt 是一次解析尝试的调用日志记录。
type Attempt struct {
	K          int    `json:"k"`
	Group      string `json:"group"`
	Layer      int    `json:"layer"`
	Strategy   string `json:"strategy"`
	Prefix     string `json:"prefix"`
	ErrClass   string `json:"err_class"`
	ParseOK    bool   `json:"parse_ok"`
	DispatchOK bool   `json:"dispatch_ok"`
}

// 朴素逐块正则取值器：对每块独立抽 "key":"value" 后合并，
// 用来复现“不做结构缓冲、字段顺序错乱/拿错值”的故障形态。
var kvRe = regexp.MustCompile(`"(\w+)"\s*:\s*"((?:[^"\\]|\\.)*)"`)

func naiveExtract(chunks []string) map[string]string {
	out := map[string]string{}
	for _, ch := range chunks {
		for _, m := range kvRe.FindAllStringSubmatch(ch, -1) {
			out[m[1]] = m[2]
		}
	}
	return out
}

func layerOf(st scanState) int {
	// 切点处深度即其所在/紧邻的结构层次
	switch st.depth {
	case 1:
		return 1
	case 2:
		return 2
	default:
		return 3
	}
}

func main() {
	logDir := "artifacts"
	if len(os.Args) > 1 {
		logDir = os.Args[1]
	}
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	var attempts []Attempt
	groupSize := map[string]int{}
	naiveFail := map[string]int{}
	bufferFail := map[string]int{}
	bufferAttempts := map[string]int{}

	// —— 全切点枚举：k=0..len-1，共 61 个位置 ——
	for k := 0; k < len(payload); k++ {
		g := classify(payload, k)
		st := scanAt(payload, k)
		groupSize[g]++
		prefix := payload[:k]

		// 策略 A：逐块即解析（朴素）。每个切点对前缀解析一次。
		var v any
		err := json.Unmarshal([]byte(prefix), &v)
		if err != nil {
			naiveFail[g]++
		}
		attempts = append(attempts, Attempt{
			K: k, Group: g, Layer: layerOf(st), Strategy: "naive",
			Prefix: prefix, ErrClass: errClass(err), ParseOK: err == nil,
		})

		// 策略 B：缓冲到括号闭合。仅在闭合时解析一次。
		jb := stream.NewJSONBuffer()
		jb.Feed(prefix)
		ready := jb.Feed(payload[k:])
		if len(ready) == 1 {
			bufferAttempts[g]++
			be := json.Unmarshal([]byte(ready[0]), &v)
			if be != nil {
				bufferFail[g]++
			}
			attempts = append(attempts, Attempt{
				K: k, Group: g, Layer: layerOf(st), Strategy: "buffered",
				Prefix: ready[0], ErrClass: errClass(be), ParseOK: be == nil, DispatchOK: be == nil,
			})
		}
	}

	// —— 三个示例切点 ——
	samples := []struct {
		id    string
		k     int
		note  string
		layer string
	}{
		{id: "P1", k: 12, note: "切在 L1 字符串 \"search\" 中间：{\"tool\":\"sea", layer: "L1"},
		{id: "P2", k: 24, note: "切在 L2 开括号边界：...\"args\":{", layer: "L2"},
		{id: "P3", k: 55, note: "切在 L3 转义中间：...\"tenant\":\"t\\（悬空反斜杠）", layer: "L3"},
	}

	// —— 调用日志核对：期望 = 组大小（朴素每组必全败），缓冲期望失败 0 ——
	type reconcileRow struct {
		Group         string `json:"group"`
		Rule          string `json:"rule"`
		Positions     int    `json:"positions"`
		NaiveExpected int    `json:"naive_expected"`
		NaiveActual   int    `json:"naive_actual"`
		NaiveDelta    int    `json:"naive_delta"`
		BufExpected   int    `json:"buf_expected"`
		BufActual     int    `json:"buf_actual"`
		BufDelta      int    `json:"buf_delta"`
	}
	var rows []reconcileRow
	for _, g := range groups {
		nf, bf := naiveFail[g], bufferFail[g]
		rows = append(rows, reconcileRow{
			Group: g, Rule: groupRule[g], Positions: groupSize[g],
			NaiveExpected: groupSize[g], NaiveActual: nf, NaiveDelta: nf - groupSize[g],
			BufExpected: 0, BufActual: bf, BufDelta: bf,
		})
	}

	// —— 朴素取值器拿错值（字段顺序/跨块引号的直接后果）——
	p1a, p1b := payload[:12], payload[12:]
	naiveMap := naiveExtract([]string{p1a, p1b})
	correct := map[string]any{}
	_ = json.Unmarshal([]byte(payload), &correct)

	// —— 多对象流：派发时序 ——
	obj2 := `{"tool":"rerank","args":{"topk":3,"opts":{"mode":"fast"}}}`
	multi := payload + obj2
	jb := stream.NewJSONBuffer()
	naiveAttempts, naiveFails := 0, 0
	dispatchAt, held := []int{}, []int{}
	var v any
	for i := 0; i < len(multi); i++ {
		if err := json.Unmarshal([]byte(multi[:i+1]), &v); err != nil {
			naiveFails++
		}
		naiveAttempts++
		for _, r := range jb.Feed(multi[i : i+1]) {
			if json.Unmarshal([]byte(r), &v) == nil {
				dispatchAt = append(dispatchAt, i)
				held = append(held, len(r))
			}
		}
	}

	// —— 写日志 ——
	writeJSONL(filepath.Join(logDir, "attempts.jsonl"), attempts)
	writeJSON(filepath.Join(logDir, "reconcile.json"), rows)

	// —— 控制台报告 ——
	fmt.Println("载荷（三层结构，61 字节）：", payload)
	fmt.Println("\n[结构层次与拼接要求] 层数 =", len(layers), "→ 规则组见下；切点位置共", len(groups), "组")
	for i, l := range layers {
		fmt.Printf("  %s (depth=%d)\n    括号: %s\n    分隔: %s\n    串/转义: %s\n",
			l.name, l.depthAt, l.ruleBrace, l.ruleSep, l.ruleStr)
		_ = i
	}
	fmt.Println("\n[四组切点位置规则]")
	for _, g := range groups {
		fmt.Printf("  %s: %s\n", g, groupRule[g])
	}
	fmt.Println("\n[全切点枚举与调用日志核对]")
	fmt.Printf("  %-3s %-6s %-8s %-8s %-7s %-7s %-7s\n", "组", "位置数", "朴素期望", "朴素实际", "偏差", "缓冲实际", "偏差")
	bad := 0
	for _, r := range rows {
		fmt.Printf("  %-3s %-6d %-8d %-8d %-7d %-7d %-7d\n",
			r.Group, r.Positions, r.NaiveExpected, r.NaiveActual, r.NaiveDelta, r.BufActual, r.BufDelta)
		if r.NaiveDelta != 0 || r.BufDelta != 0 {
			bad++
		}
	}
	fmt.Printf("  核对结论：%d 组存在偏差\n", bad)

	fmt.Println("\n[三个示例切点]")
	for _, s := range samples {
		st := scanAt(payload, s.k)
		var x any
		naiveErr := errClass(json.Unmarshal([]byte(payload[:s.k]), &x))
		fmt.Printf("  %s k=%d %s 组=%s depth=%d\n    位置: %s\n    规则: %s\n    朴素前缀解析: %s\n",
			s.id, s.k, s.layer, classify(payload, s.k), st.depth, s.note, groupRule[classify(payload, s.k)], naiveErr)
	}

	fmt.Println("\n[跨块引号 → 拿错值实证]")
	fmt.Printf("  块1=%q 块2=%q\n", p1a, p1b)
	fmt.Printf("  朴素逐块正则合并: %v（tool 键缺失，正确值 tool=search 被跨块引号吞掉）\n", naiveMap)
	fmt.Printf("  正确解析结果: tool=%v\n", correct["tool"])

	fmt.Println("\n[缓冲策略的代价：派发时机推迟]（多对象流，1 字符/块）")
	fmt.Printf("  朴素: %d 次解析尝试，失败 %d 次\n", naiveAttempts, naiveFails)
	fmt.Printf("  缓冲: 仅 %d 次解析全部成功，派发块=%v，各对象缓冲字符=%v\n", len(dispatchAt), dispatchAt, held)
	fmt.Printf("  工具#1 最早可派发块 = %d（其闭合括号所在块），此前 %d 个块只能留在 Pending\n",
		len(payload)-1, len(payload)-1)

	if bad != 0 {
		os.Exit(1)
	}
}

func writeJSON(path string, data any) {
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// writeJSONL 每条记录一行紧凑 JSON，保证是合法 JSONL。
func writeJSONL(path string, data any) {
	rows, ok := data.([]Attempt)
	if !ok {
		fmt.Fprintln(os.Stderr, "writeJSONL: 类型错误")
		os.Exit(1)
	}
	var b strings.Builder
	for _, r := range rows {
		line, err := json.Marshal(r)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
