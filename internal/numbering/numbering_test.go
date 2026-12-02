package numbering

import (
	"math/rand"
	"reflect"
	"testing"
)

// TestFiveParagraphOneMerge 固化题目指定的示例：
// 五段 P1..P5 各带标签 1..5；中间合并一处（P3 并入 P2，块 [2,3] 保留块首标签 2）。
// 过期显示标签为 [1,2,4,5]，恰好缺 3；跳号条数 1 == 被合并段落数 1。
func TestFiveParagraphOneMerge(t *testing.T) {
	const n = 5
	blocks := [][]int{{1}, {2, 3}, {4}, {5}} // 唯一一处中间合并：P3 被 P2 吸收
	labels, removed := Collapse(n, blocks)

	if want := []int{1, 2, 4, 5}; !reflect.DeepEqual(labels, want) {
		t.Fatalf("存活标签 = %v, want %v", labels, want)
	}
	if want := []int{3}; !reflect.DeepEqual(removed, want) {
		t.Fatalf("被移除槽位 = %v, want %v", removed, want)
	}
	missing := MissingOrdinals(labels)
	if want := []int{3}; !reflect.DeepEqual(missing, want) {
		t.Fatalf("跳号编号 = %v, want %v", missing, want)
	}
	if len(missing) != len(removed) || len(missing) != 1 {
		t.Fatalf("跳号数 %d != 被合并段落数 %d", len(missing), len(removed))
	}

	// 统一重排：[1,2,4,5] -> [1,2,3,4]，必然连续
	newLabels, oldToNew := Renumber(labels)
	if !Consecutive(newLabels) || !reflect.DeepEqual(newLabels, []int{1, 2, 3, 4}) {
		t.Fatalf("重排结果 = %v, 应连续为 1..4", newLabels)
	}
	// 块映射覆盖全部 5 个原始段落：被吸收的旧 3 映射到合并块的新标签 2
	bm := BlockMap(n, blocks, oldToNew)
	wantMap := map[int]int{1: 1, 2: 2, 3: 2, 4: 3, 5: 4}
	if !reflect.DeepEqual(bm, wantMap) {
		t.Fatalf("块映射 = %v, want %v", bm, wantMap)
	}
	// 引用同步：P4 正文“见第三步”(旧3) -> 新2；P5“回到第四步”(旧4) -> 新3
	if got := RewriteReference(bm, 3); got != 2 {
		t.Fatalf("旧引用 3 应改写为 2, got %d", got)
	}
	if got := RewriteReference(bm, 4); got != 3 {
		t.Fatalf("旧引用 4 应改写为 3, got %d", got)
	}
}

// TestTheoremRandomInternalMerges 性质测试：
// 对任意 n 与任意“只在中间发生、首尾槽位独立存活”的合并/删改模式，
// 跳号条数恒等于被移除的段落槽位数（= Σ(块大小-1)）。
func TestTheoremRandomInternalMerges(t *testing.T) {
	rng := rand.New(rand.NewSource(20261203))
	for trial := 0; trial < 2000; trial++ {
		n := 3 + rng.Intn(38) // 3..40
		// 随机把中间槽位 2..n-1 切成若干块；保证槽 1 与槽 n 各自独立存活
		blocks := [][]int{{1}}
		middle := []int{}
		for i := 2; i <= n-1; i++ {
			middle = append(middle, i)
		}
		cur := []int{}
		for _, slot := range middle {
			cur = append(cur, slot)
			// 以概率 0.35 在当前块收尾（形成一次合并块），否则继续并入下一段
			if rng.Float64() < 0.35 {
				blocks = append(blocks, cur)
				cur = nil
			}
		}
		if len(cur) > 0 {
			blocks = append(blocks, cur)
		}
		blocks = append(blocks, []int{n})

		labels, removed := Collapse(n, blocks)
		missing := MissingOrdinals(labels)

		if len(missing) != len(removed) {
			t.Fatalf("trial %d n=%d blocks=%v: 跳号数 %d != 移除槽位数 %d (missing=%v removed=%v)",
				trial, n, blocks, len(missing), len(removed), missing, removed)
		}
		// 缺失集合必须恰为被移除集合（首尾存活 => 跨度 [1,n]）
		if !reflect.DeepEqual(missing, removed) {
			t.Fatalf("trial %d: missing=%v != removed=%v", trial, missing, removed)
		}

		// 重排后必然连续，且块映射是满射式的正确搬迁
		newLabels, oldToNew := Renumber(labels)
		if !Consecutive(newLabels) || len(newLabels) != len(labels) {
			t.Fatalf("trial %d: 重排不连续 %v", trial, newLabels)
		}
		bm := BlockMap(n, blocks, oldToNew)
		for slot, newLabel := range bm {
			if newLabel < 1 || newLabel > len(labels) {
				t.Fatalf("trial %d: 槽 %d 映射到越界新标签 %d", trial, slot, newLabel)
			}
		}
	}
}

// TestDeletionSameInvariant 删改（整段删除中间段落）与合并给出相同的跳号计数。
func TestDeletionSameInvariant(t *testing.T) {
	// 五段中直接删除第三段（不合并文字）：存活标签 [1,2,4,5]，缺 3，删 1 段 -> 跳 1 号
	labels := []int{1, 2, 4, 5}
	missing := MissingOrdinals(labels)
	if !reflect.DeepEqual(missing, []int{3}) || len(missing) != 1 {
		t.Fatalf("删除情形跳号 = %v", missing)
	}
}

// TestRenumberFixesSkips 直接验证“统一重排修好跳号”：
// 任意带跳号的旧标签序列，重排后 MissingOrdinals 为空。
func TestRenumberFixesSkips(t *testing.T) {
	cases := [][]int{
		{1, 2, 4},       // 题述答案 第一/第二/第四
		{1, 2, 4, 5},    // 五段一合并
		{1, 2, 5},       // D 组：缺 3、4
		{1, 3, 4, 7},    // 任意多处跳号
	}
	for _, old := range cases {
		newLabels, _ := Renumber(old)
		if m := MissingOrdinals(newLabels); len(m) != 0 {
			t.Fatalf("旧序列 %v 重排后仍有缺失 %v", old, m)
		}
		if !Consecutive(newLabels) {
			t.Fatalf("旧序列 %v 重排结果 %v 不连续", old, newLabels)
		}
	}
}
