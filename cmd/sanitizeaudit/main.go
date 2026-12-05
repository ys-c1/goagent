// Command sanitizeaudit 跑“工具富文本未清洗进入答案”的全量审计并输出结果。
//
//	go run ./cmd/sanitizeaudit          # 人读报告
//	go run ./cmd/sanitizeaudit -json    # 机读结果（写入 artifacts/sanitize/results.json 的内容）
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"

	"goagent/internal/sanitize"
	"goagent/internal/sanitizeaudit"
)

func main() {
	jsonOut := flag.Bool("json", false, "输出 JSON")
	flag.Parse()

	results := build()
	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(results); err != nil {
			fmt.Fprintln(os.Stderr, "encode:", err)
			os.Exit(1)
		}
		return
	}
	printHuman(results)
}

// Results 是全部实验的机读结果。
type Results struct {
	Sources []string    `json:"sources"`
	Marker  []string    `json:"markerTypes"`
	Rules   []RuleRow   `json:"rules"`
	Matrix  []MatrixRow `json:"matrix"`
	Entry   []EntryRow  `json:"entry"`
	Logs    []LogRow    `json:"logs"`
	Recon   []ReconRow  `json:"reconcile"`
	Cleaned []CleanRow  `json:"cleaned"`
	FP      FPReport    `json:"falsePositives"`
	Adv     []AdvRow    `json:"adversarial"`
}

type RuleRow struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Desc string `json:"desc"`
}

type MatrixRow struct {
	Source     string         `json:"source"`
	Counts     map[string]int `json:"counts"`
	PerSnippet map[string]int `json:"perSnippet"`
}

type EntryRow struct {
	Group       string  `json:"group"`
	P           float64 `json:"richShare"`
	Segments    int     `json:"segments"`
	RichSegs    int     `json:"richSegments"`
	MarkerSegs  int     `json:"markerSegments"`
	EntryRate   float64 `json:"entryRate"`
	AnswerDirty int     `json:"answersDirty"`
	Answers     int     `json:"answers"`
}

type LogRow struct {
	Group    string         `json:"group"`
	Total    int            `json:"errors"`
	ByCat    map[string]int `json:"byCategory"`
	Answered int            `json:"answers"`
}

type ReconRow struct {
	Group     string         `json:"group"`
	P         float64        `json:"richShare"`
	Markers   int            `json:"markers"`
	ByType    map[string]int `json:"byType"`
	ByRule    map[string]int `json:"byRule"`
	Logged    int            `json:"logged"`
	LogByCat  map[string]int `json:"logByCategory"`
	GapByRule map[string]int `json:"gapByRule"`
	Gap       int            `json:"gap"`
	Deviation float64        `json:"deviationPP"`
}

type CleanRow struct {
	Group             string `json:"group"`
	MarkersAfterClean int    `json:"markersAfterClean"`
	ErrorsAfterClean  int    `json:"errorsAfterClean"`
	SegmentsShrunk    int    `json:"segmentsChanged"`
	BytesBefore       int    `json:"bytesBefore"`
	BytesAfter        int    `json:"bytesAfter"`
}

type FPReport struct {
	Total       int            `json:"total"`
	Changed     int            `json:"changed"`
	ChangedRate float64        `json:"changedRate"`
	LostRunes   int            `json:"lostRunes"`
	ByRule      map[string]int `json:"byRule"`
	Items       []FPItemRow    `json:"items"`
}

type FPItemRow struct {
	ID      string   `json:"id"`
	Before  string   `json:"before"`
	After   string   `json:"after"`
	Changed bool     `json:"changed"`
	Rules   []string `json:"rules"`
}

type AdvRow struct {
	Before  string `json:"before"`
	After   string `json:"after"`
	Markers int    `json:"markers"`
	Clean   bool   `json:"clean"`
}

func build() Results {
	rs := Results{}
	for _, s := range sanitizeaudit.Sources {
		rs.Sources = append(rs.Sources, string(s))
	}
	for _, t := range sanitize.MarkerTypes {
		rs.Marker = append(rs.Marker, string(t))
	}
	for _, r := range sanitize.Rules {
		rs.Rules = append(rs.Rules, RuleRow{r.ID, string(r.Type), r.Desc})
	}
	for _, src := range sanitizeaudit.Sources {
		m := sanitizeaudit.Matrix()[src]
		row := MatrixRow{Source: string(src), Counts: map[string]int{}, PerSnippet: map[string]int{}}
		for _, t := range sanitize.MarkerTypes {
			row.Counts[string(t)] = m[t]
		}
		ps := sanitizeaudit.PerSnippet(src)
		for _, t := range sanitize.MarkerTypes {
			row.PerSnippet[string(t)] = ps[t]
		}
		rs.Matrix = append(rs.Matrix, row)
	}
	for _, g := range sanitizeaudit.Groups {
		as := sanitizeaudit.BuildAnswers(g)
		e := sanitizeaudit.MeasureEntry(g, as)
		rs.Entry = append(rs.Entry, EntryRow{g.Name, g.P, e.Segments, e.RichSegs, e.MarkerSegs, e.EntryRate, e.AnswerDirty, len(as)})
		log := sanitizeaudit.CollectLogs(g, as)
		rs.Logs = append(rs.Logs, LogRow{g.Name, log.Total, log.ByCat, log.Answered})
		rc := sanitizeaudit.ReconcileGroup(g, as, log)
		rr := ReconRow{
			Group: g.Name, P: g.P, Markers: rc.Markers,
			ByType: map[string]int{}, ByRule: map[string]int{},
			Logged: rc.Logged, LogByCat: rc.LogByCat, GapByRule: map[string]int{},
			Gap: rc.Gap, Deviation: rc.Deviation,
		}
		for k, v := range rc.ByType {
			rr.ByType[string(k)] = v
		}
		for k, v := range rc.ByRule {
			rr.ByRule[k] = v
		}
		for k, v := range rc.GapByRule {
			rr.GapByRule[k] = v
		}
		rs.Recon = append(rs.Recon, rr)
		c := sanitizeaudit.CleanGroup(g, as)
		rs.Cleaned = append(rs.Cleaned, CleanRow{g.Name, c.MarkersAfterClean, c.ErrorsAfterClean, c.SegmentsShrunk, c.BytesBefore, c.BytesAfter})
	}
	fp := sanitizeaudit.EvalFP()
	fr := FPReport{Total: fp.Total, Changed: fp.Changed, ChangedRate: fp.ChangedRate, LostRunes: fp.LostRunes, ByRule: fp.ByRule}
	for _, it := range fp.Items {
		fr.Items = append(fr.Items, FPItemRow{it.ID, it.Before, it.After, it.Changed, it.Rules})
	}
	rs.FP = fr
	for _, a := range sanitizeaudit.AuditClean() {
		rs.Adv = append(rs.Adv, AdvRow{a.Before, a.After, a.Markers, a.Clean})
	}
	return rs
}

func printHuman(r Results) {
	fmt.Println("# 规则集合")
	for _, x := range r.Rules {
		fmt.Printf("  %s  %-12s %s\n", x.ID, x.Type, x.Desc)
	}
	fmt.Printf("  规则数=%d 标记类型数=%d\n\n", len(r.Rules), len(r.Marker))

	fmt.Println("# 来源 × 标记类型（24 片段总计 / 单片段）")
	fmt.Printf("  %-6s", "src")
	for _, t := range r.Marker {
		fmt.Printf(" %-12s", t)
	}
	fmt.Println()
	for _, m := range r.Matrix {
		fmt.Printf("  %-6s", m.Source)
		for _, t := range r.Marker {
			fmt.Printf(" %-12s", fmt.Sprintf("%d/%d", m.Counts[t], m.PerSnippet[t]))
		}
		fmt.Println()
	}
	fmt.Println()

	fmt.Println("# 不清洗：标记进入率 vs 富文本占比")
	for _, e := range r.Entry {
		fmt.Printf("  %-20s P=%.0f%% 片段=%d 富文本=%d 带标记=%d 进入率=%.4f 脏答案=%d/%d\n",
			e.Group, e.P*100, e.Segments, e.RichSegs, e.MarkerSegs, e.EntryRate, e.AnswerDirty, e.Answers)
	}
	fmt.Println()

	fmt.Println("# 对账：脏标签条数 vs 前端日志条数")
	sort.SliceStable(r.Recon, func(i, j int) bool { return r.Recon[i].P < r.Recon[j].P })
	for _, x := range r.Recon {
		fmt.Printf("  %-20s 脏=%d 日志=%d 差额=%d 偏差=%+.2fpp 规则=%v 日志分类=%v 差额分解=%v\n",
			x.Group, x.Markers, x.Logged, x.Gap, x.Deviation, x.ByRule, x.LogByCat, x.GapByRule)
	}
	fmt.Println()

	fmt.Println("# 全量清洗后")
	for _, c := range r.Cleaned {
		fmt.Printf("  %-20s 残留标记=%d 残留错误=%d 改动片段=%d 字节 %d->%d\n",
			c.Group, c.MarkersAfterClean, c.ErrorsAfterClean, c.SegmentsShrunk, c.BytesBefore, c.BytesAfter)
	}
	for _, a := range r.Adv {
		fmt.Printf("    对抗 %v 残留=0：%q -> %q\n", a.Clean, a.Before, a.After)
	}
	fmt.Println()

	fmt.Println("# 误删语料（看着像标签的正常内容）")
	fmt.Printf("  改动 %d/%d = %.2f%%，丢失字符 %d，按规则：%v\n", r.FP.Changed, r.FP.Total, r.FP.ChangedRate*100, r.FP.LostRunes, r.FP.ByRule)
	for _, it := range r.FP.Items {
		fmt.Printf("    %-4s changed=%v rules=%v  %q -> %q\n", it.ID, it.Changed, it.Rules, it.Before, it.After)
	}
}
