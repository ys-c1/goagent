package eval

import (
	"fmt"
	"sort"
	"time"
)

// RunAudit 执行完整的入口治理 + 四组划分键对照审计（测试与便捷入口）。
func RunAudit(cfg AuditConfig) (*AuditReport, error) {
	started := time.Now()
	samples, err := Generate(cfg)
	if err != nil {
		return nil, err
	}
	manifest, err := SealDataset(samples, cfg.Seed, started)
	if err != nil {
		return nil, fmt.Errorf("入口封存失败: %w", err)
	}
	if err := VerifyManifest(samples, manifest); err != nil {
		return nil, fmt.Errorf("封存校验失败: %w", err)
	}
	return AuditSealed(samples, manifest, cfg, started)
}

// AuditSealed 在“已生成、已封存、已校验”的数据集上执行入口闸门与四键审计。
// 顺序即工单要求的流水线入口顺序：先过闸门，再切分，最后跑指标分桶与复核面板。
func AuditSealed(samples []Sample, manifest *Manifest, cfg AuditConfig, started time.Time) (*AuditReport, error) {
	// 3) 流水线入口闸门：生产划分键必须是用户维度唯一键。
	gate := GateReport{
		SealVerified:  true,
		ManifestSHA:   manifest.ManifestSHA256,
		ProvenanceOK:  true,
		ProductionKey: ProductionKey,
		Passed:        true,
	}
	if err := ValidateUserSplitKey(samples, ProductionKey); err != nil {
		gate.KeyGuardOK = false
		gate.KeyGuardReason = err.Error()
		gate.Errors = append(gate.Errors, err.Error())
		gate.Passed = false
	} else {
		info := AnalyzeKey(samples, ProductionKey)
		gate.KeyGuardOK = true
		gate.KeyGuardReason = info.GuardReason
	}

	// 4) 反解全部候选划分键的可用集合（含示例 schema 中存在的五个键 + 场景轴）。
	catalogKeys := []string{"sample_id", "session_id", "conversation_id", "user_id", "account_id", "scenario"}
	catalog := make([]KeyCatalogEntry, 0, len(catalogKeys))
	for _, k := range catalogKeys {
		catalog = append(catalog, AnalyzeKey(samples, k))
	}

	// 5) 四组划分键逐一运行（审计模式：非法键也照跑以量化危害，但其守卫判定留痕）。
	pages := globalKB()
	runs := make([]KeyRun, 0, len(ExperimentKeys))
	var userScored []ScoredSample
	var userRecords []ReviewRecord
	userRunIdx := -1

	for ki, key := range ExperimentKeys {
		info := AnalyzeKey(samples, key)
		sp, err := GroupedSplit(samples, key, cfg)
		if err != nil {
			return nil, fmt.Errorf("键 %s 切分失败: %w", key, err)
		}
		if key == ProductionKey {
			if err := AssertNoUserOverlap(samples, sp); err != nil {
				gate.NoUserOverlap = false
				gate.Errors = append(gate.Errors, err.Error())
				gate.Passed = false
			} else {
				gate.NoUserOverlap = true
			}
		}

		train := pickSamples(samples, sp.TrainIdx)
		test := pickSamples(samples, sp.TestIdx)

		answerer := NewAnswerer(pages, cfg)
		answerer.BuildUserMemory(train)

		scored := make([]ScoredSample, 0, len(test))
		answers := make(map[string]AnswerResult, len(test))
		for _, s := range test {
			ar := answerer.Answer(s)
			answers[s.ID] = ar
			scored = append(scored, ScoreAnswer(s, ar.Text, ar.Resolved, ar.EvidenceIDs))
		}

		metrics := aggregateByScenario(scored, nil)
		panel := SelectPanel(scored, cfg.ReviewPerScenario, cfg.Seed+int64(ki)*104729)
		records := ReviewPanel(panel, answers, key)
		ownReview := 0.0
		for _, r := range records {
			if r.ReviewVerdict {
				ownReview++
			}
		}
		ownReviewRate := 0.0
		if len(records) > 0 {
			ownReviewRate = ownReview / float64(len(records))
		}

		run := KeyRun{
			Key:             key,
			Label:           keyLabel(key),
			Grain:           info.Grain,
			GuardAllowed:    info.AllowedForUserSplit,
			GuardReason:     info.GuardReason,
			Split:           *sp,
			ByScenario:      metrics,
			MacroExact:      macro(metrics, func(m ScenarioMetric) float64 { return m.ExactAcc }),
			MacroTokenF1:    macro(metrics, func(m ScenarioMetric) float64 { return m.TokenF1 }),
			MacroSlotRecall: macro(metrics, func(m ScenarioMetric) float64 { return m.SlotRecall }),
			OwnReviewExact:  ownReviewRate,
			OwnReviewN:      len(records),
		}
		runs = append(runs, run)

		if key == ProductionKey {
			userRunIdx = len(runs) - 1
			userScored = scored
			userRecords = records
		}
	}
	if userRunIdx < 0 {
		return nil, fmt.Errorf("审计缺少生产键 %s 的运行", ProductionKey)
	}

	// 6) 人工复核锚点：固定面板来自合法 user_id 切分的评测侧，按场景注入复核率。
	userReviewMap := reviewRecordMap(userRecords)
	runs[userRunIdx].ByScenario = aggregateByScenario(userScored, userReviewMap)
	humanAnchor := macro(runs[userRunIdx].ByScenario, func(m ScenarioMetric) float64 { return m.ReviewAcc })
	if len(userRecords) == 0 {
		return nil, fmt.Errorf("人工复核面板为空")
	}

	userMacroExact := runs[userRunIdx].MacroExact
	for i := range runs {
		r := &runs[i]
		r.HumanAnchorExact = humanAnchor
		r.DeltaVsUserSplitPP = (r.MacroExact - userMacroExact) * 100
		r.InflationPP = (r.MacroExact - humanAnchor) * 100
		if humanAnchor > 0 {
			r.InflationRelPct = (r.MacroExact - humanAnchor) / humanAnchor * 100
		}
		r.Over10Pct = r.InflationRelPct > 10
	}

	// 7) 虚高超一成的键显式成单（键、幅度、差值），按相对虚高降序。
	findings := []Finding{}
	for _, r := range runs {
		if !r.Over10Pct {
			continue
		}
		findings = append(findings, Finding{
			Key:             r.Key,
			Label:           r.Label,
			Grain:           r.Grain,
			InflationRelPct: r.InflationRelPct,
			InflationPP:     r.InflationPP,
			DeltaVsUserPP:   r.DeltaVsUserSplitPP,
			ReportedExact:   r.MacroExact,
			HumanAnchor:     humanAnchor,
			CrossSideUsers:  r.Split.CrossSideUsers,
			LeakTestFrac:    r.Split.LeakTestFrac,
		})
	}
	sort.Slice(findings, func(i, j int) bool { return findings[i].InflationRelPct > findings[j].InflationRelPct })

	report := &AuditReport{
		Config:           cfg,
		GeneratedAt:      started.UTC().Format(time.RFC3339),
		SealedBeforeEval: true,
		Gate:             gate,
		KeyCatalog:       catalog,
		HumanPanel:       userRecords,
		HumanAnchor: ScenarioMetric{
			Scenario:     "ALL",
			ScenarioName: "人工复核面板（user_id 合法切分评测侧，分层 40/场景）",
			N:            len(userRecords),
			ExactAcc:     humanAnchor,
		},
		Runs:           runs,
		FindingsOver10: findings,
	}
	return report, nil
}

func pickSamples(all []Sample, idx []int) []Sample {
	out := make([]Sample, 0, len(idx))
	for _, i := range idx {
		out = append(out, all[i])
	}
	return out
}
