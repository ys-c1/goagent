#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""统计分析：四个证明目标对应四张表。

E1 简化率与从句深度：A 条件按 depth 的丢失率 + 趋势检验（Spearman / Cochran-Armitage）
E2 拆句保信息但更啰嗦：A vs B 的保留率（McNemar）、长度（Wilcoxon）、冗余指标
E3 规则集清单：规则数 = 可识别例外标记数（数据来自 rules.py 自检）
E4 四句式丢失与人工复核：规则判定 vs 人工裁定的条数、句式、规则、占比偏差
"""
import json
import os
import sys
from collections import defaultdict

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import numpy as np
from scipy import stats

HERE = os.path.dirname(os.path.abspath(__file__))
VERSION = sys.argv[1] if len(sys.argv) > 1 else "v1"
RUNS = os.path.join(HERE, "results", f"raw_runs{'_v2' if VERSION == 'v2' else ''}.json")
HUMAN = os.path.join(HERE, "results", f"human_review{'_v2' if VERSION == 'v2' else ''}.json")
OUT = os.path.join(HERE, "results", f"analysis_{VERSION}.json")

PATTERN_RULE = {
    "P1_chule": ("R1", "除了…以外"),
    "P2_chuwai": ("R2", "…除外"),
    "P3_jin": ("R3", "仅…不…"),
    "P4_chufei": ("R4", "除非…否则…"),
}


def load():
    recs = list(json.load(open(RUNS, encoding="utf-8")).values())
    human = {}
    if os.path.exists(HUMAN):
        human = {r["doc_id"] + "|" + r["condition"]: r for r in
                 json.load(open(HUMAN, encoding="utf-8"))}
    return recs, human


def cochran_armitage(depths, lost):
    """二分类结局随有序水平的趋势检验，返回 z 与单侧 p（趋势上升）。"""
    levels = sorted(set(depths))
    n = np.array([sum(1 for d in depths if d == k) for k in levels], dtype=float)
    x = np.array([sum(1 for d, l in zip(depths, lost) if d == k and l) for k in levels],
                 dtype=float)
    w = np.array(levels, dtype=float)
    p_bar = x.sum() / n.sum()
    num = (w * (x - n * p_bar)).sum()
    den = np.sqrt(p_bar * (1 - p_bar) * (n * (w - (n * w).sum() / n.sum()) ** 2).sum())
    z = num / den if den > 0 else 0.0
    return float(z), float(1 - stats.norm.cdf(z))


def mcnemar(a_lost, b_lost):
    """配对二分类：b01=A丢B保，b10=A保B丢；返回 OR 方向与双侧 p（精确二项）。"""
    b01 = sum(1 for a, b in zip(a_lost, b_lost) if a and not b)
    b10 = sum(1 for a, b in zip(a_lost, b_lost) if not a and b)
    disc = b01 + b10
    if disc == 0:
        return b01, b10, 1.0
    p = 2 * stats.binom.cdf(min(b01, b10), disc, 0.5)
    return b01, b10, min(1.0, p)


def main():
    recs, human = load()
    A = sorted((r for r in recs if r["condition"] == "A_orig"), key=lambda r: r["doc_id"])
    B = sorted((r for r in recs if r["condition"] == "B_split"), key=lambda r: r["doc_id"])
    assert len(A) == len(B) == 60, (len(A), len(B))

    # ---------- E1：简化（丢失）率 × 从句深度 ----------
    e1 = {"by_depth": [], "n_per_depth": 20}
    for dep in (1, 2, 3):
        rows = [r for r in A if r["depth"] == dep]
        lost = sum(r["lost"] for r in rows)
        e1["by_depth"].append({
            "depth": dep, "n": len(rows), "lost": lost,
            "loss_rate": round(lost / len(rows), 4),
        })
    depths = [r["depth"] for r in A]
    lost_flags = [1 if r["lost"] else 0 for r in A]
    if len(set(lost_flags)) < 2:
        # 零方差：全部丢失或全部保留，相关系数无定义——这本身就是“无深度趋势”的结论
        e1["spearman"] = {"rho": None, "p": None, "note": "结局零方差，相关系数无定义（无趋势可估）"}
        e1["kendall"] = {"tau": None, "p": None, "note": "结局零方差，相关系数无定义"}
        e1["cochran_armitage"] = {"z": None, "one_sided_p": None,
                                  "note": "各深度丢失数全为 0，趋势检验无信号"}
    else:
        rho, p_rho = stats.spearmanr(depths, lost_flags)
        tau, p_tau = stats.kendalltau(depths, lost_flags)
        z_ca, p_ca = cochran_armitage(depths, [bool(v) for v in lost_flags])
        e1["spearman"] = {"rho": round(float(rho), 4), "p": round(float(p_rho), 6)}
        e1["kendall"] = {"tau": round(float(tau), 4), "p": round(float(p_tau), 6)}
        e1["cochran_armitage"] = {"z": round(z_ca, 4), "one_sided_p": round(p_ca, 6)}
    e1["main_kept_rate"] = round(sum(r["main_kept"] for r in A) / len(A), 4)

    # ---------- E2：拆句保信息 vs 啰嗦 ----------
    a_lost = [r["lost"] for r in A]
    b_lost = [r["lost"] for r in B]
    b01, b10, p_mc = mcnemar(a_lost, b_lost)
    a_len = np.array([r["tokens_est"] for r in A], dtype=float)
    b_len = np.array([r["tokens_est"] for r in B], dtype=float)
    w_stat, p_w = stats.wilcoxon(b_len, a_len, alternative="greater")
    e2 = {
        "A_exception_retention": round(1 - sum(a_lost) / len(a_lost), 4),
        "B_exception_retention": round(1 - sum(b_lost) / len(b_lost), 4),
        "mcnemar": {"A丢B保": b01, "A保B丢": b10, "two_sided_p": round(p_mc, 6)},
        "length_tokens": {
            "A_mean": round(float(a_len.mean()), 2), "B_mean": round(float(b_len.mean()), 2),
            "A_median": float(np.median(a_len)), "B_median": float(np.median(b_len)),
            "mean_ratio_B_over_A": round(float(b_len.mean() / a_len.mean()), 4),
            "wilcoxon_greater_p": round(float(p_w), 6),
        },
        "length_chars": {
            "A_mean": round(float(np.mean([r["chars"] for r in A])), 2),
            "B_mean": round(float(np.mean([r["chars"] for r in B])), 2),
        },
    }
    # 冗余量化：B 答案中模板化例外措辞“例外情况/适用范围/不适用上述规则”的出现率
    tpl = ("例外情况", "适用范围", "不适用上述规则")
    e2["boilerplate_rate"] = {
        "A": round(sum(any(t in r["answer"] for t in tpl) for r in A) / len(A), 4),
        "B": round(sum(any(t in r["answer"] for t in tpl) for r in B) / len(B), 4),
    }

    # ---------- E3：规则集 ----------
    import rules
    e3 = {"marker_count": len(rules.MARKERS), "rule_count": len(rules.RULES),
          "markers": rules.MARKERS,
          "rules": [{"rule_id": r.rule_id, "marker": r.marker} for r in rules.RULES],
          "equal": len(rules.MARKERS) == len(rules.RULES)}

    # ---------- E4：四句式 × 规则/人工 ----------
    e4 = {"human_available": bool(human), "by_pattern": []}
    for p in ("P1_chule", "P2_chuwai", "P3_jin", "P4_chufei"):
        rid, marker = PATTERN_RULE[p]
        for cond, rows in (("A_orig", [r for r in A if r["pattern"] == p]),
                           ("B_split", [r for r in B if r["pattern"] == p])):
            rule_lost = sum(r["lost"] for r in rows)
            row = {
                "pattern": p, "rule_id": rid, "marker": marker, "condition": cond,
                "n": len(rows), "rule_lost": rule_lost,
                "rule_loss_rate": round(rule_lost / len(rows), 4),
            }
            if human:
                h = [human[r["doc_id"] + "|" + r["condition"]] for r in rows]
                h_lost = sum(1 for x in h if x["human_lost"])
                disagree = sum(1 for r in rows
                               if int(r["lost"]) != int(human[r["doc_id"] + "|" + r["condition"]]["human_lost"]))
                row.update({
                    "human_lost": h_lost,
                    "human_loss_rate": round(h_lost / len(rows), 4),
                    "rule_minus_human_pct_point": round(
                        (rule_lost - h_lost) / len(rows) * 100, 2),
                    "disagreement_count": disagree,
                })
            e4["by_pattern"].append(row)
    if human:
        all_rows = A + B
        e4["total_disagreement"] = sum(
            int(r["lost"]) != int(human[r["doc_id"] + "|" + r["condition"]]["human_lost"])
            for r in all_rows)
        e4["rule_total_lost"] = sum(int(r["lost"]) for r in all_rows)
        e4["human_total_lost"] = sum(
            human[r["doc_id"] + "|" + r["condition"]]["human_lost"] for r in all_rows)

    result = {"version": VERSION, "E1_depth_trend": e1, "E2_split_tradeoff": e2,
              "E3_rule_set": e3, "E4_pattern_review": e4,
              "n_docs": 60, "model": os.environ.get("EXP_MODEL", "auto_model/urm")}
    with open(OUT, "w", encoding="utf-8") as f:
        json.dump(result, f, ensure_ascii=False, indent=1)
    print(f"wrote {OUT}")
    print(json.dumps({"E1": e1["by_depth"], "E2_retention": [
        e2["A_exception_retention"], e2["B_exception_retention"]],
        "E2_len": [e2["length_tokens"]["A_mean"], e2["length_tokens"]["B_mean"]]},
        ensure_ascii=False))


if __name__ == "__main__":
    main()
