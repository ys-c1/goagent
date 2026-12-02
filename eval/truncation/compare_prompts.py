"""跨提示词条件对比：neutral vs guarded 在 0.95（唯一观测到编造的条件）下的
编造率、可见字段正确率、拒答率、标记效应。输出 Markdown 片段与 JSON。"""
from __future__ import annotations

import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import paths
from trunc_core import TRUNC_RATIOS


def load_stats(mode: str) -> dict:
    with open(paths.stats_path(mode), encoding="utf-8") as f:
        return json.load(f)


def main() -> None:
    modes = ["neutral", "guarded"]
    available = [m for m in modes if os.path.exists(paths.stats_path(m))]
    if len(available) < 2:
        print(f"等待两套 stats 齐备，当前仅有: {available}")
        return

    out = ["# 提示词条件对比：neutral vs guarded（聚焦切进值内部 p=0.95）\n"]
    out.append("| 提示词 | 标记 | 编造率(0.95) | 编造条数/机会 | 可见字段正确率 | 可见字段误伤率 | 拒答率 | 平均字符 |")
    out.append("|---|---|---|---|---|---|---|---|")
    summary = {}
    for m in available:
        s = load_stats(m)
        summary[m] = {}
        for arm in ("off", "on"):
            cell = s["cells"][f"p=0.95|{arm}"]
            summary[m][arm] = {
                "fab_rate": cell["fab_rate"], "fab_count": cell["fab_count"],
                "fab_opportunities": cell["fab_opportunities"],
                "vis_correct_rate": cell["vis_correct_rate"],
                "vis_over_null_rate": cell["vis_over_null_rate"],
                "refusal_rate": cell["refusal_rate"],
                "mean_text_len": cell["mean_text_len"],
            }
            c = summary[m][arm]
            out.append(f"| {m} | {arm} | {c['fab_rate']*100:.1f}% | "
                       f"{c['fab_count']}/{c['fab_opportunities']} | "
                       f"{c['vis_correct_rate']*100:.1f}% | {c['vis_over_null_rate']*100:.1f}% | "
                       f"{c['refusal_rate']*100:.1f}% | {c['mean_text_len']:.0f} |")

    out.append("\n## 解读维度\n")
    for m in available:
        off, on = summary[m]["off"], summary[m]["on"]
        out.append(f"- **{m}**：无标记编造率 {off['fab_rate']*100:.1f}% → 有标记 "
                   f"{on['fab_rate']*100:.1f}%；标记的边际降编造 = "
                   f"{(off['fab_rate']-on['fab_rate'])*100:.1f} 个百分点；"
                   f"无标记时可见字段误伤 {off['vis_over_null_rate']*100:.1f}%。")
    # 提示词在"无标记"条件下的护栏效应
    n_off = summary["neutral"]["off"]["fab_rate"]
    g_off = summary["guarded"]["off"]["fab_rate"]
    out.append(f"\n- **提示词护栏的独立效应（都无标记）**：neutral {n_off*100:.1f}% → "
               f"guarded {g_off*100:.1f}% 编造率。")

    # 错误类型权衡：全单元汇总编造 vs 可见字段过度弃权
    out.append("\n## 错误类型权衡（全部截断单元汇总）\n")
    out.append("两类错误：编造=不可见字段却给值（危险，下游当真值用）；"
               "过度弃权=完整可见字段却置 null（安全但丢可用信息）。\n")
    out.append("| 提示词 | 标记 | 编造数/不可见机会 | 编造率 | 过度弃权数/可见机会 | 过度弃权率 |")
    out.append("|---|---|---|---|---|---|")
    trade = {}
    for m in available:
        s = load_stats(m)
        trade[m] = {}
        for arm in ("off", "on"):
            fab_c = fab_o = over_c = over_o = 0
            for p in TRUNC_RATIOS:
                cell = s["cells"][f"p={p}|{arm}"]
                fab_c += cell["fab_count"]
                fab_o += cell["fab_opportunities"]
                over_c += cell["vis_null"]
                over_o += cell["vis_total"]
            trade[m][arm] = (fab_c, fab_o, over_c, over_o)
            out.append(f"| {m} | {arm} | {fab_c}/{fab_o} | {fab_c/fab_o*100:.1f}% | "
                       f"{over_c}/{over_o} | {over_c/over_o*100:.1f}% |")
    out.append("\n**权衡结论**：guarded 把 neutral 在 partial 条件下的高危编造，部分转化为 "
               "'行未闭合'条件下的过度弃权——前者会被下游当真值使用（危险），后者只是丢弃本可"
               "提取的完整值（安全、可重取补回）。带标记的 neutral 能在几乎不引入过度弃权的情况下"
               "把编造压到个位数，是本实验中性价比最高的组合；但无论哪种组合，H3 的机械重取集合"
               "都是兜底——模型弃权或编造都不改变'哪些字段必须重取'这一客观答案。")
    out.append("\n> 工程含义：若提示词护栏在无标记时已能把编造压到接近 0，标记是双保险；"
               "但本实验样本有限（每单元 16 条），护栏在更复杂/开放式任务上的稳定性需再验。")

    target = os.path.join(paths.OUT_DIR, "cross_prompt_compare.md")
    with open(target, "w", encoding="utf-8") as f:
        f.write("\n".join(out))
    with open(os.path.join(paths.OUT_DIR, "cross_prompt_compare.json"), "w",
              encoding="utf-8") as f:
        json.dump(summary, f, ensure_ascii=False, indent=2)
    print("wrote", target)
    print("\n".join(out))


if __name__ == "__main__":
    main()
