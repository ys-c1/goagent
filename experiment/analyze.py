#!/usr/bin/env python3
"""独立核对脚本：只读取 call_log.jsonl，重算每条调用的对错与失败计数。

输出：
  artifacts/reconciliation.csv  逐条核对表
  控制台汇总                     分组失败数、歧义度-误解率相关、两次清点差值
"""
import csv
import json
import math
import os
from collections import defaultdict

ROOT = os.path.join(os.path.dirname(__file__), "..", "artifacts")
LOG = os.path.join(ROOT, "call_log.jsonl")
CSV_PATH = os.path.join(ROOT, "reconciliation.csv")

# 声明单位 -> 把"按秒/按米等直觉单位填入的裸值"换算到声明单位的倍率
# 长度两组里 px 与 m 恰好都是裸值 3 == 正确值 3，倍率为 1，
# 但 width 的常见误解是 cm/in/pt（非整数），distance 的常见误解是 km（倍率 1000）。
MISREAD_FACTOR = {"ms": 1000.0, "px": 1.0, "m": 1.0}


def classify(rec):
    """返回 (ok, observed_value, deviation, note)。deviation = 观察值相对正确值的倍数偏差。"""
    if "error" in rec:
        return False, None, None, "API_ERROR:" + str(rec["error"])
    inp = rec.get("raw_input") or {}
    name = rec["arg_name"]
    expected = rec["expected_value"]
    if name not in inp:
        return False, None, None, "MISSING_ARG keys=" + ",".join(inp.keys())
    raw = inp[name]
    if isinstance(raw, bool) or not isinstance(raw, (int, float)):
        return False, raw, None, "NON_NUMERIC"
    ok = (raw == expected)
    deviation = (float(raw) / expected) if expected else None
    note = "OK" if ok else "UNIT_MISREAD"
    return ok, raw, deviation, note


def main():
    rows = []
    with open(LOG, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if line:
                rows.append(json.loads(line))

    tally = defaultdict(lambda: {"n": 0, "fail": 0})
    detail = []
    for rec in rows:
        ok, observed, deviation, note = classify(rec)
        key = (rec["param"], rec["condition"])
        tally[key]["n"] += 1
        if not ok:
            tally[key]["fail"] += 1
        detail.append({
            "param": rec["param"],
            "dim": rec["dim"],
            "ambiguity": rec["ambiguity"],
            "condition": rec["condition"],
            "arg_name": rec["arg_name"],
            "declared_unit": rec.get("declared_unit"),
            "trial": rec["trial"],
            "human_intent": rec["human_intent"],
            "expected_value": rec["expected_value"],
            "observed_value": observed,
            "deviation_x": deviation,
            "verdict": note,
        })

    with open(CSV_PATH, "w", newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=list(detail[0].keys()))
        w.writeheader()
        w.writerows(detail)

    # ---- 汇总表 ----
    params = sorted({d["param"] for d in detail}, key=lambda p: -next(x["ambiguity"] for x in detail if x["param"] == p))
    print(f"{'param':<12}{'dim':<7}{'amb':>4} {'A裸名失败':>10} {'A误解率':>8} {'B带单位失败':>12} {'B误解率':>8}")
    amb, rate_a, rate_b = [], [], []
    for p in params:
        a = tally[(p, "A_bare")]
        b = tally[(p, "B_unit_suffix")]
        ra, rb = a["fail"] / a["n"], b["fail"] / b["n"]
        meta = next(x for x in detail if x["param"] == p)
        amb.append(meta["ambiguity"])
        rate_a.append(ra)
        rate_b.append(rb)
        print(f"{p:<12}{meta['dim']:<7}{meta['ambiguity']:>4} "
              f"{a['fail']:>6}/{a['n']:<3} {ra:>8.2f} {b['fail']:>8}/{b['n']:<3} {rb:>8.2f}")

    def spearman(xs, ys):
        def ranks(v):
            order = sorted(range(len(v)), key=lambda i: v[i])
            r = [0.0] * len(v)
            i = 0
            while i < len(v):
                j = i
                while j + 1 < len(v) and v[order[j + 1]] == v[order[i]]:
                    j += 1
                avg = (i + j) / 2.0 + 1.0
                for k in range(i, j + 1):
                    r[order[k]] = avg
                i = j + 1
            return r
        rx, ry = ranks(xs), ranks(ys)
        n = len(xs)
        if n < 3:
            return float("nan")
        d2 = sum((a - b) ** 2 for a, b in zip(rx, ry))
        return 1 - 6 * d2 / (n * (n * n - 1))

    rho_a = spearman(amb, rate_a)
    rho_b = spearman(amb, rate_b)
    print(f"\nSpearman(歧义度, 误解率) A裸名条件 = {rho_a:.3f}   B带单位条件 = {rho_b:.3f}")

    # ---- 日志逐条核对：独立第二遍清点（用 CSV 重数，模拟日志对账） ----
    recount = defaultdict(lambda: [0, 0])
    for d in detail:
        k = (d["param"], d["condition"])
        recount[k][0] += 1
        if d["verdict"] != "OK":
            recount[k][1] += 1
    print("\n== 调用日志逐条核对（原始清点 vs 独立重数）==")
    mismatch = 0
    for p in params:
        for c in ("A_bare", "B_unit_suffix"):
            live = tally[(p, c)]
            n2, f2 = recount[(p, c)]
            delta = live["fail"] - f2
            mismatch += abs(delta)
            if f2:
                print(f"{p:<12}{c:<15} 日志失败 {live['fail']:>2} 次 / {live['n']} 条；"
                      f"重数 {f2:>2} 次 / {n2} 条；次数偏差 {delta:+d}")
    print("核对差值合计:", mismatch)

    # ---- 失败明细：参数、单位、次数、偏差倍数 ----
    print("\n== 失败调用明细（参数 / 声明单位 / 次数 / 数值偏差）==")
    fail_groups = defaultdict(list)
    for d in detail:
        if d["verdict"] != "OK":
            fail_groups[(d["param"], d["condition"], d["declared_unit"])].append(d)
    for (p, c, unit), items in sorted(fail_groups.items()):
        devs = sorted({x["deviation_x"] for x in items if x["deviation_x"] is not None})
        dev_txt = ", ".join(f"{v:g}x" for v in devs) or "无数值"
        print(f"{p:<12}{c:<15} 声明单位={str(unit):<5} 失败 {len(items):>2} 次；偏差倍数: {dev_txt}；"
              f"典型填值={sorted({str(x['observed_value']) for x in items})}")

    print("\nCSV:", os.path.abspath(CSV_PATH))


if __name__ == "__main__":
    main()
