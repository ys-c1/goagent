// Package numbering 给出“按段落锚定编号”的组合模型与机器证明。
//
// 模型：生成时 n 个段落槽位 1..n 各带一个等于其段落序号的标签（第 i 段 -> 第 i 号）。
// 一次合并把若干相邻段落块 [a..b] 压成一个存活段落，并保留块内第一个槽位的标签，
// 其余槽位的标签消失；删改等价于直接移除若干中间槽位。
//
// 核心不变量（中间合并/删改，首尾槽位存活）：
//
//	显示标签集合 S = {1..n} \\ R，R 为被吞掉/删除的槽位序号；
//	MissingOrdinals(S) = R，故 跳号条数 = |R| = Σ(块大小-1) = 被合并段落数。
//
// 生成后统一重排把 m 个存活锚点按文档顺序重贴 1..m，序列必然连续；
// 但旧标签 -> 新标签不是恒等映射，正文里的编号指针必须按 BlockMap 同步改写。
package numbering

// MissingOrdinals 返回在 [1, max(labels)] 内未作为标签出现的序号（即跳号编号）。
// labels 为按文档顺序排列的存活旧标签（中间合并场景下严格递增）。
func MissingOrdinals(labels []int) []int {
	if len(labels) == 0 {
		return nil
	}
	max := labels[0]
	for _, l := range labels[1:] {
		if l > max {
			max = l
		}
	}
	present := make(map[int]bool, len(labels))
	for _, l := range labels {
		present[l] = true
	}
	var missing []int
	for i := 1; i <= max; i++ {
		if !present[i] {
			missing = append(missing, i)
		}
	}
	return missing
}

// Collapse 用块划分模拟合并：每个块是一段连续原槽位，合并后只保留块首槽位的标签。
// 返回存活标签（各块首序号，按块顺序）与被移除的槽位序号（各块非首成员）。
func Collapse(n int, blocks [][]int) (survivingLabels []int, removed []int) {
	seen := map[int]bool{}
	for _, b := range blocks {
		if len(b) == 0 {
			continue
		}
		survivingLabels = append(survivingLabels, b[0])
		for _, slot := range b[1:] {
			removed = append(removed, slot)
			seen[slot] = true
		}
		_ = seen
	}
	return survivingLabels, removed
}

// Renumber 按文档顺序把 m 个存活旧标签重贴为 1..m，返回新标签序列与 旧->新 映射。
func Renumber(oldLabels []int) (newLabels []int, oldToNew map[int]int) {
	oldToNew = make(map[int]int, len(oldLabels))
	for i, old := range oldLabels {
		newLabels = append(newLabels, i+1)
		oldToNew[old] = i + 1
	}
	return newLabels, oldToNew
}

// BlockMap 把每个原始段落槽位序号映射到它合并后所在存活块的新标签序号。
// 被吸收槽位映射到所属块首（存活锚点）重排后的新号；未合并槽位映射到自身新号。
func BlockMap(n int, blocks [][]int, oldToNew map[int]int) map[int]int {
	m := make(map[int]int, n)
	for _, b := range blocks {
		if len(b) == 0 {
			continue
		}
		survivorOld := b[0]
		newLabel := oldToNew[survivorOld]
		for _, slot := range b {
			m[slot] = newLabel
		}
	}
	return m
}

// RewriteReference 把正文里指向旧编号 oldRef 的指针，按块映射改写为新编号。
func RewriteReference(blockMap map[int]int, oldRef int) int {
	if v, ok := blockMap[oldRef]; ok {
		return v
	}
	return oldRef
}

// Consecutive 报告序列是否恰为 1..len(seq)。
func Consecutive(seq []int) bool {
	for i, v := range seq {
		if v != i+1 {
			return false
		}
	}
	return true
}
