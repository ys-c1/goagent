package prompt

import (
	"fmt"
	"math/big"
	"testing"
)

func TestFlatAmbiguityAcrossTranspose(t *testing.T) {
	words := []string{"计费", "租户", "限流", "超限", "重试", "幂等"}
	p, err := ProveFlatAmbiguity(words)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Shapes) != 4 { // 1×6 2×3 3×2 6×1
		t.Fatalf("6 个单元格应有 4 种矩形形状，实为 %d", len(p.Shapes))
	}
	want := big.NewInt(243) // 3^5
	if p.Branchings.Cmp(want) != 0 {
		t.Fatalf("间隙归属数应为 %v，实为 %v", want, p.Branchings)
	}
	rows3 := Table{Rows: [][]string{words[0:2], words[2:4], words[4:6]}}
	rows2 := Table{Rows: [][]string{words[0:3], words[3:6]}}
	same, err := SharedFlat(rows3, rows2)
	if err != nil {
		t.Fatal(err)
	}
	if !same {
		t.Fatal("3×2 与 2×3 的拼接串应完全相同")
	}
}

func TestFlatAmbiguityLargeShapes(t *testing.T) {
	words := make([]string, 50)
	for i := range words {
		words[i] = fmt.Sprintf("词%02d", i)
	}
	p, err := ProveFlatAmbiguity(words)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Shapes) != 6 {
		t.Fatalf("50 个单元格应有 6 种矩形形状，实为 %d", len(p.Shapes))
	}
	tenByFive := Table{Rows: make([][]string, 10)}
	for i := range tenByFive.Rows {
		tenByFive.Rows[i] = words[i*5 : (i+1)*5]
	}
	fiveByTen := Table{Rows: make([][]string, 5)}
	for i := range fiveByTen.Rows {
		fiveByTen.Rows[i] = words[i*10 : (i+1)*10]
	}
	same, err := SharedFlat(tenByFive, fiveByTen)
	if err != nil {
		t.Fatal(err)
	}
	if !same {
		t.Fatal("10×5 与 5×10 的拼接串应完全相同")
	}
}

func TestBoundarySchemeDisambiguatesTranspose(t *testing.T) {
	words := []string{"计费", "租户", "限流", "超限", "重试", "幂等"}
	a, _ := TableForShape(words, Shape{Rows: 3, Cols: 2})
	b, _ := TableForShape(words, Shape{Rows: 2, Cols: 3})
	for _, s := range BoundarySchemes {
		sa, _ := a.Serialize(s)
		sb, _ := b.Serialize(s)
		if sa == sb {
			t.Errorf("%s 未能区分转置：%q", s, sa)
		}
	}
}

func TestProveRejectsDuplicateWords(t *testing.T) {
	if _, err := ProveFlatAmbiguity([]string{"a", "a"}); err == nil {
		t.Fatal("重复单元格应报错")
	}
}
