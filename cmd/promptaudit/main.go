package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"goagent/internal/model"
	"goagent/internal/prompt"
)

// ---------- 结果结构 ----------

type SlotInfo struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type MarkerSite struct {
	Marker               markerInfo `json:"marker"`
	TargetSlot           string     `json:"targetSlot"`
	ReplacedBy           string     `json:"replacedBy"`
	SiteMarkerRunes      int        `json:"siteMarkerRunes"`
	SiteValueRunes       int        `json:"siteValueRunes"`
	SiteLengthDeltaPct   float64    `json:"siteLengthDeltaPct"`
	InputRuneStart       int        `json:"inputRuneStart"`
	InputRuneEnd         int        `json:"inputRuneEnd"`
	OutputExpansionStart int        `json:"outputExpansionRuneStart"`
	OutputExpansionEnd   int        `json:"outputExpansionRuneEnd"`
	GoldenMarkerStart    int        `json:"goldenMarkerRuneStart"`
	GoldenMarkerEnd      int        `json:"goldenMarkerRuneEnd"`
}

type RenderCheck struct {
	Order           []string     `json:"order"`
	Output          string       `json:"output"`
	LenRunes        int          `json:"lenRunes"`
	InjectionEvents int          `json:"injectionEvents"`
	MatchesGolden   bool         `json:"matchesGolden"`
	LengthDeltaPct  float64      `json:"lengthDeltaPct"`
	DivergencePct   float64      `json:"snapshotDivergencePct"`
	Hunks           []Hunk       `json:"diffHunks"`
	MarkerSites     []MarkerSite `json:"markerSites"`
	TrackedEvents   []TEvent     `json:"trackedEvents"`
}

type OrderStats struct {
	Total                           int        `json:"totalPermutations"`
	Safe                            int        `json:"safePermutations"`
	Unsafe                          int        `json:"unsafePermutations"`
	TotalInjectionEventsAcrossPerms int        `json:"totalInjectionEventsAcrossPerms"`
	MaxAnomalyPerRender             int        `json:"maxAnomalyPerRender"`
	SafeOrders                      [][]string `json:"safeOrders"`
	UnsafeOrders                    [][]string `json:"unsafeOrders"`
}

type TallyGroup struct {
	Runs                   int         `json:"runs"`
	RunsWithAnomaly        int         `json:"runsWithAnomaly"`
	TotalAnomalyEvents     int         `json:"totalAnomalyEvents"`
	RunsMatchingGolden     int         `json:"runsMatchingGolden"`
	Histogram              map[int]int `json:"anomalyHistogram"`
	RepresentativeBad      string      `json:"representativeBadOutput,omitempty"`
	RepresentativeBadFound bool        `json:"representativeBadFound"`
}

type GroupResult struct {
	ID             string       `json:"id"`
	Title          string       `json:"title"`
	Kind           string       `json:"kind"`
	Question       string       `json:"question"`
	QuestionRunes  int          `json:"questionRunes"`
	Markers        []markerInfo `json:"markers"`
	MarkerCount    int          `json:"markerCount"`
	MarkerRunes    int          `json:"markerRunes"`
	MarkerSharePct float64      `json:"markerShareInQuestionPct"`
	GoldenRender   string       `json:"goldenRender"`
	GoldenRunes    int          `json:"goldenRunes"`
	Worst          *RenderCheck `json:"worstOrderQuestionFirst"`
	SafeOrder      []string     `json:"safeOrderExample"`
	SafeRender     string       `json:"safeRender"`
	OrderStats     OrderStats   `json:"orderStats"`
	RealFill       *TallyGroup  `json:"realPromptFill"`
}

type Counterexample struct {
	Template            string   `json:"template"`
	Question            string   `json:"question"`
	ContextValue        string   `json:"contextValue"`
	BadOrder            []string `json:"badOrder"`
	GoodOrder           []string `json:"goodOrder"`
	ExpectedVerbatim    string   `json:"expectedVerbatimRender"`
	ActualBad           string   `json:"actualBadRender"`
	ActualGood          string   `json:"actualGoodRender"`
	BadEvents           []TEvent `json:"badTrackedEvents"`
	ContextCopiesInBad  int      `json:"contextValueCopiesInBad"`
	ContextCopiesInGood int      `json:"contextValueCopiesInGood"`
}

type RegionAgg struct {
	Group                 string `json:"group"`
	Scheme                string `json:"scheme"`
	Position              string `json:"position"`
	OrdersStrictAgree     int    `json:"ordersAssemblyEqualsSnapshot"`
	OrdersDecodedAgree    int    `json:"ordersAfterDecodeEqualsSnapshot"`
	OrdersWithInjection   int    `json:"ordersWithInjection"`
	InjectionEventsTotal  int    `json:"injectionEventsTotal"`
	SharedDisplayVerbatim bool   `json:"sharedEscapedDisplayEqualsSnapshot"`
}

type RegionCell struct {
	Group                       string   `json:"group"`
	Scheme                      string   `json:"scheme"`
	Position                    string   `json:"position"`
	Order                       []string `json:"order"`
	InjectionEvents             int      `json:"injectionEvents"`
	AsmEqualsSnapshot           bool     `json:"assemblyEqualsSnapshot"`
	DecodedEqualsSnapshot       bool     `json:"decodedEqualsSnapshot"`
	SharedDisplayEqualsSnapshot bool     `json:"sharedEscapedDisplayEqualsSnapshot"`
}

type OrderZone struct {
	Constraint string                `json:"constraint"`
	Groups     map[string]OrderStats `json:"groups"`
}

type RegionReport struct {
	Schemes          []string     `json:"schemes"`
	Positions        []string     `json:"positions"`
	PermutationCount int          `json:"permutationCount"`
	OrderZone        OrderZone    `json:"orderZone"`
	Aggregated       []RegionAgg  `json:"aggregated"`
	Grid             []RegionCell `json:"grid"`
}

type Results struct {
	Label          string                 `json:"label"`
	RepoSHA        string                 `json:"repoSha"`
	GeneratedAt    string                 `json:"generatedAt"`
	GoVersion      string                 `json:"goVersion"`
	Template       string                 `json:"template"`
	Slots          []SlotInfo             `json:"slots"`
	Groups         []*GroupResult         `json:"groups"`
	Counterexample Counterexample         `json:"counterexample"`
	Region         RegionReport           `json:"region"`
	BuildGolden    map[string]string      `json:"buildGoldenRender"`
	RealBuild      map[string]*TallyGroup `json:"realPromptBuild"`
}

const tallyRuns = 300

// ---------- 构建结果 ----------

func varsFor(g groupDef) map[string]string {
	return map[string]string{
		"role":     roleValue,
		"context":  contextVal,
		"format":   formatValue,
		"question": g.Question,
	}
}

func buildResults(label, sha string) *Results {
	perms := allPermutations(slotOrder)
	res := &Results{
		Label:       label,
		RepoSHA:     sha,
		GeneratedAt: time.Now().Format(time.RFC3339),
		GoVersion:   runtime.Version(),
		Template:    auditTmpl,
		Slots: []SlotInfo{
			{Name: "role", Value: roleValue},
			{Name: "context", Value: contextVal},
			{Name: "question", Value: "<每组输入不同>"},
			{Name: "format", Value: formatValue},
		},
		BuildGolden: map[string]string{},
		RealBuild:   map[string]*TallyGroup{},
	}

	for _, g := range groups {
		res.Groups = append(res.Groups, buildGroup(g, perms))
		goldenBuild, tally := tallyRealBuild(g, tallyRuns)
		res.BuildGolden[g.ID] = goldenBuild
		res.RealBuild[g.ID] = tally
	}

	res.Counterexample = buildCounterexample()
	res.Region = buildRegion(perms)
	return res
}

func buildGroup(g groupDef, perms [][]string) *GroupResult {
	slotsMap := varsFor(g)
	markers := scanMarkers(g.Question, slotsMap)
	qRunes := runeLen(g.Question)
	markerRunes := 0
	for _, m := range markers {
		markerRunes += m.QRunEnd - m.QRunestart
	}
	golden := renderData(auditTmpl, slotsMap)

	gr := &GroupResult{
		ID:             g.ID,
		Title:          g.Title,
		Kind:           g.Kind,
		Question:       g.Question,
		QuestionRunes:  qRunes,
		Markers:        markers,
		MarkerCount:    len(markers),
		MarkerRunes:    markerRunes,
		MarkerSharePct: round2(pct(markerRunes, qRunes)),
		GoldenRender:   golden,
		GoldenRunes:    runeLen(golden),
	}

	var safeOrders, unsafeOrders [][]string
	totalEv, maxAnom := 0, 0
	worstOrder := []string{"question", "context", "role", "format"}
	var worstTracked TrackedRender
	for _, order := range perms {
		out := legacyFillOrdered(auditTmpl, slotsMap, order)
		ev := 0
		for _, m := range markers {
			if markerExpanded(m, order, g.Question) {
				ev++
			}
		}
		totalEv += ev
		if ev > maxAnom {
			maxAnom = ev
		}
		if out == golden {
			safeOrders = append(safeOrders, append([]string(nil), order...))
			if gr.SafeOrder == nil {
				gr.SafeOrder = append([]string(nil), order...)
				gr.SafeRender = out
			}
		} else {
			unsafeOrders = append(unsafeOrders, append([]string(nil), order...))
		}
		if sameOrder(order, worstOrder) {
			worstTracked = trackedLegacy(auditTmpl, slotsMap, worstOrder)
		}
	}

	gr.OrderStats = OrderStats{
		Total:                           len(perms),
		Safe:                            len(safeOrders),
		Unsafe:                          len(unsafeOrders),
		TotalInjectionEventsAcrossPerms: totalEv,
		MaxAnomalyPerRender:             maxAnom,
		SafeOrders:                      safeOrders,
		UnsafeOrders:                    unsafeOrders,
	}
	gr.Worst = buildRenderCheck(worstOrder, worstTracked, golden, markers, slotsMap)
	gr.RealFill = tallyRealFill(auditTmpl, slotsMap, golden, markers, tallyRuns)
	return gr
}

func buildRenderCheck(order []string, tr TrackedRender, golden string, markers []markerInfo, vars map[string]string) *RenderCheck {
	hunks := diffHunks(golden, tr.Output)
	goldenChanged := 0
	for _, h := range hunks {
		goldenChanged += h.GoldenEnd - h.GoldenStart
	}
	rc := &RenderCheck{
		Order:           append([]string(nil), order...),
		Output:          tr.Output,
		LenRunes:        runeLen(tr.Output),
		InjectionEvents: 0,
		MatchesGolden:   tr.Output == golden,
		LengthDeltaPct:  round2(pct(runeLen(tr.Output)-runeLen(golden), runeLen(golden))),
		DivergencePct:   round2(pct(goldenChanged, runeLen(golden))),
		Hunks:           hunks,
		TrackedEvents:   tr.Events,
	}
	for _, ev := range tr.Events {
		if ev.Class != "data-reexpansion" || ev.DataSlot != "question" {
			continue
		}
		rc.InjectionEvents++
		var m *markerInfo
		for i := range markers {
			if markers[i].Text == ev.Marker {
				m = &markers[i]
				break
			}
		}
		site := MarkerSite{
			TargetSlot:           ev.PassKey,
			ReplacedBy:           ev.Value,
			SiteMarkerRunes:      ev.PreEndRune - ev.PreStartRune, // token 在旧串中的 rune 长度恒为 len({{k}})
			SiteValueRunes:       runeLen(ev.Value),
			OutputExpansionStart: ev.FinalStartRune,
			OutputExpansionEnd:   ev.FinalEndRune,
		}
		if m != nil {
			site.Marker = *m
			site.InputRuneStart = m.QRunestart
			site.InputRuneEnd = m.QRunEnd
			gs := runeIndex(golden, m.Text)
			if gs >= 0 {
				site.GoldenMarkerStart = gs
				site.GoldenMarkerEnd = gs + runeLen(m.Text)
			}
		}
		site.SiteLengthDeltaPct = round2(pct(site.SiteValueRunes-site.SiteMarkerRunes, site.SiteMarkerRunes))
		rc.MarkerSites = append(rc.MarkerSites, site)
	}
	return rc
}

// markerExpanded 判断某条问题标记在给定次序的旧管线里是否会被二次替换。
// qInPipeline 是 question 轮注入的字符串（可能已被转义编码）。
func markerExpanded(m markerInfo, order []string, qInPipeline string) bool {
	qPos := orderIndex(order, "question")
	tPos := orderIndex(order, m.Name)
	if qPos < 0 || tPos < 0 || tPos <= qPos {
		return false // 目标槽位轮次不晚于 question 注入：标记尚未进入 out，或同键不可能
	}
	return strings.Contains(qInPipeline, m.Text) // 编码若破坏了字面模式，ReplaceAll 命中不了
}

func sameOrder(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func runeIndex(s, sub string) int {
	rs := []rune(s)
	rsub := []rune(sub)
	if len(rsub) == 0 || len(rsub) > len(rs) {
		return -1
	}
	for i := 0; i+len(rsub) <= len(rs); i++ {
		ok := true
		for k := range rsub {
			if rs[i+k] != rsub[k] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// ---------- 真实包实测 ----------

func tallyRealFill(tmpl string, vars map[string]string, golden string, markers []markerInfo, runs int) *TallyGroup {
	tg := &TallyGroup{Runs: runs, Histogram: map[int]int{}}
	badSample := ""
	for i := 0; i < runs; i++ {
		out := prompt.Fill(tmpl, vars)
		anom := 0
		for _, m := range markers {
			if !strings.Contains(out, m.Text) {
				anom++
			}
		}
		tg.Histogram[anom]++
		tg.TotalAnomalyEvents += anom
		if anom > 0 {
			tg.RunsWithAnomaly++
			if !tg.RepresentativeBadFound {
				tg.RepresentativeBadFound = true
				badSample = out
			}
		}
		if out == golden {
			tg.RunsMatchingGolden++
		}
	}
	tg.RepresentativeBad = badSample
	return tg
}

func tallyRealBuild(g groupDef, runs int) (string, *TallyGroup) {
	buildSlots := map[string]string{"context": buildContextBlock, "question": g.Question}
	golden := renderData(buildTmpl, buildSlots)
	markers := scanMarkers(g.Question, buildSlots)
	hits := []model.Hit{{Chunk: model.Chunk{ID: "kb#0", Text: buildChunkText}}}
	tg := &TallyGroup{Runs: runs, Histogram: map[int]int{}}
	badSample := ""
	for i := 0; i < runs; i++ {
		out := prompt.Build(buildTmpl, hits, g.Question)
		anom := 0
		for _, m := range markers {
			if !strings.Contains(out, m.Text) {
				anom++
			}
		}
		tg.Histogram[anom]++
		tg.TotalAnomalyEvents += anom
		if anom > 0 {
			tg.RunsWithAnomaly++
			if !tg.RepresentativeBadFound {
				tg.RepresentativeBadFound = true
				badSample = out
			}
		}
		if out == golden {
			tg.RunsMatchingGolden++
		}
	}
	tg.RepresentativeBad = badSample
	return golden, tg
}

// ---------- 最小反例 ----------

func buildCounterexample() Counterexample {
	ceTmpl := "Q={{question}}\nC={{context}}\n"
	ceQ := "正文里写两个花括号加槽位名：{{context}}，它会被当成槽位再替换一次。"
	ceVars := map[string]string{"question": ceQ, "context": "CTX-VALUE"}
	badOrder := []string{"question", "context"}
	goodOrder := []string{"context", "question"}
	bad := trackedLegacy(ceTmpl, ceVars, badOrder)
	good := legacyFillOrdered(ceTmpl, ceVars, goodOrder)
	return Counterexample{
		Template:            ceTmpl,
		Question:            ceQ,
		ContextValue:        "CTX-VALUE",
		BadOrder:            badOrder,
		GoodOrder:           goodOrder,
		ExpectedVerbatim:    renderData(ceTmpl, ceVars),
		ActualBad:           bad.Output,
		ActualGood:          good,
		BadEvents:           bad.Events,
		ContextCopiesInBad:  strings.Count(bad.Output, "CTX-VALUE"),
		ContextCopiesInGood: strings.Count(good, "CTX-VALUE"),
	}
}

// ---------- 搭配区域枚举 ----------

func buildRegion(perms [][]string) RegionReport {
	rep := RegionReport{
		Schemes:          append([]string(nil), escapeSchemes...),
		Positions:        append([]string(nil), escapePositions...),
		PermutationCount: len(perms),
		OrderZone: OrderZone{
			Constraint: "对问题中的每个标记 {{t}}，必须让 t 轮先于 question 轮完成（pos(t) < pos(question)）；" +
				"对本组即 question 排在所有被引用槽位之后。满足时无转义也能逐字节等于快照。",
			Groups: map[string]OrderStats{},
		},
	}

	for _, g := range groups {
		slotsMap := varsFor(g)
		markers := scanMarkers(g.Question, slotsMap)
		golden := renderData(auditTmpl, slotsMap)

		var safe, unsafe [][]string
		totalEv, maxA := 0, 0
		for _, order := range perms {
			out := legacyFillOrdered(auditTmpl, slotsMap, order)
			ev := 0
			for _, m := range markers {
				if markerExpanded(m, order, g.Question) {
					ev++
				}
			}
			totalEv += ev
			if ev > maxA {
				maxA = ev
			}
			if out == golden {
				safe = append(safe, append([]string(nil), order...))
			} else {
				unsafe = append(unsafe, append([]string(nil), order...))
			}
		}
		rep.OrderZone.Groups[g.ID] = OrderStats{
			Total: len(perms), Safe: len(safe), Unsafe: len(unsafe),
			TotalInjectionEventsAcrossPerms: totalEv, MaxAnomalyPerRender: maxA,
			SafeOrders: safe, UnsafeOrders: unsafe,
		}

		for _, scheme := range escapeSchemes {
			encodedQ := encode(g.Question, scheme)
			sharedView := renderData(auditTmpl, map[string]string{
				"role": roleValue, "context": contextVal, "format": formatValue, "question": encodedQ,
			})
			sharedVerbatim := sharedView == golden
			for _, pos := range escapePositions {
				agg := RegionAgg{Group: g.ID, Scheme: scheme, Position: pos, SharedDisplayVerbatim: sharedVerbatim}
				for _, order := range perms {
					qPipeline := g.Question
					if pos != posPostFill {
						qPipeline = encodedQ
					}
					vmap := map[string]string{
						"role": roleValue, "context": contextVal, "format": formatValue, "question": qPipeline,
					}
					asm := legacyFillOrdered(auditTmpl, vmap, order)
					if pos == posPostFill {
						asm = encode(asm, scheme)
					}
					decoded := decode(asm, scheme)
					ev := 0
					for _, m := range markers {
						if markerExpanded(m, order, qPipeline) {
							ev++
						}
					}
					cell := RegionCell{
						Group:                       g.ID,
						Scheme:                      scheme,
						Position:                    pos,
						Order:                       append([]string(nil), order...),
						InjectionEvents:             ev,
						AsmEqualsSnapshot:           asm == golden,
						DecodedEqualsSnapshot:       decoded == golden,
						SharedDisplayEqualsSnapshot: sharedVerbatim,
					}
					rep.Grid = append(rep.Grid, cell)
					if cell.AsmEqualsSnapshot {
						agg.OrdersStrictAgree++
					}
					if cell.DecodedEqualsSnapshot {
						agg.OrdersDecodedAgree++
					}
					if ev > 0 {
						agg.OrdersWithInjection++
					}
					agg.InjectionEventsTotal += ev
				}
				rep.Aggregated = append(rep.Aggregated, agg)
			}
		}
	}
	return rep
}

// ---------- 落盘与输出 ----------

func main() {
	label := "run"
	if len(os.Args) > 1 {
		label = os.Args[1]
	}
	root, err := findRepoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "找不到 goagent 模块根目录:", err)
		os.Exit(2)
	}
	outDir := filepath.Join(root, "artifacts", "audit", label)
	snapDir := filepath.Join(outDir, "snapshots")
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "创建输出目录失败:", err)
		os.Exit(2)
	}

	res := buildResults(label, repoSHA(root))
	mustWriteJSON(filepath.Join(outDir, "results.json"), res)
	writeSnapshotFiles(snapDir, res)
	writeSnapshotsMarkdown(filepath.Join(outDir, "SNAPSHOTS.md"), res)
	writeRegionMarkdown(filepath.Join(outDir, "REGION.md"), res)
	printSummary(res, outDir)
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil && strings.HasPrefix(string(b), "module goagent\n") {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("未找到 module goagent 的 go.mod")
		}
		dir = parent
	}
}

func repoSHA(root string) string {
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func mustWriteJSON(path string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o644); err != nil {
		panic(err)
	}
}

func writeSnapshotFiles(dir string, res *Results) {
	for _, g := range res.Groups {
		mustWriteFile(filepath.Join(dir, g.ID+"__golden.txt"), g.GoldenRender)
		mustWriteFile(filepath.Join(dir, g.ID+"__legacy-worst.txt"), g.Worst.Output)
		mustWriteFile(filepath.Join(dir, g.ID+"__legacy-safe.txt"), g.SafeRender)
		if g.RealFill.RepresentativeBadFound {
			mustWriteFile(filepath.Join(dir, g.ID+"__real-fill-bad.txt"), g.RealFill.RepresentativeBad)
		}
	}
	ce := res.Counterexample
	var sb strings.Builder
	sb.WriteString("模板: " + strings.ReplaceAll(ce.Template, "\n", "\\n") + "\n")
	sb.WriteString("问题: " + ce.Question + "\n")
	sb.WriteString("上下文值: " + ce.ContextValue + "\n\n")
	sb.WriteString("== 期望（数据语义，标记原样） ==\n" + ce.ExpectedVerbatim + "\n")
	sb.WriteString("== 旧替换 [question, context] 实际（反例） ==\n" + ce.ActualBad + "\n")
	sb.WriteString(fmt.Sprintf("CTX-VALUE 在坏渲染中出现 %d 次（模板槽位 1 次 + 正文标记被二次展开 1 次）\n", ce.ContextCopiesInBad))
	sb.WriteString("== 旧替换 [context, question] 实际（次序安全） ==\n" + ce.ActualGood + "\n")
	mustWriteFile(filepath.Join(dir, "counterexample.txt"), sb.String())
}

func mustWriteFile(path, content string) {
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		panic(err)
	}
}

func writeSnapshotsMarkdown(path string, res *Results) {
	var b strings.Builder
	b.WriteString("# 渲染快照与四组输入检查\n\n")
	b.WriteString(fmt.Sprintf("- label: `%s`\n- repo sha: `%s`\n- go: %s\n- generated: %s\n\n", res.Label, res.RepoSHA, res.GoVersion, res.GeneratedAt))
	b.WriteString("## 模板（4 槽位）\n\n```\n" + res.Template + "```\n\n")
	for _, g := range res.Groups {
		b.WriteString(fmt.Sprintf("## %s %s\n\n", g.ID, g.Title))
		b.WriteString("**输入问题**：`" + g.Question + "`\n\n")
		b.WriteString(fmt.Sprintf("- 问题 rune 数：%d；标记数：%d；标记 rune：%d；标记占问题比例：%.2f%%\n",
			g.QuestionRunes, g.MarkerCount, g.MarkerRunes, g.MarkerSharePct))
		for _, m := range g.Markers {
			b.WriteString(fmt.Sprintf("- 标记 `%s`：问题内 rune 区间 [%d,%d)，字节偏移 %d\n", m.Text, m.QRunestart, m.QRunEnd, m.QByteStart))
		}
		bs := g.OrderStats
		b.WriteString(fmt.Sprintf("- 24 种拼装次序：安全 %d / 异常 %d；跨次序异常事件总数 %d；单渲染最大异常 %d\n",
			bs.Safe, bs.Unsafe, bs.TotalInjectionEventsAcrossPerms, bs.MaxAnomalyPerRender))
		rf := g.RealFill
		b.WriteString(fmt.Sprintf("- 真实 `prompt.Fill` ×%d：异常运行 %d，异常事件 %d，等于快照 %d；异常直方图 %v\n",
			rf.Runs, rf.RunsWithAnomaly, rf.TotalAnomalyEvents, rf.RunsMatchingGolden, sortedHist(rf.Histogram)))
		rb := res.RealBuild[g.ID]
		b.WriteString(fmt.Sprintf("- 真实 `prompt.Build` ×%d：异常运行 %d，等于快照 %d；异常直方图 %v\n\n",
			rb.Runs, rb.RunsWithAnomaly, rb.RunsMatchingGolden, sortedHist(rb.Histogram)))

		b.WriteString("### 期望快照（数据语义 / 展示基准）\n\n```\n" + g.GoldenRender + "```\n\n")
		w := g.Worst
		b.WriteString(fmt.Sprintf("### 旧字符串替换·劣序 %v（异常 %d，与快照长度偏差 %.2f%%，rune 差异占比 %.2f%%）\n\n```\n%s```\n\n",
			w.Order, w.InjectionEvents, w.LengthDeltaPct, w.DivergencePct, w.Output))
		for _, s := range w.MarkerSites {
			b.WriteString(fmt.Sprintf("  - 变更位点：输入 `%s` @问题rune[%d,%d) → 坏渲染输出rune[%d,%d)；标记 %d rune 被替换为 %q（%d rune，位点长度偏差 %.2f%%）；快照中标记位于输出rune[%d,%d)\n",
				s.Marker.Text, s.InputRuneStart, s.InputRuneEnd, s.OutputExpansionStart, s.OutputExpansionEnd,
				s.SiteMarkerRunes, s.ReplacedBy, s.SiteValueRunes, s.SiteLengthDeltaPct,
				s.GoldenMarkerStart, s.GoldenMarkerEnd))
		}
		if len(w.MarkerSites) == 0 {
			b.WriteString("  - 无二次展开位点（该组在任何次序下都与快照一致）。\n")
		}
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf("### 旧字符串替换·安全次序示例 %v\n\n```\n%s```\n\n", g.SafeOrder, g.SafeRender))
		if g.RealFill.RepresentativeBadFound {
			b.WriteString("### 真实 prompt.Fill 随机 map 次序捕获到的异常渲染\n\n```\n" + g.RealFill.RepresentativeBad + "```\n\n")
		}
	}
	ce := res.Counterexample
	b.WriteString("## 最小反例\n\n")
	b.WriteString("模板：`" + strings.ReplaceAll(ce.Template, "\n", "\\n") + "`\n\n")
	b.WriteString("问题正文：`" + ce.Question + "`\n\n")
	b.WriteString("### 期望（标记原样）\n\n```\n" + ce.ExpectedVerbatim + "```\n\n")
	b.WriteString("### 劣序 [question, context] 实际（正文标记被第二次替换）\n\n```\n" + ce.ActualBad + "```\n\n")
	b.WriteString(fmt.Sprintf("`CTX-VALUE` 出现次数：坏渲染 %d（模板槽位 + 正文二次展开），安全次序 %d。\n",
		ce.ContextCopiesInBad, ce.ContextCopiesInGood))
	mustWriteFile(path, b.String())
}

func writeRegionMarkdown(path string, res *Results) {
	var b strings.Builder
	b.WriteString("# 转义位置 × 拼装次序 搭配区域枚举\n\n")
	b.WriteString("网格：5 种转义方案 × 4 个转义位置 × 24 种槽位次序 × 4 组输入。\n\n")
	b.WriteString("## 次序区（E=none）约束与计数\n\n")
	b.WriteString(res.Region.OrderZone.Constraint + "\n\n")
	b.WriteString("| 输入组 | 标记数 | 安全次序数 | 异常次序数 | 跨次序异常事件 | 单渲染最大异常 |\n|---|---|---|---|---|---|\n")
	for _, g := range res.Groups {
		st := res.Region.OrderZone.Groups[g.ID]
		b.WriteString(fmt.Sprintf("| %s | %d | %d/24 | %d | %d | %d |\n",
			g.ID, g.MarkerCount, st.Safe, st.Unsafe, st.TotalInjectionEventsAcrossPerms, st.MaxAnomalyPerRender))
	}
	b.WriteString("\n## 方案 × 位置聚合（每个单元格统计 24 个次序）\n\n")
	b.WriteString("| 组 | 转义方案 | 转义位置 | 装配==快照次序数 | 解码后==快照次序数 | 发生注入的次序数 | 注入事件总数 | 共享转义展示是否仍原样 |\n|---|---|---|---|---|---|---|---|\n")
	for _, a := range res.Region.Aggregated {
		b.WriteString(fmt.Sprintf("| %s | %s | %s | %d | %d | %d | %d | %v |\n",
			a.Group, a.Scheme, a.Position, a.OrdersStrictAgree, a.OrdersDecodedAgree,
			a.OrdersWithInjection, a.InjectionEventsTotal, a.SharedDisplayVerbatim))
	}
	b.WriteString("\n## 读法\n\n")
	b.WriteString("- `assemblyEqualsSnapshot`：拼装路径原始结果与原样快照逐字节一致。\n")
	b.WriteString("- `decodedEqualsSnapshot`：拼装结果经配对逆变换 D 后与快照一致（编解码成对边界）。\n")
	b.WriteString("- `sharedEscapedDisplayEqualsSnapshot`：若展示路径共用被转义的同一字符串，展示是否仍等于原样输入。\n")
	mustWriteFile(path, b.String())
}

func sortedHist(h map[int]int) string {
	keys := make([]int, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%d异常:%d次", k, h[k]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func printSummary(res *Results, outDir string) {
	fmt.Printf("audit label=%s sha=%s out=%s\n", res.Label, res.RepoSHA, outDir)
	fmt.Printf("%-22s %8s %6s %10s | %-22s | %-26s | %s\n",
		"group", "qRunes", "marks", "markShare", "legacy worst(anom/diverg%)", "order safe", "real Fill bad/runs")
	for _, g := range res.Groups {
		w := g.Worst
		fmt.Printf("%-22s %8d %6d %9.2f%% | anom=%d div=%.2f%% lenΔ=%.2f%% | safe=%2d/24 maxAnom=%d | bad=%d/%d events=%d hist=%s\n",
			g.ID, g.QuestionRunes, g.MarkerCount, g.MarkerSharePct,
			w.InjectionEvents, w.DivergencePct, w.LengthDeltaPct,
			g.OrderStats.Safe, g.OrderStats.MaxAnomalyPerRender,
			g.RealFill.RunsWithAnomaly, g.RealFill.Runs, g.RealFill.TotalAnomalyEvents, sortedHist(g.RealFill.Histogram))
		for _, s := range w.MarkerSites {
			fmt.Printf("    site %s: Qrune[%d,%d) -> outRune[%d,%d] marker=%dR -> value=%dR(%q) siteLenΔ=%.2f%%\n",
				s.Marker.Text, s.InputRuneStart, s.InputRuneEnd, s.OutputExpansionStart, s.OutputExpansionEnd,
				s.SiteMarkerRunes, s.SiteValueRunes, s.ReplacedBy, s.SiteLengthDeltaPct)
		}
		rb := res.RealBuild[g.ID]
		fmt.Printf("    real Build: bad=%d/%d matchGolden=%d hist=%s\n",
			rb.RunsWithAnomaly, rb.Runs, rb.RunsMatchingGolden, sortedHist(rb.Histogram))
	}
	ce := res.Counterexample
	fmt.Printf("counterexample: CTX copies bad=%d good=%d\n", ce.ContextCopiesInBad, ce.ContextCopiesInGood)
	fmt.Println("wrote results.json / SNAPSHOTS.md / REGION.md / snapshots/")
}
