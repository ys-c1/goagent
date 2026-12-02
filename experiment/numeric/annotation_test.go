package numeric

import (
	"encoding/csv"
	"os"
	"strconv"
	"testing"
)

// TestManualAnnotationAgreement 把人工独立推导的 27 边界用例 × 3 条件 = 81 个标签
// （artifacts/numeric/annotation_manual.tsv）与谓词机械生成的金标逐条比对。
// 人工标签不是从代码抄录：先按真值手算再落盘；任何不一致都意味着金标逻辑或
// 人工判定之一出错，测试失败即触发复核。
func TestManualAnnotationAgreement(t *testing.T) {
	f, err := os.Open("../../artifacts/numeric/annotation_manual.tsv")
	if err != nil {
		t.Skipf("人工标注文件不存在，跳过交叉校验: %v", err)
	}
	defer f.Close()

	prods := map[string]Product{}
	for _, p := range edgeCases() {
		prods[p.ID] = p
	}
	conds := map[string]Condition{}
	for _, c := range Conditions() {
		conds[c.ID] = c
	}

	r := csv.NewReader(f)
	r.Comma = '\t'
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatalf("读取人工标注: %v", err)
	}
	if len(rows) <= 1 {
		t.Fatal("人工标注为空")
	}
	checked := 0
	for i, row := range rows[1:] {
		if len(row) < 3 {
			t.Fatalf("第 %d 行列数不足: %v", i+2, row)
		}
		pid, cid, labelStr := row[0], row[1], row[2]
		p, ok := prods[pid]
		if !ok {
			t.Errorf("行 %d: 未知商品 %s", i+2, pid)
			continue
		}
		cond, ok := conds[cid]
		if !ok {
			t.Errorf("行 %d: 未知条件 %s", i+2, cid)
			continue
		}
		human, err := strconv.Atoi(labelStr)
		if err != nil || (human != 0 && human != 1) {
			t.Errorf("行 %d: 非法人工标签 %q", i+2, labelStr)
			continue
		}
		machine := 0
		if cond.Pred.Eval(p) {
			machine = 1
		}
		if machine != human {
			t.Errorf("%s × %s: 人工=%d 机器=%d（reason: %s）",
				pid, cid, human, machine, row[3])
		}
		checked++
	}
	if checked != 27*3 {
		t.Fatalf("人工标注覆盖 %d 条，预期 %d", checked, 27*3)
	}
	t.Logf("人工/机器金标一致：%d 条全部通过", checked)
}
