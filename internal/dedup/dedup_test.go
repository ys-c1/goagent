package dedup

import (
	"encoding/json"
	"os"
	"testing"

	"goagent/internal/model"
)

func TestOverlapIdentical(t *testing.T) {
	s := "本月结算单金额为壹万贰仟元，已于到账日完成扣款。"
	if got := Overlap(s, s); got != 1.0 {
		t.Fatalf("完全相同块重叠率应为 1，实为 %.4f", got)
	}
}

func TestOverlapHandComputed(t *testing.T) {
	// A 的二元组：结算/算周/周期/期为/为自/自然/然月（7）
	// B 的二元组：结算/算周/周期/期按/按自/自然/然月（7）
	// 公共多重集 5 个 => Dice = 2*5/(7+7) = 10/14 ≈ 0.7142857
	a := "结算周期为自然月"
	b := "结算周期按自然月"
	got := Overlap(a, b)
	want := 10.0 / 14.0
	if abs(got-want) > 1e-9 {
		t.Fatalf("重叠率应为 %.6f，实为 %.6f", want, got)
	}
}

func TestOverlapPunctuationNormalized(t *testing.T) {
	// 仅标点/空白/大小写不同，归一化后二元组一致 => 1。
	a := "Settlement: 120 chars, 结算单（甲）。"
	b := "settlement 120 chars 结算单甲"
	if got := Overlap(a, b); got != 1.0 {
		t.Fatalf("标点空白归一化后应判为完全重叠，实为 %.4f", got)
	}
}

func TestOverlapDisjoint(t *testing.T) {
	if got := Overlap("甲乙丙丁", "戊己庚辛"); got != 0 {
		t.Fatalf("无公共二元组应为 0，实为 %.4f", got)
	}
	if got := Overlap("", "非空"); got != 0 {
		t.Fatalf("空块对非空块应为 0，实为 %.4f", got)
	}
	if got := Overlap("", ""); got != 1 {
		t.Fatalf("两空块应视为相同，实为 %.4f", got)
	}
}

func TestGroupsThreshold(t *testing.T) {
	texts := []string{
		"本月结算周期为十一月一日至十一月三十日，账单金额合计壹万贰仟元。",     // 0 基准
		"本月结算周期为十一月一日至十一月三十日，账单金额合计壹万贰仟元。",     // 1 逐字重复
		"本结算周期自十一月一日起至十一月三十日止，账单应付金额合计壹万贰仟元整。", // 2 改写，高重叠
		"上月结算周期为十月一日至十月三十一日，账单金额合计玖仟捌佰元。",      // 3 同模板不同数值（互补）
		"退款申请需在七个工作日内提交，逾期平台有权不予受理。",           // 4 另一主题
	}
	g9 := Groups(texts, 0.9)
	// 0、1 必须同簇；改写块 2 与互补块 3 在 0.9 下都不应并入。
	if !sameGroup(g9, 0, 1) {
		t.Fatalf("τ=0.9 时逐字重复应同簇：%+v", g9)
	}
	if sameGroup(g9, 0, 2) {
		t.Fatalf("τ=0.9 时高改写不应并入：%+v", g9)
	}
	if sameGroup(g9, 0, 3) {
		t.Fatalf("τ=0.9 时互补内容不应并入：%+v", g9)
	}
	g6 := Groups(texts, 0.6)
	// τ=0.6 下改写块 2 应被并入（该例改写重叠高于 0.6）。
	if !sameGroup(g6, 0, 2) {
		t.Fatalf("τ=0.6 时改写重复应被合并：%+v", g6)
	}
	// 并查集连通性：若 2 与 0 连边、3 与 2 也连边才会误并；
	// 这里断言 3 是否被误并取决于实测重叠，打印供人工核对。
	t.Logf("overlap(0,2)=%.4f overlap(0,3)=%.4f overlap(2,3)=%.4f",
		Overlap(texts[0], texts[2]), Overlap(texts[0], texts[3]), Overlap(texts[2], texts[3]))
}

func TestDedupHitsKeepsBestOrdered(t *testing.T) {
	mk := func(id, text string) model.Hit {
		return model.Hit{Chunk: model.Chunk{ID: id, Text: text}}
	}
	hits := []model.Hit{
		mk("a#0", "同一段结算说明：本月账单已出，请核对金额后于十五日前付款。"),
		mk("a#1", "同一段结算说明：本月账单已出，请核对金额后于十五日前付款。"),
		mk("a#2", "同一段结算说明：本月账单已出，请核对金额后于十五日前付款。"),
		mk("b#0", "退款规则：七个工作日内审核，原路退回支付账户。"),
	}
	kept, removed, clusters := DedupHits(hits, 0.9)
	if len(kept) != 2 || len(removed) != 2 {
		t.Fatalf("应保留 2 条移除 2 条，实为 kept=%d removed=%d", len(kept), len(removed))
	}
	if kept[0].Chunk.ID != "a#0" || kept[1].Chunk.ID != "b#0" {
		t.Fatalf("代表应取排序最靠前的块：%s %s", kept[0].Chunk.ID, kept[1].Chunk.ID)
	}
	if len(clusters) != 1 || len(clusters[0].Members) != 3 || clusters[0].Representative != 0 {
		t.Fatalf("应有一个 3 成员簇且代表为 0：%+v", clusters)
	}
	// threshold=0 关闭去重。
	kept0, removed0, clusters0 := DedupHits(hits, 0)
	if len(kept0) != 4 || len(removed0) != 0 || len(clusters0) != 0 {
		t.Fatalf("τ=0 应关闭去重：kept=%d removed=%d clusters=%d", len(kept0), len(removed0), len(clusters0))
	}
}

// TestOverlapCrossCheckPython 读取 Python 实验产出的 testdata/overlap_cases.json，
// 逐对核对 Go 实现与分析脚本的重叠率完全一致（同一指标的双实现互验）。
func TestOverlapCrossCheckPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/overlap_cases.json")
	if err != nil {
		t.Skipf("跳过跨语言互验（未生成 testdata/overlap_cases.json）：%v", err)
	}
	var cases []struct {
		A  string  `json:"a"`
		B  string  `json:"b"`
		Ov float64 `json:"ov"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("解析 overlap_cases.json 失败：%v", err)
	}
	if len(cases) == 0 {
		t.Fatal("overlap_cases.json 为空")
	}
	for _, c := range cases {
		got := Overlap(c.A, c.B)
		if abs(got-c.Ov) > 1e-9 {
			t.Errorf("重叠率不一致：a=%q b=%q go=%.12f py=%.12f", truncate(c.A), truncate(c.B), got, c.Ov)
		}
	}
	t.Logf("跨语言互验通过：%d 对", len(cases))
}

func sameGroup(groups [][]int, i, j int) bool {
	for _, g := range groups {
		hasI, hasJ := false, false
		for _, x := range g {
			if x == i {
				hasI = true
			}
			if x == j {
				hasJ = true
			}
		}
		if hasI && hasJ {
			return true
		}
	}
	return false
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

func truncate(s string) string {
	r := []rune(s)
	if len(r) > 24 {
		return string(r[:24]) + "…"
	}
	return s
}
