package stopword

import "testing"

func TestTableShape(t *testing.T) {
	if len(Words) != 200 {
		t.Fatalf("词表应为 200 词，实为 %d", len(Words))
	}
	if len(Classes) != 8 {
		t.Fatalf("词类/规则数应为 8，实为 %d", len(Classes))
	}
	seen := map[string]bool{}
	counts := ClassCount()
	sum := 0
	for i, n := range counts {
		if n == 0 {
			t.Fatalf("词类 %d 没有词条", i+1)
		}
		sum += n
		c := Classes[i]
		if c.ID != i+1 || c.Name == "" || c.Rule == "" {
			t.Fatalf("词类元数据不完整: %+v", c)
		}
		if i == 7 && !c.Legacy {
			t.Fatal("Class 8 应标记为旧虚词表")
		}
	}
	if sum != 200 {
		t.Fatalf("各类词条数之和=%d，应为 200", sum)
	}
	for _, w := range Words {
		if w.Text == "" || w.Class < 1 || w.Class > 8 {
			t.Fatalf("非法词条: %+v", w)
		}
		if seen[w.Text] {
			t.Fatalf("词条重复: %q", w.Text)
		}
		seen[w.Text] = true
	}
	if len(BaseWords) != counts[7] {
		t.Fatalf("旧虚词表 %d 条与 Class8 计数 %d 不一致", len(BaseWords), counts[7])
	}
	full, base, q := Set(), BaseSet(), QuestionSet()
	if len(full) != 200 || len(base) != len(BaseWords) || len(q) != 200-len(BaseWords) {
		t.Fatalf("集合大小异常 full=%d base=%d q=%d", len(full), len(base), len(q))
	}
	for _, w := range BaseWords {
		if !full[w] {
			t.Fatalf("旧词 %q 不在全表中", w)
		}
	}
}

func TestFilterTerms(t *testing.T) {
	got := FilterTerms([]string{"这个", "功能", "怎么", "用", "啊"}, Set())
	want := map[string]bool{"功能": true, "用": true}
	if len(got) != 2 {
		t.Fatalf("过滤结果应为 [功能 用]，实为 %v", got)
	}
	for _, term := range got {
		if !want[term] {
			t.Fatalf("意外保留词项 %q", term)
		}
	}
}
