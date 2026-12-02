package contract

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// N 是每组调用次数，共 20 次。
const N = 20

// LogEntry 是一条调用日志，记录工具实际吐出的原始载荷与真值，
// 作为事后对账的唯一事实来源（ground truth）。
type LogEntry struct {
	CallID  string             `json:"call_id"`
	Version string             `json:"version"`
	Mode    string             `json:"mode"`
	Raw     map[string]any     `json:"raw"`
	Truth   map[string]float64 `json:"truth"`
}

// GroupResult 是一组（工具版本 × 解析模式）跑 N 次后的统计。
type GroupResult struct {
	Version      string
	Mode         string
	Calls        int
	TruthMissing int     // 按调用日志，契约字段在原始载荷里缺失的“字段次”真值
	ParseErrors  int     // 解析期报错的调用数
	SilentFields int     // 被当零值吞掉的“字段次”（TruthMissing 中没被报错的部分）
	WrongTotals  int     // 结算总额与真值不一致的调用数
	HiddenRate   float64 // 隐藏率 = 静默字段次 / 真值缺失字段次
	FieldDetail  []FieldStat
}

// FieldStat 是单个字段在一组内的对账结果。
type FieldStat struct {
	ContractKey string
	FieldName   string
	Renamed     bool
	Missing     int     // 调用日志确认的缺失次数
	Hidden      int     // 被当零值隐藏的次数
	Deviation   float64 // 占比偏差：日志缺失占比 - 被观测到的错误占比
}

// BuildRecords 生成确定性的 N 条真值记录；真值满足 amount == quantity*unit_price。
func BuildRecords() []Record {
	recs := make([]Record, 0, N)
	for i := 1; i <= N; i++ {
		qty := float64(i + 1)  // 2..21
		unit := 10.0           // 单价固定 10，避免浮点噪声
		amount := qty * unit   // 20..210
		discount := float64(i) // 1..20
		tax := float64(2 * i)  // 2..40
		freight := 5.0
		recs = append(recs, Record{
			CallID:  callID(i),
			TraceID: "trace-" + callID(i),
			Values: map[string]float64{
				"amount":          amount,
				"tax_amount":      tax,
				"discount_amount": discount,
				"freight":         freight,
				"quantity":        qty,
				"unit_price":      unit,
			},
		})
	}
	return recs
}

// RunGroup 跑一组实验，并把每条调用（含原始载荷与真值）追加到日志。
func RunGroup(recs []Record, version, mode string, log *[]LogEntry) GroupResult {
	g := GroupResult{Version: version, Mode: mode, Calls: len(recs)}
	byField := map[string]*FieldStat{}
	for _, f := range ComputedFields {
		byField[f.NewKey] = &FieldStat{ContractKey: f.NewKey, FieldName: f.Name, Renamed: f.Renamed}
	}
	for _, r := range recs {
		raw := r.Emit(version)
		*log = append(*log, LogEntry{CallID: r.CallID, Version: version, Mode: mode, Raw: raw, Truth: r.Values})

		parsed, err := parse(raw, mode)
		truthTotal := Settle(r.Values).Total
		if err != nil {
			g.ParseErrors++
		} else if len(parsed.Missing) > 0 {
			g.SilentFields += len(parsed.Missing)
		}
		for _, f := range ComputedFields {
			if _, ok := raw[f.NewKey]; !ok {
				g.TruthMissing++
				st := byField[f.NewKey]
				st.Missing++
				if err == nil { // 解析没报错 → 缺失被当零值隐藏
					st.Hidden++
				}
			}
		}
		if err == nil {
			if got := Settle(parsed.Values).Total; got != truthTotal {
				g.WrongTotals++
			}
		}
	}
	if g.TruthMissing > 0 {
		g.HiddenRate = float64(g.SilentFields) / float64(g.TruthMissing)
	}
	for _, f := range ComputedFields {
		st := byField[f.NewKey]
		observed := float64(st.Missing-st.Hidden) / float64(len(recs)) // 被解析期报错捕获的占比
		actual := float64(st.Missing) / float64(len(recs))
		st.Deviation = actual - observed
		g.FieldDetail = append(g.FieldDetail, *st)
	}
	return g
}

// WriteLog 把调用日志按 JSONL 落盘，供事后人工/脚本对账。
func WriteLog(path string, log []LogEntry) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func parse(raw map[string]any, mode string) (Parsed, error) {
	if mode == ModeStrict {
		return ParseStrict(raw)
	}
	return ParseLenient(raw), nil
}

func callID(i int) string { return fmt.Sprintf("c%02d", i) } // c01..c20
