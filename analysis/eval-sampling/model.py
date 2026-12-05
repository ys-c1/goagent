#!/usr/bin/env python3
"""评测抽样模型：头部-only 与分层抽样的覆盖/成本/波动，附漏检对账台账。

只用标准库；输出 results.json、ledger.csv、tables.md 到本目录。
口径与假设见同目录 REPORT.md。运行：
    python3 -I analysis/eval-sampling/model.py
"""

from __future__ import annotations

import csv
import json
import math
import random
from dataclasses import dataclass, asdict
from pathlib import Path

OUT = Path(__file__).resolve().parent

# ---------------------------------------------------------------- 场景与流量

@dataclass(frozen=True)
class Scene:
    key: str
    name: str
    cat: str          # head = 电商大类，tail = 长尾
    share: float      # 线上样本/流量占比


SCENES = [
    Scene("search",    "商品搜索",   "head", 0.20),
    Scene("detail",    "商品详情",   "head", 0.15),
    Scene("checkout",  "下单支付",   "head", 0.15),
    Scene("after",     "售后与退换", "head", 0.10),
    Scene("content",   "内容社区",   "tail", 0.08),
    Scene("member",    "会员权益",   "tail", 0.06),
    Scene("logistics", "物流查询",   "tail", 0.05),
    Scene("coupon",    "优惠券",     "tail", 0.05),
    Scene("live",      "直播带货",   "tail", 0.04),
    Scene("cross",     "跨境交易",   "tail", 0.04),
    Scene("merchant",  "商家后台",   "tail", 0.04),
    Scene("service",   "客服工单",   "tail", 0.04),
]
HEAD = [s for s in SCENES if s.cat == "head"]
TAIL = [s for s in SCENES if s.cat == "tail"]
HEAD_SHARE = sum(s.share for s in HEAD)          # 0.60
TAIL_SHARE = sum(s.share for s in TAIL)          # 0.40
TOTAL_ISSUES = 120                               # 一个季度线上问题台账（建模）
BASE_P = 0.05                                    # 单条样本触发某问题的概率
TRIALS = 2000
SEED = 20261206

# ---------------------------------------------------------------- 基本工具

def apportion(total: int, weights: list[float], tie: list[float]) -> list[int]:
    """最大余数法分配整数样本；tie 用于打破同余数，值越大越优先。"""
    raw = [total * w for w in weights]
    got = [math.floor(x) for x in raw]
    rem = total - sum(got)
    order = sorted(range(len(raw)),
                   key=lambda i: (-(raw[i] - got[i]), -tie[i], i))
    for i in order[:rem]:
        got[i] += 1
    assert sum(got) == total, (sum(got), total)
    return got


def n_min_power(p: float, beta: float) -> int:
    """至少一次触发概率达到 1-beta 所需样本：1-(1-p)^n >= 1-beta。"""
    if p <= 0:
        return 0
    return math.ceil(math.log(beta) / math.log1p(-p))


def n_precision(p: float, half_width: float) -> int:
    """二项比例 95% 置信区间半宽 <= half_width 所需样本。"""
    z = 1.96
    return math.ceil(z * z * p * (1 - p) / (half_width * half_width))


def detect(n: int, p: float) -> float:
    return 0.0 if n == 0 else 1 - (1 - p) ** n


def miss(n: int, p: float) -> float:
    return 1.0 if n == 0 else (1 - p) ** n


def ci_half(n: int, p: float) -> float | None:
    if n == 0:
        return None
    return 1.96 * math.sqrt(p * (1 - p) / n)


# ---------------------------------------------------------------- 分配方案

def allocate(n: int, scheme: str) -> list[int]:
    if scheme == "head_only":
        w = [s.share / HEAD_SHARE if s.cat == "head" else 0.0 for s in SCENES]
        tie = [s.share for s in SCENES]
        return apportion(n, w, tie)
    if scheme == "stratified_equal":
        w = [1 / len(SCENES)] * len(SCENES)
        tie = [s.share for s in SCENES]
        return apportion(n, w, tie)
    if scheme == "stratified_prop":
        w = [s.share for s in SCENES]
        tie = [s.share for s in SCENES]
        return apportion(n, w, tie)
    raise ValueError(scheme)


SCHEME_CN = {
    "head_only": "只测头部",
    "stratified_equal": "分层·等额",
    "stratified_prop": "分层·按流量",
}
GROUP_CN = {
    "G1": "500 条 / 只测头部",
    "G2": "500 条 / 分层等额",
    "G3": "5000 条 / 只测头部",
    "G4": "5000 条 / 分层等额",
}

# 线上问题台账：按流量占比切 120 条（最大余数取整）
ISSUES = apportion(TOTAL_ISSUES, [s.share for s in SCENES],
                   [s.share for s in SCENES])
assert sum(ISSUES[i] for i, s in enumerate(SCENES) if s.cat == "head") == 72
assert sum(ISSUES[i] for i, s in enumerate(SCENES) if s.cat == "tail") == 48

# ---------------------------------------------------------------- 指标

def evaluate(n: int, scheme: str, p: float) -> dict:
    alloc = allocate(n, scheme)
    rows = []
    for i, s in enumerate(SCENES):
        nh = alloc[i]
        rows.append({
            "condition": f"C{i+1:02d}",
            "scene": s.name,
            "cat": s.cat,
            "online_share_pct": s.share * 100,
            "issues": ISSUES[i],
            "samples": nh,
            "eval_share_pct": nh / n * 100,
            "share_dev_pp": (nh / n - s.share) * 100,
            "share_factor": (nh / n) / s.share if s.share else None,
            "p_detect": detect(nh, p),
            "expected_missed": ISSUES[i] * miss(nh, p),
            "ci_half_pp": (ci_half(nh, p) * 100) if nh else None,
            "ci_rel_pct": (ci_half(nh, p) / p * 100) if nh else None,
        })
    head_m = sum(r["expected_missed"] for r in rows if r["cat"] == "head")
    tail_m = sum(r["expected_missed"] for r in rows if r["cat"] == "tail")
    total_m = head_m + tail_m
    min_vis = min(r["p_detect"] for r in rows)
    vals = [r for r in rows if r["samples"] > 0]
    return {
        "n": n,
        "scheme": scheme,
        "scheme_cn": SCHEME_CN[scheme],
        "conditions_active": len(vals),
        "n_per_condition": (n / len(vals)) if vals else 0,
        "head_samples": sum(r["samples"] for r in rows if r["cat"] == "head"),
        "tail_samples": sum(r["samples"] for r in rows if r["cat"] == "tail"),
        "head_missed": head_m,
        "tail_missed": tail_m,
        "expected_missed": total_m,
        "miss_rate_pct": total_m / TOTAL_ISSUES * 100,
        "min_visibility": min_vis,
        "rows": rows,
    }


def group(n: int, scheme: str, p: float) -> dict:
    return evaluate(n, scheme, p)

GROUPS = {
    "G1": group(500, "head_only", BASE_P),
    "G2": group(500, "stratified_equal", BASE_P),
    "G3": group(5000, "head_only", BASE_P),
    "G4": group(5000, "stratified_equal", BASE_P),
}

# ---------------------------------------------------------------- 蒙特卡洛校验

def monte_carlo(n: int, scheme: str, p: float, trials: int, seed: int) -> dict:
    alloc = allocate(n, scheme)
    rng = random.Random(seed)
    sims = []
    for _ in range(trials):
        m = 0
        for i in range(len(SCENES)):
            d = detect(alloc[i], p)
            caught = 0
            for _ in range(ISSUES[i]):
                if rng.random() < d:
                    caught += 1
            m += ISSUES[i] - caught
        sims.append(m)
    sims.sort()
    lo = sims[int(0.025 * trials)]
    hi = sims[min(trials - 1, int(0.975 * trials))]
    mean = sum(sims) / trials
    return {"mean": mean, "lo95": lo, "hi95": hi,
            "analytic": GROUPS[_gid(n, scheme)]["expected_missed"]}


def _gid(n: int, scheme: str) -> str:
    for gid, g in GROUPS.items():
        if g["n"] == n and g["scheme"] == scheme:
            return gid
    raise KeyError((n, scheme))


MC = {gid: monte_carlo(g["n"], g["scheme"], BASE_P, TRIALS, SEED)
      for gid, g in GROUPS.items()}

# ---------------------------------------------------------------- 敏感性

P_GRID = [0.01, 0.02, 0.05, 0.10, 0.20]
SENS = []
for p in P_GRID:
    for gid in GROUPS:
        g = GROUPS[gid]
        m = evaluate(g["n"], g["scheme"], p)
        SENS.append({"p": p, "group": gid, "n": m["n"], "scheme": m["scheme"],
                     "expected_missed": m["expected_missed"],
                     "miss_rate_pct": m["miss_rate_pct"],
                     "min_visibility": m["min_visibility"]})

# 预算扫描（p=BASE_P）
BUDGETS = [500, 540, 1000, 1368, 2000, 2760, 5000, 10000]
SWEEP = []
for n in BUDGETS:
    for scheme in ("head_only", "stratified_equal"):
        m = evaluate(n, scheme, BASE_P)
        SWEEP.append({"n": n, "scheme": scheme, "expected_missed": m["expected_missed"],
                      "miss_rate_pct": m["miss_rate_pct"],
                      "min_visibility": m["min_visibility"],
                      "n_per_condition": m["n_per_condition"],
                      "conditions_active": m["conditions_active"]})

# 条件数 -> 最低预算
STD_SEEDS = [0.01, 0.02, 0.05, 0.10, 0.20]
SIZING = []
for p in STD_SEEDS:
    row = {"p": p, "n_power_beta10": n_min_power(p, 0.10),
           "n_power_beta05": n_min_power(p, 0.05),
           "n_prec_2pp": n_precision(p, 0.02),
           "n_prec_3pp": n_precision(p, 0.03),
           "n_prec_1pp": n_precision(p, 0.01)}
    row["total_power_beta10_12"] = 12 * row["n_power_beta10"]
    row["total_prec_3pp_12"] = 12 * row["n_prec_3pp"]
    row["total_prec_2pp_12"] = 12 * row["n_prec_2pp"]
    SIZING.append(row)

# 长尾缺陷率放大倍数 k：漏检率 = k*s_T/(s_H+k*s_T)
MULT = [{"k": k, "miss_rate_pct": k * TAIL_SHARE /
         (HEAD_SHARE + k * TAIL_SHARE) * 100} for k in (1, 2, 3, 5)]

# 分配对照：等额 vs 按流量（尾部最薄的一层）
ALLOC_CMP = []
for n in (500, 5000):
    for scheme in ("stratified_equal", "stratified_prop"):
        m = evaluate(n, scheme, BASE_P)
        tail_rows = [r for r in m["rows"] if r["cat"] == "tail"]
        thin = min(tail_rows, key=lambda r: r["samples"])
        head_rows = [r for r in m["rows"] if r["cat"] == "head"]
        ALLOC_CMP.append({
            "n": n, "scheme": scheme,
            "tail_min_samples": thin["samples"], "tail_min_scene": thin["scene"],
            "tail_min_detect": thin["p_detect"],
            "tail_min_ci_pp": thin["ci_half_pp"],
            "head_min_samples": min(r["samples"] for r in head_rows),
            "max_abs_share_dev_pp": max(abs(r["share_dev_pp"]) for r in m["rows"]),
            "expected_missed": m["expected_missed"],
            "miss_rate_pct": m["miss_rate_pct"],
        })

# 小预算下"分层 vs 只测头部"的漏检交叉点（二分）
def crossover(n: int, scheme: str, p: float) -> float:
    return evaluate(n, scheme, p)["expected_missed"]

def bisect_crossover(n: int, scheme: str, lo: float = 0.005, hi: float = 0.05) -> float:
    for _ in range(60):
        mid = (lo + hi) / 2
        if crossover(n, scheme, mid) > crossover(n, "head_only", mid):
            lo = mid
        else:
            hi = mid
    return (lo + hi) / 2

CROSSOVER = {scheme: bisect_crossover(500, scheme)
             for scheme in ("stratified_equal", "stratified_prop")}

# ---------------------------------------------------------------- 台账

LEDGER = []
for gid, g in GROUPS.items():
    for r in g["rows"]:
        if r["expected_missed"] <= 0:
            continue
        LEDGER.append({
            "group": gid, "budget": g["n"], "scheme": g["scheme_cn"],
            "condition": r["condition"], "scene": r["scene"], "cat": r["cat"],
            "online_issues": r["issues"], "samples": r["samples"],
            "eval_share_pct": round(r["eval_share_pct"], 3),
            "online_share_pct": round(r["online_share_pct"], 3),
            "share_dev_pp": round(r["share_dev_pp"], 3),
            "share_factor": round(r["share_factor"], 3) if r["share_factor"] else 0,
            "p_detect": round(r["p_detect"], 4),
            "expected_missed": round(r["expected_missed"], 4),
            "miss_share_pct": round(r["expected_missed"] / TOTAL_ISSUES * 100, 3),
            "cause": ("条件未纳入：0 样本" if r["samples"] == 0
                      else "层内样本不足" if r["expected_missed"] >= 0.5
                      else "残余概率漏检"),
        })

# ---------------------------------------------------------------- 输出

results = {
    "meta": {
        "scenes": len(SCENES), "total_issues": TOTAL_ISSUES,
        "base_p": BASE_P, "trials": TRIALS, "seed": SEED,
        "head_share_pct": HEAD_SHARE * 100, "tail_share_pct": TAIL_SHARE * 100,
        "assumption": "线上问题按流量占比分布；每条问题的触发相互独立；"
                      "样本是否触发某问题服从参数 p 的二项分布。台账为建模数据，非线上真实数据。",
    },
    "scenes": [asdict(s) | {"issues": ISSUES[i], "index": i + 1}
               for i, s in enumerate(SCENES)],
    "groups": {gid: {k: v for k, v in g.items() if k != "rows"}
               for gid, g in GROUPS.items()},
    "group_rows": {gid: g["rows"] for gid, g in GROUPS.items()},
    "mc": MC,
    "sensitivity": SENS,
    "budget_sweep": SWEEP,
    "condition_sizing": SIZING,
    "tail_defect_multiplier": MULT,
    "allocation_compare": ALLOC_CMP,
    "crossover_500": CROSSOVER,
}
(OUT / "results.json").write_text(
    json.dumps(results, ensure_ascii=False, indent=2), encoding="utf-8")

with (OUT / "ledger.csv").open("w", newline="", encoding="utf-8") as f:
    w = csv.DictWriter(f, fieldnames=list(LEDGER[0].keys()))
    w.writeheader()
    w.writerows(LEDGER)

# 自检：命题的极限形式
big = evaluate(1_000_000, "head_only", BASE_P)
assert abs(big["miss_rate_pct"] - TAIL_SHARE * 100) < 1e-3, big["miss_rate_pct"]
big_s = evaluate(1_000_000, "stratified_equal", BASE_P)
assert big_s["expected_missed"] < 1e-6, big_s["expected_missed"]
assert abs(sum(s.share for s in SCENES) - 1) < 1e-9

# 控制台摘要
print("== 四组（p=%.2f，线上问题 %d 条，长尾占比 %.0f%%）==" %
      (BASE_P, TOTAL_ISSUES, TAIL_SHARE * 100))
print("%-4s %-8s %-6s %-9s %-9s %-8s %-8s" %
      ("组", "预算", "方案", "漏检", "漏检率%", "最小可见", "单层CI±pp"))
for gid in GROUPS:
    g = GROUPS[gid]
    ci = [r["ci_half_pp"] for r in g["rows"] if r["ci_half_pp"]]
    print("%-4s %-8d %-6s %-9.2f %-9.2f %-8.3f %-8.2f" %
          (gid, g["n"], SCHEME_CN[g["scheme"]], g["expected_missed"],
           g["miss_rate_pct"], g["min_visibility"], max(ci)))
print("\n== 蒙特卡洛 ==")
for gid in GROUPS:
    m = MC[gid]
    print("%s mean=%.2f 95%%=[%d,%d] analytic=%.2f" %
          (gid, m["mean"], m["lo95"], m["hi95"], m["analytic"]))
print("\n== 敏感性：漏检率%（按样本平衡，独立于 p）==")
print("p      " + "  ".join("%-6s" % gid for gid in GROUPS))
for p in P_GRID:
    row = [s for s in SENS if s["p"] == p]
    print("%-7.2f" % p + "  ".join("%-6.1f" % s["miss_rate_pct"] for s in row))
print("\n== 条件最低预算（单条件）==")
for r in SIZING:
    print("p=%.2f  power(b=.10)=%d  prec±3pp=%d  prec±2pp=%d  -> 12条件 %d/%d/%d" %
          (r["p"], r["n_power_beta10"], r["n_prec_3pp"], r["n_prec_2pp"],
           r["total_power_beta10_12"], r["total_prec_3pp_12"],
           r["total_prec_2pp_12"]))
print("\n已写出 results.json / ledger.csv")
