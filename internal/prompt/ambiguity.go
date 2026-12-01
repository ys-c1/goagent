package prompt

import (
	"fmt"
	"math/big"
)

// Shape 是矩形表的行列数。
type Shape struct {
	Rows int
	Cols int
}

func (s Shape) String() string { return fmt.Sprintf("%d×%d", s.Rows, s.Cols) }

// DivisorShapes 返回 n 个单元格能组成的全部矩形形状（按行数升序）。
// 行优先平铺后，这些形状的拼接串完全相同。
func DivisorShapes(n int) []Shape {
	if n <= 0 {
		return nil
	}
	var out []Shape
	for r := 1; r <= n; r++ {
		if n%r == 0 {
			out = append(out, Shape{Rows: r, Cols: n / r})
		}
	}
	return out
}

// TableForShape 把 words 按行优先填入 rows×cols 的表。
func TableForShape(words []string, s Shape) (Table, error) {
	if s.Rows <= 0 || s.Cols <= 0 || s.Rows*s.Cols != len(words) {
		return Table{}, fmt.Errorf("形状 %v 无法容纳 %d 个单元格", s, len(words))
	}
	rows := make([][]string, s.Rows)
	for i := 0; i < s.Rows; i++ {
		row := make([]string, s.Cols)
		copy(row, words[i*s.Cols:(i+1)*s.Cols])
		rows[i] = row
	}
	t := Table{Rows: rows}
	if _, _, err := t.Shape(); err != nil {
		return Table{}, err
	}
	return t, nil
}

// AmbiguityProof 记录拼接式序列化的信息损失。
type AmbiguityProof struct {
	Cells      int
	Words      []string
	Flat       string   // 所有形状共享的拼接串
	Shapes     []Shape  // 能产生同一 Flat 的全部矩形形状
	Branchings *big.Int // 3^(Cells-1)：每个间隙的三种归属（格内/列间/行间）
	Witnesses  []Table  // 其中前两个（转置对）
}

// ProveFlatAmbiguity 证明：对互不相同的单 token 单元格，拼接串与形状无关。
// 因此只读拼接串无法区分任何一种形状，也无法区分转置。
func ProveFlatAmbiguity(words []string) (AmbiguityProof, error) {
	if len(words) < 2 {
		return AmbiguityProof{}, fmt.Errorf("至少需要 2 个单元格")
	}
	seen := map[string]bool{}
	for _, w := range words {
		if w == "" {
			return AmbiguityProof{}, fmt.Errorf("单元格为空")
		}
		if seen[w] {
			return AmbiguityProof{}, fmt.Errorf("单元格重复：%q", w)
		}
		seen[w] = true
	}
	p := AmbiguityProof{Cells: len(words), Words: append([]string(nil), words...)}
	p.Shapes = DivisorShapes(len(words))
	base, err := TableForShape(words, p.Shapes[0])
	if err != nil {
		return AmbiguityProof{}, err
	}
	p.Flat, err = base.Serialize(SchemeFlat)
	if err != nil {
		return AmbiguityProof{}, err
	}
	for _, s := range p.Shapes {
		t, err := TableForShape(words, s)
		if err != nil {
			return AmbiguityProof{}, err
		}
		got, err := t.Serialize(SchemeFlat)
		if err != nil {
			return AmbiguityProof{}, err
		}
		if got != p.Flat {
			return AmbiguityProof{}, fmt.Errorf("内部错误：%v 拼接串不同", s)
		}
		p.Witnesses = append(p.Witnesses, t)
	}
	branch := big.NewInt(1)
	three := big.NewInt(3)
	for i := 0; i < len(words)-1; i++ {
		branch.Mul(branch, three)
	}
	p.Branchings = branch
	return p, nil
}

// SharedFlat 判断两张不同形状的表是否具有逐字节相同的拼接串。
func SharedFlat(a, b Table) (bool, error) {
	ra, _, err := a.Shape()
	if err != nil {
		return false, err
	}
	rb, _, err := b.Shape()
	if err != nil {
		return false, err
	}
	if ra == rb && len(a.Rows[0]) == len(b.Rows[0]) {
		return false, nil
	}
	fa, err := a.Serialize(SchemeFlat)
	if err != nil {
		return false, err
	}
	fb, err := b.Serialize(SchemeFlat)
	if err != nil {
		return false, err
	}
	return fa == fb, nil
}
