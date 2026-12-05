package numeric

import "testing"

func TestReconcileOpeningExample(t *testing.T) {
	full := "增长两成。\n\n| 指标 | 增长 |\n| --- | --- |\n| 值 | 18% |\n"
	r := Reconcile(full, DefaultFields())
	if len(r.Before.Conflicts) != 1 {
		t.Fatalf("核对前应有 1 条分叉：%d", len(r.Before.Conflicts))
	}
	if len(r.After.Conflicts) != 0 {
		t.Fatalf("核对后应无分叉：%+v", r.After.Conflicts)
	}
	if r.Replaced != 1 {
		t.Fatalf("应改写 1 个单元格：%d", r.Replaced)
	}
	if want := "| 值 | 20% |"; !contains(r.Text, want) {
		t.Fatalf("改写结果错：%q", r.Text)
	}
	if contains(r.Text, "18%") {
		t.Fatalf("旧值应被替换：%q", r.Text)
	}
}

func TestReconcileNoOpWhenConsistent(t *testing.T) {
	full := "增长 0.18。\n\n| 指标 | 增长 |\n| --- | --- |\n| 值 | 百分之十八 |\n"
	r := Reconcile(full, DefaultFields())
	if r.Replaced != 0 || r.Text != full {
		t.Fatalf("一致的回答不应改动：replaced=%d", r.Replaced)
	}
}

func TestReconcileKeepsOtherCells(t *testing.T) {
	full := "增长 3%，份额 15%。\n\n| 指标 | 增长 | 份额 |\n| --- | --- | --- |\n| 值 | 3% | 15% |\n"
	r := Reconcile(full, DefaultFields())
	if r.Replaced != 0 {
		t.Fatalf("全一致不应改写：%d", r.Replaced)
	}
	if r.Text != full {
		t.Fatal("文本应原样返回")
	}
}

func TestReconcileMultiOccurrence(t *testing.T) {
	// 一份表格里同一字段有多次出现，其中一格漂移，只改这一格。
	full := "增长率为 3%。增长率为 3%。\n\n" +
		"| 项目 | 增长 |\n| --- | --- |\n" +
		"| 第一次 | 3% |\n| 第二次 | 15% |\n"
	r := Reconcile(full, DefaultFields())
	if r.Replaced != 1 {
		t.Fatalf("应只改写 1 格：%d", r.Replaced)
	}
	if contains(r.Text, "15%") {
		t.Fatalf("漂移值应被清除：%q", r.Text)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
