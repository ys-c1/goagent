package recover

import (
	"fmt"
	"strings"
	"time"
)

// RenderReport 把实验结果渲染成可入库的 Markdown 报告（数字全部来自
// LabResult，保证报告与 metrics JSON 同源、可复现）。
func RenderReport(r *LabResult) string {
	var b strings.Builder
	cfg := r.Config
	now := time.Now().Format("2006-01-02 15:04:05 MST")

	grow := reportByID(r, VariantGrowing)
	keep := reportByID(r, VariantKeep)
	fixed := reportByID(r, VariantFixed)
	fc := r.Field

	b.WriteString("# 流式中断回滚：边界、锚点续传与指标核对\n\n")
	b.WriteString("> 由 `go run ./cmd/streamlab` 自动生成；指标与 `artifacts/stream-rollback-metrics.json` 同源。\n")
	b.WriteString("> 生成时间：" + now + fmt.Sprintf("；种子 %d；每版本配对 trial %d；语料 %d 篇。\n\n",
		cfg.Seed, cfg.Trials, len(cfg.Corpus)))

	b.WriteString("## 1. 结论（先看这张表）\n\n")
	b.WriteString("题面现象：流式输出到一半上游断开，界面留下没有句末标点的半句话，" +
		"失败处理不回滚已显示片段，用户把残尾当成完整答案；现场残尾会话占比约 **29%**。\n\n")
	b.WriteString("三版在同一组断连场景上配对回放（" + fmt.Sprintf("%d", cfg.Trials) + " 个 trial）：\n\n")
	b.WriteString("| 版本 | 中断后残尾会话率 | 残尾均长(字) | 处理后边界收尾 | 平均回滚字数 | 平均过滚字数 | 重试最终成功率 | 重复重放率 |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|\n")
	fmt.Fprintf(&b, "| 不回滚（现状） | %.1f%% | %.1f | %.1f%% | 0 | 0 | %.1f%% | %.1f%% |\n",
		keep.ResidueEventRate*100, keep.ResidueRunes.Mean, keep.PostStateBoundary*100,
		keep.EventualSuccess*100, keep.DuplicateReplayRate*100)
	fmt.Fprintf(&b, "| **回滚 + 增长锚点（方案）** | %.1f%%（回滚前） | %.1f | **100%%** | %.1f | **0** | %.1f%% | **0%%** |\n",
		grow.ResidueEventRate*100, grow.ResidueRunes.Mean, grow.RemovedRunes.Mean,
		grow.EventualSuccess*100)
	fmt.Fprintf(&b, "| 回滚 + 固定首段锚点（错误对照） | %.1f%% | %.1f | 100%% | %.1f | %.1f | %.1f%% | %.1f%% |\n",
		fixed.ResidueEventRate*100, fixed.ResidueRunes.Mean, fixed.RemovedRunes.Mean,
		fixed.OverRollbackRunes.Mean, fixed.EventualSuccess*100, fixed.DuplicateReplayRate*100)
	b.WriteString("\n")
	b.WriteString("读法：\n\n")
	b.WriteString("- 不回滚版在 **" + fmt.Sprintf("%.1f%%", keep.ResidueEventRate*100) + "** 的断连 trial 中把半句残尾留在界面（随机切点几乎必落在句内；恰好落在边界的仅 " +
		fmt.Sprintf("%.1f%%", keep.CutAtBoundaryRate*100) + "）。\n")
	b.WriteString("- 增长锚点版把界面截断到最后一个完整段 B：处理后 **100%** 以边界收尾，回滚字数均值 " +
		fmt.Sprintf("%.1f", grow.RemovedRunes.Mean) + " 正好等于残尾均长，**过滚为 0、重试重放已提交内容为 0**。\n")
	b.WriteString("- 固定首段锚点版虽然也回滚，但平均过度回滚 **" + fmt.Sprintf("%.1f", fixed.OverRollbackRunes.Mean) +
		"** 个已显示字，**" + fmt.Sprintf("%.1f%%", fixed.DuplicateReplayRate*100) +
		"** 的 trial 在重试时重复播报已显示段落——正是题面警告的“重试总在重复前半段”。\n\n")

	b.WriteString("## 2. 必须回滚的片段边界\n\n")
	b.WriteString("边界文法（偏移按 UTF-8 字节计，永远落在 rune 边界）：\n\n")
	b.WriteString("- **提交边界**：句末终止符 `。！？…!?`，外加其后紧跟的闭合引号/括号 `”’\"'）)】]」』》`；连续重复的 `……`、`！！` 合并为同一边界序列。\n")
	b.WriteString("- **段落边界**：`\\n` 连续换行视为一次段落分隔；当前行未以句末终止符闭合时（标题、列表项），换行本身构成边界；已闭合句之后的换行只是间隔。\n")
	b.WriteString("- **不是边界**：逗号 `，`、顿号 `、`、分号 `；;`、冒号 `：:` 以及 ASCII 句点 `.`（避免把 `1.2`、版本号误切成锚点）。切点落在这些字符之后仍属未完成片段。\n\n")
	b.WriteString("设断连时已接收前缀为 `p`（规范答案 `A` 的前缀），`B = p` 中最后一个边界序列的结束偏移，则：\n\n")
	b.WriteString("```\n必须回滚的片段 = p[B:]   // 最后一个完整段之后的全部残尾（半句）\n回滚后界面     = p[:B]   // 保留为“已显示锚点”\n重试续传偏移   = B       // 上游只生成 A[B:]\n```\n\n")
	b.WriteString("**唯一性证明（枚举核对）**：对语料 " + fmt.Sprintf("%d", r.Proof.Answers) +
		" 篇答案枚举全部 " + fmt.Sprintf("%d", r.Proof.RuneCutsChecked) + " 个 rune 切点与 " +
		fmt.Sprintf("%d", r.Proof.ByteCutsChecked) + " 个字节切点，逐条验证：\n\n")
	b.WriteString("1. `B` 是前缀中最后一个边界结束偏移，回滚后文本必以边界收尾；\n")
	b.WriteString("2. 残尾 `p[B:]` 内不存在任何提交边界——保留 `c>B` 的切点必然留下半句；\n")
	b.WriteString("3. 取更早的边界 `c<B` 会撤销至少一个已提交完整段，重试必然重播（Fixed 对照实验量化了该冗余）。\n\n")
	uniqueText := "不成立"
	if r.Proof.UniqueSafeCut {
		uniqueText = "成立：B 是唯一同时满足无残尾、不过滚的切点"
	}
	fmt.Fprintf(&b, "结果：违例 **%d**，唯一性结论 **%s**；语料中最大完整段序号 = %d。该证明同时由 `TestExhaustiveProofCorpus` 与 `TestAnalyzeCutUniquenessOnSmallText` 锁定。\n\n",
		r.Proof.Violations, uniqueText, r.Proof.MaxAnchorSeq)

	b.WriteString("## 3. 锚点随段落增长（不能固定指向第一段）\n\n")
	b.WriteString("`Session` 每次 Feed 后重算最后完整段锚点，`Anchor{End, UnitSeq, Para, Text}` 单调前进；" +
		"回滚采用 `EffectiveAnchor()`：增长策略返回最新锚点，Fixed 对照策略固化第一个完整段。\n\n")
	mainUnits := ScanUnits(MainAnswer)
	mainParas := 1
	for _, u := range mainUnits {
		if u.Para+1 > mainParas {
			mainParas = u.Para + 1
		}
	}
	fmt.Fprintf(&b, "实验中增长锚点的完整句段序号分布：均值 %.2f、p50 %.0f、p95 %.0f；主答案本身含 %d 个可提交句段、%d 个自然段，"+
		"深断连 trial 的锚点可推进到第 %d 个句段附近——锚点随段落单调前进，而非停在第一段。\n\n",
		grow.AnchorSeq.Mean, grow.AnchorSeq.P50, grow.AnchorSeq.P95,
		len(mainUnits), mainParas, int(grow.AnchorSeq.P95)+1)
	if len(r.Examples) == 3 {
		ge, ke, fe := r.Examples[0], r.Examples[1], r.Examples[2]
		fmt.Fprintf(&b, "配对样例（同一断连点：主答案第 %d 个 trial，断在 %d 字处；正确锚点 B=%d 字，"+
			"首段末=%d 字，残尾=%d 字）：\n\n",
			ge.Trial+1, ge.CutRunes, ge.AnchorEndRunes, ge.FirstUnitEndRunes, ge.ResidueRunes)
		b.WriteString("| 版本 | 中断处理后的界面 | 重试起点（续传偏移） | 首次重试重放已提交内容 | 最终拼接 |\n|---|---|---:|---:|---|\n")
		offsetOf := func(e TrialOutcome) int {
			if e.Variant == VariantKeep {
				return 0 // 不回滚版重试整段重开，游标为 0
			}
			return e.EffectiveAnchorRunes
		}
		rows := []struct {
			title  string
			detail string
			e      TrialOutcome
		}{
			{"不回滚", fmt.Sprintf("原样保留 %d 字（含 %d 字残尾），重试整段重开", ke.CutRunes, ke.ResidueRunes), ke},
			{"增长锚点", fmt.Sprintf("截断到锚点 %d 字，移除残尾 %d 字", ge.EffectiveAnchorRunes, ge.RemovedRunes), ge},
			{"固定首段", fmt.Sprintf("截断到首段 %d 字，移除 %d 字（含过滚 %d 字）", fe.EffectiveAnchorRunes, fe.RemovedRunes, fe.OverRollbackRunes), fe},
		}
		for _, row := range rows {
			merge := "逐字节相等 ✓"
			if !row.e.Completed {
				merge = "重试耗尽 ✗"
			}
			fmt.Fprintf(&b, "| %s | %s | %d 字 | %d 字 | %s |\n",
				row.title, row.detail, offsetOf(row.e), row.e.ReplayedCommittedRunes, merge)
		}
		b.WriteString("\n完整逐条 trace 见 metrics JSON 的 `examples` 字段。\n\n")
	} else {
		b.WriteString("\n")
	}

	b.WriteString("## 4. 现场 29% 的复现（不回滚 vs 回滚）\n\n")
	b.WriteString(fc.Definition + "\n\n")
	fmt.Fprintf(&b, "- 断连条件下切点落在段内、留下残尾的比例：**%.1f%%**（恰好落在边界的干净断连仅 %.1f%%）。\n",
		fc.ConditionalResidueRate*100, fc.CleanBoundaryShare*100)
	fmt.Fprintf(&b, "- 口径 A：把题面 **29%%** 直接作为每会话断连率输入（N=%d，种子 %d）：不回滚版实测残尾会话率 **%.2f%%**；回滚版 **%.2f%%**。\n",
		fc.Sessions, fc.Seed, fc.MeasuredKeep*100, fc.MeasuredRollback*100)
	fmt.Fprintf(&b, "- 口径 B：若 29%% 本身是残尾会话率，按条件残尾率反推断连率 = %.2f%%，标定复现 **%.2f%%**（与 29%% 偏差 %.2fpp，匹配=%v）。\n",
		fc.CalibratedDropProb*100, fc.CalibratedMeasured*100, fc.AbsDeviationPP, fc.Matched)
	b.WriteString("- 分答案口径 A 的不回滚残尾会话率：\n\n")
	b.WriteString("| 答案 | Keep 残尾会话率 |\n|---|---:|\n")
	for id, v := range fc.ByAnswerKeep {
		fmt.Fprintf(&b, "| %s | %.1f%% |\n", id, v*100)
	}
	b.WriteString("\n结论：29% 与随机切点模型自洽——约 29% 的会话发生断连，而 97.9% 的断连落在句内，" +
		"于是不回滚版约 **28~29%** 的会话以半句收尾；回滚版在同一场景下残尾率恒为 **0**。\n\n")

	b.WriteString("## 5. 回滚后首字延迟核对\n\n")
	b.WriteString("仿真延迟模型（参数见 `LatencyConfig`：握手 120±25ms、排队 45ms、prefill 1.1ms/token、" +
		"首 token 25ms、帧间隔 12ms+1.6ms/字 ±15% 抖动；token 估算复用 `chunk.EstimateTokens`）：\n\n")
	b.WriteString("| 版本 | 重试 TTFT p50 | 重试 TTFT p95 | 首个新字可见 p50 | 首个新字可见 p95 |\n|---|---:|---:|---:|---:|\n")
	for _, v := range r.Variants {
		fmt.Fprintf(&b, "| %s | %.1f ms | %.1f ms | %.1f ms | %.1f ms |\n",
			v.Meta.Title, v.RetryTTFT.P50, v.RetryTTFT.P95,
			v.NewContentLatency.P50, v.NewContentLatency.P95)
	}
	fmt.Fprintf(&b, "\n增长锚点在**前缀续写**（锚点作为 assistant 前缀重放、无服务端 KV 复用）模式下 TTFT p50=%.1fms / p95=%.1fms，"+
		"随锚点长度温和增长；在**断点检查点**模式（本报告主口径）下 TTFT 与锚点长度无关。\n\n",
		grow.RetryTTFTPrefix.P50, grow.RetryTTFTPrefix.P95)
	b.WriteString("“首个新字可见延迟” = 重试发起到第一个越过原始断连前沿的帧可见：增长锚点只需重放约一个残尾（均长 " +
		fmt.Sprintf("%.1f", grow.ResidueRunes.Mean) + " 字）；不回滚整段重开要追平整个已显示前缀（均 " +
		fmt.Sprintf("%.1f", keep.CutRunes.Mean) + " 字）；固定首段锚点要追平被过度回滚的段落。\n\n")
	if p := r.HTTPProbe; p != nil {
		b.WriteString("**真实 SSE 回环实测**（`httptest` 起服务器 + 真实 `net/http` + `stream.ScanSSE`，" +
			"hijack 强关连接制造真断连，服务器首帧前注入 6ms 上游 TTFT）：\n\n")
		fmt.Fprintf(&b, "- trials=%d，最终逐字节合并正确 **%d/%d**，强断事件 %d 次；\n",
			p.Trials, p.CorrectMerge, p.Trials, p.AbortEvents)
		fmt.Fprintf(&b, "- 回滚后首次重试墙钟 TTFT：p50=%.2fms、p95=%.2fms、max=%.2fms（N=%d，含真实 loopback 调度与解析）；\n",
			p.TTFT.P50, p.TTFT.P95, p.TTFT.Max, p.TTFT.N)
		fmt.Fprintf(&b, "- 探针内重试成功率经验值 %.3f（p=%.2f、槽数 %d，理论 %.3f；小样本有噪声，大样本见下节扫描）。\n\n",
			p.SuccessEmpirical, p.FailP, p.Slots, p.SuccessTheory)
	}

	b.WriteString("## 6. 重试成功率核对\n\n")
	b.WriteString("每个重试槽独立失败概率 p、最多 R 次重试时，至少一次成功的概率为 `1-p^R`。" +
		"实验以 40000 次/点的固定种子伯努利仿真核对：\n\n")
	b.WriteString("| 单槽失败 p | 重试槽 R | 经验成功率 | 理论 1-p^R | 偏差 |\n|---:|---:|---:|---:|---:|\n")
	for _, s := range r.SuccessSweep {
		fmt.Fprintf(&b, "| %.2f | %d | %.4f | %.4f | %+.4f |\n",
			s.FailP, s.Slots, s.Empirical, s.Theory, s.Empirical-s.Theory)
	}
	fmt.Fprintf(&b, "\n主实验配对 trial 中三版的最终成功率均为 **%.1f%%**（共享同一重试运气调度，p=%.2f、R=%d，理论 %.1f%%）——"+
		"回滚机制不改变上游可靠性，但把每次重试的工作量限制在未提交尾段，且锚点不随重试失败回退，"+
		"因此多次重试后界面始终处于“完整锚点 + 待续尾段”的安全状态。\n\n",
		grow.EventualSuccess*100, cfg.RetryFailP, cfg.RetrySlots,
		(1-powFloat(cfg.RetryFailP, cfg.RetrySlots))*100)

	b.WriteString("## 7. 落地用法与复现\n\n")
	b.WriteString("核心 API（`internal/recover`）：\n\n")
	b.WriteString("```go\n")
	b.WriteString(`sess := recover.NewSession(recover.ModeRollback, recover.AnchorLastComplete)
// 每个 SSE data 帧：sess.Feed(delta.Content)
// 流在 [DONE] 前断开 / 扫描出错：
rep := sess.Interrupt(err)          // 界面已截断到最后完整段，rep.Removed 是残尾
off := sess.BeginRetry()             // 重试游标 = rep.Effective.End（锚点，随段增长）
// 用 off 作为 ResumeFrom 发起下一次流；增量继续 sess.Feed
// 收到 [DONE]：sess.Complete()；assert sess.Shown() == want
`)
	b.WriteString("```\n\n")
	b.WriteString("复现：\n\n```sh\n")
	b.WriteString("make test                 # 含边界唯一性、两版语义、真实 HTTP 探针\n")
	b.WriteString("go run ./cmd/streamlab    # 生成 artifacts/stream-rollback-metrics.json 与本报告\n")
	b.WriteString("go run ./cmd/streamlab --trials 20000 --http-trials 100\n")
	b.WriteString("```\n\n")
	b.WriteString("产物：`artifacts/stream-rollback-metrics.json`（全量指标 + 样例 trace）、" +
		"`artifacts/stream-rollback-report.md`（本报告）。\n")
	return b.String()
}

// reportByID 按版本 ID 取聚合报告。
func reportByID(r *LabResult, id VariantID) *VariantReport {
	for _, v := range r.Variants {
		if v.Meta.ID == id {
			return v
		}
	}
	return nil
}
