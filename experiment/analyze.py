# -*- coding: utf-8 -*-
"""分析 call_log.jsonl，产出全部结论表。

输出：
  artifacts/analysis.json     机器可读的全部聚合数字
  artifacts/选错明细.md        每一次选错/参数错误的逐条清单（可与调用日志复核）
"""
import json
import os
import sys
from collections import defaultdict

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from tools_data import PAIRS, VARIANTS, VARIANT_LABEL  # noqa: E402
from run_experiment import overlap_metrics  # noqa: E402

ART = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "artifacts")
LOG = os.path.join(ART, "call_log.jsonl")


def spearman(xs, ys):
    """秩相关，手工实现（并列取平均秩）。"""
    def ranks(v):
        order = sorted(range(len(v)), key=lambda i: v[i])
        r = [0.0] * len(v)
        i = 0
        while i < len(v):
            j = i
            while j + 1 < len(v) and v[order[j + 1]] == v[order[i]]:
                j += 1
            avg = (i + j) / 2.0 + 1
            for k in range(i, j + 1):
                r[order[k]] = avg
            i = j + 1
        return r
    rx, ry = ranks(xs), ranks(ys)
    n = len(xs)
    mx = sum(rx) / n
    my = sum(ry) / n
    cov = sum((a - mx) * (b - my) for a, b in zip(rx, ry))
    vx = sum((a - mx) ** 2 for a in rx) ** 0.5
    vy = sum((b - my) ** 2 for b in ry) ** 0.5
    return cov / (vx * vy)


def boot_ci(vals_a, vals_b, n_boot=5000, seed=42):
    """配对 bootstrap：vals_a/vals_b 为同序的每查询错误指示，返回错误率差(A-B)的 95% CI。"""
    import random
    rng = random.Random(seed)
    n = len(vals_a)
    diffs = []
    for _ in range(n_boot):
        idx = [rng.randrange(n) for _ in range(n)]
        da = sum(vals_a[i] for i in idx) / n
        db = sum(vals_b[i] for i in idx) / n
        diffs.append(da - db)
    diffs.sort()
    return round(sum(vals_a) / n - sum(vals_b) / n, 4), round(diffs[250], 4), round(diffs[4750], 4)


def main():
    records = [json.loads(l) for l in open(LOG, encoding="utf-8") if l.strip()]
    assert len(records) == 720, f"日志条数 {len(records)} != 720"
    keys = {(r["pair_id"], r["variant"], r["query_index"], r["replicate"]) for r in records}
    assert len(keys) == 720, "存在重复或缺失调用"

    # ---------- 1. 描述侧：重合度与长度 ----------
    desc_stats = {}
    for pair in PAIRS:
        pid = pair["id"]
        desc_stats[pid] = {"theme": pair["theme"], "dimensions": pair["dimensions"], "variants": {}}
        for v in VARIANTS:
            m = overlap_metrics(pair["tools"]["A"][v], pair["tools"]["B"][v])
            m["shared_ratio_avg"] = round((m["shared_ratio_a"] + m["shared_ratio_b"]) / 2, 4)
            desc_stats[pid]["variants"][v] = m

    # ---------- 2. 调用侧：选错/参数错误聚合 ----------
    agg = defaultdict(lambda: {"n": 0, "sel_err": 0, "param_err": 0, "in_tok": 0})
    per_pair_variant = defaultdict(lambda: {"n": 0, "sel_err": 0, "param_err": 0})
    per_variant_query = defaultdict(lambda: [0, 0])  # (variant, qi 全局) -> [err, n] 用于 bootstrap
    for r in records:
        k = r["variant"]
        agg[k]["n"] += 1
        agg[k]["sel_err"] += int(r["selection_error"])
        agg[k]["param_err"] += int(r["param_error"])
        agg[k]["in_tok"] += r["usage"].get("input_tokens", 0)
        pk = (r["pair_id"], r["variant"])
        per_pair_variant[pk]["n"] += 1
        per_pair_variant[pk]["sel_err"] += int(r["selection_error"])
        per_pair_variant[pk]["param_err"] += int(r["param_error"])

    variant_summary = {}
    base_rate = None
    for v in VARIANTS:
        a = agg[v]
        rate = a["sel_err"] / a["n"]
        if v == "V0":
            base_rate = rate
        variant_summary[v] = {
            "label": VARIANT_LABEL[v],
            "calls": a["n"],
            "selection_errors": a["sel_err"],
            "selection_error_rate": round(rate, 4),
            "param_errors": a["param_err"],
            "param_error_rate": round(a["param_err"] / a["n"], 4),
            "pp_diff_vs_V0": round((rate - base_rate) * 100, 2),
            "avg_input_tokens": round(a["in_tok"] / a["n"], 1),
        }

    # 描述长度（6 对平均，单条描述字符数）
    for v in VARIANTS:
        lens = [desc_stats[p["id"]]["variants"][v]["len_a_chars"] for p in PAIRS]
        lens += [desc_stats[p["id"]]["variants"][v]["len_b_chars"] for p in PAIRS]
        variant_summary[v]["avg_desc_chars"] = round(sum(lens) / len(lens), 1)

    # ---------- 3. 相关性：重合度(共有词占比) vs 选错率，24 个点 ----------
    points = []
    for pair in PAIRS:
        pid = pair["id"]
        for v in VARIANTS:
            cell = per_pair_variant[(pid, v)]
            points.append({
                "pair": pid, "variant": v,
                "shared_ratio": desc_stats[pid]["variants"][v]["shared_ratio_avg"],
                "jaccard": desc_stats[pid]["variants"][v]["jaccard"],
                "error_rate": cell["sel_err"] / cell["n"],
                "errors": cell["sel_err"], "n": cell["n"],
            })
    rho_shared = spearman([p["shared_ratio"] for p in points], [p["error_rate"] for p in points])
    rho_jaccard = spearman([p["jaccard"] for p in points], [p["error_rate"] for p in points])

    # 变体层面的单调关系（n=4）
    variant_overlap = {v: sum(desc_stats[p["id"]]["variants"][v]["shared_ratio_avg"] for p in PAIRS) / 6
                       for v in VARIANTS}
    variant_err = {v: agg[v]["sel_err"] / agg[v]["n"] for v in VARIANTS}
    rho_variant_level = spearman([variant_overlap[v] for v in VARIANTS],
                                 [variant_err[v] for v in VARIANTS])

    # A/B 两侧选错分解（模型把 B 的请求误投给 A 的方向性偏差）
    side_breakdown = defaultdict(lambda: {"n": 0, "err": 0})
    for r in records:
        want_side = "A" if r["want_tool"].endswith("alpha") else "B"
        k = (r["variant"], want_side)
        side_breakdown[k]["n"] += 1
        side_breakdown[k]["err"] += int(r["selection_error"])
    side_table = {v: {s: {"errors": side_breakdown[(v, s)]["err"],
                          "n": side_breakdown[(v, s)]["n"],
                          "rate": round(side_breakdown[(v, s)]["err"] / side_breakdown[(v, s)]["n"], 4)}
                  for s in ("A", "B")} for v in VARIANTS}

    # ---------- 4. 显著性：V0/V1 vs V2/V3 配对 bootstrap（按 60 条查询×3 重复） ----------
    def err_indicators(variant):
        rows = [r for r in records if r["variant"] == variant]
        rows.sort(key=lambda r: (r["pair_id"], r["query_index"], r["replicate"]))
        return [int(r["selection_error"]) for r in rows]

    tests = {}
    for baseline in ("V0", "V1"):
        for improved in ("V2", "V3"):
            d, lo, hi = boot_ci(err_indicators(baseline), err_indicators(improved))
            tests[f"{baseline}-{improved}"] = {
                "error_rate_diff_pp": round(d * 100, 2),
                "bootstrap95CI_pp": [lo * 100, hi * 100],
                "significant": lo > 0,
            }

    # ---------- 5. 每对×每变体选错表 + 占比偏差 ----------
    pair_table = {}
    for pair in PAIRS:
        pid = pair["id"]
        pair_table[pid] = {"theme": pair["theme"], "cells": {}}
        v0_rate = per_pair_variant[(pid, "V0")]["sel_err"] / per_pair_variant[(pid, "V0")]["n"]
        for v in VARIANTS:
            c = per_pair_variant[(pid, v)]
            rate = c["sel_err"] / c["n"]
            pair_table[pid]["cells"][v] = {
                "selection_errors": c["sel_err"],
                "n": c["n"],
                "rate": round(rate, 4),
                "pp_diff_vs_V0": round((rate - v0_rate) * 100, 2),
                "param_errors": c["param_err"],
                "shared_ratio": desc_stats[pid]["variants"][v]["shared_ratio_avg"],
            }

    # ---------- 6. 消歧字段集合 ----------
    dim_union = sorted({d for p in PAIRS for d in p["dimensions"]})
    dim_counts = {d: sum(1 for p in PAIRS if d in p["dimensions"]) for d in dim_union}
    field_set = {
        "per_pair_dimension_count": {p["id"]: len(p["dimensions"]) for p in PAIRS},
        "per_pair_dimensions": {p["id"]: p["dimensions"] for p in PAIRS},
        "dimension_union_across_pairs": dim_union,
        "union_size": len(dim_union),
        "dimension_frequency": dim_counts,
        "mandatory_in_every_pair": [d for d, c in dim_counts.items() if c == len(PAIRS)],
    }

    # ---------- 7. 选错/参数错误逐条明细 ----------
    bad = [r for r in records if r["selection_error"] or r["param_error"]]
    bad.sort(key=lambda r: (r["variant"], r["pair_id"], r["query_index"], r["replicate"]))
    lines = ["# 选错与参数错误逐条明细（来源：artifacts/call_log.jsonl）", ""]
    lines.append("改法对照：" + "；".join(f"{v}={VARIANT_LABEL[v]}" for v in VARIANTS))
    lines.append("")
    for r in bad:
        kind = "选错工具" if r["selection_error"] else "参数错误"
        lines.append(
            f"- [{r['variant']}][{r['pair_id']}][rep{r['replicate']}] {kind}｜"
            f"查询：{r['query']}｜应选 `{r['want_tool']}`，实选 `{r['chosen_tool']}`｜"
            f"参数应填 {r['want_arg_field']}={r['want_arg_value']}，实参 {json.dumps(r['args'], ensure_ascii=False)}"
        )
    with open(os.path.join(ART, "选错明细.md"), "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")

    out = {
        "total_calls": len(records),
        "variant_summary": variant_summary,
        "variant_avg_overlap": {v: round(variant_overlap[v], 4) for v in VARIANTS},
        "correlation": {
            "spearman_shared_ratio_vs_error_rate_24pts": round(rho_shared, 4),
            "spearman_jaccard_vs_error_rate_24pts": round(rho_jaccard, 4),
            "spearman_variant_level_4pts": round(rho_variant_level, 4),
            "variant_overlap": {v: round(variant_overlap[v], 4) for v in VARIANTS},
            "variant_error_rate": {v: round(variant_err[v], 4) for v in VARIANTS},
            "side_breakdown": side_table,
            "points": points,
        },
        "significance_bootstrap": tests,
        "pair_table": pair_table,
        "disambiguation_fields": field_set,
        "desc_stats": desc_stats,
        "bad_count": len(bad),
    }
    with open(os.path.join(ART, "analysis.json"), "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False, indent=2)
    print(json.dumps({k: v for k, v in out.items() if k != "desc_stats"},
                     ensure_ascii=False, indent=2))
    print(f"\n选错+参数错误明细 {len(bad)} 条 -> artifacts/选错明细.md")


if __name__ == "__main__":
    main()
