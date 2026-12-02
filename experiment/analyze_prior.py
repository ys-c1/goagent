#!/usr/bin/env python3
"""分析单位先验探针：分布熵、非声明单位先验质量、与人工歧义度/实测误解率的相关性。

读取 artifacts/prior_probe.jsonl 与 call_log.jsonl，输出控制台汇总并返回结构化结果。
"""
import json
import math
import os
from collections import Counter, defaultdict

ART = os.path.join(os.path.dirname(__file__), "..", "artifacts")
PARAMS = ["timeout", "interval", "retry_delay", "ttl", "width", "distance"]
DECLARED = {"timeout": "ms", "interval": "ms", "retry_delay": "ms", "ttl": "ms",
            "width": "px", "distance": "m"}

CANON = {
    "ms": "ms", "msec": "ms", "msecs": "ms", "millisecond": "ms", "milliseconds": "ms",
    "毫秒": "ms",
    "s": "s", "sec": "s", "secs": "s", "second": "s", "seconds": "s", "秒": "s",
    "us": "us", "µs": "us", "μs": "us", "微秒": "us",
    "min": "min", "mins": "min", "minute": "min", "minutes": "min", "分": "min", "分钟": "min",
    "px": "px", "pixel": "px", "pixels": "px", "像素": "px",
    "m": "m", "meter": "m", "meters": "m", "metre": "m", "米": "m",
    "km": "km", "kilometer": "km", "kilometers": "km", "千米": "km", "公里": "km",
    "cm": "cm", "厘米": "cm",
    "mm": "mm", "毫米": "mm",
    "in": "in", "inch": "in", "inches": "in", "英寸": "in",
    "pt": "pt", "point": "pt", "points": "pt",
}


def canon(u):
    if not u:
        return "UNPARSED"
    return CANON.get(str(u).strip().lower(), str(u).strip().lower())


def entropy(counts, n):
    h = 0.0
    for c in counts.values():
        if c:
            p = c / n
            h -= p * math.log2(p)
    return h


def ranks(v):
    order = sorted(range(len(v)), key=lambda i: v[i])
    r = [0.0] * len(v)
    i = 0
    while i < len(v):
        j = i
        while j + 1 < len(v) and v[order[j + 1]] == v[order[i]]:
            j += 1
        avg = (i + j) / 2 + 1
        for k in range(i, j + 1):
            r[order[k]] = avg
        i = j + 1
    return r


def spearman(xs, ys):
    rx, ry = ranks(xs), ranks(ys)
    n = len(xs)
    d2 = sum((a - b) ** 2 for a, b in zip(rx, ry))
    return 1 - 6 * d2 / (n * (n * n - 1))


def main():
    rows = [json.loads(l) for l in open(os.path.join(ART, "prior_probe.jsonl"), encoding="utf-8") if l.strip()]
    topup_path = os.path.join(ART, "prior_probe_topup.jsonl")
    if os.path.exists(topup_path):
        rows += [json.loads(l) for l in open(topup_path, encoding="utf-8") if l.strip()]
    calls = [json.loads(l) for l in open(os.path.join(ART, "call_log.jsonl"), encoding="utf-8") if l.strip()]

    # 工具调用 A 组实测失败率
    fail = defaultdict(lambda: [0, 0])
    for r in calls:
        if r["condition"] == "A_bare":
            fail[r["param"]][1] += 1
            inp = r.get("raw_input") or {}
            if inp.get(r["arg_name"]) != r["expected_value"]:
                fail[r["param"]][0] += 1

    print(f"{'param':<12}{'单位分布(有效n)':<48}{'熵H':>6}{'非声明先验':>10}{'人工歧义':>8}{'实测失败率':>10}")
    entropies, mis_priors, hand_ambs, fail_rates = [], [], [], []
    summary = {}
    for p in PARAMS:
        units = [canon(r.get("unit_raw")) for r in rows if r["param"] == p]
        total_n = len(units)
        c_all = Counter(units)
        # 熵与先验质量只在有效回答（排除 UNPARSED 技术失败）上计算
        valid_units = [u for u in units if u != "UNPARSED"]
        n = len(valid_units)
        c = Counter(valid_units)
        dist = " ".join(f"{u}:{v}" for u, v in c.most_common())
        h = entropy(c, n) if n else float("nan")
        non_declared = (sum(v for u, v in c.items() if u != DECLARED[p]) / n) if n else float("nan")
        fr = fail[p][0] / fail[p][1] if fail[p][1] else float("nan")
        hand = next((r["ambiguity_hand"] for r in rows if r["param"] == p), None)
        if n:
            entropies.append(h)
            mis_priors.append(non_declared)
            hand_ambs.append(hand)
            fail_rates.append(fr)
        summary[p] = {"n_total": total_n, "n_valid": n, "distribution": dict(c),
                      "unparsed": c_all.get("UNPARSED", 0),
                      "entropy": round(h, 3),
                      "non_declared_prior": round(non_declared, 3) if n else None,
                      "hand_ambiguity": hand, "observed_fail_rate": round(fr, 3)}
        print(f"{p:<12}{dist + f' (n={n})':<48}{h:>6.3f}{non_declared:>10.2f}{str(hand):>8}{fr:>10.2f}")

    print("\n== 相关性检验（n=6，Spearman ρ）==")
    print(f"ρ(人工歧义度, 实测先验熵 H)          = {spearman(hand_ambs, entropies):.2f}")
    print(f"ρ(人工歧义度, 非声明单位先验质量)     = {spearman(hand_ambs, mis_priors):.2f}")
    print(f"ρ(实测先验熵 H, A组工具调用失败率)    = {spearman(entropies, fail_rates):.2f}")
    print(f"ρ(非声明单位先验, A组工具调用失败率)  = {spearman(mis_priors, fail_rates):.2f}")

    with open(os.path.join(ART, "prior_summary.json"), "w", encoding="utf-8") as f:
        json.dump(summary, f, ensure_ascii=False, indent=2)
    print("\nwrote artifacts/prior_summary.json")


if __name__ == "__main__":
    main()
