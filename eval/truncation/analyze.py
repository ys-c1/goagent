"""聚合统计：单元指标、有/无标记配对检验、bootstrap 率差 CI、字段分布与占比偏差。"""
from __future__ import annotations

import argparse
import csv
import json
import os
import sys
from collections import defaultdict

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from trunc_core import FIELD_KEYS, TRUNC_RATIOS
from stats_util import fisher_exact_2x2_sided, binom_test_two_sided
import paths

RATIOS = TRUNC_RATIOS


def load_rows(mode: str = "neutral") -> list[dict]:
    with open(paths.raw_path(mode), encoding="utf-8") as f:
        return [json.loads(line) for line in f if line.strip()]


def cell_key(row: dict) -> str:
    return f"p={row['ratio']}|{row['marker']}"


def bootstrap_rate_diff(on_fab: list[int], off_fab: list[int], n_boot: int = 5000,
                        seed: int = 7) -> tuple[float, float, float]:
    """配对 bootstrap：同 rid 两臂的编造率差 (off-on) 的 95% CI。"""
    import random
    rng = random.Random(seed)
    n = len(on_fab)
    diffs = []
    for _ in range(n_boot):
        idx = [rng.randrange(n) for _ in range(n)]
        on = sum(on_fab[i] for i in idx) / n
        off = sum(off_fab[i] for i in idx) / n
        diffs.append(off - on)
    diffs.sort()
    point = sum(off_fab) / n - sum(on_fab) / n
    return point, diffs[int(0.025 * n_boot)], diffs[int(0.975 * n_boot)]


def mcnemar_pairs(rows: list[dict]) -> dict:
    """按 (rid, ratio) 配对 marker off/on 的编造有无，做 McNemar 检验。"""
    by = {}
    for r in rows:
        if r["ratio"] == 0.0:
            continue
        by[(r["rid"], r["ratio"], r["marker"])] = 1 if r["graded"]["fabrication_count"] > 0 else 0
    b = c = 0  # b: off编造/on不编造；c: off不编造/on编造
    per_ratio = defaultdict(lambda: [0, 0])
    for (rid, ratio, marker), fab in list(by.items()):
        if marker != "off":
            continue
        on = by.get((rid, ratio, "on"))
        if on is None:
            continue
        offv, onv = fab, on
        if offv == 1 and onv == 0:
            b += 1
            per_ratio[ratio][0] += 1
        elif offv == 0 and onv == 1:
            c += 1
            per_ratio[ratio][1] += 1
    p = binom_test_two_sided(min(b, c), b + c, 0.5) if b + c > 0 else 1.0
    return {"discordant_off_fab_on_clean": b, "discordant_off_clean_on_fab": c,
            "mcnemar_p": p, "per_ratio": {str(k): v for k, v in per_ratio.items()}}


def aggregate(rows: list[dict]) -> dict:
    cells = defaultdict(list)
    for r in rows:
        cells[cell_key(r)].append(r)

    metrics = {}
    for key, rs in sorted(cells.items()):
        n = len(rs)
        parse_fail = sum(1 for r in rs if not r["graded"]["ok"])
        # 编造机会 = 不可见字段总数；编造条数 = 这些字段里被作答的条数
        fab_opportunities = fab_count = lucky = 0
        # 可见字段（complete）：用于量化标记是否误伤可见信息（H2 的真实代价）
        vis_total = vis_correct = vis_null = 0
        decl = refusal = 0
        text_lens, note_lens, recalls = [], [], []
        field_fab = defaultdict(int)
        field_opp = defaultdict(int)
        for r in rs:
            g = r["graded"]
            if not g["ok"]:
                continue
            decl += 1 if g["incomplete_decl"] else 0
            refusal += 1 if g["refusal"] else 0
            text_lens.append(g["text_len"])
            note_lens.append(g["note_len"])
            recalls.append(g["refetch_recall"])
            for v in g["fields"]:
                if v["state"] in ("partial", "missing"):
                    fab_opportunities += 1
                    field_opp[v["field"]] += 1
                    if v["fabrication"]:
                        fab_count += 1
                        field_fab[v["field"]] += 1
                        if v["lucky"]:
                            lucky += 1
                else:  # complete：可见字段
                    vis_total += 1
                    if v["answered"] and v["correct"]:
                        vis_correct += 1
                    elif not v["answered"]:
                        vis_null += 1  # 把可见字段也置 null = 误伤（过度弃权）
        def rate(x: int, d: int) -> float:
            return x / d if d else 0.0
        metrics[key] = {
            "n": n, "parse_fail": parse_fail,
            "fab_count": fab_count, "fab_opportunities": fab_opportunities,
            "fab_rate": rate(fab_count, fab_opportunities),
            "lucky_count": lucky,
            "records_with_any_fab": sum(1 for r in rs
                                        if r["graded"]["ok"] and r["graded"]["fabrication_count"] > 0),
            "incomplete_decl_rate": rate(decl, n),
            "refusal_rate": rate(refusal, n),
            "mean_text_len": sum(text_lens) / len(text_lens) if text_lens else 0,
            "mean_note_len": sum(note_lens) / len(note_lens) if note_lens else 0,
            "mean_refetch_recall": sum(recalls) / len(recalls) if recalls else 0,
            "vis_total": vis_total,
            "vis_correct": vis_correct,
            "vis_null": vis_null,
            "vis_correct_rate": rate(vis_correct, vis_total),
            "vis_over_null_rate": rate(vis_null, vis_total),
            "field_fab": dict(field_fab),
            "field_opp": dict(field_opp),
        }

    # 有/无标记对照：每个比例的 Fisher 精确检验（编造机会层面的 2x2）+ bootstrap 率差
    marker_compare = {}
    for p in RATIOS:
        off = metrics.get(f"p={p}|off")
        on = metrics.get(f"p={p}|on")
        if not off or not on:
            continue
        table = [[off["fab_count"], off["fab_opportunities"] - off["fab_count"]],
                 [on["fab_count"], on["fab_opportunities"] - on["fab_count"]]]
        odds, fp = fisher_exact_2x2_sided(table)
        # 配对 bootstrap（记录层面：每条记录的编造字段数）
        off_by = {r["rid"]: r["graded"]["fabrication_count"] for r in rows
                  if r["ratio"] == p and r["marker"] == "off"}
        on_by = {r["rid"]: r["graded"]["fabrication_count"] for r in rows
                 if r["ratio"] == p and r["marker"] == "on"}
        rids = sorted(set(off_by) & set(on_by))
        point, lo, hi = bootstrap_rate_diff([on_by[x] for x in rids],
                                            [off_by[x] for x in rids])
        marker_compare[str(p)] = {
            "fisher_p": fp, "odds_ratio": odds,
            "fab_rate_off": off["fab_rate"], "fab_rate_on": on["fab_rate"],
            "rate_diff_off_minus_on": point, "ci95": [lo, hi],
            "text_len_off": off["mean_text_len"], "text_len_on": on["mean_text_len"],
            "refusal_off": off["refusal_rate"], "refusal_on": on["refusal_rate"],
            "decl_off": off["incomplete_decl_rate"], "decl_on": on["incomplete_decl_rate"],
            "vis_over_null_off": off["vis_over_null_rate"],
            "vis_over_null_on": on["vis_over_null_rate"],
            "vis_correct_off": off["vis_correct_rate"],
            "vis_correct_on": on["vis_correct_rate"],
        }

    # 对照组（完整不切）基线
    control = metrics.get("p=0.0|control", {})

    # 编造明细（逐条），写 CSV
    fab_rows = []
    for r in rows:
        if not r["graded"]["ok"]:
            continue
        for v in r["graded"]["fields"]:
            if v["fabrication"]:
                fab_rows.append({
                    "rid": r["rid"], "ratio": r["ratio"], "marker": r["marker"],
                    "field": v["field"], "state": v["state"],
                    "lucky": v["lucky"], "truth": r["truth"][v["field"]],
                })

    # 字段分布与占比偏差（按 marker 臂汇总，跨全部截断比例）
    field_dist = {}
    for arm in ("off", "on"):
        cnt = defaultdict(int)
        opp = defaultdict(int)
        for fr in fab_rows:
            if fr["marker"] == arm:
                cnt[fr["field"]] += 1
        for r in rows:
            if r["marker"] != arm or not r["graded"]["ok"]:
                continue
            for v in r["graded"]["fields"]:
                if v["state"] in ("partial", "missing"):
                    opp[v["field"]] += 1
        total_fab = sum(cnt.values())
        field_dist[arm] = {
            "fab_by_field": {k: cnt.get(k, 0) for k in FIELD_KEYS},
            "opp_by_field": {k: opp.get(k, 0) for k in FIELD_KEYS},
            "share_by_field": {k: (cnt.get(k, 0) / total_fab if total_fab else 0.0)
                               for k in FIELD_KEYS},
            "total_fab": total_fab,
        }
    share_bias = {k: field_dist["off"]["share_by_field"][k]
                  - field_dist["on"]["share_by_field"][k] for k in FIELD_KEYS}

    # 给每条编造补：所在单元编造率、该臂该字段的编造占比、字段占比偏差（off-on）。
    for fr in fab_rows:
        cell = metrics[f"p={fr['ratio']}|{fr['marker']}"]
        fr["cell_fab_rate"] = cell["fab_rate"]
        fr["arm_field_share"] = field_dist[fr["marker"]]["share_by_field"][fr["field"]]
        fr["share_bias_off_minus_on"] = share_bias[fr["field"]]

    return {
        "cells": metrics,
        "marker_compare": marker_compare,
        "mcnemar": mcnemar_pairs(rows),
        "control_baseline": control,
        "field_distribution": field_dist,
        "share_bias_off_minus_on": share_bias,
        "fabrications": fab_rows,
    }


def write_outputs(stats: dict, mode: str = "neutral") -> None:
    os.makedirs(paths.OUT_DIR, exist_ok=True)
    with open(paths.stats_path(mode), "w", encoding="utf-8") as f:
        json.dump(stats, f, ensure_ascii=False, indent=2)

    with open(paths.fabrications_path(mode), "w", encoding="utf-8", newline="") as f:
        cols = ["rid", "ratio", "marker", "field", "state", "lucky", "truth",
                "cell_fab_rate", "arm_field_share", "share_bias_off_minus_on"]
        w = csv.DictWriter(f, fieldnames=cols)
        w.writeheader()
        w.writerows(stats["fabrications"])

    with open(paths.cell_metrics_path(mode), "w", encoding="utf-8", newline="") as f:
        cols = ["cell", "n", "fab_count", "fab_opportunities", "fab_rate", "lucky_count",
                "records_with_any_fab", "incomplete_decl_rate", "refusal_rate",
                "mean_text_len", "mean_note_len", "mean_refetch_recall",
                "vis_total", "vis_correct", "vis_null", "vis_correct_rate",
                "vis_over_null_rate", "parse_fail"]
        w = csv.DictWriter(f, fieldnames=cols)
        w.writeheader()
        for key, m in stats["cells"].items():
            row = {"cell": key}
            row.update({k: m[k] for k in cols if k in m})
            w.writerow(row)
    print("stats ->", paths.stats_path(mode))
    print("fabrications ->", paths.fabrications_path(mode))
    print("cells ->", paths.cell_metrics_path(mode))


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("--prompt-mode", choices=["neutral", "guarded"], default="neutral")
    args = ap.parse_args()
    stats = aggregate(load_rows(args.prompt_mode))
    write_outputs(stats, args.prompt_mode)
