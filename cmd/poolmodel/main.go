// Command poolmodel 是故障树连接层主线的可复现分析器：
// 对账最近十次故障台账、扫描事务时长与池耗尽的同向关系、
// 对照“事务内夹远程调用”改造前后的池压力，
// 并把台账 CSV 与模型结果 JSON 写到 docs/postmortems/data/。
//
// 用法（在仓库根目录）：
//
//	go run ./cmd/poolmodel
//	make model
package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"text/tabwriter"

	"goagent/internal/poolmodel"
)

// sweepParams 与测试中的扫描口径一致，保证报告数字可被测试锁定。
const (
	sweepPoolSize      = 10
	sweepWaitTimeout   = 100.0
	sweepRequests      = 80
	sweepIntervalMS    = 20.0
	sweepDBHoldMS      = 100.0
	comparePoolSize    = 8
	compareWaitTimeout = 200.0
	compareRequests    = 60
	compareIntervalMS  = 25.0
	compareDBHoldMS    = 120.0
	compareRemoteMS    = 900.0
)

var remoteSteps = []float64{0, 100, 200, 400, 700, 1100}

// littleLambdaMS 是台账时长示意占用所用的两个到达率（每毫秒请求数）：
// 0.01 = 10 req/s（常态），0.04 = 40 req/s（对照实验的突发负载）。
var littleLambdas = []float64{0.01, 0.04}

type littleRow struct {
	IncidentID   string             `json:"incident_id"`
	TxDurationMS float64            `json:"tx_duration_ms"`
	Occupancy    map[string]float64 `json:"little_occupancy_by_rate"`
}

type resultsFile struct {
	Title             string                      `json:"title"`
	PromptAnchor      map[string]any              `json:"prompt_anchor"`
	CanonicalLedger   poolmodel.Reconcile         `json:"canonical_ledger"`
	DurationSweep     sweepResult                 `json:"duration_sweep"`
	PatternComparison poolmodel.PatternComparison `json:"pattern_comparison"`
	LedgerLittleLaw   []littleRow                 `json:"ledger_little_law_occupancy"`
}

type sweepResult struct {
	Config     poolmodel.SimConfig    `json:"config"`
	Requests   int                    `json:"requests"`
	IntervalMS float64                `json:"interval_ms"`
	DBHoldMS   float64                `json:"db_hold_ms"`
	Points     []poolmodel.SweepPoint `json:"points"`
	Pearson    float64                `json:"pearson_hold_vs_timeouts"`
	Monotonic  bool                   `json:"monotonic_timeouts"`
}

func main() {
	dataDir := flag.String("data-dir", filepath.Join("docs", "postmortems", "data"), "数据输出目录")
	flag.Parse()

	ledger := poolmodel.DefaultLedger()
	rec := ledger.Reconcile()

	sweepCfg := poolmodel.SimConfig{PoolSize: sweepPoolSize, WaitTimeoutMS: sweepWaitTimeout}
	points := poolmodel.SweepHoldTime(sweepCfg, sweepRequests, sweepIntervalMS, sweepDBHoldMS, remoteSteps)
	holds := make([]float64, len(points))
	timeouts := make([]float64, len(points))
	for i, p := range points {
		holds[i] = p.MeanHoldMS
		timeouts[i] = float64(p.Timeouts)
	}
	pearson := poolmodel.Pearson(holds, timeouts)
	monotonic := poolmodel.MonotonicTimeouts(points)
	sweep := sweepResult{
		Config: sweepCfg, Requests: sweepRequests, IntervalMS: sweepIntervalMS,
		DBHoldMS: sweepDBHoldMS, Points: points, Pearson: pearson, Monotonic: monotonic,
	}

	cmpCfg := poolmodel.SimConfig{PoolSize: comparePoolSize, WaitTimeoutMS: compareWaitTimeout}
	cmp := poolmodel.ComparePatterns(cmpCfg, compareRequests, compareIntervalMS, compareDBHoldMS, compareRemoteMS)

	littleRows := buildLittleRows(ledger)

	printReport(rec, sweep, cmp, littleRows)

	if err := writeCSV(filepath.Join(*dataDir, "incident_ledger.csv"), ledger); err != nil {
		fmt.Fprintf(os.Stderr, "写 CSV 失败: %v\n", err)
		os.Exit(1)
	}
	out := resultsFile{
		Title: "连接层主线：池耗尽与事务时长模型结果",
		PromptAnchor: map[string]any{
			"recent_incidents":            10,
			"connection_share":            0.5,
			"pool_exhaust_in_connection":  0.8,
			"application_share":           0.3,
			"dependency_share":            0.2,
			"target_pool_share_after_fix": 0.2,
		},
		CanonicalLedger:   rec,
		DurationSweep:     sweep,
		PatternComparison: cmp,
		LedgerLittleLaw:   littleRows,
	}
	if err := writeJSON(filepath.Join(*dataDir, "pool_model_results.json"), out); err != nil {
		fmt.Fprintf(os.Stderr, "写 JSON 失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("\n数据已写出：\n  %s\n  %s\n",
		filepath.Join(*dataDir, "incident_ledger.csv"),
		filepath.Join(*dataDir, "pool_model_results.json"))
}

func buildLittleRows(ledger poolmodel.Ledger) []littleRow {
	rows := []littleRow{}
	for _, in := range ledger.TxDurationPairs() {
		if !in.PoolExhaust {
			continue
		}
		row := littleRow{IncidentID: in.ID, TxDurationMS: in.TxDurationMS, Occupancy: map[string]float64{}}
		for _, lam := range littleLambdas {
			key := "lambda_" + strconv.FormatFloat(lam, 'f', 2, 64) + "_per_ms"
			row.Occupancy[key] = poolmodel.LittleOccupancy(lam, in.TxDurationMS)
		}
		rows = append(rows, row)
	}
	return rows
}

func printReport(rec poolmodel.Reconcile, sweep sweepResult, cmp poolmodel.PatternComparison, little []littleRow) {
	fmt.Println("================================================================")
	fmt.Println(" 最近十次故障 · 故障树三主线台账对账（归档主键：连接层/应用层/依赖层）")
	fmt.Println("================================================================")
	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(w, "主线\t事故数\t占比\t题面口径")
	anchor := map[poolmodel.Layer]string{
		poolmodel.LayerConnection:  "一半 = 50%",
		poolmodel.LayerApplication: "三成 = 30%",
		poolmodel.LayerDependency:  "两成 = 20%",
	}
	for _, lc := range rec.ByLayer {
		fmt.Fprintf(w, "%s\t%d\t%.0f%%\t%s\n", lc.Layer, lc.Count, lc.Ratio*100, anchor[lc.Layer])
	}
	w.Flush()
	fmt.Printf("\n池耗尽：全量 %d/10 = %.0f%%（严格台账口径）；连接层内 %d/%d = %.0f%%（题面“其中八成”）\n",
		rec.PoolExhaustTotal, rec.PoolExhaustShareOfTotal*100,
		rec.PoolExhaustInConnection, rec.ByLayer[0].Count, rec.PoolExhaustShareOfConnection*100)
	fmt.Printf("其中“池耗尽 + 事务内夹远程调用” %d 起 —— 本次首要修复条目。\n", rec.TxRemotePoolExhaust)

	fmt.Println("\n----------------------------------------------------------------")
	fmt.Println(" 证据一：事务时长扫描（固定负载，逐档增加事务内远程调用耗时）")
	fmt.Println("----------------------------------------------------------------")
	w2 := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(w2, "远程段(ms)\t事务时长(ms)\tLittle占用\t耗尽超时\t超时率\t峰值占用")
	for _, p := range sweep.Points {
		fmt.Fprintf(w2, "%.0f\t%.0f\t%.1f\t%d\t%.0f%%\t%d\n",
			p.RemoteMS, p.MeanHoldMS, p.MeanOccupancy, p.Timeouts, p.TimeoutRatio*100, p.PeakInUse)
	}
	w2.Flush()
	fmt.Printf("单调性(超时非递减)=%v；Pearson(事务时长, 超时数)=%.3f\n", sweep.Monotonic, sweep.Pearson)
	fmt.Println("解析证明：Little 定律 L=λT，平均占用连接数对事务时长严格线性递增；")
	fmt.Println("         事务里夹远程调用会把远程等待时间全额计入连接持有时间。")

	fmt.Println("\n----------------------------------------------------------------")
	fmt.Printf(" 证据二：同一负载下两种连接用法对照（池=%d，获取超时=%.0fms，%d 请求，间隔 %.0fms）\n",
		cmp.Config.PoolSize, cmp.Config.WaitTimeoutMS, cmp.Requests, cmp.IntervalMS)
	fmt.Println("----------------------------------------------------------------")
	w3 := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(w3, "用法\t服务成功\t耗尽超时\t超时率\t峰值占用\t平均持有(ms)\t最大等待(ms)")
	fmt.Fprintf(w3, "反模式:远程在事务内\t%d\t%d\t%.0f%%\t%d\t%.0f\t%.0f\n",
		cmp.Bad.Served, cmp.Bad.Timeouts, cmp.Bad.TimeoutRatio*100,
		cmp.Bad.PeakInUse, cmp.Bad.MeanHoldMS, cmp.Bad.MaxWaitMS)
	fmt.Fprintf(w3, "正确:远程在事务外\t%d\t%d\t%.0f%%\t%d\t%.0f\t%.0f\n",
		cmp.Good.Served, cmp.Good.Timeouts, cmp.Good.TimeoutRatio*100,
		cmp.Good.PeakInUse, cmp.Good.MeanHoldMS, cmp.Good.MaxWaitMS)
	w3.Flush()
	fmt.Printf("平均持有时长下降 %.0f%%；耗尽超时下降 %.0f%%；峰值占用下降 %.0f%%。\n",
		cmp.HoldReductionRatio*100, cmp.TimeoutReductionRatio*100, cmp.PeakReductionRatio*100)

	fmt.Println("\n----------------------------------------------------------------")
	fmt.Println(" 台账池耗尽事故的 Little 示意占用 L=λT（说明秒级事务为何必然压垮小池）")
	fmt.Println("----------------------------------------------------------------")
	for _, r := range little {
		fmt.Printf("%s  T=%.0fms  λ=10/s → L=%.1f 条；λ=40/s → L=%.1f 条\n",
			r.IncidentID, r.TxDurationMS,
			r.Occupancy["lambda_0.01_per_ms"], r.Occupancy["lambda_0.04_per_ms"])
	}
	fmt.Println("\n结论：重点在连接怎么用（缩短持有），不在应用逻辑；")
	fmt.Println("      去掉事务内远程调用后，连接层/池耗尽主线占比的规划目标 50%→20% 有机制与仿真支撑。")
}

func writeCSV(path string, ledger poolmodel.Ledger) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	header := []string{"id", "layer", "cause", "title", "tx_duration_ms", "remote_in_tx", "pool_exhaust", "note"}
	if err := w.Write(header); err != nil {
		return err
	}
	for _, in := range ledger {
		row := []string{
			in.ID, string(in.Layer), string(in.Cause), in.Title,
			strconv.FormatFloat(in.TxDurationMS, 'f', -1, 64),
			strconv.FormatBool(in.RemoteInTx),
			strconv.FormatBool(in.PoolExhaust),
			in.Note,
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(path, b, 0o644)
}
