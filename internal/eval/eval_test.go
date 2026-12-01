package eval

import "testing"

func TestCorpusAnnotationsResolve(t *testing.T) {
	ids := map[string]bool{}
	for _, c := range Corpus {
		ids[c.ID] = true
	}
	for _, tp := range Topics {
		if len(tp.Relevant) == 0 {
			t.Fatalf("%s 缺少人工标注", tp.ID)
		}
		for _, id := range tp.Relevant {
			if !ids[id] {
				t.Fatalf("%s 标注了不存在的块 %s", tp.ID, id)
			}
		}
		if len(tp.Variants) != 4 {
			t.Fatalf("%s 应有 4 档改写，实为 %d", tp.ID, len(tp.Variants))
		}
		for i, v := range tp.Variants {
			if int(v.Level) != i {
				t.Fatalf("%s 第 %d 问档位为 %d", tp.ID, i, v.Level)
			}
			if v.Method == "" {
				t.Fatalf("%s 第 %d 问缺少做法说明", tp.ID, i)
			}
		}
	}
}

// 词面基线：原问全中，档位越深召回越低且单调不回升。
func TestBaselineRecallFallsWithRewrite(t *testing.T) {
	res := Run()
	base := ArmByName(res, ArmBaseline)
	for i := 1; i < len(base.Levels); i++ {
		if base.Levels[i].Recall > base.Levels[i-1].Recall {
			t.Fatalf("%s 召回高于上一档：%.2f > %.2f",
				base.Levels[i].LevelName, base.Levels[i].Recall, base.Levels[i-1].Recall)
		}
	}
	if base.Levels[0].Recall != 1 {
		t.Fatalf("原问应全部召回，实为 %.2f", base.Levels[0].Recall)
	}
	if base.Levels[0].Recall <= base.Levels[len(base.Levels)-1].Recall {
		t.Fatalf("原问召回 %.2f 未高于重度档 %.2f",
			base.Levels[0].Recall, base.Levels[len(base.Levels)-1].Recall)
	}
	if res.Correlation >= 0 || res.Spearman >= 0 {
		t.Fatalf("档位与召回应负相关：r=%.2f rho=%.2f", res.Correlation, res.Spearman)
	}
}

// 同义扩展：重度改写召回回升，且单一来源就能贡献新增相关块。
func TestExpansionRecoversHeavyRewrite(t *testing.T) {
	res := Run()
	base := ArmByName(res, ArmBaseline)
	exp := ArmByName(res, ArmExpanded)
	heavy := int(LevelHeavy)
	if exp.Levels[heavy].Recall <= base.Levels[heavy].Recall {
		t.Fatalf("重度档扩展召回 %.2f 未高于基线 %.2f",
			exp.Levels[heavy].Recall, base.Levels[heavy].Recall)
	}
	if exp.Levels[heavy].Recall < base.Levels[0].Recall-0.5 {
		t.Fatalf("重度档扩展召回 %.2f 仍远低于原问 %.2f",
			exp.Levels[heavy].Recall, base.Levels[0].Recall)
	}
	effects := RunSourceEffects()
	if len(effects) != 2 {
		t.Fatalf("应为两种来源，实为 %d", len(effects))
	}
	anyRelevant := false
	for _, e := range effects {
		if e.Relevant > 0 {
			anyRelevant = true
		}
	}
	if !anyRelevant {
		t.Fatal("两种来源都没有新增任何相关块，扩展无效")
	}
}

// 扩展有净代价：原问与轻度档精确率不升，深度截断下无关块增加，
// 且单一来源新增里必然混有无关块。
func TestExpansionHasNoiseCost(t *testing.T) {
	res := Run()
	base := ArmByName(res, ArmBaseline)
	exp := ArmByName(res, ArmExpanded)
	for _, lvl := range []int{int(LevelOriginal), int(LevelLight)} {
		if exp.Levels[lvl].Precision > base.Levels[lvl].Precision {
			t.Fatalf("%s 扩展精确率反而更高：%.2f > %.2f",
				exp.Levels[lvl].LevelName, exp.Levels[lvl].Precision, base.Levels[lvl].Precision)
		}
	}
	noise := RunNoise()
	if noise[1].MeanUnrel <= noise[0].MeanUnrel {
		t.Fatalf("K=%d 下扩展无关块未增加：%.2f <= %.2f",
			TopKForNoise, noise[1].MeanUnrel, noise[0].MeanUnrel)
	}
	unrelated := 0
	for _, e := range RunSourceEffects() {
		unrelated += e.Unrelated
	}
	if unrelated == 0 {
		t.Fatal("单来源扩展没有引入任何无关块，无法证明代价")
	}
}

// 掉超两成的每一条都要带程度、做法与占比偏差，空结果不能被吞掉。
func TestDropsCarryDetail(t *testing.T) {
	res := Run()
	base := ArmByName(res, ArmBaseline)
	if len(res.Drops) == 0 {
		t.Fatal("应至少有一条掉超两成的问法")
	}
	methods := map[string]string{}
	for _, tp := range Topics {
		for _, v := range tp.Variants {
			methods[v.Query] = v.Method
		}
	}
	inDrops := map[string]bool{}
	for _, d := range res.Drops {
		inDrops[d.Query] = true
		if d.LossPP <= DropThresholdPP {
			t.Fatalf("%s/%s 损失 %.0f pp 不应入选", d.Topic, d.Level, d.LossPP)
		}
		if methods[d.Query] == "" || d.Method != methods[d.Query] {
			t.Fatalf("%s/%s 做法缺失或错配：%q", d.Topic, d.Level, d.Method)
		}
		if d.LevelNum < 1 || d.LevelNum > 3 {
			t.Fatalf("%s 档位非法 %d", d.Query, d.LevelNum)
		}
	}
	for _, c := range base.Cases {
		if c.Level == int(LevelOriginal) {
			continue
		}
		if c.Returned < c.Matched {
			t.Fatalf("%s 命中数大于返回数", c.Query)
		}
		if c.Recall == 0 && !inDrops[c.Query] {
			t.Fatalf("召回为零的问法 %q 未进入掉点清单", c.Query)
		}
	}
}

// 来源数量决定可选范围：恰好两个来源，扩展只加词不丢原词。
func TestExpansionSources(t *testing.T) {
	res := Run()
	if len(res.Sources) != 2 {
		t.Fatalf("示例要求两种扩展来源，实为 %d", len(res.Sources))
	}
	for _, s := range SourceOrder {
		if len(ExpansionSources[s]) == 0 {
			t.Fatalf("来源 %s 没有规则", s)
		}
	}
	if got := len(SortedSourceNames()); got != len(ExpansionSources) {
		t.Fatalf("来源名数量不一致：%d vs %d", got, len(ExpansionSources))
	}
	q := "审计日志保存多久"
	orig := map[string]bool{}
	for _, term := range Expand(q) {
		orig[term] = true
	}
	exp := Expand(q, SourceOrder...)
	if len(exp) <= len(orig) {
		t.Fatalf("扩展未增加检索词：%d -> %d", len(orig), len(exp))
	}
	for term := range orig {
		found := false
		for _, e := range exp {
			if e == term {
				found = true
			}
		}
		if !found {
			t.Fatalf("扩展丢掉了原词 %q", term)
		}
	}
}
