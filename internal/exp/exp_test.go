package exp

import (
	"testing"

	"goagent/internal/intent"
)

func runFixture(t *testing.T) *Result {
	t.Helper()
	r := Run(20261206)
	if r.DocCount != 80 || r.ChunkCount != 320 || r.QueryCount != 240 {
		t.Fatalf("规模不符 docs=%d chunks=%d queries=%d", r.DocCount, r.ChunkCount, r.QueryCount)
	}
	return r
}

// TestSwingRisesWithHomogeneity 论点一：不问意图时召回在类型间摇摆，且摇摆率随同质度上升。
func TestSwingRisesWithHomogeneity(t *testing.T) {
	r := runFixture(t)
	if len(r.Tiers) != 5 {
		t.Fatalf("应 5 个档，实为 %d", len(r.Tiers))
	}
	for i := 1; i < len(r.Tiers); i++ {
		if r.Tiers[i].EmpiricalHomog <= r.Tiers[i-1].EmpiricalHomog {
			t.Errorf("实测同质度应单调上升：%.3f -> %.3f",
				r.Tiers[i-1].EmpiricalHomog, r.Tiers[i].EmpiricalHomog)
		}
		if r.Tiers[i].Top1SwingRate < r.Tiers[i-1].Top1SwingRate {
			t.Errorf("top1 摇摆率应随同质度不降：%.3f -> %.3f",
				r.Tiers[i-1].Top1SwingRate, r.Tiers[i].Top1SwingRate)
		}
	}
	if r.Tiers[0].Top1SwingRate >= r.Tiers[4].Top1SwingRate {
		t.Fatalf("最高档摇摆率应显著高于最低档：%.3f vs %.3f",
			r.Tiers[4].Top1SwingRate, r.Tiers[0].Top1SwingRate)
	}
	// 同质度与摇摆率强正相关。
	if r.HomogSwingPearson < 0.8 {
		t.Fatalf("Pearson 相关应 >=0.8，实为 %.3f", r.HomogSwingPearson)
	}
	if r.HomogSwingSpearman < 0.9 {
		t.Fatalf("Spearman 相关应 >=0.9，实为 %.3f", r.HomogSwingSpearman)
	}
	t.Logf("摇摆率 %.3f→%.3f，Pearson=%.3f Spearman=%.3f",
		r.Tiers[0].Top1SwingRate, r.Tiers[4].Top1SwingRate,
		r.HomogSwingPearson, r.HomogSwingSpearman)
}

// TestIntentFilterHitsSteps 论点二：分类正确（oracle）时，意图过滤稳定命中正确类型，与同质度无关。
func TestIntentFilterHitsSteps(t *testing.T) {
	r := runFixture(t)
	for _, st := range r.Tiers {
		if st.OracleStepHitRate != 1.0 {
			t.Fatalf("档 %d oracle 意图过滤命中率应=1.0，实为 %.3f", st.Tier, st.OracleStepHitRate)
		}
	}
}

// TestCascade 论点三：先分类则分类错就全错——端到端命中率随分类准确率线性崩塌。
func TestCascade(t *testing.T) {
	r := runFixture(t)
	if len(r.NoisyCurve) != 5 {
		t.Fatalf("噪声扫描应有 5 个点，实为 %d", len(r.NoisyCurve))
	}
	for _, p := range r.NoisyCurve {
		if abs(p.EndToEndHitRate-p.ClassifierAcc) > 0.02 {
			t.Fatalf("误分率 %.2f：端到端命中 %.3f 应≈分类准确率 %.3f（错分类则全错）",
				p.ErrRate, p.EndToEndHitRate, p.ClassifierAcc)
		}
	}
	first, last := r.NoisyCurve[0], r.NoisyCurve[len(r.NoisyCurve)-1]
	if first.EndToEndHitRate <= 0.99 || last.EndToEndHitRate >= 0.01 {
		t.Fatalf("级联端点错误：完美分类 %.3f，全错分类 %.3f", first.EndToEndHitRate, last.EndToEndHitRate)
	}
}

// TestWrongRowsContainTypeFieldDeviation 论点四：错召表含类型、误触发字段、占比偏差。
func TestWrongRowsContainTypeFieldDeviation(t *testing.T) {
	r := runFixture(t)
	if len(r.WrongRows) == 0 {
		t.Fatal("应有错召记录")
	}
	seenGold := map[string]bool{}
	for _, row := range r.WrongRows {
		if row.GoldType == row.RetrievedType {
			t.Fatalf("错召行的金标准与召回类型不应相同：%+v", row)
		}
		if row.FiredField == "" || row.Count <= 0 {
			t.Fatalf("错召行缺字段或计数：%+v", row)
		}
		// 占比必须在 (0,1]，偏差相对 25% 先验。
		if row.ShareOfWrong <= 0 || row.ShareOfWrong > 1.0001 {
			t.Fatalf("占比越界：%+v", row)
		}
		wantDev := (row.ShareOfWrong - UniformShare) * 100
		if abs(wantDev-row.DeviationPP) > 0.01 {
			t.Fatalf("占比偏差计算错误：%+v 应≈%.2f", row, wantDev)
		}
		seenGold[row.GoldType] = true
	}
	if len(seenGold) != intent.Count {
		t.Fatalf("四类问题都应出现错召，实际覆盖 %d 类：%v", len(seenGold), seenGold)
	}
}

// TestAnnotationAudit 人工标注抽查：样本量、字段完整性与三态自证率。
func TestAnnotationAudit(t *testing.T) {
	r := runFixture(t)
	if r.AnnotTotal != AnnotSampleN {
		t.Fatalf("应抽查 %d 条，实为 %d", AnnotSampleN, r.AnnotTotal)
	}
	if r.AnnotGTRate != 1.0 {
		t.Fatalf("金标准标签核对应 100%% 一致，实为 %.3f", r.AnnotGTRate)
	}
	if r.AnnotSelfRate <= 0 || r.AnnotSelfRate >= 1.0 {
		t.Fatalf("自证率应落在 (0,1)，体现部分块类型信号被稀释，实为 %.3f", r.AnnotSelfRate)
	}
	for _, a := range r.Annotations {
		if a.Query == "" || a.FiredField == "" || a.ChunkID == "" || a.GoldType == a.RetrievedType {
			t.Fatalf("标注记录字段不完整或类型未错：%+v", a)
		}
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
