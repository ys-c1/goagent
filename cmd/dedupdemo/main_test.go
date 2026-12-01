package main

import (
	"math"
	"testing"

	"goagent/internal/dedup"
)

// TestExampleStringsMatchAnalysis 锁定演示内嵌的 120 字示例与 Python 实验
// （analysis/run_experiment.py 的 EXAMPLE、artifacts/experiment/summary.json）
// 给出的重叠率一致，防止两处文本漂移。
func TestExampleStringsMatchAnalysis(t *testing.T) {
	cases := []struct {
		name       string
		a, b       string
		wantPython float64
	}{
		{"B0/B0 逐字", exampleB0, exampleB0, 1.0},
		{"B0/B2 改写", exampleB0, exampleB2, 0.6822},
		{"B0/B3 互补", exampleB0, exampleB3, 0.7009},
		{"B2/B3", exampleB2, exampleB3, 0.4579},
	}
	for _, c := range cases {
		got := dedup.Overlap(c.a, c.b)
		if math.Abs(got-c.wantPython) > 5e-4 {
			t.Errorf("%s: Go=%.4f 与 Python 报告值 %.4f 不一致", c.name, got, c.wantPython)
		}
	}
	if n := len([]rune(exampleB0)); n != 120 {
		t.Errorf("示例 B0 应为 120 字符，实为 %d", n)
	}
	if n := len([]rune(exampleB2)); n != 120 {
		t.Errorf("示例 B2 应为 120 字符，实为 %d", n)
	}
	if n := len([]rune(exampleB3)); n != 120 {
		t.Errorf("示例 B3 应为 120 字符，实为 %d", n)
	}
}

// TestDemoThresholdDecisions 验证示例场景在关键阈值下的聚类方向。
func TestDemoThresholdDecisions(t *testing.T) {
	bs := exampleBlocks()
	hits := toHits(bs)

	// τ=0.9：只有逐字三连成簇；改写 R4(0.682) 漏网，互补 R5(0.701) 安全保留。
	kept9, removed9, clusters9 := dedup.DedupHits(hits, 0.9)
	if len(clusters9) != 1 || len(clusters9[0].Members) != 3 {
		t.Fatalf("τ=0.9 应只有一个三连同文簇：%+v", clusters9)
	}
	if len(kept9) != 3 || len(removed9) != 2 {
		t.Fatalf("τ=0.9 应保留 3 条（代表+改写+互补）移除 2 条拷贝：kept=%d removed=%d",
			len(kept9), len(removed9))
	}

	// τ=0.6：B0 与改写(0.682)、互补(0.701) 都连边，五块被并成一个簇（过度合并）。
	kept6, _, clusters6 := dedup.DedupHits(hits, 0.6)
	if len(clusters6) != 1 || len(clusters6[0].Members) != 5 {
		t.Fatalf("τ=0.6 应把五块全部并入一个簇（低阈值误删互补）：%+v", clusters6)
	}
	if len(kept6) != 1 {
		t.Fatalf("τ=0.6 最终应只剩 1 条代表，实为 %d", len(kept6))
	}

	// τ=0 关闭去重。
	kept0, removed0, clusters0 := dedup.DedupHits(hits, 0)
	if len(kept0) != 5 || len(removed0) != 0 || len(clusters0) != 0 {
		t.Fatalf("τ=0 应关闭去重：kept=%d removed=%d clusters=%d", len(kept0), len(removed0), len(clusters0))
	}
}
