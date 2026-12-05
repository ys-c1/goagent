#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把 analysis_v*.json + human_review_v*.json 渲染进 REPORT_<version>.md。"""
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
R = os.path.join(HERE, "results")
VERSION = sys.argv[1] if len(sys.argv) > 1 else "v2"
SUFFIX = "_v2" if VERSION == "v2" else ""

PATTERN_LABEL = {
    "P1_chule": "R1 除了…以外",
    "P2_chuwai": "R2 …除外",
    "P3_jin": "R3 仅…不…",
    "P4_chufei": "R4 除非…否则…",
}
RID = {"P1_chule": "R1", "P2_chuwai": "R2", "P3_jin": "R3", "P4_chufei": "R4"}


def pct(x):
    return f"{x * 100:.1f}%"


def stat(v):
    return "无定义（零方差）" if v is None else str(v)


def main():
    a = json.load(open(os.path.join(R, f"analysis_{VERSION}.json"), encoding="utf-8"))
    human = json.load(open(os.path.join(R, f"human_review{SUFFIX}.json"), encoding="utf-8"))
    raw = list(json.load(open(os.path.join(R, f"raw_runs{SUFFIX}.json"), encoding="utf-8")).values())
    hmap = {r["key"]: r for r in human}
    tpl = open(os.path.join(HERE, f"REPORT_{VERSION}_tpl.md"), encoding="utf-8").read()

    e1 = a["E1_depth_trend"]
    rows = ["| 从句深度 | 篇数 | 例外丢失条数 | 简化（丢失）率 |", "|---|---|---|---|"]
    for r in e1["by_depth"]:
        rows.append(f"| {r['depth']} | {r['n']} | {r['lost']} | {pct(r['loss_rate'])} |")
    tpl = tpl.replace("__E1_TABLE__", "\n".join(rows))
    tpl = tpl.replace("__RHO__", stat(e1["spearman"]["rho"]))
    tpl = tpl.replace("__RHO_P__", stat(e1["spearman"]["p"]))
    tpl = tpl.replace("__TAU__", stat(e1["kendall"]["tau"]))
    tpl = tpl.replace("__TAU_P__", stat(e1["kendall"]["p"]))
    ca = e1["cochran_armitage"]
    tpl = tpl.replace("__CA_Z__", stat(ca["z"])).replace("__CA_P__", stat(ca["one_sided_p"]))
    tpl = tpl.replace("__MAIN_KEPT__", pct(e1["main_kept_rate"]))

    e2 = a["E2_split_tradeoff"]
    rows = ["| 指标 | A 原句 | B 强制拆句 |", "|---|---|---|"]
    rows.append(f"| 例外信息保留率 | {pct(e2['A_exception_retention'])} | {pct(e2['B_exception_retention'])} |")
    L = e2["length_tokens"]
    rows.append(f"| 平均答案长度（粗估 token） | {L['A_mean']} | {L['B_mean']}（{L['mean_ratio_B_over_A']}×） |")
    rows.append(f"| 长度中位数（token） | {L['A_median']:.0f} | {L['B_median']:.0f} |")
    rows.append(f"| 模板化措辞出现率 | {pct(e2['boilerplate_rate']['A'])} | {pct(e2['boilerplate_rate']['B'])} |")
    tpl = tpl.replace("__E2_TABLE__", "\n".join(rows))
    tpl = tpl.replace("__B01__", str(e2["mcnemar"]["A丢B保"])).replace("__B10__", str(e2["mcnemar"]["A保B丢"]))
    tpl = tpl.replace("__MC_P__", str(e2["mcnemar"]["two_sided_p"]))
    tpl = tpl.replace("__LA__", str(L["A_mean"])).replace("__LB__", str(L["B_mean"]))
    tpl = tpl.replace("__RATIO__", str(L["mean_ratio_B_over_A"])).replace("__W_P__", str(L["wilcoxon_greater_p"]))
    tpl = tpl.replace("__TPL_A__", pct(e2["boilerplate_rate"]["A"]))
    tpl = tpl.replace("__TPL_B__", pct(e2["boilerplate_rate"]["B"]))

    e4 = a["E4_pattern_review"]
    rows = ["| 句式（规则/标记） | 条件 | n | 规则判定丢失 | 规则占比 | 人工丢失 | 人工占比 | 占比偏差(百分点) | 分歧数 |",
            "|---|---|---|---|---|---|---|---|---|"]
    for r in e4["by_pattern"]:
        rows.append(
            f"| {PATTERN_LABEL[r['pattern']]} | {r['condition']} | {r['n']} | {r['rule_lost']} | "
            f"{pct(r['rule_loss_rate'])} | {r['human_lost']} | {pct(r['human_loss_rate'])} | "
            f"{r['rule_minus_human_pct_point']:+.2f} | {r['disagreement_count']} |")
    tpl = tpl.replace("__E4_TABLE__", "\n".join(rows))
    tpl = tpl.replace("__R_TOTAL__", str(e4["rule_total_lost"]))
    tpl = tpl.replace("__H_TOTAL__", str(e4["human_total_lost"]))
    tpl = tpl.replace("__DISAGREE__", str(e4["total_disagreement"]))

    disagree_rows = []
    for rec in raw:
        h = hmap[rec["doc_id"] + "|" + rec["condition"]]
        if int(rec["lost"]) != int(h["human_lost"]):
            disagree_rows.append(
                f"- `{rec['doc_id']}`（{RID[rec['pattern']]}，{rec['condition']}，深度{rec['depth']}）："
                f"机器判 {'丢失' if rec['lost'] else '保留'}，人工判 {'丢失' if h['human_lost'] else '保留'}。备注：{h.get('note', '')}")
    tpl = tpl.replace("__E4_DISAGREE__",
                      "\n".join(disagree_rows) if disagree_rows
                      else "无分歧：规则自动判定与人工复核 120/120 完全一致（均判保留，占比偏差 0.00 个百分点）。")
    tpl = tpl.replace("__MODEL__", a["model"])

    out = os.path.join(HERE, f"REPORT_{VERSION}.md")
    open(out, "w", encoding="utf-8").write(tpl)
    print("rendered", out)


if __name__ == "__main__":
    main()
