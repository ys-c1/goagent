package fieldorder

import (
	"encoding/json"
)

// SizeRow 是一个字段组在两种线格式下的实测字节数（同一份真值、同一套值）。
type SizeRow struct {
	GroupID           string  `json:"group_id"`
	GroupName         string  `json:"group_name"`
	N                 int     `json:"n"`
	PositionalBytes   int     `json:"positional_bytes"`    // JSON 字符串数组：只有值
	NamedBytes        int     `json:"named_bytes"`         // JSON 对象：每个字段带名
	NameOverheadBytes int     `json:"name_overhead_bytes"` // Named - Positional
	NameRawBytes      int     `json:"name_raw_bytes"`      // Σ len(key)（键名原始字节）
	NameCostAnalytic  int     `json:"name_cost_analytic"`  // Σ (len(key)+3)：键引号2 + 冒号1
	OverheadPerField  float64 `json:"overhead_per_field"`  // NameOverhead / n
	OverheadRatio     float64 `json:"overhead_ratio"`      // NameOverhead / Positional
}

// MeasureSize 用真实 encoding/json 序列化同一组字段的规范顺序，量两种格式体积。
//
// 位置格式：["v1","v2",...]；名字格式：{"k1":"v1",...}。
// 两者的值编码、逗号数(n-1)、括号数(2)完全相同，唯一差别是每个成员多了
// `"key":` 前缀，故名字开销严格等于 Σ_j (len(key_j) + 3)（键均为 ASCII，
// 无转义）；这给出“体积按字段数增长”的线性斜率。
func MeasureSize(g Group) SizeRow {
	values := g.Values()
	posData := EncodePositionalOrdered(values)

	entries := make([]NamedEntry, g.N)
	nameRaw := 0
	for i, f := range g.Fields {
		entries[i] = NamedEntry{Name: f.Key, Value: f.Value}
		nameRaw += len(f.Key)
	}
	namedData := EncodeNamedOrdered(entries)

	posB, namedB := len(posData), len(namedData)
	return SizeRow{
		GroupID:           g.ID,
		GroupName:         g.Name,
		N:                 g.N,
		PositionalBytes:   posB,
		NamedBytes:        namedB,
		NameOverheadBytes: namedB - posB,
		NameRawBytes:      nameRaw,
		NameCostAnalytic:  nameRaw + 3*g.N,
		OverheadPerField:  float64(namedB-posB) / float64(g.N),
		OverheadRatio:     float64(namedB-posB) / float64(posB),
	}
}

// CurvePoint 是固定键长/值长假设下的体积曲线一个点，用来隔离“字段数”
// 这一个变量，验证名字开销随 n 严格线性。
type CurvePoint struct {
	N               int     `json:"n"`
	NameLen         int     `json:"name_len"`
	ValueBytes      int     `json:"value_bytes"`
	PositionalBytes int     `json:"positional_bytes"`
	NamedBytes      int     `json:"named_bytes"`
	OverheadBytes   int     `json:"overhead_bytes"`
	OverheadPerN    float64 `json:"overhead_per_n"`
}

// SizeCurve 生成 n=1..maxN 的解析体积曲线。
//
// 假设：每个键长 L 字节（ASCII），每个值是 V 字节的 JSON 字符串内容。
// 逐成员核算：
//
//	位置数组：每个元素 "value" 占 V+2，n-1 个逗号，一对方括号 2
//	          Pos(n) = n(V+2) + (n-1) + 2 = n(V+3) + 1
//	名字对象：每个成员 "name":"value" 占 (L+2)+1+(V+2) = L+V+5，
//	          n-1 个逗号，一对花括号 2
//	          Named(n) = n(L+V+5) + (n-1) + 2 = n(L+V+6) + 1
//	Δ(n) = Named − Pos = n(L+3)
//
// 即名字开销关于字段数 n 严格线性，斜率 = 每个字段的名字成本 L+3。
func SizeCurve(maxN, nameLen, valueBytes int) []CurvePoint {
	out := make([]CurvePoint, 0, maxN)
	for n := 1; n <= maxN; n++ {
		pos := n*(valueBytes+3) + 1
		named := n*(nameLen+valueBytes+6) + 1
		over := named - pos
		out = append(out, CurvePoint{
			N:               n,
			NameLen:         nameLen,
			ValueBytes:      valueBytes,
			PositionalBytes: pos,
			NamedBytes:      named,
			OverheadBytes:   over,
			OverheadPerN:    float64(over) / float64(n),
		})
	}
	return out
}

// MustJSON 把 v 序列化为缩进 JSON（CLI 写 results.json 用）。
func MustJSON(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}
