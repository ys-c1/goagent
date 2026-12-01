#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""结算单近重复去重：字符重叠率阈值实验（可复现，单一入口）。

语料与人工标注见 analysis/corpus_data.py（78 块，三档模板化，单元级标签）。
产出（artifacts/experiment/ 与 internal/dedup/testdata/）：
  blocks.json / annotations.csv / pair_ledger.csv
  threshold_eval.csv / threshold_sweep_full.csv / summary.json / results_tables.md
  fig_distribution.png / fig_curves_interval.png
  overlap_cases.json（供 Go 包 TestOverlapCrossCheckPython 双实现互验）

用法：python3 analysis/run_experiment.py
"""
from __future__ import annotations

import csv
import json
import random
import sys
from collections import defaultdict
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager
from matplotlib.lines import Line2D

sys.path.insert(0, str(Path(__file__).parent))
from dedup_metric import overlap, char_jaccard  # noqa: E402
from corpus_data import UNITS, STRATA_META  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "artifacts" / "experiment"
TESTDATA = ROOT / "internal" / "dedup" / "testdata"
OUT.mkdir(parents=True, exist_ok=True)
TESTDATA.mkdir(parents=True, exist_ok=True)

THRESHOLDS = [0.60, 0.70, 0.80, 0.90]
GRID = [round(0.30 + 0.005 * i, 3) for i in range(137)]  # 0.30 .. 0.985
MISS_BUDGET = 2  # 任务规定：漏删超过两对即须在报告中写出阈值/块数/占比偏差

# 参考调色板（dataviz 校验通过的默认 categorical 槽位，蓝/橙相邻对 ALL PASS）
C_DUP = "#2a78d6"
C_COMP = "#eb6834"
C_GRAY = "#52514e"
C_GRID = "#e5e4df"
C_GREEN = "#008300"
C_SURFACE = "#fcfcfb"

# ---------------------------------------------------------------------------
# 1) 120 字示例四块（报告 0.6/0.9 锚点演示；断言恰好 120 字符）
# ---------------------------------------------------------------------------
EXAMPLE = {
    "B0": "客户：您二〇二六年十一月结算单（JS2026110086）已生成，"
          "结算周期为十一月一日至三十日，本期应付人民币壹万贰仟叁佰肆拾伍元陆角柒分"
          "（¥12345.67），请于十二月十五日前付至平台账户；"
          "有异议请于收单后五个工作日内联系结算专员核实。",
    "B2": "客户您好：您2026年11月结算单（JS2026110086）已出具，"
          "结算周期自11月1日至30日，本期应付款壹万贰仟叁佰肆拾伍元陆角柒分"
          "（¥12345.67），请在12月15日前付入平台账户；"
          "有异议请于收单后五个工作日内联系结算专员核对。",
    "B3": "尊敬的客户：您二〇二六年十月结算单（JS2026100052）已生成，"
          "结算周期为十月一日至十月三十一日，本期应付人民币玖仟捌佰贰拾元叁角整"
          "（¥9820.30），请于十一月十五日之前付至平台账户；"
          "有异议请于收单后五个工作日内联系结算专员核实。",
}
EXAMPLE["B1"] = EXAMPLE["B0"]  # 逐字拷贝（投诉中“同一段三遍”的另外两份）
for _k in ("B0", "B1", "B2", "B3"):
    assert len(EXAMPLE[_k]) == 120, (_k, len(EXAMPLE[_k]))

STRATA = STRATA_META


# ---------------------------------------------------------------------------
# 2) 从人工标注单元组装块表
# ---------------------------------------------------------------------------
def build_corpus():
    blocks, units = [], []
    rho_of = {s["key"]: s["rho"] for s in STRATA}
    for skey, uid, kind, items in UNITS:
        members = []
        for idx, (role, text) in enumerate(items):
            bid = f"{uid}-{idx}" if len(items) > 1 or kind != "unique" else uid
            # unique 单元只有一块，直接用单元 ID 作块 ID，便于阅读
            if kind == "unique":
                bid = uid
            blocks.append({"id": bid, "stratum": skey, "rho": rho_of[skey],
                           "unit": uid, "role": role, "text": text, "length": len(text)})
            members.append(bid)
        units.append({"unit": uid, "stratum": skey, "kind": kind, "members": members})
    return blocks, units


# ---------------------------------------------------------------------------
# 3) 并查集聚类（与 Go internal/dedup.Groups 同语义：ov≥τ 连边、连通分量成簇）
# ---------------------------------------------------------------------------
class DSU:
    def __init__(self, n):
        self.p = list(range(n))
        self.sz = [1] * n

    def find(self, x):
        while self.p[x] != x:
            self.p[x] = self.p[self.p[x]]
            x = self.p[x]
        return x

    def union(self, a, b):
        ra, rb = self.find(a), self.find(b)
        if ra == rb:
            return
        if self.sz[ra] < self.sz[rb]:
            ra, rb = rb, ra
        self.p[rb] = ra
        self.sz[ra] += self.sz[rb]


def cluster_indices(texts, tau):
    n = len(texts)
    dsu = DSU(n)
    for i in range(n):
        for j in range(i + 1, n):
            if overlap(texts[i], texts[j]) >= tau:
                dsu.union(i, j)
    groups = defaultdict(list)
    for i in range(n):
        groups[dsu.find(i)].append(i)
    return list(groups.values())


def same_cluster_set(groups):
    m = set()
    for g in groups:
        for a_i, a in enumerate(g):
            for b in g[a_i + 1:]:
                m.add((min(a, b), max(a, b)))
    return m


# ---------------------------------------------------------------------------
# 4) 评估：全块对台账 + 阈值网格指标 + 搭配区间
# ---------------------------------------------------------------------------
def evaluate(blocks, units):
    by_stratum = defaultdict(list)
    for b in blocks:
        by_stratum[b["stratum"]].append(b)
    unit_by_id = {u["unit"]: u for u in units}
    block_by_id = {b["id"]: b for b in blocks}

    curated = []  # (stratum, id_i, id_j, label, unit)
    for u in units:
        mem = u["members"]
        label = "dup" if u["kind"] == "dup" else ("complement" if u["kind"] == "complement" else "unique")
        for a in range(len(mem)):
            for b in range(a + 1, len(mem)):
                curated.append((u["stratum"], mem[a], mem[b], label, u["unit"]))

    ledger, eval_rows, intervals = [], [], []

    for s in STRATA:
        k = s["key"]
        sb = by_stratum[k]
        idx_of = {b["id"]: i for i, b in enumerate(sb)}
        texts = [b["text"] for b in sb]
        n = len(sb)

        pair_records = []
        for i in range(n):
            for j in range(i + 1, n):
                ui, uj = sb[i]["unit"], sb[j]["unit"]
                if ui == uj:
                    uk = unit_by_id[ui]["kind"]
                    label = "dup" if uk == "dup" else ("complement" if uk == "complement" else "unique")
                else:
                    label = "unrelated"
                pair_records.append({
                    "stratum": k, "i": i, "j": j,
                    "id_i": sb[i]["id"], "id_j": sb[j]["id"],
                    "unit_i": ui, "unit_j": uj, "label": label,
                    "overlap": round(overlap(texts[i], texts[j]), 6),
                    "char_jaccard": round(char_jaccard(texts[i], texts[j]), 6),
                })

        cluster_cache = {tau: same_cluster_set(cluster_indices(texts, tau)) for tau in GRID}

        def same_at(tau, ida, idb):
            i, j = idx_of[ida], idx_of[idb]
            return (min(i, j), max(i, j)) in cluster_cache[tau]

        dup_pairs = [c for c in curated if c[0] == k and c[3] == "dup"]
        comp_pairs = [c for c in curated if c[0] == k and c[3] == "complement"]
        gt_dup_blocks = sum(1 for b in sb if unit_by_id[b["unit"]]["kind"] == "dup")

        for tau in GRID:
            scm = cluster_cache[tau]
            groups = cluster_indices(texts, tau)  # 仅用于簇计数（缓存集合不含簇大小）
            missed = sum(1 for _, a, b, _, _ in dup_pairs if not same_at(tau, a, b))
            wrong = sum(1 for _, a, b, _, _ in comp_pairs if same_at(tau, a, b))
            unrelated_merged = sum(1 for r in pair_records
                                   if r["label"] == "unrelated" and (r["i"], r["j"]) in scm)
            dup_clusters = [g for g in groups if len(g) >= 2]
            det_blocks = {i for g in dup_clusters for i in g}
            row = {
                "scope": k, "rho": s["rho"], "tau": tau, "n_blocks": n,
                "gt_dup_pairs": len(dup_pairs), "gt_comp_pairs": len(comp_pairs),
                "missed_dup_pairs": missed, "wrong_comp_pairs": wrong,
                "unrelated_merged_pairs": unrelated_merged,
                "dup_clusters": len(dup_clusters),
                "detected_dup_blocks": len(det_blocks),
                "removed_blocks": sum(len(g) - 1 for g in dup_clusters),
                "gt_dup_blocks": gt_dup_blocks,
                "pred_dup_ratio": round(len(det_blocks) / n, 4),
                "manual_dup_ratio": round(gt_dup_blocks / n, 4),
                "ratio_dev_pp": round((len(det_blocks) - gt_dup_blocks) / n * 100, 2),
            }
            eval_rows.append(row)

        for r in pair_records:
            for tau in THRESHOLDS:
                r[f"edge_{tau:.2f}"] = int(r["overlap"] >= tau)
                r[f"cluster_{tau:.2f}"] = int((r["i"], r["j"]) in cluster_cache[tau])
            ledger.append(r)

        # —— 重叠率与召回损失搭配区间（预注册定义）——
        # 预算：漏删真重复对 ≤ MISS_BUDGET(=2) 对。
        # 漏删数 M(τ)=#{dup ov<τ} 随 τ 单调不减；τ* 取第 3 小的重复对重叠 d_(3)，
        # 此时恰有最低的 2 对（最重的两次改写）处于漏删边缘。
        dup_ovs = sorted(overlap(block_by_id[a]["text"], block_by_id[b]["text"])
                         for st, a, b, lab, _ in curated if st == k and lab == "dup")
        comp_ovs = sorted(overlap(block_by_id[a]["text"], block_by_id[b]["text"])
                          for st, a, b, lab, _ in curated if st == k and lab == "complement")
        tau_star = round(dup_ovs[MISS_BUDGET], 3)
        m_at_06 = sum(1 for o in dup_ovs if o < 0.60)
        # 互补侧保护下限 τ†：误删互补对 ≤2 的最低阈值（第 3 小互补重叠处）
        tau_dag = round(comp_ovs[MISS_BUDGET], 3)
        joint_lo = round(max(0.60, tau_dag), 3)
        intervals.append({
            "stratum": k, "name": s["name"], "rho": s["rho"],
            "desc": s["desc"],
            "dup_overlaps": [round(x, 4) for x in dup_ovs],
            "comp_overlaps": [round(x, 4) for x in comp_ovs],
            "missed_at_0.60": m_at_06,
            "tau_star": tau_star, "K_lo": 0.60, "K_hi": tau_star,
            "K_width": round(tau_star - 0.60, 3),
            "tau_dagger_comp": tau_dag,
            "joint_lo": joint_lo, "joint_hi": tau_star,
            "joint_width": round(max(0.0, tau_star - joint_lo), 3),
        })

    pooled = []
    for tau in GRID:
        rs = [r for r in eval_rows if r["tau"] == tau]
        agg = {"scope": "pooled", "tau": tau}
        for col in ["n_blocks", "gt_dup_pairs", "gt_comp_pairs", "missed_dup_pairs",
                    "wrong_comp_pairs", "unrelated_merged_pairs", "dup_clusters",
                    "detected_dup_blocks", "removed_blocks", "gt_dup_blocks"]:
            agg[col] = sum(r[col] for r in rs)
        agg["pred_dup_ratio"] = round(agg["detected_dup_blocks"] / agg["n_blocks"], 4)
        agg["manual_dup_ratio"] = round(agg["gt_dup_blocks"] / agg["n_blocks"], 4)
        agg["ratio_dev_pp"] = round(
            (agg["detected_dup_blocks"] - agg["gt_dup_blocks"]) / agg["n_blocks"] * 100, 2)
        pooled.append(agg)

    return ledger, eval_rows, pooled, intervals, curated


# ---------------------------------------------------------------------------
# 5) 落盘
# ---------------------------------------------------------------------------
LEDGER_FIELDS = ["stratum", "i", "j", "id_i", "id_j", "unit_i", "unit_j", "label",
                 "overlap", "char_jaccard"] + \
                [f"edge_{t:.2f}" for t in THRESHOLDS] + [f"cluster_{t:.2f}" for t in THRESHOLDS]
EVAL_FIELDS = ["scope", "rho", "tau", "n_blocks", "gt_dup_pairs", "gt_comp_pairs",
               "missed_dup_pairs", "wrong_comp_pairs", "unrelated_merged_pairs",
               "dup_clusters", "detected_dup_blocks", "removed_blocks",
               "gt_dup_blocks", "pred_dup_ratio", "manual_dup_ratio", "ratio_dev_pp"]


def write_outputs(blocks, units, ledger, eval_rows, pooled, intervals, curated):
    (OUT / "blocks.json").write_text(json.dumps(blocks, ensure_ascii=False, indent=2), encoding="utf-8")
    with open(OUT / "annotations.csv", "w", newline="", encoding="utf-8-sig") as f:
        w = csv.DictWriter(f, fieldnames=["id", "stratum", "rho", "unit", "role", "length", "text"])
        w.writeheader()
        w.writerows(blocks)
    with open(OUT / "pair_ledger.csv", "w", newline="", encoding="utf-8-sig") as f:
        w = csv.DictWriter(f, fieldnames=LEDGER_FIELDS)
        w.writeheader()
        w.writerows(ledger)
    with open(OUT / "threshold_eval.csv", "w", newline="", encoding="utf-8-sig") as f:
        w = csv.DictWriter(f, fieldnames=EVAL_FIELDS)
        w.writeheader()
        w.writerows([r for r in eval_rows if r["tau"] in THRESHOLDS])
        w.writerows([r for r in pooled if r["tau"] in THRESHOLDS])
    with open(OUT / "threshold_sweep_full.csv", "w", newline="", encoding="utf-8-sig") as f:
        w = csv.DictWriter(f, fieldnames=EVAL_FIELDS)
        w.writeheader()
        w.writerows(eval_rows)
        w.writerows(pooled)

    # Go 跨语言互验用例：示例 6 对 + 全部人工标注 curated 对
    cases = []
    ex = list(EXAMPLE.items())
    for i in range(len(ex)):
        for j in range(i + 1, len(ex)):
            (na, a), (nb, b) = ex[i], ex[j]
            cases.append({"name": f"example-{na}-{nb}", "a": a, "b": b,
                          "ov": round(overlap(a, b), 12)})
    bmap = {b["id"]: b for b in blocks}
    for st, ia, ib, lab, unit in curated:
        cases.append({"name": f"{st}-{lab}-{ia}-{ib}", "a": bmap[ia]["text"],
                      "b": bmap[ib]["text"], "ov": round(overlap(bmap[ia]["text"], bmap[ib]["text"]), 12)})
    (TESTDATA / "overlap_cases.json").write_text(json.dumps(cases, ensure_ascii=False, indent=1),
                                                 encoding="utf-8")
    (OUT / "overlap_cases_copy.json").write_text(json.dumps(cases, ensure_ascii=False, indent=1),
                                                 encoding="utf-8")

    summary = {
        "n_blocks": len(blocks), "n_strata": len(STRATA),
        "n_curated_pairs": len(curated),
        "n_dup_pairs": sum(1 for c in curated if c[3] == "dup"),
        "n_comp_pairs": sum(1 for c in curated if c[3] == "complement"),
        "example_overlaps": {f"{a}-{b}": round(overlap(EXAMPLE[a], EXAMPLE[b]), 4)
                             for a, b in [("B0", "B1"), ("B0", "B2"), ("B0", "B3"), ("B2", "B3")]},
        "threshold_groups_pooled": [r for r in pooled if r["tau"] in THRESHOLDS],
        "threshold_groups_by_stratum": [r for r in eval_rows if r["tau"] in THRESHOLDS],
        "intervals": intervals,
    }
    (OUT / "summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8")
    write_markdown(pooled, intervals)
    return summary


def md_table(rows):
    cols = list(rows[0].keys())
    lines = ["| " + " | ".join(cols) + " |", "|" + "---|" * len(cols)]
    for r in rows:
        lines.append("| " + " | ".join(str(r[c]) for c in cols) + " |")
    return "\n".join(lines)


def write_markdown(pooled, intervals):
    L = ["# 实验结果表（run_experiment.py 自动生成）\n"]
    L.append("## 四组阈值 · 池化\n")
    rows = []
    for r in pooled:
        if r["tau"] in THRESHOLDS:
            rows.append({
                "τ": f"{r['tau']:.2f}",
                "判定重复块数": r["detected_dup_blocks"],
                "人工标注重复块数": r["gt_dup_blocks"],
                "判定重复块占比": f"{r['pred_dup_ratio'] * 100:.1f}%",
                "标注重复块占比": f"{r['manual_dup_ratio'] * 100:.1f}%",
                "占比偏差(pp)": f"{r['ratio_dev_pp']:+.2f}",
                "漏删真重复对": r["missed_dup_pairs"],
                "误删互补对": r["wrong_comp_pairs"],
                "跨组误并对": r["unrelated_merged_pairs"],
                "重复簇数": r["dup_clusters"],
                "移除块数": r["removed_blocks"],
            })
    L.append(md_table(rows))
    L.append("\n## 分档搭配区间（漏删预算 ≤2 对）\n")
    irows = [{
        "模板档": f"{iv['name']} ρ={iv['rho']}",
        "9个重复对重叠(升序)": "/".join(f"{x:.2f}" for x in iv["dup_overlaps"]),
        "4个互补对重叠(升序)": "/".join(f"{x:.2f}" for x in iv["comp_overlaps"]),
        "M(0.60)漏删": iv["missed_at_0.60"],
        "τ*上限 d(3)": f"{iv['tau_star']:.3f}",
        "搭配区间K": f"[{iv['K_lo']:.2f}, {iv['K_hi']:.2f}]",
        "K宽度": f"{iv['K_width']:.2f}",
        "互补下限τ†": f"{iv['tau_dagger_comp']:.3f}",
        "双约束可行窗": f"[{iv['joint_lo']:.2f},{iv['joint_hi']:.2f}]/{iv['joint_width']:.2f}",
    } for iv in intervals]
    L.append(md_table(irows))
    L.append("\n## 漏删超两对的阈值告警（任务要求逐项写出）\n")
    warn = [r for r in pooled if r["tau"] in THRESHOLDS and r["missed_dup_pairs"] > MISS_BUDGET]
    wrows = [{
        "阈值τ": f"{r['tau']:.2f}",
        "判定重复块数": r["detected_dup_blocks"],
        "人工标注重复块数": r["gt_dup_blocks"],
        "占比偏差(pp)": f"{r['ratio_dev_pp']:+.2f}",
        "漏删对数": r["missed_dup_pairs"],
        "误删互补对": r["wrong_comp_pairs"],
    } for r in warn]
    L.append(md_table(wrows) if wrows else "无")
    (OUT / "results_tables.md").write_text("\n".join(L) + "\n", encoding="utf-8")


# ---------------------------------------------------------------------------
# 6) 图表（遵循 dataviz：固定实体色、单轴、细标记、直接标注、CJK 字体）
# ---------------------------------------------------------------------------
def setup_font():
    fp = Path("/home/ys/.local/share/fonts/NotoSansCJKsc-Regular.ttf")
    if fp.exists():
        font_manager.fontManager.addfont(str(fp))
    plt.rcParams["font.sans-serif"] = ["Noto Sans CJK SC", "DejaVu Sans"]
    plt.rcParams["axes.unicode_minus"] = False
    plt.rcParams["axes.edgecolor"] = C_GRID
    plt.rcParams["axes.labelcolor"] = C_GRAY
    plt.rcParams["text.color"] = "#0b0b0b"
    plt.rcParams["xtick.color"] = C_GRAY
    plt.rcParams["ytick.color"] = C_GRAY


def fig_distribution(intervals):
    setup_font()
    fig, axes = plt.subplots(1, 3, figsize=(13.5, 4.8), sharey=True, facecolor=C_SURFACE)
    rng = random.Random(20261202)
    for ax, iv in zip(axes, intervals):
        ax.set_facecolor(C_SURFACE)
        ax.axvspan(0.60, iv["tau_star"], color=C_DUP, alpha=0.10, zorder=0)
        ax.text((0.60 + iv["tau_star"]) / 2, 1.78, f"搭配区间宽 {iv['K_width']:.2f}",
                ha="center", va="top", fontsize=8.5, color=C_DUP)
        for tau in THRESHOLDS:
            anchor = tau in (0.6, 0.9)
            ax.axvline(tau, color=C_GRAY if anchor else "#b9b8b0",
                       lw=1.5 if anchor else 0.8, ls="--" if anchor else ":", zorder=1)
        for tau in (0.6, 0.9):
            ax.text(tau, 1.93, f"τ={tau:.1f}", ha="center", fontsize=8.5,
                    color=C_GRAY, fontweight="bold")
        for o in iv["dup_overlaps"]:
            ax.plot([o], [1.0 + rng.uniform(-0.15, 0.15)], "o", color=C_DUP, ms=7,
                    alpha=0.92, markeredgecolor="white", markeredgewidth=0.8, zorder=3)
        for o in iv["comp_overlaps"]:
            ax.plot([o], [0.0 + rng.uniform(-0.15, 0.15)], "s", color=C_COMP, ms=7,
                    alpha=0.92, markeredgecolor="white", markeredgewidth=0.8, zorder=3)
        ax.plot([min(iv["dup_overlaps"]), max(iv["dup_overlaps"])], [1.0, 1.0],
                color=C_DUP, lw=2.5, alpha=0.30, zorder=2)
        ax.plot([min(iv["comp_overlaps"]), max(iv["comp_overlaps"])], [0.0, 0.0],
                color=C_COMP, lw=2.5, alpha=0.30, zorder=2)
        ax.set_title(f"{iv['name']}（ρ={iv['rho']}）", fontsize=12.5, pad=24)
        ax.set_xlim(0.25, 1.03)
        ax.set_ylim(-0.42, 2.05)
        ax.set_yticks([1.0, 0.0])
        ax.set_yticklabels(["真重复对 n=9", "互补对 n=4"], fontsize=10.5)
        ax.grid(axis="x", color=C_GRID, lw=0.7)
        ax.set_axisbelow(True)
        for sp in ["top", "right", "left"]:
            ax.spines[sp].set_visible(False)
    axes[0].set_xlabel("字符重叠率 ov（二元组多重集 Dice）", fontsize=11)
    fig.suptitle("三档模板化下人工标注对的重叠率分布与四组阈值",
                 fontsize=14, fontweight="bold", x=0.5, y=1.03)
    handles = [
        Line2D([0], [0], marker="o", color="w", markerfacecolor=C_DUP, markersize=10,
               label="真重复对（三连逐字/微差 + 轻中重改写）"),
        Line2D([0], [0], marker="s", color="w", markerfacecolor=C_COMP, markersize=10,
               label="互补对（同模板、不同事实）"),
        Line2D([0], [0], color=C_GRAY, lw=1.5, ls="--", label="锚点阈值 0.60 / 0.90"),
    ]
    fig.legend(handles=handles, loc="lower center", ncol=3, frameon=False,
               fontsize=9.5, bbox_to_anchor=(0.5, -0.07))
    fig.tight_layout(rect=[0, 0.07, 1, 0.96])
    fig.savefig(OUT / "fig_distribution.png", dpi=170, facecolor=C_SURFACE, bbox_inches="tight")
    plt.close(fig)


def fig_curves(pooled, intervals):
    setup_font()
    fig, (axL, axR) = plt.subplots(1, 2, figsize=(13.8, 4.9),
                                   gridspec_kw={"width_ratios": [1.4, 1]}, facecolor=C_SURFACE)
    axL.set_facecolor(C_SURFACE)
    taus = [r["tau"] for r in pooled]
    miss_rate = [r["missed_dup_pairs"] / r["gt_dup_pairs"] for r in pooled]
    wrong_rate = [r["wrong_comp_pairs"] / r["gt_comp_pairs"] for r in pooled]
    axL.plot(taus, miss_rate, color=C_DUP, lw=2.4, label="漏删率（真重复对未并入同簇）", zorder=3)
    axL.plot(taus, wrong_rate, color=C_COMP, lw=2.4, label="误删率（互补对被并入同簇）", zorder=3)
    axL.axhline(MISS_BUDGET / 27, color=C_DUP, lw=1.2, ls=":", alpha=0.85)
    axL.text(0.315, MISS_BUDGET / 27 + 0.018, "漏删预算线：≤2 对（7.4%）",
             color=C_DUP, fontsize=9,
             bbox=dict(facecolor=C_SURFACE, edgecolor="none", pad=1.5, alpha=0.9))
    for tau in THRESHOLDS:
        axL.axvline(tau, color="#b9b8b0", lw=0.8, ls=":", zorder=1)
        r = next(r for r in pooled if r["tau"] == tau)
        axL.scatter([tau], [r["missed_dup_pairs"] / 27], color=C_DUP, s=46, zorder=4,
                    edgecolor="white", linewidth=1.0)
        axL.scatter([tau], [r["wrong_comp_pairs"] / 12], color=C_COMP, s=46, marker="s",
                    zorder=4, edgecolor="white", linewidth=1.0)
        axL.text(tau, 1.02, f"τ={tau:.2f}", fontsize=8.5, ha="center", color=C_GRAY,
                 fontweight="bold")
    axL.set_xlim(0.30, 0.985)
    axL.set_ylim(0, 1.10)
    axL.set_xlabel("阈值 τ（ov≥τ 判为两块一体）", fontsize=11)
    axL.set_ylabel("配对错误率（池化：27 真重复对 / 12 互补对）", fontsize=10.5)
    axL.set_title("阈值扫描：调高漏删改写、调低误删互补，方向相反",
                  fontsize=12.5, fontweight="bold")
    axL.grid(color=C_GRID, lw=0.7)
    axL.set_axisbelow(True)
    for sp in ["top", "right"]:
        axL.spines[sp].set_visible(False)
    axL.legend(loc="upper left", frameon=False, fontsize=9.5)

    axR.set_facecolor(C_SURFACE)
    label_bbox = dict(facecolor=C_SURFACE, edgecolor="none", pad=2.0, alpha=0.9)
    ys = list(range(len(intervals)))[::-1]
    for y, iv in zip(ys, intervals):
        axR.plot([iv["K_lo"], iv["K_hi"]], [y, y], color=C_DUP, lw=11, alpha=0.25,
                 solid_capstyle="round", zorder=2)
        axR.plot([iv["K_lo"], iv["K_hi"]], [y, y], color=C_DUP, lw=2.2, zorder=3)
        axR.plot(iv["K_hi"], y, "o", color=C_DUP, ms=9, markeredgecolor="white", zorder=4)
        axR.text(iv["K_hi"] + 0.012, y + 0.17,
                 f"K=[{iv['K_lo']:.2f},{iv['K_hi']:.2f}] 宽{iv['K_width']:.2f}",
                 va="bottom", fontsize=9.5, color="#0b0b0b", bbox=label_bbox, zorder=5)
        # 互补侧下限 τ†（误删≤2 的最低阈值）：橙色竖刺
        axR.plot(iv["tau_dagger_comp"], y - 0.26, "|", color=C_COMP, ms=16, mew=2.8, zorder=4)
    axR.axvline(0.70, color=C_GREEN, lw=1.6, ls="--", zorder=1)
    axR.text(0.525, 0.965, "推荐默认 τ=0.70", color=C_GREEN, fontsize=9.5,
             ha="left", va="top", transform=axR.transAxes, fontweight="bold",
             bbox=dict(facecolor=C_SURFACE, edgecolor=C_GREEN, boxstyle="round,pad=0.3",
                       alpha=0.95))
    axR.set_yticks(ys)
    axR.set_yticklabels([f"{iv['name']}（ρ={iv['rho']}）" for iv in intervals], fontsize=10.5)
    axR.set_xlim(0.30, 1.08)
    axR.set_ylim(-0.70, len(intervals) - 0.10)
    axR.set_xlabel("阈值 τ / 重叠率", fontsize=11)
    axR.set_title("重叠率–召回损失搭配区间随模板化变宽\n（橙刺=互补侧 ≤2 误删下限 τ†）",
                  fontsize=12.5, fontweight="bold")
    axR.grid(axis="x", color=C_GRID, lw=0.7)
    axR.set_axisbelow(True)
    for sp in ["top", "right", "left"]:
        axR.spines[sp].set_visible(False)
    fig.tight_layout()
    fig.savefig(OUT / "fig_curves_interval.png", dpi=170, facecolor=C_SURFACE, bbox_inches="tight")
    plt.close(fig)


def print_diagnostics(summary, intervals, pooled):
    print("== 120字示例重叠 ==")
    for k, v in summary["example_overlaps"].items():
        print(f"  {k}: {v:.4f}")
    print("== 分档标注对重叠 ==")
    for iv in intervals:
        print(f"  {iv['stratum']:4s} dup ={[round(x, 3) for x in iv['dup_overlaps']]}")
        print(f"  {'':4s} comp={[round(x, 3) for x in iv['comp_overlaps']]}")
        print(f"  {'':4s} K=[{iv['K_lo']:.2f},{iv['K_hi']:.3f}] w={iv['K_width']:.3f} "
              f"tau_dag={iv['tau_dagger_comp']:.3f} joint=[{iv['joint_lo']:.3f},{iv['joint_hi']:.3f}]")
    print("== 池化四阈值（聚类后实际结果）==")
    for r in pooled:
        if r["tau"] in THRESHOLDS:
            print(f"  τ={r['tau']:.2f} det={r['detected_dup_blocks']:2d}/gt={r['gt_dup_blocks']:2d} "
                  f"dev={r['ratio_dev_pp']:+6.2f}pp miss={r['missed_dup_pairs']:2d} "
                  f"wrong={r['wrong_comp_pairs']:2d} unrel={r['unrelated_merged_pairs']:2d} "
                  f"clusters={r['dup_clusters']:2d} removed={r['removed_blocks']:2d}")


def main():
    blocks, units = build_corpus()
    ledger, eval_rows, pooled, intervals, curated = evaluate(blocks, units)
    summary = write_outputs(blocks, units, ledger, eval_rows, pooled, intervals, curated)
    fig_distribution(intervals)
    fig_curves(pooled, intervals)
    print_diagnostics(summary, intervals, pooled)
    print(f"\n[ok] {len(blocks)} blocks / {len(units)} units / {len(curated)} curated pairs "
          f"({summary['n_dup_pairs']} dup + {summary['n_comp_pairs']} complement)")
    print(f"[ok] artifacts -> {OUT.relative_to(ROOT)}; go cross-check -> {TESTDATA.relative_to(ROOT)}")


if __name__ == "__main__":
    main()
