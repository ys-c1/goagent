package main

import (
	"strings"
	"testing"

	"goagent/internal/evalaudit"
)

func TestReportContainsRequiredSections(t *testing.T) {
	md := Render()
	for _, want := range []string{
		"评测集错标审计报告",
		"偏移与错标率成正比",
		"小样本放大",
		"四组并列",
		"复核成本随样本量线性上升",
		"噪声过滤条件集合",
		"偏移超两点",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("报告缺少章节：%s", want)
		}
	}
}

func TestReportTablesRender(t *testing.T) {
	md := Render()
	if strings.Contains(md, "---|") && !strings.Contains(md, "|---") {
		t.Fatal("表格分隔行缺少换行")
	}
	if strings.Contains(md, "!）") || strings.Contains(md, "%!") {
		t.Fatal("出现未转义的格式动词")
	}
	// 每行表格应以 | 开头结尾。
	for _, ln := range strings.Split(md, "\n") {
		if strings.HasPrefix(ln, "|") && !strings.HasSuffix(ln, "|") {
			t.Fatalf("表格行列数不齐：%q", ln)
		}
	}
}

func TestReportIncludesFourGroupsAndBothSizes(t *testing.T) {
	md := Render()
	for _, cell := range []string{"| 200 | 1% |", "| 200 | 5% |", "| 5000 | 1% |", "| 5000 | 5% |"} {
		if !strings.Contains(md, cell) {
			t.Fatalf("报告缺少组合行：%s", cell)
		}
	}
}

func TestFlaggedRowsShowDifference(t *testing.T) {
	rows := flagRows()
	if len(rows) == 0 {
		t.Fatal("应有超阈值行")
	}
	for _, r := range rows {
		if r[5] == "" || r[5] == "0.00" {
			t.Fatalf("超阈值行应给出非零差值：%v", r)
		}
	}
	// p=1% 的期望偏移不应超阈值，只有观测上界可超。
	if strings.Contains(strings.Join(rows[0], ""), "| 200 | 1% | 期望 |") {
		t.Fatalf("p=1%% 期望偏移不应标记为超阈值：%v", rows[0])
	}
}

func TestFlagRowsUseSignals(t *testing.T) {
	if evalaudit.ConditionCount() != len(evalaudit.Signals) {
		t.Fatal("条件数与信号数不一致")
	}
	rows := flagRows()
	for _, r := range rows {
		if len(r) != 9 {
			t.Fatalf("超阈值行应有 9 列，实为 %d：%v", len(r), r)
		}
	}
}
