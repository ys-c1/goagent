package enumval

import (
	"testing"
)

func runDefault(t *testing.T) ([]Field, []Stats) {
	t.Helper()
	schema := Schema()
	return schema, Run(schema, DefaultGroups(), 2000, 42)
}

// 命题四：必须先校验的字段集合 = 全部闭集字段，集合大小 = 闭集字段数。
func TestMustValidateSetEqualsClosedSet(t *testing.T) {
	schema := Schema()
	mv := MustValidate(schema)
	if len(mv) != ClosedCount(schema) {
		t.Fatalf("|MustValidate|=%d != 闭集字段数=%d", len(mv), ClosedCount(schema))
	}
	if len(mv) != 5 {
		t.Fatalf("示例 schema 应有 5 个闭集字段，得到 %d", len(mv))
	}
	seen := map[string]bool{}
	for _, name := range mv {
		seen[name] = true
	}
	for _, f := range schema {
		if f.Closed() != seen[f.Name] {
			t.Fatalf("字段 %s 的闭集性与是否入选不一致", f.Name)
		}
	}
}

// 命题一：不校验时每档开放度都出现越界（必然发生），且越界率随开放度单调上升。
func TestOOBInevitableAndMonotonic(t *testing.T) {
	schema, stats := runDefault(t)
	var ps, rates []float64
	prev := -1.0
	for _, st := range stats {
		if st.OOBValues == 0 {
			t.Fatalf("%s 未出现越界，与“必然发生”矛盾", st.Group.Name)
		}
		if p := Inevitable(st.Group.POOB, st.N*ClosedCount(schema)); p < 0.9999 {
			t.Fatalf("%s 理论越界概率应≈1，得到 %.4f", st.Group.Name, p)
		}
		r := st.OOBRate(schema)
		if r <= prev {
			t.Fatalf("越界率未随开放度单调上升：%s rate=%.4f <= %.4f", st.Group.Name, r, prev)
		}
		prev = r
		ps = append(ps, st.Group.POOB)
		rates = append(rates, r)
	}
	if r := Pearson(ps, rates); r < 0.99 {
		t.Fatalf("开放度与越界率相关性不足：r=%.4f", r)
	}
}

// 命题一核对：解析侧越界数与写库失败日志条数必须一致（不校验时一一对应）。
func TestWriteLogMatchesOOB(t *testing.T) {
	_, stats := runDefault(t)
	for _, st := range stats {
		if st.OOBValues != st.FailEntries {
			t.Fatalf("%s 解析侧越界 %d != 写库失败日志 %d", st.Group.Name, st.OOBValues, st.FailEntries)
		}
		sum := 0
		for _, c := range st.FieldFails {
			sum += c
		}
		if sum != st.FailEntries {
			t.Fatalf("%s 分字段失败数 %d != 日志总数 %d", st.Group.Name, sum, st.FailEntries)
		}
	}
}

// 命题二：严格校验挡住全部脏值（通过的记录写库零失败，由 Run 内 panic 保证），
// 但把本可全部映射正确的记录整条误杀。
func TestStrictBlocksButDiscardsSalvageable(t *testing.T) {
	_, stats := runDefault(t)
	for _, st := range stats {
		if st.StrictRejected == 0 {
			t.Fatalf("%s 严格校验应拒绝记录", st.Group.Name)
		}
		if st.StrictSalvageableLost == 0 {
			t.Fatalf("%s 应存在被误杀的可挽救记录", st.Group.Name)
		}
		if st.StrictSalvageableLost >= st.StrictRejected {
			t.Fatalf("%s 误杀数 %d 不应 >= 拒绝数 %d", st.Group.Name, st.StrictSalvageableLost, st.StrictRejected)
		}
	}
}

// 命题三：宽松映射既救回一部分，也把歧义值映成错误状态并静默落库。
func TestLenientRescuesButMismaps(t *testing.T) {
	_, stats := runDefault(t)
	for _, st := range stats {
		if st.LenientRescuedRows == 0 {
			t.Fatalf("%s 宽松映射应救回记录", st.Group.Name)
		}
		if st.LenientMismapped == 0 || st.LenientDirtyRows == 0 {
			t.Fatalf("%s 应存在映错值与静默污染行", st.Group.Name)
		}
		if st.LenientRejectedRows == 0 {
			t.Fatalf("%s 应存在不可映射仍被拒绝的行", st.Group.Name)
		}
	}
}
