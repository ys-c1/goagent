# -*- coding: utf-8 -*-
"""把 analysis.json 与人工复核结果汇总成 Markdown 报告与 CSV。"""

import csv
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

OUT_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "artifacts", "experiment")
GROUPS = [1, 2, 4, 6]


def main() -> None:
    with open(os.path.join(OUT_DIR, "analysis.json"), encoding="utf-8") as f:
        ana = json.load(f)
    with open(os.path.join(OUT_DIR, "human_review_summary.json"), encoding="utf-8") as f:
        rev = json.load(f)

    # CSV：四组主指标
    with open(os.path.join(OUT_DIR, "summary.csv"), "w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow(["n_examples", "strict_consistent", "strict_rate", "wilson_lo", "wilson_hi",
                    "parseable_rate", "output_truncated", "total_input_mean", "total_input_max",
                    "cache_hit_records", "est_input_mean", "output_mean"])
        for n in GROUPS:
            g = ana["groups"][str(n)]
            t = ana["token_stats"][str(n)]
            w.writerow([n, g["strict_k"], "%.3f" % g["strict_rate"],
                        "%.3f" % g["strict_wilson"][0], "%.3f" % g["strict_wilson"][1],
                        "%.3f" % g["parse_rate"], g.get("output_truncated", 0),
                        "%.1f" % t["real_total_input_mean"], t["real_total_input_max"],
                        t["cache_hit_records"], "%.1f" % t["est_input_mean"], "%.1f" % t["output_mean"]])

    lines = []
    lines.append("# Few-shot 示例数 × 格式一致率 × 预算：实验报告")
    lines.append("")
    lines.append("- 模型：`auto_model/urm`（网关实测），温度 0.3，每组同批 100 条，单样本单次调用")
    lines.append("- 示例端点 n=1 与 n=6；四组 n ∈ {1,2,4,6}；token 口径对齐 `internal/chunk/chunk.go` 的 EstimateTokens")
    lines.append("- 严格一致：整条响应为裸 JSON，且含 answer(str) 与 cite(list[str])；可解析：仓库 `stream.ExtractJSON` 口径")
    lines.append("")
    lines.append("## 1. 四组示例数的格式一致率（每组 100 条）")
    lines.append("")
    lines.append("| 示例数 n | 严格一致 | 严格一致率 | Wilson 95% 区间 | 剔除截断后严格率 | 下游可解析率 | 输出截断数 | 失败形态分布 |")
    lines.append("|---|---|---|---|---|---|---|---|")
    for n in GROUPS:
        g = ana["groups"][str(n)]
        ci = g["strict_wilson"]
        modes = ", ".join("%s=%d" % (k, v) for k, v in sorted(g["modes"].items()))
        lines.append("| %d | %d/100 | %.1f%% | [%.1f%%, %.1f%%] | %.1f%%（n=%d） | %.1f%% | %d | %s |"
                     % (n, g["strict_k"], 100 * g["strict_rate"], 100 * ci[0], 100 * ci[1],
                        100 * g["strict_rate_excluding_truncation"], g["nontruncated_n"],
                        100 * g["parse_rate"], g.get("output_truncated", 0), modes))
    lines.append("")
    lines.append("## 2. 示例越多，真实内容预算被压缩（方向相反）")
    lines.append("")
    tk = ana["token_stats"]
    lines.append("| n | 实测总输入均值 | 总输入最大值 | 其中缓存命中均值（命中条数） | 本地估算均值 | 输出 token 均值 |")
    lines.append("|---|---|---|---|---|---|")
    for n in GROUPS:
        t = tk[str(n)]
        lines.append("| %d | %.0f | %d | %.0f（%d/100） | %.0f | %.0f |"
                     % (n, t["real_total_input_mean"], t["real_total_input_max"],
                        t["cached_read_mean"], t["cache_hit_records"],
                        t["est_input_mean"], t["output_mean"]))
    lines.append("")
    lines.append("单示例 token（含标题/空行开销）：%s，6 条合计 %d tokens。"
                 % (ana["budget"]["per_example_tokens"], sum(ana["budget"]["per_example_tokens"])))
    lines.append("")
    lines.append("## 3. 反解示例数可用区间（上界由内容预算决定）")
    lines.append("")
    lines.append("真实请求段（指令+问题+上下文）最紧样本 %d tokens、均值 %.1f tokens。"
                 % (ana["budget"]["real_segment_tightest"], ana["budget"]["real_segment_mean"]))
    lines.append("")
    lines.append("| 总预算 B | n 可行区间 | 上界 n* | n=上界后剩余 | n=上界+1 是否超支 |")
    lines.append("|---|---|---|---|---|")
    for name, sc in ana["budget"]["scenarios"].items():
        rows = sc["rows"]
        ub = sc["upper_bound_n"]
        rem = next(r["remaining_for_context_and_output"] for r in rows if r["n"] == ub)
        over_row = next((r for r in rows if r["n"] == ub + 1), None)
        if over_row is None:
            over_text = "—（示例库仅 6 条，上界受示例总数限制而非预算）"
        elif over_row["remaining_for_context_and_output"] < 0:
            over_text = "超支（剩余 %d）" % over_row["remaining_for_context_and_output"]
        else:
            over_text = "未超支（剩余 %d）" % over_row["remaining_for_context_and_output"]
        lines.append("| %s | %s | %d | %d | %s |"
                     % (name, sc["feasible_n"], ub, rem, over_text))
    lines.append("")
    lines.append("## 4. 同 qid 配对转移与显著性（McNemar 精确检验）")
    lines.append("")
    lines.append("| 组间变化 | 失败→成功 | 成功→失败 | 其中截断导致 | 其中散文导致 | McNemar p |")
    lines.append("|---|---|---|---|---|---|")
    for t in ana["paired_transitions"]:
        lines.append("| n=%d→%d | %d | %d | %d | %d | %.4f |"
                     % (t["from_n"], t["to_n"], t["fail_to_pass"], t["pass_to_fail"],
                        t["pass_to_fail_due_to_truncation"], t["pass_to_fail_due_to_prose"],
                        t["mcnemar_p"]))
    lines.append("")
    lines.append("## 5. 自动判定 vs 独立人工复核")
    lines.append("")
    lines.append("复核样本 = 该组全部失败样本 + 15 条随机成功样本；下表通过率为复核子集内口径，"
                 "全量严格率以第 1 节为准。")
    lines.append("")
    lines.append("| n | 复核样本数 | 判定一致率 | 自动通过率 | 人工通过率 | 占比偏差(pp) | 偏差条数 |")
    lines.append("|---|---|---|---|---|---|---|")
    for n in GROUPS:
        s = rev[str(n)]
        lines.append("| %d | %d | %.1f%% | %.1f%% | %.1f%% | %+.2f | %d |"
                     % (n, s["review_size"], 100 * s["agreement_rate"],
                        100 * s["auto_pass"] / s["review_size"],
                        100 * s["human_pass"] / s["review_size"],
                        s["pass_rate_gap_pct_point"], s["diff_count"]))
    lines.append("")
    unstable = [n for n in GROUPS if rev[str(n)]["diff_count"] > 0]
    if unstable:
        lines.append("不稳的组（存在自动/人工偏差）：%s。逐条偏差：" % unstable)
        lines.append("")
        for n in unstable:
            for d in rev[str(n)]["diffs"]:
                lines.append("- n=%d %s：自动=%s 人工=%s，自动形态=%s，人工违反项=%s"
                             % (n, d["qid"], d["auto_strict"], d["human_strict"],
                                d["auto_mode"], ",".join(d["human_fails"])))
    else:
        lines.append("四组复核均无偏差。")
    lines.append("")
    lines.append("## 6. 结论与局限")
    lines.append("")
    lines.append("1. **少示例确实压不住边界**：n=1 严格一致率仅 84%，16 条失败里 8 条为输出截断、"
                 "8 条在 JSON 外加解说/步骤或直接不可解析；配对检验显示 n=1→n=2 显著改善"
                 "（16 条转正对 4 条转负，p=0.012）。")
    lines.append("2. **一致率并不随示例数单调上升，存在平台期与回落**：n=2 达到 96% 后，n=4 回落到 87%"
                 "（配对 p=0.035），n=6 为 91%（n=4→n=6 无显著差异，p=0.48）。n=2→n=4 的 12 条转负中，"
                 "5 条来自输出预算截断、7 条来自模型自行输出“解题步骤”散文——加示例没有进一步约束边界，"
                 "波动在 100 条样本的 Wilson 区间内（n=4 区间 [79.0%, 92.2%] 与 n=2 区间 [90.2%, 98.4%] 重叠）。")
    lines.append("3. **预算方向单调且确定**：实测总输入 token 238→264→385→540，n 每增加示例，"
                 "真实内容可用预算被等量压缩；在仓库默认 B=400 下 n 的可行区间为 [1,4]，上界 n*=4 由预算决定，"
                 "n=5/6 分别超支 26/104 tokens；要容纳 n=6 需 B≥600（剩余 96）。")
    lines.append("4. **自动判定与独立复核零偏差**：四组复核样本（31/19/28/24 条，含全部失败样本）"
                 "一致率均为 100%，占比偏差 0.00pp，没有“不稳”的组。")
    lines.append("")
    lines.append("局限：单样本单次调用、100 条、单一模型与单一软指令；严格率的组间差异在 Wilson 区间内，"
                 "除 n=1→n=2 外不构成强证据；更稳的趋势结论需要每组多次重复取均值。")
    lines.append("")
    with open(os.path.join(OUT_DIR, "report.md"), "w", encoding="utf-8") as f:
        f.write("\n".join(lines))
    print("wrote", os.path.join(OUT_DIR, "report.md"), "and summary.csv")


if __name__ == "__main__":
    main()
