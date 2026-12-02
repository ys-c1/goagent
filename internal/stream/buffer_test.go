package stream

import (
	"testing"
)

// 三层结构的工具调用载荷：L1 根对象 / L2 args 对象 / L3 opts 对象
const fixture = `{"tool":"search","args":{"q":"429","opts":{"tenant":"t\"1"}}}`

// 按字节切成两块。
func splitAt(s string, k int) (string, string) { return s[:k], s[k:] }

// TestNaiveFailsInsideQuote 证明按字符切不保证落在结构边界：
// 切点落在引号中间（G3）时，前缀不是合法 JSON，解析必失败。
func TestNaiveFailsInsideQuote(t *testing.T) {
	first, _ := splitAt(fixture, 12) // {"tool":"sea —— 字符串 "sea..." 被切开
	if _, err := ExtractJSON(first); err == nil {
		t.Fatalf("G3 切点前缀不应可解析：%q", first)
	}
}

// TestNaiveFailsInsideEscape 证明转义中间（G4）是更强的失败形态：
// 块以悬空反斜杠结尾，报错是 ESCAPE 而非普通 EOF。
func TestNaiveFailsInsideEscape(t *testing.T) {
	first, _ := splitAt(fixture, 55) // ..."tenant":"t\ —— 反斜杠悬空
	if _, err := ExtractJSON(first); err == nil {
		t.Fatalf("G4 切点前缀不应可解析：%q", first)
	}
}

// TestNaiveFailsAtStructuralBoundary 即使切点落在括号边界（G1），
// 未闭合前缀同样解析失败——朴素“每块都解析”在任何不闭合位置都失败。
func TestNaiveFailsAtStructuralBoundary(t *testing.T) {
	first, _ := splitAt(fixture, 24) // ..."args":{ —— 括号边界但对象未闭合
	if _, err := ExtractJSON(first); err == nil {
		t.Fatalf("G1 未闭合前缀不应可解析：%q", first)
	}
}

// TestBufferRejoinsAllGroups 缓冲到括号闭合再解析：四组切点全部可恢复，
// 吐出的对象与原载荷逐字节相等且可解析。
func TestBufferRejoinsAllGroups(t *testing.T) {
	cuts := map[string]int{
		"G1": 24, // L2 开括号边界
		"G2": 17, // 顶层逗号附近的分隔符边界
		"G3": 12, // L1 字符串内部
		"G4": 55, // L3 转义内部
	}
	for g, k := range cuts {
		a, b := splitAt(fixture, k)
		jb := NewJSONBuffer()
		if r := jb.Feed(a); len(r) != 0 {
			t.Fatalf("%s: 未闭合前不应吐出对象", g)
		}
		r := jb.Feed(b)
		if len(r) != 1 || r[0] != fixture {
			t.Fatalf("%s: 缓冲重拼错误：%v", g, r)
		}
		if jb.Pending() != "" {
			t.Fatalf("%s: 闭合后缓冲应清空", g)
		}
		if _, err := ParseReady(r[0]); err != nil {
			t.Fatalf("%s: 闭合对象解析失败：%v", g, err)
		}
	}
}

// TestBufferSingleCharChunks 最坏情况（1 字符一块）：解析次数恰为对象数，
// 不会产生任何失败解析。
func TestBufferSingleCharChunks(t *testing.T) {
	jb := NewJSONBuffer()
	parses := 0
	for i := 0; i < len(fixture); i++ {
		for _, obj := range jb.Feed(fixture[i : i+1]) {
			if _, err := ParseReady(obj); err != nil {
				t.Fatalf("闭合对象解析失败：%v", err)
			}
			parses++
		}
	}
	if parses != 1 {
		t.Fatalf("单对象应只解析 1 次，实为 %d", parses)
	}
}

// TestBufferMultiObjectDispatch 多对象流：工具#1 的派发被推迟到其闭合
// 括号所在块（idx=60），证明缓冲策略消除失败解析的代价是推迟调用时机。
func TestBufferMultiObjectDispatch(t *testing.T) {
	obj2 := `{"tool":"rerank","args":{"topk":3,"opts":{"mode":"fast"}}}`
	stream := fixture + obj2
	jb := NewJSONBuffer()
	dispatchAt := []int{}
	for i := 0; i < len(stream); i++ {
		for range jb.Feed(stream[i : i+1]) {
			dispatchAt = append(dispatchAt, i)
		}
	}
	if len(dispatchAt) != 2 || dispatchAt[0] != len(fixture)-1 || dispatchAt[1] != len(stream)-1 {
		t.Fatalf("派发块不符合预期：%v（对象#1闭合块应为 %d）", dispatchAt, len(fixture)-1)
	}
}

// TestBufferSurvivesChunkThatLooksLikeTwoObjects 朴素 ExtractJSON 对
// “两对象拼接”的流会报 '{' after top-level value；缓冲器按 depth 逐个吐出。
func TestBufferSurvivesChunkThatLooksLikeTwoObjects(t *testing.T) {
	jb := NewJSONBuffer()
	r := jb.Feed(`{"a":1}{"b":2}`)
	if len(r) != 2 || r[0] != `{"a":1}` || r[1] != `{"b":2}` {
		t.Fatalf("应吐出两个独立对象：%v", r)
	}
}
