package cite

import "testing"

func TestMovedCountEqualsCitationErrors(t *testing.T) {
	cites := AllCites(len(Sample))
	if len(cites) != 8 {
		t.Fatalf("示例块应为 8 个，实为 %d", len(cites))
	}
	for _, g := range Groups {
		r := Evaluate(g, cites)
		if len(r.Moved) != 3 {
			t.Errorf("%s：应移动 3 块，实为 %v", g.Name, r.Moved)
		}
		// 引用覆盖全部块时，按编号直查的错引集合恰是被移动的块。
		if len(r.Naive) != len(r.Moved) {
			t.Errorf("%s：直查错引 %d 条，移动 %d 块", g.Name, len(r.Naive), len(r.Moved))
		}
		for i, b := range r.Naive {
			if b != r.MovedNos[i] {
				t.Errorf("%s：直查错引集合 %v 与移动集合 %v 不一致", g.Name, r.Naive, r.MovedNos)
				break
			}
		}
		// 渲染前一次性建映射，回查必须全对。
		if len(r.OneShot) != 0 {
			t.Errorf("%s：一次性映射仍有错引 %v", g.Name, r.OneShot)
		}
	}
}

func TestPerItemRebuildDriftBounds(t *testing.T) {
	// 一次性重建全对；本四组都是单个三循环，逐条重建的错引条数 = 位移跨度 − 3。
	want := map[string]int{
		"A 相邻三块循环": 0, // 跨度 1..3
		"B 首位三块置换": 1, // 跨度 1..4
		"C 中段三块置换": 3, // 跨度 1..6
		"D 两端三块置换": 5, // 跨度 1..8
	}
	cites := AllCites(len(Sample))
	for _, g := range Groups {
		r := Evaluate(g, cites)
		if got := len(r.PerItem); got != want[g.Name] {
			t.Errorf("%s：逐条重建错引 %d 条，期望 %d：%v", g.Name, got, want[g.Name], r.PerItem)
		}
		if r.Deviation != want[g.Name] {
			t.Errorf("%s：偏差 %+d，期望 %+d", g.Name, r.Deviation, want[g.Name])
		}
		// 逐条重建的二次错位只能落在“被移动块的最小、最大位置之间、且自身未移动”的块上。
		lo, hi := len(Sample), 1
		for no := range r.Moved {
			if no < lo {
				lo = no
			}
			if no > hi {
				hi = no
			}
		}
		for _, no := range r.PerItem {
			if _, moved := r.Moved[no]; moved {
				t.Errorf("%s：逐条重建把被移动块 %d 也算错了", g.Name, no)
			}
			if no < lo || no > hi {
				t.Errorf("%s：二次错位块 %d 落在跨度 [%d,%d] 之外", g.Name, no, lo, hi)
			}
		}
	}
}

func TestManualReview(t *testing.T) {
	cites := AllCites(len(Sample))
	for _, g := range Groups {
		r := Evaluate(g, cites)
		if r.Review.Cite != r.Naive[0] {
			t.Fatalf("%s：复核对象应为首条错引 %d", g.Name, r.Naive[0])
		}
		if r.Review.Got != r.Review.Cite && r.Review.Shift == 0 {
			t.Fatalf("%s：块 %d 错引但位移为 0", g.Name, r.Review.Cite)
		}
		if r.Review.GotTxt != Sample[r.Review.Got-1] || r.Review.WantTxt != Sample[r.Review.Want-1] {
			t.Fatalf("%s：复核原文与块号不符", g.Name)
		}
		if r.Review.Got == r.Review.Cite {
			t.Fatalf("%s：复核未取到错误块", g.Name)
		}
	}
}

func TestOneShotMapIsBijection(t *testing.T) {
	for _, g := range Groups {
		m := Build(Display(g.Order))
		seen := map[int]bool{}
		for no := 1; no <= len(Sample); no++ {
			p, ok := m.Position(no)
			if !ok {
				t.Fatalf("%s：块 %d 缺映射", g.Name, no)
			}
			if seen[p] {
				t.Fatalf("%s：位置 %d 被多个块占用", g.Name, p)
			}
			seen[p] = true
			ref, ok := m.Ref(no)
			if !ok || ref.No != no || ref.Text != Sample[no-1] {
				t.Fatalf("%s：块 %d 回查错误 %+v", g.Name, no, ref)
			}
		}
		if len(seen) != len(Sample) {
			t.Fatalf("%s：映射覆盖 %d 块", g.Name, len(seen))
		}
	}
}

func TestIncrementalDiffersFromOneShot(t *testing.T) {
	// 至少要有一组能展示逐条重建的二次错位。
	drifted := false
	for _, g := range Groups {
		display := Display(g.Order)
		one := Build(display)
		inc := Incremental(display)
		for no := 1; no <= len(Sample); no++ {
			if inc[no] != one.MovedPosition(no) {
				drifted = true
			}
		}
	}
	if !drifted {
		t.Fatal("四组都未展示出逐条重建的二次错位，实验无效")
	}
}
