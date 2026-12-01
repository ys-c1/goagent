// Package cite 从模型答案文本中解析块引用标记、统计引用粒度并核对悬空。
//
// 引用标记沿用 prompt.Build 拼进上下文的锚点格式：[块ID]，例如 [kb#6]。
// 裁剪必须在“统计引用”之后进行，否则被丢块若已被答案引用，引用就会悬空。
package cite

import (
	"errors"
	"regexp"
	"strings"
)

// ErrUnknownBlock 表示答案引用了上下文中不存在的块 ID（悬空的极端情形）。
var ErrUnknownBlock = errors.New("引用目标块不在上下文中")

// Ref 是答案中的一个引用标记，即一次引用出现（marker 粒度的最小单元）。
type Ref struct {
	Order   int    `json:"order"`   // 在答案中按出现顺序的序号，从 0 起
	Pos     int    `json:"pos"`     // 标记在答案原文中的字节偏移
	BlockID string `json:"blockId"` // 引用目标块 ID
	Raw     string `json:"raw"`     // 原始标记文本，如 [kb#6]
	Clause  string `json:"clause"`  // 标记所在短句（人工核对用，由调用方填充）
}

// markerRe 匹配方括号标记；块 ID 本身不含方括号与换行。
var markerRe = regexp.MustCompile(`\[([^\[\]\r\n]{1,64})\]`)

// Extract 按已知块 ID 集合解析答案中的引用标记。
// 只承认命中 known 的方括号，避免把 [DONE]、[注] 等非引用标记误算为引用；
// known 为 nil 时不过滤（仅用于无 ID 表的纯解析）。返回按出现顺序排列的 Ref。
func Extract(answer string, known map[string]bool) []Ref {
	var refs []Ref
	for _, loc := range markerRe.FindAllStringSubmatchIndex(answer, -1) {
		raw := answer[loc[0]:loc[1]]
		id := strings.TrimSpace(answer[loc[2]:loc[3]])
		if known != nil && !known[id] {
			continue
		}
		refs = append(refs, Ref{Order: len(refs), Pos: loc[0], BlockID: id, Raw: raw})
	}
	return refs
}

// Count 按块 ID 统计引用出现次数（marker 粒度计数）。
func Count(refs []Ref) map[string]int {
	out := make(map[string]int, len(refs))
	for _, r := range refs {
		out[r.BlockID]++
	}
	return out
}

// DistinctBlocks 返回被引用的不同块 ID，按首次出现顺序排列（block 粒度）。
func DistinctBlocks(refs []Ref) []string {
	seen := make(map[string]bool, len(refs))
	var out []string
	for _, r := range refs {
		if !seen[r.BlockID] {
			seen[r.BlockID] = true
			out = append(out, r.BlockID)
		}
	}
	return out
}

// Audit 以 kept 为“裁剪后仍在上下文”的块 ID 集合，返回所有悬空引用。
// 悬空引用 = 标记目标块不在 kept 中（包括被裁剪丢弃与从未存在两种）。
func Audit(refs []Ref, kept map[string]bool) []Ref {
	var dangling []Ref
	for _, r := range refs {
		if !kept[r.BlockID] {
			dangling = append(dangling, r)
		}
	}
	return dangling
}

// KnownSet 是块 ID 列表的集合视图。
func KnownSet(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}
