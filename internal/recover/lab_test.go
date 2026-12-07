package recover

import (
	"encoding/json"
	"testing"
)

func smallLabConfig() LabConfig {
	cfg := DefaultLabConfig()
	cfg.Trials = 600
	cfg.Seed = 20261208
	return cfg
}

func TestLabPairwiseInvariants(t *testing.T) {
	res := NewEngine(smallLabConfig()).Run()

	if !res.Proof.UniqueSafeCut || res.Proof.Violations != 0 {
		t.Fatalf("边界唯一性证明失败：%+v", res.Proof)
	}
	if len(res.Variants) != 3 {
		t.Fatalf("应有三版报告，实得 %d", len(res.Variants))
	}
	keep := reportByID(res, VariantKeep)
	grow := reportByID(res, VariantGrowing)
	fixed := reportByID(res, VariantFixed)
	if keep == nil || grow == nil || fixed == nil {
		t.Fatal("缺少版本报告")
	}

	// 不回滚版：绝大多数随机切点留下残尾；中断处理后界面通常不在边界。
	if keep.ResidueEventRate < 0.90 {
		t.Fatalf("不回滚版残尾事件率应 >90%%，实得 %.3f", keep.ResidueEventRate)
	}
	if keep.PostStateBoundary > 0.08 {
		t.Fatalf("不回滚版保留残句，边界收尾率应接近干净切点率，实得 %.3f", keep.PostStateBoundary)
	}

	// 增长锚点版：中断后 100% 边界收尾；移除量恰为残尾量；
	// 重试零已提交内容重放、零重复播报。
	if grow.PostStateBoundary != 1.0 {
		t.Fatalf("回滚版边界收尾率必须为 100%%，实得 %.3f", grow.PostStateBoundary)
	}
	if grow.DuplicateReplayRate != 0 {
		t.Fatalf("增长锚点不应重放已提交内容，重复重放率=%.3f", grow.DuplicateReplayRate)
	}
	if grow.ReplayedCommitted.Mean != 0 {
		t.Fatalf("增长锚点重放已提交字数均值应为 0，实得 %.2f", grow.ReplayedCommitted.Mean)
	}
	if abs(grow.RemovedRunes.Mean-grow.ResidueRunes.Mean) > 0.01 {
		t.Fatalf("增长锚点回滚移除量应等于残尾量：removed=%.2f residue=%.2f",
			grow.RemovedRunes.Mean, grow.ResidueRunes.Mean)
	}
	if grow.OverRollbackRunes.Mean != 0 {
		t.Fatalf("增长锚点过滚量必须为 0，实得 %.2f", grow.OverRollbackRunes.Mean)
	}
	// 锚点确实随段落增长：平均锚点段序号 > 1，且最大在全语料证明里达到 22。
	if grow.AnchorSeq.Mean < 1.5 {
		t.Fatalf("锚点段序号均值应显著大于 0（随段增长），实得 %.2f", grow.AnchorSeq.Mean)
	}

	// 固定首段对照：存在显著过度回滚与重复重放。
	if fixed.OverRollbackRunes.Mean < 30 {
		t.Fatalf("固定首段锚点的平均过滚字数应显著，实得 %.2f", fixed.OverRollbackRunes.Mean)
	}
	if fixed.DuplicateReplayRate < 0.5 {
		t.Fatalf("固定首段锚点应在多数深断连 trial 中重复重播，率=%.3f", fixed.DuplicateReplayRate)
	}

	// 三版共享同一重试运气，最终成功率应一致且接近 1-0.3^2=0.91。
	for _, v := range []*VariantReport{keep, grow, fixed} {
		if v.EventualSuccess < 0.84 || v.EventualSuccess > 0.98 {
			t.Fatalf("%s 最终成功率 %.3f 偏离理论 0.91 过多", v.Meta.ID, v.EventualSuccess)
		}
	}

	// 增长锚点的“首个新字可见延迟”应显著短于不回滚整段重开。
	if grow.NewContentLatency.P50 >= keep.NewContentLatency.P50 {
		t.Fatalf("增长锚点新字延迟 p50=%.1f 应短于不回滚 %.1f",
			grow.NewContentLatency.P50, keep.NewContentLatency.P50)
	}
}

func TestSuccessRateSweepMatchesTheory(t *testing.T) {
	pts := SuccessRateSweep(4242, 2)
	if len(pts) != 5 {
		t.Fatalf("应有 5 个扫描点，实得 %d", len(pts))
	}
	for _, p := range pts {
		if abs(p.Empirical-p.Theory) > 0.02 {
			t.Fatalf("p=%.2f 经验 %.4f 与理论 %.4f 偏差过大", p.FailP, p.Empirical, p.Theory)
		}
	}
	// 默认口径 p=0.30 / R=2 → 0.91。
	var def *SuccessPoint
	for i := range pts {
		if pts[i].FailP == 0.30 {
			def = &pts[i]
		}
	}
	if def == nil || def.Theory != 0.91 {
		t.Fatalf("默认理论值应为 0.91：%+v", def)
	}
}

func TestFieldCalibrationReproduces29(t *testing.T) {
	cfg := smallLabConfig()
	cfg.Trials = 3000
	res := NewEngine(cfg).Run()
	fc := res.Field
	if fc.ConditionalResidueRate < 0.90 {
		t.Fatalf("断连条件残尾率应约 98%%，实得 %.3f", fc.ConditionalResidueRate)
	}
	// 口径 A：29% 直接作断连率 → 残尾会话率 ≈ 0.29*0.98 ≈ 28.4%。
	if fc.MeasuredKeep < 0.24 || fc.MeasuredKeep > 0.33 {
		t.Fatalf("口径 A 实测残尾会话率 %.3f 不在 29%% 附近", fc.MeasuredKeep)
	}
	if fc.MeasuredRollback != 0 {
		t.Fatal("回滚版残尾会话率必须为 0")
	}
	// 口径 B：反推断连率标定后应回到 29% 附近。
	if fc.CalibratedMeasured < 0.25 || fc.CalibratedMeasured > 0.33 {
		t.Fatalf("标定复现 %.3f 偏离 29%% 过多", fc.CalibratedMeasured)
	}
}

func TestLabResultJSONSerializable(t *testing.T) {
	res := NewEngine(smallLabConfig()).Run()
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("结果应可 JSON 序列化：%v", err)
	}
	var back LabResult
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("JSON 往返失败：%v", err)
	}
	if len(back.Variants) != 3 || back.Proof.RuneCutsChecked == 0 {
		t.Fatal("JSON 往返后关键字段丢失")
	}
}
