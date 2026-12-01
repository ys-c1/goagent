// Command tolerancecampaign 用四个示例工具、八个字段跑一场确定性的
// “模型参数形态”实测 Campaign：
//
//   - 校准段（calib）：按内置故障分布生成带真值(oracle)的调用，
//     每个字段同时跑严格/宽松解析，估计拒绝率 s_i、残留拒绝率 l_i、
//     宽松错值率 e_i，并据权重比 ρ=wW/wR 反解前缀严格策略；
//   - 评测段（eval）：换种子生成调用，逐条写出 call_log.jsonl，
//     记录当前全严格(legacy)、全宽松、校准前缀三种策略的结果，
//     供 analysis/audit.py 独立逐条核对。
//
// 所有数字都可由 `go run ./cmd/tolerancecampaign` 复现。
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"goagent/internal/param"
)

// ---------- 日志结构 ----------

type fieldLog struct {
	Name     string        `json:"name"`
	Kind     string        `json:"kind"`
	Group    string        `json:"group"`
	Pattern  string        `json:"pattern"`
	RawToken string        `json:"raw_token"`
	Native   string        `json:"native_type"`
	Oracle   any           `json:"oracle"`
	Strict   param.Outcome `json:"strict"`
	Lenient  param.Outcome `json:"lenient"`
}

type legacyResult struct {
	OK             bool     `json:"ok"`
	RejectedFields []string `json:"rejected_fields"`
	Error          string   `json:"error"`
}

type strategyResult struct {
	Modes          map[string]string `json:"modes,omitempty"`
	OK             bool              `json:"ok"`
	RejectedFields []string          `json:"rejected_fields"`
	WrongFields    []string          `json:"wrong_fields"`
	Wrong          bool              `json:"wrong"`
}

type callLog struct {
	Seq        int                       `json:"seq"`
	Phase      string                    `json:"phase"`
	Group      string                    `json:"group"`
	Tool       string                    `json:"tool"`
	Seed       int64                     `json:"seed"`
	RawArg     string                    `json:"raw_arg"`
	Oracle     map[string]any            `json:"oracle"`
	Fields     []fieldLog                `json:"fields"`
	Legacy     *legacyResult             `json:"legacy,omitempty"`
	Strategies map[string]strategyResult `json:"strategies,omitempty"`
}

// ---------- 生成器配置 ----------

type pattern struct {
	name          string
	weight        float64
	strictReject  bool // 名义类别：该形态下严格模式是否拒绝（用于真实网格）
	lenientReject bool // 名义类别：该形态下宽松模式仍无法归一（残留拒绝）
	lenientWrong  bool // 名义类别：该形态下宽松解析是否会偏离 oracle
	emit          func(r *rand.Rand) (token string, oracle any)
}

type fieldProfile struct {
	group   string
	spec    param.Field
	pat     []pattern
	weights []float64 // 归一化前权重（启动时展开）
}

type toolDef struct {
	group  string
	name   string
	desc   string
	fields []*fieldProfile
	schema *param.Schema
}

func ptrF(x float64) *float64 { return &x }

func qJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func commaInt(v int) string {
	s := fmt.Sprintf("%d", v)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var out []byte
	n := len(s)
	for i, c := range []byte(s) {
		if i > 0 && (n-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func fullwidthInt(v int) string {
	s := fmt.Sprintf("%d", v)
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(0xFF10 + (r - '0'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var queries = []string{"幂等键有什么用", "租户超限返回什么", "BM25 怎么打分", "日志保留多久", "重试几次合适", "429 怎么退避", "切分窗口多大", "预算怎么裁剪"}

// buildTools 定义四个示例工具、八个字段（每组两个字段）。
func buildTools() []*toolDef {
	// G1 kb_search：检索词（字符串，天然原生）+ 返回条数（审稿事故字段）。
	g1 := &toolDef{group: "G1", name: "kb_search", desc: "知识库检索"}
	fQuery := &fieldProfile{group: "G1", spec: param.Field{Name: "query", Kind: param.KindString, Mode: param.ModeLenient}}
	fQuery.pat = []pattern{
		{name: "native_string", weight: 1, emit: func(r *rand.Rand) (string, any) {
			s := queries[r.Intn(len(queries))]
			return qJSON(s), s
		}},
	}
	fTopK := &fieldProfile{group: "G1", spec: param.Field{Name: "top_k", Kind: param.KindInt, Mode: param.ModeLenient, Min: ptrF(1), Max: ptrF(20)}}
	topkVals := []int{1, 2, 3, 3, 3, 4, 5, 8, 10}
	fTopK.pat = []pattern{
		{name: "native_int", weight: 0.42, emit: func(r *rand.Rand) (string, any) {
			v := topkVals[r.Intn(len(topkVals))]
			return fmt.Sprintf("%d", v), v
		}},
		{name: "string_plain", weight: 0.26, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := topkVals[r.Intn(len(topkVals))]
			return qJSON(fmt.Sprintf("%d", v)), v
		}},
		{name: "string_spaced", weight: 0.07, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := topkVals[r.Intn(len(topkVals))]
			return qJSON("  " + fmt.Sprintf("%d", v) + " "), v
		}},
		{name: "string_fullwidth", weight: 0.05, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := topkVals[r.Intn(len(topkVals))]
			return qJSON(fullwidthInt(v)), v
		}},
		{name: "number_integral_float", weight: 0.06, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := topkVals[r.Intn(len(topkVals))]
			return fmt.Sprintf("%d.0", v), v
		}},
		{name: "string_suffix_tiao", weight: 0.04, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := topkVals[r.Intn(len(topkVals))]
			return qJSON(fmt.Sprintf("%d条", v)), v
		}},
		{name: "decimal_trunc_drift", weight: 0.07, strictReject: true, lenientWrong: true, emit: func(r *rand.Rand) (string, any) {
			v := 2 + r.Intn(4) // 真值 2..5；模型写成 (v-1).9，宽松截断得 v-1
			return qJSON(fmt.Sprintf("%d.9", v-1)), v
		}},
		{name: "string_garbage", weight: 0.03, strictReject: true, lenientReject: true, emit: func(r *rand.Rand) (string, any) {
			return qJSON([]string{"若干", "很多", "适量"}[r.Intn(3)]), 3
		}},
	}
	g1.fields = []*fieldProfile{fQuery, fTopK}

	// G2 billing_charge：租户号（字符串/数字混用）+ 金额（分，高风险）。
	g2 := &toolDef{group: "G2", name: "billing_charge", desc: "计费扣款"}
	fTenant := &fieldProfile{group: "G2", spec: param.Field{Name: "tenant_id", Kind: param.KindString, Mode: param.ModeLenient}}
	tenants := []string{"T-10086", "T-2048", "T-7788", "acme-001", "T-31337"}
	fTenant.pat = []pattern{
		{name: "native_string", weight: 0.88, emit: func(r *rand.Rand) (string, any) {
			s := tenants[r.Intn(len(tenants))]
			return qJSON(s), s
		}},
		{name: "native_number", weight: 0.08, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := []int{10086, 2048, 7788, 31337}[r.Intn(4)]
			return fmt.Sprintf("%d", v), fmt.Sprintf("%d", v) // 真值是字符串形式租户号
		}},
		{name: "string_numeric", weight: 0.04, emit: func(r *rand.Rand) (string, any) {
			v := []string{"10086", "2048", "7788"}[r.Intn(3)]
			return qJSON(v), v
		}},
	}
	fAmount := &fieldProfile{group: "G2", spec: param.Field{Name: "amount_cents", Kind: param.KindInt, Mode: param.ModeStrict, Min: ptrF(1), Max: ptrF(100_000_000)}}
	amounts := []int{9900, 19900, 29900, 1200, 50000, 88800}
	bigAmounts := []int{1_990_000, 5_000_000, 12_800_000}
	fAmount.pat = []pattern{
		{name: "native_int", weight: 0.34, emit: func(r *rand.Rand) (string, any) {
			v := amounts[r.Intn(len(amounts))]
			return fmt.Sprintf("%d", v), v
		}},
		{name: "string_plain", weight: 0.20, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := amounts[r.Intn(len(amounts))]
			return qJSON(fmt.Sprintf("%d", v)), v
		}},
		{name: "string_comma", weight: 0.10, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := amounts[r.Intn(len(amounts))]
			return qJSON(commaInt(v)), v
		}},
		{name: "string_spaced", weight: 0.05, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := amounts[r.Intn(len(amounts))]
			return qJSON(" " + fmt.Sprintf("%d", v) + " "), v
		}},
		{name: "yuan_decimal_unit_hazard", weight: 0.16, strictReject: true, lenientWrong: true, emit: func(r *rand.Rand) (string, any) {
			v := amounts[r.Intn(len(amounts))] // 单位：分；模型按元写 "199.00"
			yuan := float64(v) / 100.0
			return qJSON(fmt.Sprintf("%.2f", yuan)), v // 宽松截断得 199，差 100 倍
		}},
		{name: "wan_unit_hazard", weight: 0.08, strictReject: true, lenientWrong: true, emit: func(r *rand.Rand) (string, any) {
			v := bigAmounts[r.Intn(len(bigAmounts))]   // 分
			wan := float64(v) / 1_000_000.0            // 换算成“万元”
			return qJSON(fmt.Sprintf("%.2f万", wan)), v // 前缀提取只得 1
		}},
		{name: "string_suffix_yuan", weight: 0.04, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := amounts[r.Intn(len(amounts))]
			return qJSON(fmt.Sprintf("%d元", v)), v
		}},
		{name: "string_garbage", weight: 0.03, strictReject: true, lenientReject: true, emit: func(r *rand.Rand) (string, any) {
			return qJSON([]string{"面议", "随便", "看着扣"}[r.Intn(3)]), 9900
		}},
	}
	g2.fields = []*fieldProfile{fTenant, fAmount}

	// G3 retry_policy：最大重试次数 + 退避毫秒。
	g3 := &toolDef{group: "G3", name: "retry_policy", desc: "重试策略配置"}
	fAttempts := &fieldProfile{group: "G3", spec: param.Field{Name: "max_attempts", Kind: param.KindInt, Mode: param.ModeLenient, Min: ptrF(0), Max: ptrF(10)}}
	attVals := []int{2, 3, 3, 4, 5}
	fAttempts.pat = []pattern{
		{name: "native_int", weight: 0.40, emit: func(r *rand.Rand) (string, any) {
			v := attVals[r.Intn(len(attVals))]
			return fmt.Sprintf("%d", v), v
		}},
		{name: "string_plain", weight: 0.24, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := attVals[r.Intn(len(attVals))]
			return qJSON(fmt.Sprintf("%d", v)), v
		}},
		{name: "string_spaced", weight: 0.06, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := attVals[r.Intn(len(attVals))]
			return qJSON(fmt.Sprintf(" %d ", v)), v
		}},
		{name: "string_fullwidth", weight: 0.04, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := attVals[r.Intn(len(attVals))]
			return qJSON(fullwidthInt(v)), v
		}},
		{name: "number_integral_float", weight: 0.05, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := attVals[r.Intn(len(attVals))]
			return fmt.Sprintf("%d.0", v), v
		}},
		{name: "string_suffix_ci", weight: 0.05, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := attVals[r.Intn(len(attVals))]
			return qJSON(fmt.Sprintf("%d次", v)), v
		}},
		{name: "decimal_trunc_drift", weight: 0.08, strictReject: true, lenientWrong: true, emit: func(r *rand.Rand) (string, any) {
			v := 2 + r.Intn(4)
			return qJSON(fmt.Sprintf("%d.9", v-1)), v
		}},
		{name: "string_garbage", weight: 0.08, strictReject: true, lenientReject: true, emit: func(r *rand.Rand) (string, any) {
			return qJSON([]string{"多次", "若干次", "无限"}[r.Intn(3)]), 3
		}},
	}
	fBackoff := &fieldProfile{group: "G3", spec: param.Field{Name: "backoff_ms", Kind: param.KindInt, Mode: param.ModeLenient, Min: ptrF(0), Max: ptrF(60000)}}
	boVals := []int{200, 500, 1000, 2000, 5000}
	fBackoff.pat = []pattern{
		{name: "native_int", weight: 0.36, emit: func(r *rand.Rand) (string, any) {
			v := boVals[r.Intn(len(boVals))]
			return fmt.Sprintf("%d", v), v
		}},
		{name: "string_plain", weight: 0.22, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := boVals[r.Intn(len(boVals))]
			return qJSON(fmt.Sprintf("%d", v)), v
		}},
		{name: "string_comma", weight: 0.06, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := boVals[r.Intn(len(boVals))]
			return qJSON(commaInt(v)), v
		}},
		{name: "string_spaced", weight: 0.05, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := boVals[r.Intn(len(boVals))]
			return qJSON(" " + fmt.Sprintf("%d", v) + " "), v
		}},
		{name: "second_unit_hazard", weight: 0.14, strictReject: true, lenientWrong: true, emit: func(r *rand.Rand) (string, any) {
			v := boVals[r.Intn(len(boVals))]                         // 毫秒真值；模型写成秒 "0.5s"
			return qJSON(fmt.Sprintf("%.1fs", float64(v)/1000.0)), v // 前缀整数提取得 0
		}},
		{name: "string_suffix_ms", weight: 0.06, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			v := boVals[r.Intn(len(boVals))]
			return qJSON(fmt.Sprintf("%dms", v)), v
		}},
		{name: "decimal_trunc_drift", weight: 0.07, strictReject: true, lenientWrong: true, emit: func(r *rand.Rand) (string, any) {
			v := boVals[r.Intn(len(boVals))]
			return qJSON(fmt.Sprintf("%d.9", v)), v // 截断仍得 v？见下：用 v 本身则匹配；改为漂移
		}},
		{name: "string_garbage", weight: 0.04, strictReject: true, lenientReject: true, emit: func(r *rand.Rand) (string, any) {
			return qJSON([]string{"一会儿", "很快", "随便"}[r.Intn(3)]), 1000
		}},
	}
	// 修正 backoff 的 decimal drift：让宽松结果偏离真值（写成 v+? 的小数截断）。
	// 重新绑定该 pattern 的 emit：真值取 v，token 用 (v 附近非整数) 使截断 ≠ v。
	for i := range fBackoff.pat {
		if fBackoff.pat[i].name == "decimal_trunc_drift" {
			fBackoff.pat[i].emit = func(r *rand.Rand) (string, any) {
				v := boVals[r.Intn(len(boVals))]
				// 模型把毫秒写成带小数的“秒级”近似但漏了单位换算：
				// token 为字符串 "<v>.9"，int 截断得 v（与真值同），故这里
				// 改用量级漂移：写 v/1000 的小数串，前缀/截断结果远小于 v。
				return qJSON(fmt.Sprintf("%.2f", float64(v)/1000.0)), v
			}
		}
	}
	g3.fields = []*fieldProfile{fAttempts, fBackoff}

	// G4 notify_channel：通知渠道（枚举）+ 启用开关（布尔）。
	g4 := &toolDef{group: "G4", name: "notify_channel", desc: "通知渠道配置"}
	fChannel := &fieldProfile{group: "G4", spec: param.Field{
		Name: "channel", Kind: param.KindEnum, Mode: param.ModeLenient,
		Enum: []string{"sms", "email", "webhook"},
		Aliases: map[string]string{
			"短信": "sms", "text": "sms", "sms短信": "sms",
			"邮件": "email", "邮箱": "email", "mail": "email",
			"站内信": "webhook", "站内": "webhook", "push": "webhook",
		},
	}}
	channels := []string{"sms", "email", "webhook"}
	fChannel.pat = []pattern{
		{name: "native_exact", weight: 0.45, emit: func(r *rand.Rand) (string, any) {
			c := channels[r.Intn(len(channels))]
			return qJSON(c), c
		}},
		{name: "case_upper", weight: 0.18, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			c := channels[r.Intn(len(channels))]
			return qJSON(strings.ToUpper(c)), c
		}},
		{name: "alias_cn", weight: 0.14, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			m := []struct{ tok, canon string }{{"短信", "sms"}, {"邮件", "email"}, {"站内信", "webhook"}}
			p := m[r.Intn(len(m))]
			return qJSON(p.tok), p.canon
		}},
		{name: "alias_en", weight: 0.08, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			m := []struct{ tok, canon string }{{"text", "sms"}, {"mail", "email"}, {"push", "webhook"}}
			p := m[r.Intn(len(m))]
			return qJSON(p.tok), p.canon
		}},
		{name: "whitespace", weight: 0.05, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			c := channels[r.Intn(len(channels))]
			return qJSON(" " + c + " "), c
		}},
		{name: "multi_value_garbage", weight: 0.06, strictReject: true, lenientReject: true, emit: func(r *rand.Rand) (string, any) {
			return qJSON("email,sms"), "email"
		}},
		{name: "typo_garbage", weight: 0.04, strictReject: true, lenientReject: true, emit: func(r *rand.Rand) (string, any) {
			return qJSON("emial"), "email"
		}},
	}
	fEnabled := &fieldProfile{group: "G4", spec: param.Field{Name: "enabled", Kind: param.KindBool, Mode: param.ModeLenient}}
	fEnabled.pat = []pattern{
		{name: "native_bool", weight: 0.40, emit: func(r *rand.Rand) (string, any) {
			b := r.Float64() < 0.6
			if b {
				return "true", true
			}
			return "false", false
		}},
		{name: "string_true_word", weight: 0.16, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			return qJSON("true"), true
		}},
		{name: "string_cn_on", weight: 0.12, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			return qJSON([]string{"是", "启用", "开"}[r.Intn(3)]), true
		}},
		{name: "string_cn_off", weight: 0.10, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			return qJSON([]string{"否", "停用", "关"}[r.Intn(3)]), false
		}},
		{name: "number_bool", weight: 0.10, strictReject: true, emit: func(r *rand.Rand) (string, any) {
			if r.Float64() < 0.6 {
				return "1", true
			}
			return "0", false
		}},
		{name: "numeric_convention_reverse_hazard", weight: 0.06, strictReject: true, lenientWrong: true, emit: func(r *rand.Rand) (string, any) {
			// 真值为启用(true)，模型却在字符串里写 "0"（约定反转）；宽松按 0->false 错值。
			return qJSON("0"), true
		}},
		{name: "string_garbage", weight: 0.06, strictReject: true, lenientReject: true, emit: func(r *rand.Rand) (string, any) {
			return qJSON("也许"), true
		}},
	}
	g4.fields = []*fieldProfile{fChannel, fEnabled}

	tools := []*toolDef{g1, g2, g3, g4}
	for _, t := range tools {
		sf := param.Schema{Tool: t.name}
		for _, fp := range t.fields {
			var total float64
			for _, p := range fp.pat {
				total += p.weight
			}
			fp.weights = make([]float64, len(fp.pat))
			for i, p := range fp.pat {
				fp.weights[i] = p.weight / total
			}
			sf.Fields = append(sf.Fields, fp.spec)
		}
		t.schema = &sf
	}
	return tools
}

func pickPattern(fp *fieldProfile, r *rand.Rand) pattern {
	x := r.Float64()
	acc := 0.0
	for i, w := range fp.weights {
		acc += w
		if x <= acc {
			return fp.pat[i]
		}
	}
	return fp.pat[len(fp.pat)-1]
}

// ---------- 统计 ----------

type fieldStat struct {
	profile         *fieldProfile
	calibN          int
	calibStrictRej  int
	calibLenientRej int
	calibLenWrong   int
	evalN           int
	evalStrictRej   int
	evalLenientRej  int
	evalLenWrong    int
	// 策略级（eval）
	prefixRej   int
	prefixWrong int
}

func valuesEqual(got, want any) bool {
	if reflect.DeepEqual(got, want) {
		return true
	}
	// 数值类型归一比较（parser 返回 int，oracle 也是 int；这里兜底）。
	gf, gok := toFloat(got)
	wf, wok := toFloat(want)
	if gok && wok {
		return gf == wf
	}
	return false
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case bool:
		if n {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// ---------- 主流程 ----------

func main() {
	outDir := flag.String("out", "artifacts/tolerance", "输出目录")
	nCalib := flag.Int("calib", 400, "每个工具的校准调用数（每组）")
	nEval := flag.Int("eval", 100, "每个工具的评测调用数（每组）")
	rho := flag.Float64("rho", 4.0, "权重比 ρ=wW/wR：一个错值代价相当于多少次拒绝")
	calibSeed := flag.Int64("calib-seed", 20261202, "校准随机种子")
	evalSeed := flag.Int64("eval-seed", 20261203, "评测随机种子")
	flag.Parse()

	if err := run(*outDir, *nCalib, *nEval, *rho, *calibSeed, *evalSeed); err != nil {
		fmt.Fprintln(os.Stderr, "campaign failed:", err)
		os.Exit(1)
	}
}

func run(outDir string, nCalib, nEval int, rho float64, calibSeed, evalSeed int64) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	tools := buildTools()

	stats := map[string]*fieldStat{}
	for _, t := range tools {
		for _, fp := range t.fields {
			stats[fp.spec.Name] = &fieldStat{profile: fp}
		}
	}

	calibPath := filepath.Join(outDir, "calib_log.jsonl")
	calibF, err := os.Create(calibPath)
	if err != nil {
		return err
	}
	cw := bufio.NewWriter(calibF)
	calibSeq := 0
	calibRng := rand.New(rand.NewSource(calibSeed))
	for _, t := range tools {
		for i := 0; i < nCalib; i++ {
			rec, err := genCall(t, calibRng, "calib", calibSeed, &calibSeq, stats)
			if err != nil {
				return err
			}
			b, _ := json.Marshal(rec)
			cw.Write(b)
			cw.WriteByte('\n')
		}
	}
	cw.Flush()
	calibF.Close()

	// 由校准估计反解前缀边界：τ_i=(s_hat-l_hat)/e_hat，τ 升序，τ<=ρ 取严格前缀。
	type orderKey struct {
		name string
		tau  float64
		eHat float64
	}
	var keys []orderKey
	for _, t := range tools {
		for _, fp := range t.fields {
			st := stats[fp.spec.Name]
			sHat := float64(st.calibStrictRej) / float64(st.calibN)
			lHat := float64(st.calibLenientRej) / float64(st.calibN)
			eHat := float64(st.calibLenWrong) / float64(st.calibN)
			tau := math.Inf(1)
			if eHat > 0 {
				tau = (sHat - lHat) / eHat
			}
			keys = append(keys, orderKey{name: fp.spec.Name, tau: tau, eHat: eHat})
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if keys[i].tau != keys[j].tau {
			return keys[i].tau < keys[j].tau
		}
		return keys[i].name < keys[j].name
	})
	modeOf := map[string]string{}
	var prefix []string
	boundary := 0
	for _, k := range keys {
		modeOf[k.name] = "lenient"
		if k.tau <= rho {
			modeOf[k.name] = "strict"
			prefix = append(prefix, k.name)
			boundary++
		}
	}

	evalPath := filepath.Join(outDir, "call_log.jsonl")
	evalF, err := os.Create(evalPath)
	if err != nil {
		return err
	}
	ew := bufio.NewWriter(evalF)
	evalSeq := 0
	evalRng := rand.New(rand.NewSource(evalSeed))
	stratAgg := map[string]*strategyAgg{}
	for _, name := range []string{"all_strict", "all_lenient", "prefix"} {
		stratAgg[name] = &strategyAgg{}
	}
	groupAggs := map[string]*groupAgg{}
	for _, t := range tools {
		groupAggs[t.group] = &groupAgg{Group: t.group, Tool: t.name, Calls: nEval, FieldStrictFail: map[string]int{}}
		for i := 0; i < nEval; i++ {
			rec, err := genCall(t, evalRng, "eval", evalSeed, &evalSeq, stats)
			if err != nil {
				return err
			}
			// 三种策略结果（all_strict 与 legacy 同口径）。
			strictModes := map[string]string{}
			lenientModes := map[string]string{}
			prefixModesCall := map[string]string{}
			for _, f := range rec.Fields {
				strictModes[f.Name] = "strict"
				lenientModes[f.Name] = "lenient"
				prefixModesCall[f.Name] = modeOf[f.Name]
			}
			rec.Strategies = map[string]strategyResult{
				"all_strict":  evalStrategy(rec, strictModes),
				"all_lenient": evalStrategy(rec, lenientModes),
				"prefix":      evalStrategy(rec, prefixModesCall),
			}
			// 自检：prefix 经 Schema.ParseWithModes 真实路径的结果必须与逐字段选择一致。
			if err := selfCheckPrefix(t, rec, modeOf); err != nil {
				return fmt.Errorf("prefix 自检失败 seq=%d: %w", rec.Seq, err)
			}
			for name, sr := range rec.Strategies {
				ag := stratAgg[name]
				if sr.OK {
					ag.OK++
				} else {
					ag.RejectCalls++
				}
				if sr.Wrong {
					ag.WrongCalls++
				}
				for _, f := range rec.Fields {
					st := stats[f.Name]
					switch name {
					case "prefix":
						if modeOf[f.Name] == "strict" {
							if !f.Strict.Accepted {
								st.prefixRej++
							}
							if f.Strict.Accepted && !valuesEqual(f.Strict.Value, f.Oracle) {
								st.prefixWrong++
							}
						} else {
							if !f.Lenient.Accepted {
								st.prefixRej++
							}
							if f.Lenient.Accepted && !valuesEqual(f.Lenient.Value, f.Oracle) {
								st.prefixWrong++
							}
						}
					}
				}
			}
			ga := groupAggs[t.group]
			if !rec.Legacy.OK {
				ga.LegacyFailCalls++
			}
			for _, f := range rec.Fields {
				if !f.Strict.Accepted {
					ga.FieldStrictFail[f.Name]++
				}
			}
			b, _ := json.Marshal(rec)
			ew.Write(b)
			ew.WriteByte('\n')
		}
	}
	ew.Flush()
	evalF.Close()

	// ---------- summary.json ----------
	type fieldSummary struct {
		Group        string   `json:"group"`
		Tool         string   `json:"tool"`
		Name         string   `json:"name"`
		Kind         string   `json:"kind"`
		Designed     rates    `json:"designed_latent"`
		Calib        ratesN   `json:"calib"`
		Eval         ratesN   `json:"eval"`
		TauHat       *float64 `json:"tau_hat"`
		DeployedMode string   `json:"deployed_mode"`
	}
	fs := make([]fieldSummary, 0, 8)
	for _, t := range tools {
		for _, fp := range t.fields {
			st := stats[fp.spec.Name]
			var d rates
			for _, p := range fp.pat {
				d.StrictReject += p.weight * boolFloat(p.strictReject)
				d.LenientReject += p.weight * boolFloat(p.lenientReject)
				d.LenientWrong += p.weight * boolFloat(p.lenientWrong)
			}
			// 名义宽松残留拒绝 = 权重中 strictReject 但非 wrong、且 emit 类别为 garbage
			// 无法归一的模式；这里用实际校准 l 估计更准，designed 只给 s/e。
			sHat := float64(st.calibStrictRej) / float64(st.calibN)
			lHat := float64(st.calibLenientRej) / float64(st.calibN)
			eHat := float64(st.calibLenWrong) / float64(st.calibN)
			var tau *float64
			if eHat > 0 {
				x := (sHat - lHat) / eHat
				tau = &x
			}
			fs = append(fs, fieldSummary{
				Group: t.group, Tool: t.name, Name: fp.spec.Name, Kind: fp.spec.Kind.String(),
				Designed:     d,
				Calib:        ratesN{N: st.calibN, StrictRej: st.calibStrictRej, LenientRej: st.calibLenientRej, LenientWrong: st.calibLenWrong, SHat: sHat, LHat: lHat, EHat: eHat},
				Eval:         ratesN{N: st.evalN, StrictRej: st.evalStrictRej, LenientRej: st.evalLenientRej, LenientWrong: st.evalLenWrong, SObs: float64(st.evalStrictRej) / float64(st.evalN), LObs: float64(st.evalLenientRej) / float64(st.evalN), EObs: float64(st.evalLenWrong) / float64(st.evalN)},
				TauHat:       tau,
				DeployedMode: modeOf[fp.spec.Name],
			})
		}
	}
	orderNames := make([]string, 0, len(keys))
	tauList := make([]any, 0, len(keys))
	for _, k := range keys {
		orderNames = append(orderNames, k.name)
		if math.IsInf(k.tau, 1) || math.IsNaN(k.tau) {
			tauList = append(tauList, nil) // e_hat=0：宽松零错值，τ=+∞
		} else {
			tauList = append(tauList, k.tau)
		}
	}
	gs := make([]groupAggJSON, 0, 4)
	for _, t := range tools {
		ga := groupAggs[t.group]
		gs = append(gs, groupAggJSON{Group: ga.Group, Tool: ga.Tool, Calls: ga.Calls, LegacyFailCalls: ga.LegacyFailCalls, FieldStrictFail: ga.FieldStrictFail})
	}
	ss := strategySummary{}
	for name, ag := range stratAgg {
		ss[name] = strategyAggJSON{Calls: nEval * len(tools), OKCalls: ag.OK, RejectCalls: ag.RejectCalls, WrongCalls: ag.WrongCalls}
	}
	summary := map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"command":      "go run ./cmd/tolerancecampaign",
		"config": map[string]any{
			"n_calib_per_tool": nCalib, "n_eval_per_tool": nEval,
			"calib_seed": calibSeed, "eval_seed": evalSeed,
			"w_reject": 1.0, "w_wrong": rho, "rho": rho,
			"n_tools": len(tools), "n_fields": len(stats),
		},
		"policy": map[string]any{
			"rho": rho, "sort_key": "tau_i=(s_i-l_i)/e_i 升序",
			"order": orderNames, "tau_hat": tauList,
			"prefix_strict": prefix, "boundary_after": boundary,
			"modes": modeOf,
		},
		"fields":     fs,
		"groups":     gs,
		"strategies": ss,
	}
	sb, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal summary: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "summary.json"), sb, 0o644); err != nil {
		return err
	}

	// 控制台摘要。
	fmt.Printf("campaign written to %s\n", outDir)
	fmt.Printf("calib calls=%d (per tool %d), eval calls=%d (per tool %d), rho=%.2f\n", nCalib*len(tools), nCalib, nEval*len(tools), nEval, rho)
	fmt.Printf("risk order (tau asc): %s\n", strings.Join(orderNames, " < "))
	fmt.Printf("strict prefix (%d): %s\n", boundary, strings.Join(prefix, ", "))
	for _, name := range []string{"all_strict", "all_lenient", "prefix"} {
		ag := stratAgg[name]
		fmt.Printf("  strategy %-11s ok=%d reject_calls=%d wrong_calls=%d\n", name, ag.OK, ag.RejectCalls, ag.WrongCalls)
	}
	for _, g := range gs {
		fmt.Printf("  group %s %-15s calls=%d legacy_fail=%d field_strict_fail=%v\n", g.Group, g.Tool, g.Calls, g.LegacyFailCalls, g.FieldStrictFail)
	}
	return nil
}

type rates struct {
	StrictReject  float64 `json:"strict_reject_rate_nominal"`
	LenientReject float64 `json:"lenient_reject_rate_nominal"`
	LenientWrong  float64 `json:"lenient_wrong_rate_nominal"`
}

type ratesN struct {
	N            int     `json:"n"`
	StrictRej    int     `json:"strict_reject_count"`
	LenientRej   int     `json:"lenient_reject_count"`
	LenientWrong int     `json:"lenient_wrong_count"`
	SHat         float64 `json:"s_hat"`
	LHat         float64 `json:"l_hat"`
	EHat         float64 `json:"e_hat"`
	SObs         float64 `json:"s_obs,omitempty"`
	LObs         float64 `json:"l_obs,omitempty"`
	EObs         float64 `json:"e_obs,omitempty"`
}

type strategyAgg struct {
	OK          int
	RejectCalls int
	WrongCalls  int
}

type strategyAggJSON struct {
	Calls       int `json:"calls"`
	OKCalls     int `json:"ok_calls"`
	RejectCalls int `json:"reject_calls"`
	WrongCalls  int `json:"wrong_calls"`
}
type strategySummary map[string]strategyAggJSON

type groupAgg struct {
	Group           string
	Tool            string
	Calls           int
	LegacyFailCalls int
	FieldStrictFail map[string]int
}
type groupAggJSON struct {
	Group           string         `json:"group"`
	Tool            string         `json:"tool"`
	Calls           int            `json:"calls"`
	LegacyFailCalls int            `json:"legacy_fail_calls"`
	FieldStrictFail map[string]int `json:"field_strict_failures"`
}

func boolFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// genCall 生成一次调用并跑完两个模式的逐字段解析，同时累计统计。
func genCall(t *toolDef, r *rand.Rand, phase string, seed int64, seq *int, stats map[string]*fieldStat) (*callLog, error) {
	*seq++
	rec := &callLog{Seq: *seq, Phase: phase, Group: t.group, Tool: t.name, Seed: seed, Oracle: map[string]any{}}
	var argParts []string
	for _, fp := range t.fields {
		p := pickPattern(fp, r)
		token, oracle := p.emit(r)
		specStrict := fp.spec
		specStrict.Mode = param.ModeStrict
		oStrict := param.ParseField(specStrict, token)
		specLenient := fp.spec
		specLenient.Mode = param.ModeLenient
		oLenient := param.ParseField(specLenient, token)
		fl := fieldLog{
			Name: fp.spec.Name, Kind: fp.spec.Kind.String(), Group: t.group,
			Pattern: p.name, RawToken: token, Native: oStrict.Native, Oracle: oracle,
			Strict: oStrict, Lenient: oLenient,
		}
		rec.Fields = append(rec.Fields, fl)
		rec.Oracle[fp.spec.Name] = oracle
		argParts = append(argParts, qJSON(fp.spec.Name)+":"+token)

		st := stats[fp.spec.Name]
		if phase == "calib" {
			st.calibN++
			if !oStrict.Accepted {
				st.calibStrictRej++
			}
			if !oLenient.Accepted {
				st.calibLenientRej++
			} else if !valuesEqual(oLenient.Value, oracle) {
				st.calibLenWrong++
			}
		} else {
			st.evalN++
			if !oStrict.Accepted {
				st.evalStrictRej++
			}
			if !oLenient.Accepted {
				st.evalLenientRej++
			} else if !valuesEqual(oLenient.Value, oracle) {
				st.evalLenWrong++
			}
		}
	}
	rec.RawArg = "{" + strings.Join(argParts, ",") + "}"

	if phase == "eval" {
		leg := &legacyResult{OK: true}
		var reasons []string
		for _, f := range rec.Fields {
			if !f.Strict.Accepted {
				leg.OK = false
				leg.RejectedFields = append(leg.RejectedFields, f.Name)
				reasons = append(reasons, fmt.Sprintf("%s: %s", f.Name, f.Strict.Reason))
			}
		}
		if !leg.OK {
			leg.Error = strings.Join(reasons, "; ")
		}
		rec.Legacy = leg
	}
	return rec, nil
}

// evalStrategy 按字段模式选择逐字段结果，汇总调用级成败/错值。
// modes 给出每个字段使用 "strict" 还是 "lenient"。
func evalStrategy(rec *callLog, modes map[string]string) strategyResult {
	sr := strategyResult{Modes: modes}
	for _, f := range rec.Fields {
		var o param.Outcome
		if modes[f.Name] == "strict" {
			o = f.Strict
		} else {
			o = f.Lenient
		}
		if !o.Accepted {
			sr.OK = false
			sr.RejectedFields = append(sr.RejectedFields, f.Name)
			continue
		}
		if !valuesEqual(o.Value, f.Oracle) {
			sr.Wrong = true
			sr.WrongFields = append(sr.WrongFields, f.Name)
		}
	}
	sr.OK = len(sr.RejectedFields) == 0
	return sr
}

// selfCheckPrefix 用生产解析路径 Schema.ParseWithModes 重放，
// 与日志里逐字段选择的 prefix 结果必须完全一致。
func selfCheckPrefix(t *toolDef, rec *callLog, modeOf map[string]string) error {
	override := map[string]param.Mode{}
	for _, fp := range t.fields {
		if modeOf[fp.spec.Name] == "strict" {
			override[fp.spec.Name] = param.ModeStrict
		} else {
			override[fp.spec.Name] = param.ModeLenient
		}
	}
	rep, err := t.schema.ParseWithModes(rec.RawArg, override)
	if err != nil {
		return err
	}
	want := rec.Strategies["prefix"]
	if rep.OK() != want.OK {
		return fmt.Errorf("OK 不一致: parser=%v log=%v reject=%s", rep.OK(), want.OK, rep.RejectSummary())
	}
	for _, o := range rep.Outcomes {
		var fl *fieldLog
		for i := range rec.Fields {
			if rec.Fields[i].Name == o.Name {
				fl = &rec.Fields[i]
			}
		}
		if fl == nil {
			return fmt.Errorf("schema 多出字段 %s", o.Name)
		}
		selected := fl.Lenient
		if modeOf[o.Name] == "strict" {
			selected = fl.Strict
		}
		if o.Accepted != selected.Accepted || o.Reason != selected.Reason {
			return fmt.Errorf("字段 %s 结果不一致", o.Name)
		}
		if o.Accepted && !reflect.DeepEqual(o.Value, selected.Value) {
			return fmt.Errorf("字段 %s 值不一致: parser=%v log=%v", o.Name, o.Value, selected.Value)
		}
	}
	return nil
}
