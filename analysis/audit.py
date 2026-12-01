#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
audit.py — 对 artifacts/tolerance 下的调用日志做独立逐条核对与策略/网格分析。

它不调用 Go 解析器：所有字段成败、错值、策略结果都从 JSONL 里记录的
逐字段 strict/lenient 结果与 oracle 重新聚合，并与 Go 端写出的
summary.json 双实现对账。随后完成：
  1. 四组工具的失败次数逐条核对；
  2. 八字段风险/占比偏差审计（失败 >1 的字段）；
  3. 2^8=256 种模式分配枚举，验证“风险排序前缀严格”最优；
  4. 边界随权重比 ρ 移动的扫描；
  5. n 字段均匀网格族：边界两侧代价差线性增长、格宽 ~1/n；
  6. 风险估计误差 vs 一个格的蒙特卡洛边界稳定性。

输出：audit.json / tables.md / scaling.csv / mc_grid.csv。
"""
import csv
import json
import math
import os
from collections import Counter, OrderedDict

import numpy as np

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LOGDIR = os.path.join(ROOT, "artifacts", "tolerance")

# 字段的规范顺序（= 四个工具的声明顺序，每组两个字段，共 8 个）。
FIELD_ORDER = [
    ("G1", "kb_search", "query", "string"),
    ("G1", "kb_search", "top_k", "int"),
    ("G2", "billing_charge", "tenant_id", "string"),
    ("G2", "billing_charge", "amount_cents", "int"),
    ("G3", "retry_policy", "max_attempts", "int"),
    ("G3", "retry_policy", "backoff_ms", "int"),
    ("G4", "notify_channel", "channel", "enum"),
    ("G4", "notify_channel", "enabled", "bool"),
]
FIELD_NAMES = [f[2] for f in FIELD_ORDER]
RHO_DEFAULT = 4.0

checks = []


def check(name, ok, detail=""):
    checks.append({"check": name, "pass": bool(ok), "detail": detail})
    if not ok:
        raise SystemExit(f"[AUDIT FAIL] {name}: {detail}")


def load_jsonl(path):
    rows = []
    with open(path, "r", encoding="utf-8") as fh:
        for ln, line in enumerate(fh, 1):
            line = line.strip()
            if not line:
                continue
            try:
                rows.append(json.loads(line))
            except json.JSONDecodeError as exc:
                raise SystemExit(f"[AUDIT FAIL] {path}:{ln} JSON 解析失败: {exc}")
    return rows


def eq_value(a, b):
    """类型感知的 oracle 比对：bool 不与 int 混同。"""
    if isinstance(a, bool) or isinstance(b, bool):
        return isinstance(a, bool) and isinstance(b, bool) and a == b
    return a == b


def tau_of(s, l, e):
    return (s - l) / e if e > 0 else math.inf


def aggregate(records):
    """从调用记录聚合每个字段的计数与错值样例。"""
    stat = {name: {
        "n": 0, "strict_rej": 0, "lenient_rej": 0, "lenient_wrong": 0,
        "strict_wrong": 0, "strict_reasons": Counter(), "lenient_reasons": Counter(),
        "wrong_examples": [],
    } for _, _, name, _ in FIELD_ORDER}
    for rec in records:
        for f in rec["fields"]:
            name = f["name"]
            st = stat[name]
            st["n"] += 1
            so, lo = f["strict"], f["lenient"]
            if not so["accepted"]:
                st["strict_rej"] += 1
                st["strict_reasons"][so.get("reason", "")] += 1
            elif not eq_value(so.get("value"), f["oracle"]):
                st["strict_wrong"] += 1
            if not lo["accepted"]:
                st["lenient_rej"] += 1
                st["lenient_reasons"][lo.get("reason", "")] += 1
            elif not eq_value(lo.get("value"), f["oracle"]):
                st["lenient_wrong"] += 1
                if len(st["wrong_examples"]) < 6:
                    st["wrong_examples"].append({
                        "seq": rec["seq"], "group": rec["group"], "tool": rec["tool"],
                        "pattern": f.get("pattern"), "raw_token": f["raw_token"],
                        "oracle": f["oracle"], "lenient_value": lo.get("value"),
                        "path": lo.get("path"), "lossy": lo.get("lossy"),
                    })
    for st in stat.values():
        n = max(st["n"], 1)
        st["s"] = st["strict_rej"] / n
        st["l"] = st["lenient_rej"] / n
        st["e"] = st["lenient_wrong"] / n
        st["tau"] = tau_of(st["s"], st["l"], st["e"])
        st["strict_reasons"] = dict(st["strict_reasons"])
        st["lenient_reasons"] = dict(st["lenient_reasons"])
    return stat


def recompute_strategy(rec, modes):
    rej, wrong, wrong_fields, rej_fields = False, False, [], []
    for f in rec["fields"]:
        o = f["strict"] if modes.get(f["name"]) == "strict" else f["lenient"]
        if not o["accepted"]:
            rej = True
            rej_fields.append(f["name"])
            continue
        if not eq_value(o.get("value"), f["oracle"]):
            wrong = True
            wrong_fields.append(f["name"])
    return {"ok": not rej, "rejected_fields": rej_fields, "wrong_fields": wrong_fields, "wrong": wrong}


def main():
    summary = json.load(open(os.path.join(LOGDIR, "summary.json"), encoding="utf-8"))
    deployed_modes_go = summary["policy"]["modes"]
    calib = load_jsonl(os.path.join(LOGDIR, "calib_log.jsonl"))
    evals = load_jsonl(os.path.join(LOGDIR, "call_log.jsonl"))

    # ---------- 1. 日志逐条核对 ----------
    check("eval 日志行数=400", len(evals) == 400, f"实际 {len(evals)}")
    check("calib 日志行数=1600", len(calib) == 1600, f"实际 {len(calib)}")
    seqs = [r["seq"] for r in evals]
    check("eval seq 连续 1..400 且唯一", seqs == list(range(1, 401)))
    calseqs = [r["seq"] for r in calib]
    check("calib seq 连续 1..1600 且唯一", calseqs == list(range(1, 1601)))

    group_calls = Counter(r["group"] for r in evals)
    check("四组各 100 条", all(group_calls[g] == 100 for g in ["G1", "G2", "G3", "G4"]),
          dict(group_calls))
    tool_of_group = {g: t for g, t, _, _ in FIELD_ORDER}
    check("日志工具名与四组对应", all(r["tool"] == tool_of_group[r["group"]] for r in evals))

    token_checks = 0
    for rec in evals + calib:
        arg = json.loads(rec["raw_arg"])  # raw_arg 必须是合法 JSON 对象
        check(f"seq{rec['seq']} raw_arg 为对象", isinstance(arg, dict))
        for f in rec["fields"]:
            # 日志记录的 raw_token 必须就是 raw_arg 中该字段的原始值（语义一致）。
            tok_val = json.loads(f["raw_token"])
            check(f"seq{rec['seq']} 字段{f['name']} token 与 raw_arg 一致",
                  f["name"] in arg and eq_value(arg[f["name"]], tok_val),
                  f"token={f['raw_token']} arg={arg.get(f['name'])!r}")
            token_checks += 1
    check("全部 2000 条调用 × 2 字段 token 核对", token_checks == 4000, f"{token_checks} 个字段")

    # eval 的 legacy / strategies 必须能由逐字段结果重算复现。
    legacy_fail_recomputed = 0
    strat_recompute = {k: {"ok": 0, "rej_calls": 0, "wrong_calls": 0}
                       for k in ["all_strict", "all_lenient", "prefix"]}
    group_audit = {g: {"calls": 0, "legacy_fail": 0, "field_strict": Counter()}
                   for g in ["G1", "G2", "G3", "G4"]}
    for rec in evals:
        g = rec["group"]
        group_audit[g]["calls"] += 1
        leg = rec["legacy"]
        leg_rej = [f["name"] for f in rec["fields"] if not f["strict"]["accepted"]]
        if leg["ok"]:
            check(f"seq{rec['seq']} legacy.ok 一致", len(leg_rej) == 0)
        else:
            legacy_fail_recomputed += 1
            group_audit[g]["legacy_fail"] += 1
            check(f"seq{rec['seq']} legacy 拒绝字段一致",
                  sorted(leg["rejected_fields"]) == sorted(leg_rej),
                  f"log={leg['rejected_fields']} recompute={leg_rej}")
        for f in rec["fields"]:
            if not f["strict"]["accepted"]:
                group_audit[g]["field_strict"][f["name"]] += 1
        for sname, logged in rec["strategies"].items():
            modes = logged["modes"]
            if sname == "prefix":
                # 每条日志的 modes 只覆盖本工具的两个字段，必须与校准策略一致。
                expected_modes = {f["name"]: deployed_modes_go[f["name"]] for f in rec["fields"]}
                check(f"seq{rec['seq']} prefix.modes 与校准策略一致",
                      modes == expected_modes, f"log={modes} expected={expected_modes}")
            rc = recompute_strategy(rec, modes)
            log_rej = logged.get("rejected_fields") or []
            log_wrong = logged.get("wrong_fields") or []
            check(f"seq{rec['seq']} 策略{sname} 重算一致",
                  rc["ok"] == logged["ok"] and rc["wrong"] == logged["wrong"]
                  and sorted(rc["rejected_fields"]) == sorted(log_rej)
                  and sorted(rc["wrong_fields"]) == sorted(log_wrong),
                  f"logged={logged} recompute={rc}")
            agg = strat_recompute[sname]
            if logged["ok"]:
                agg["ok"] += 1
            else:
                agg["rej_calls"] += 1
            if logged["wrong"]:
                agg["wrong_calls"] += 1
    check("legacy 失败调用总数=279", legacy_fail_recomputed == 279, str(legacy_fail_recomputed))

    # ---------- 2. 聚合 calib / eval ----------
    calib_stat = aggregate(calib)
    eval_stat = aggregate(evals)

    # 与 Go summary 双实现对账。
    sum_fields = {f["name"]: f for f in summary["fields"]}
    for name in FIELD_NAMES:
        cs, es, sf = calib_stat[name], eval_stat[name], sum_fields[name]
        check(f"[{name}] calib n 对账", cs["n"] == sf["calib"]["n"] == 400)
        check(f"[{name}] calib strict_rej 对账", cs["strict_rej"] == sf["calib"]["strict_reject_count"],
              f"py={cs['strict_rej']} go={sf['calib']['strict_reject_count']}")
        check(f"[{name}] calib lenWrong 对账", cs["lenient_wrong"] == sf["calib"]["lenient_wrong_count"],
              f"py={cs['lenient_wrong']} go={sf['calib']['lenient_wrong_count']}")
        check(f"[{name}] eval strict_rej 对账", es["strict_rej"] == sf["eval"]["strict_reject_count"],
              f"py={es['strict_rej']} go={sf['eval']['strict_reject_count']}")
        check(f"[{name}] eval lenWrong 对账", es["lenient_wrong"] == sf["eval"]["lenient_wrong_count"],
              f"py={es['lenient_wrong']} go={sf['eval']['lenient_wrong_count']}")
    for g in ["G1", "G2", "G3", "G4"]:
        gs = next(x for x in summary["groups"] if x["group"] == g)
        check(f"[{g}] 组 legacy_fail 对账", group_audit[g]["legacy_fail"] == gs["legacy_fail_calls"],
              f"py={group_audit[g]['legacy_fail']} go={gs['legacy_fail_calls']}")
        for name, cnt in group_audit[g]["field_strict"].items():
            check(f"[{g}/{name}] 字段严格失败数对账", cnt == gs["field_strict_failures"][name],
                  f"py={cnt} go={gs['field_strict_failures'][name]}")
    for sname in ["all_strict", "all_lenient", "prefix"]:
        go = summary["strategies"][sname]
        py = strat_recompute[sname]
        check(f"策略[{sname}] 调用级聚合对账",
              py["ok"] == go["ok_calls"] and py["rej_calls"] == go["reject_calls"]
              and py["wrong_calls"] == go["wrong_calls"],
              f"py={py} go={go}")

    rho = float(summary["config"]["rho"])
    wR, wW = 1.0, rho

    # ---------- 3. 校准估计 -> 前缀策略 ----------
    calib_tau = {n: calib_stat[n]["tau"] for n in FIELD_NAMES}
    eval_tau = {n: eval_stat[n]["tau"] for n in FIELD_NAMES}
    designed = {n: sum_fields[n]["designed_latent"] for n in FIELD_NAMES}
    designed_tau = {
        n: tau_of(designed[n]["strict_reject_rate_nominal"],
                  designed[n]["lenient_reject_rate_nominal"],
                  designed[n]["lenient_wrong_rate_nominal"])
        for n in FIELD_NAMES}

    calib_order = sorted(FIELD_NAMES, key=lambda n: (calib_tau[n] if math.isfinite(calib_tau[n]) else math.inf,
                                                     FIELD_NAMES.index(n)))
    calib_prefix = [n for n in calib_order if calib_tau[n] <= rho]
    deployed_modes_go = summary["policy"]["modes"]
    deployed_modes = {n: ("S" if deployed_modes_go[n] == "strict" else "L") for n in FIELD_NAMES}
    check("Go 前缀与 Python 阈值反解一致",
          sorted([n for n, m in deployed_modes.items() if m == "S"]) == sorted(calib_prefix),
          f"go={summary['policy']['prefix_strict']} py={calib_prefix}")

    # ---------- 4. 256 种分配枚举（字段级可加代价，eval 实测率） ----------
    def field_cost(n, mode, stat_src, rho_use):
        st = stat_src[n]
        if mode == "S":
            return st["s"] * wR
        return st["l"] * wR + st["e"] * rho_use

    def assignment_cost(modes, stat_src, rho_use):
        return sum(field_cost(n, modes[n], stat_src, rho_use) for n in FIELD_NAMES)

    enumeration = []
    best = None
    for bits in __import__("itertools").product("SL", repeat=8):
        modes = dict(zip(FIELD_NAMES, bits))
        c_eval = assignment_cost(modes, eval_stat, rho)
        c_cal = assignment_cost(modes, calib_stat, rho)
        enumeration.append({"modes": modes, "cost_eval": c_eval, "cost_calib": c_cal})
        if best is None or c_eval < best["cost_eval"] - 1e-12:
            best = {"modes": modes, "cost_eval": c_eval, "cost_calib": c_cal}
    expost_prefix = sorted([n for n, m in best["modes"].items() if m == "S"],
                           key=lambda n: eval_tau[n])
    # 定理校验：枚举最优必须是 eval τ 升序的某个前缀（阈值策略）。
    eval_sorted = sorted(FIELD_NAMES, key=lambda n: (eval_tau[n] if math.isfinite(eval_tau[n]) else math.inf,
                                                      FIELD_NAMES.index(n)))
    threshold_prefix_modes = {n: ("S" if eval_tau[n] <= rho else "L") for n in FIELD_NAMES}
    c_threshold = assignment_cost(threshold_prefix_modes, eval_stat, rho)
    check("枚举最优 == eval 阈值前缀（前缀最优定理）",
          abs(c_threshold - best["cost_eval"]) < 1e-12,
          f"threshold_cost={c_threshold:.6f} enum_best={best['cost_eval']:.6f}")

    def named_costs(modes):
        return {
            "eval_field_cost": assignment_cost(modes, eval_stat, rho),
            "calib_field_cost": assignment_cost(modes, calib_stat, rho),
        }

    all_s = {n: "S" for n in FIELD_NAMES}
    all_l = {n: "L" for n in FIELD_NAMES}
    deployed = deployed_modes
    expost = threshold_prefix_modes
    strategy_costs = {
        "all_strict": {**named_costs(all_s),
                       "call_reject_rate": strat_recompute["all_strict"]["rej_calls"] / 400,
                       "call_wrong_rate": strat_recompute["all_strict"]["wrong_calls"] / 400,
                       "call_reject_calls": strat_recompute["all_strict"]["rej_calls"],
                       "call_wrong_calls": strat_recompute["all_strict"]["wrong_calls"]},
        "all_lenient": {**named_costs(all_l),
                        "call_reject_rate": strat_recompute["all_lenient"]["rej_calls"] / 400,
                        "call_wrong_rate": strat_recompute["all_lenient"]["wrong_calls"] / 400,
                        "call_reject_calls": strat_recompute["all_lenient"]["rej_calls"],
                        "call_wrong_calls": strat_recompute["all_lenient"]["wrong_calls"]},
        "prefix_deployed": {**named_costs(deployed),
                            "call_reject_rate": strat_recompute["prefix"]["rej_calls"] / 400,
                            "call_wrong_rate": strat_recompute["prefix"]["wrong_calls"] / 400,
                            "call_reject_calls": strat_recompute["prefix"]["rej_calls"],
                            "call_wrong_calls": strat_recompute["prefix"]["wrong_calls"]},
        "prefix_expost_eval": {**named_costs(expost)},
    }
    regret_deployed = strategy_costs["prefix_deployed"]["eval_field_cost"] - best["cost_eval"]

    # 沿校准风险序的 C(k) 曲线（k=前 k 个严格），分别用 calib/eval 率计价。
    curve = []
    for k in range(0, 9):
        modes_k = {n: ("S" if calib_order.index(n) < k else "L") for n in FIELD_NAMES}
        curve.append({
            "k": k, "strict_fields": calib_order[:k],
            "cost_eval_rates": assignment_cost(modes_k, eval_stat, rho),
            "cost_calib_rates": assignment_cost(modes_k, calib_stat, rho),
        })
    k_star_calib = len(calib_prefix)
    k_star_eval = sum(1 for n in eval_sorted if eval_tau[n] <= rho)

    # ---------- 5. 权重比扫描：边界移动 ----------
    rho_grid = [0.5, 1.0, 1.5, 2.0, 2.2, 2.3, 2.4, 2.5, 2.6, 2.7, 2.75, 2.8,
                3.0, 3.5, 4.0, 5.0, 6.0, 6.5, 7.0, 8.0, 10.0, 12.0, 15.0, 20.0]
    sweep = []
    for rv in rho_grid:
        kc = sum(1 for n in FIELD_NAMES if calib_tau[n] <= rv)
        ke = sum(1 for n in FIELD_NAMES if eval_tau[n] <= rv)
        kd = sum(1 for n in FIELD_NAMES if designed_tau[n] <= rv)
        sweep.append({"rho": rv, "k_calib": kc, "k_eval": ke, "k_designed": kd,
                      "prefix_calib": [n for n in calib_order if calib_tau[n] <= rv]})

    # ---------- 6. n=8 网格与估计误差 ----------
    def ladder(tau_map, names=None):
        names = names or [n for n in FIELD_NAMES if math.isfinite(tau_map[n])]
        ordered = sorted(names, key=lambda n: tau_map[n])
        gaps = [tau_map[ordered[i + 1]] - tau_map[ordered[i]] for i in range(len(ordered) - 1)]
        return ordered, gaps

    ord_star, gap_star = ladder(designed_tau)
    ord_hat, gap_hat = ladder(calib_tau)
    ord_obs, gap_obs = ladder(eval_tau)
    grid_n8 = {
        "designed": {"order": ord_star, "tau": {n: designed_tau[n] for n in ord_star},
                     "gaps": gap_star, "min_gap": min(gap_star)},
        "calib_hat": {"order": ord_hat, "tau": {n: calib_tau[n] for n in ord_hat},
                      "gaps": gap_hat, "min_gap": min(gap_hat)},
        "eval_obs": {"order": ord_obs, "tau": {n: eval_tau[n] for n in ord_obs},
                     "gaps": gap_obs, "min_gap": min(gap_obs)},
        "tau_error_vs_design": {n: (calib_tau[n] - designed_tau[n]) for n in FIELD_NAMES
                                if math.isfinite(designed_tau[n]) and math.isfinite(calib_tau[n])},
        "rate_deviation": {n: {
            "abs_e_hat_minus_e_obs_pp": abs(calib_stat[n]["e"] - eval_stat[n]["e"]) * 100,
            "abs_e_hat_minus_e_design_pp": abs(calib_stat[n]["e"] - designed[n]["lenient_wrong_rate_nominal"]) * 100,
            "abs_s_hat_minus_s_obs_pp": abs(calib_stat[n]["s"] - eval_stat[n]["s"]) * 100,
            "abs_s_hat_minus_s_design_pp": abs(calib_stat[n]["s"] - designed[n]["strict_reject_rate_nominal"]) * 100,
        } for n in FIELD_NAMES},
    }

    # ---------- 7. 字段数缩放族：线性增长 + 格宽 1/n ----------
    ns = [8, 16, 32, 64, 128, 256]
    scaling_rows = []
    for n in ns:
        j = np.arange(1, n + 1, dtype=float)
        tau = j / n                       # 均匀阈值网格，格宽 Δ=1/n
        e = 0.08 + 0.12 * (j - 1) / (n - 1)  # 错值率确定性铺开 [0.08,0.20]
        l = np.full(n, 0.03)
        d = tau * e
        s = d + l
        rho_op = 0.5
        k = int(np.sum(tau <= rho_op))    # 偶数 n -> n/2
        cS = s
        cL = l + rho_op * e
        cstar = float(cS[:k].sum() + cL[k:].sum())
        callS = float(cS.sum())
        callL = float(cL.sum())
        g_strict_side = callS - cstar     # 全严格相对最优前缀的额外代价（宽松侧字段）
        g_lenient_side = callL - cstar    # 全宽松相对最优前缀的额外代价（严格侧字段）
        delta = 1.0 / n
        rho_mid = 0.5 + 0.5 / n           # 边界放在第 k 与 k+1 格点正中
        local_flip_gap = float(e[k - 1] * abs(tau[k - 1] - rho_mid))
        m_cell = math.ceil(0.09 / delta ** 2)      # p(1-p)≈0.09, SE<=Δ
        m_half = math.ceil(0.36 / delta ** 2)     # SE<=Δ/2
        scaling_rows.append({
            "n": n, "k_boundary": k, "grid_cell_delta": delta,
            "cost_optimal": cstar, "cost_all_strict": callS, "cost_all_lenient": callL,
            "gap_strict_side": g_strict_side, "gap_lenient_side": g_lenient_side,
            "gap_per_n_strict": g_strict_side / n, "gap_per_n_lenient": g_lenient_side / n,
            "local_one_field_flip_gap": local_flip_gap,
            "m_samples_for_one_cell_p01": m_cell, "m_samples_for_half_cell_p01": m_half,
        })
    gn = np.array([r["gap_strict_side"] for r in scaling_rows])
    gl = np.array([r["gap_lenient_side"] for r in scaling_rows])
    nn = np.array(ns, dtype=float)
    fit_s = np.polyfit(nn, gn, 1)
    fit_l = np.polyfit(nn, gl, 1)
    def r2(y, yhat):
        ss_res = float(np.sum((y - yhat) ** 2))
        ss_tot = float(np.sum((y - y.mean()) ** 2))
        return 1 - ss_res / ss_tot
    scaling_fit = {
        "strict_side": {"slope": float(fit_s[0]), "intercept": float(fit_s[1]),
                        "r2": r2(gn, np.polyval(fit_s, nn))},
        "lenient_side": {"slope": float(fit_l[0]), "intercept": float(fit_l[1]),
                         "r2": r2(gl, np.polyval(fit_l, nn))},
    }
    with open(os.path.join(LOGDIR, "scaling.csv"), "w", newline="", encoding="utf-8") as fh:
        w = csv.DictWriter(fh, fieldnames=list(scaling_rows[0].keys()))
        w.writeheader()
        w.writerows(scaling_rows)

    # ---------- 8. 蒙特卡洛：固定估计噪声下边界错位概率随 n ----------
    rng = np.random.default_rng(20261202)
    mc_rows = []
    trials = 4000
    for n in [8, 32, 128]:
        tau = np.arange(1, n + 1, dtype=float) / n
        rho_mid = 0.5 + 0.5 / n
        k_true = int(np.sum(tau <= rho_mid))
        for sigma in [0.02, 0.05, 0.10]:
            errs = rng.normal(0.0, sigma, size=(trials, n))
            k_hat = np.sum(tau[None, :] + errs <= rho_mid, axis=1)
            p_err = float(np.mean(k_hat != k_true))
            mc_rows.append({"n": n, "sigma_tau": sigma, "grid_cell": 1 / n,
                            "sigma_over_cell": sigma * n, "k_true": k_true,
                            "boundary_misplace_prob": p_err})
    with open(os.path.join(LOGDIR, "mc_grid.csv"), "w", newline="", encoding="utf-8") as fh:
        w = csv.DictWriter(fh, fieldnames=list(mc_rows[0].keys()))
        w.writeheader()
        w.writerows(mc_rows)

    # ---------- 写出 audit.json ----------
    audit = {
        "checks_summary": {"total": len(checks),
                           "passed": sum(1 for c in checks if c["pass"]),
                           "failed": [c for c in checks if not c["pass"]][:20]},
        "rho": rho,
        "field_order": FIELD_NAMES,
        "calib_stat": {n: {k: v for k, v in calib_stat[n].items() if k != "wrong_examples"} for n in FIELD_NAMES},
        "eval_stat": {n: {k: v for k, v in eval_stat[n].items() if k != "wrong_examples"} for n in FIELD_NAMES},
        "wrong_examples": {n: eval_stat[n]["wrong_examples"] for n in FIELD_NAMES},
        "group_audit": {g: {"calls": group_audit[g]["calls"], "legacy_fail": group_audit[g]["legacy_fail"],
                            "field_strict": dict(group_audit[g]["field_strict"])} for g in group_audit},
        "strategy_call_agg": strat_recompute,
        "strategy_costs": strategy_costs,
        "regret_deployed_vs_expost": regret_deployed,
        "best_enum": {"modes": best["modes"], "cost_eval": best["cost_eval"]},
        "calib_order": calib_order, "calib_prefix": calib_prefix,
        "eval_sorted": eval_sorted, "k_star_calib": k_star_calib, "k_star_eval": k_star_eval,
        "curve": curve, "sweep": sweep,
        "grid_n8": grid_n8,
        "scaling_rows": scaling_rows, "scaling_fit": scaling_fit, "mc_rows": mc_rows,
        "n_checks": len(checks), "all_checks_pass": all(c["pass"] for c in checks),
    }
    with open(os.path.join(LOGDIR, "audit.json"), "w", encoding="utf-8") as fh:
        json.dump(audit, fh, ensure_ascii=False, indent=2, default=str)

    write_tables_md(audit, summary)
    print(f"[audit] 全部 {len(checks)} 项核对通过")
    print(f"[audit] rho={rho} 部署前缀={calib_prefix}")
    print(f"[audit] eval 字段代价: all_strict={strategy_costs['all_strict']['eval_field_cost']:.3f} "
          f"all_lenient={strategy_costs['all_lenient']['eval_field_cost']:.3f} "
          f"prefix={strategy_costs['prefix_deployed']['eval_field_cost']:.3f} "
          f"expost={strategy_costs['prefix_expost_eval']['eval_field_cost']:.3f} "
          f"regret={regret_deployed:.4f}")
    print(f"[audit] 调用级拒绝率 all_strict={strat_recompute['all_strict']['rej_calls']/400:.3f} "
          f"all_lenient={strat_recompute['all_lenient']['rej_calls']/400:.3f} "
          f"prefix={strat_recompute['prefix']['rej_calls']/400:.3f}")
    print(f"[audit] 调用级错值率 all_lenient={strat_recompute['all_lenient']['wrong_calls']/400:.3f} "
          f"prefix={strat_recompute['prefix']['wrong_calls']/400:.3f}")


def md_table(headers, rows):
    def cell(x):
        return str(x).replace("|", "\\|").replace("\n", " ")
    out = ["| " + " | ".join(cell(h) for h in headers) + " |",
           "|" + "---|" * len(headers)]
    for r in rows:
        out.append("| " + " | ".join(cell(x) for x in r) + " |")
    return "\n".join(out)


def write_tables_md(audit, summary):
    L = []
    L.append("# 自动核对与计算表（analysis/audit.py 生成）\n")
    L.append(f"核对项 {audit['n_checks']} 条，全部通过：{audit['all_checks_pass']}。\n")

    # T1 日志核对
    L.append("## T1 日志逐条核对\n")
    L.append(md_table(["对象", "数量", "核对方式", "结果"], [
        ["calib_log.jsonl", "1600 行", "JSON 逐行解析 + seq 连续 1..1600", "PASS"],
        ["call_log.jsonl", "400 行", "JSON 逐行解析 + seq 连续 1..400", "PASS"],
        ["字段 token", "4000 个", "raw_token 与 raw_arg 同名字段语义一致", "PASS"],
        ["legacy 结果", "400 条", "由 strict.accepted 重算 legacy.ok/拒绝字段", "PASS"],
        ["三策略结果", "1200 条", "由逐字段双模式结果按 modes 重算", "PASS"],
        ["Go summary 对账", "8 字段×4 计数 + 4 组 + 3 策略", "Python 独立聚合 vs summary.json", "PASS"],
    ]))
    L.append("")

    # T2 四组失败对账
    rows = []
    go_groups = {g["group"]: g for g in summary["groups"]}
    for g in ["G1", "G2", "G3", "G4"]:
        ga = audit["group_audit"][g]
        gg = go_groups[g]
        ff = ga["field_strict"]
        fstr = ", ".join(f"{n}:{c}" for n, c in ff.items()) or "—"
        rows.append([g, gg["tool"], ga["calls"], ga["legacy_fail"], gg["legacy_fail_calls"],
                     "一致" if ga["legacy_fail"] == gg["legacy_fail_calls"] else "不一致", fstr])
    L.append("## T2 四组字段失败次数 vs 调用日志（逐条汇总）\n")
    L.append(md_table(["组", "示例工具", "调用数", "日志重算 legacy 失败", "summary 记录", "对账", "组内各字段严格失败数"], rows))
    L.append("")
    L.append(f"四组合计 legacy 失败 {sum(audit['group_audit'][g]['legacy_fail'] for g in audit['group_audit'])}"
             f"/400（= 全严格策略调用拒绝数 {audit['strategy_call_agg']['all_strict']['rej_calls']}）。\n")

    # T3 八字段审计总表
    rows = []
    for idx, (g, tool, name, kind) in enumerate(FIELD_ORDER):
        es, cs = audit["eval_stat"][name], audit["calib_stat"][name]
        rd = audit["grid_n8"]["rate_deviation"][name]
        tauo = audit["grid_n8"]["eval_obs"]["tau"].get(name)
        taug = audit["grid_n8"]["calib_hat"]["tau"].get(name)
        tas = audit["grid_n8"]["designed"]["tau"].get(name)
        rows.append([
            f"{g}/{tool}", name, kind, es["n"], es["strict_rej"], f"{es['s']:.3f}",
            es["lenient_rej"], es["lenient_wrong"], f"{es['e']:.3f}",
            f"{cs['e']:.3f}", f"{rd['abs_e_hat_minus_e_obs_pp']:.1f}pp",
            ("∞" if tauo is None or math.isinf(tauo) else f"{tauo:.2f}"),
            ("∞" if taug is None or math.isinf(taug) else f"{taug:.2f}"),
            ("∞" if tas is None or math.isinf(tas) else f"{tas:.2f}"),
            summary["policy"]["modes"][name],
        ])
    L.append("## T3 八个字段实测风险与估计偏差（eval n=100/字段，calib n=400/字段）\n")
    L.append(md_table(["组/工具", "字段", "类型", "n", "严格失败次", "s_obs", "宽松残留拒", "宽松错值次",
                       "风险 e_obs", "风险估计 ê(calib)", "占比偏差|ê−e_obs|",
                       "τ_obs", "τ̂_calib", "τ*_设计", "部署模式"], rows))
    L.append("")

    # T4 失败超一次字段清单（题目硬性要求）
    rows = []
    for g, tool, name, kind in FIELD_ORDER:
        es = audit["eval_stat"][name]
        if es["strict_rej"] > 1:
            rd = audit["grid_n8"]["rate_deviation"][name]
            ex = audit["wrong_examples"][name]
            ex_str = "; ".join(f"seq{x['seq']} {x['pattern']}→{x['lenient_value']!r}≠{x['oracle']!r}" for x in ex[:3]) or "无"
            rows.append([
                f"{g} {tool}", name, kind, es["strict_rej"],
                f"{es['e']*100:.1f}%（{es['lenient_wrong']}/{es['n']}）",
                f"{rd['abs_e_hat_minus_e_obs_pp']:.1f}pp（calib {audit['calib_stat'][name]['e']*100:.1f}% vs eval {es['e']*100:.1f}%）",
                f"{rd['abs_s_hat_minus_s_obs_pp']:.1f}pp", ex_str,
            ])
    L.append("## T4 失败超过一次的字段：字段 / 风险 / 占比偏差（逐条日志可溯）\n")
    L.append(md_table(["组/工具", "字段", "类型", "严格失败次数(>1)", "风险=宽松错值率 e_obs",
                       "风险占比偏差（估计 vs 实测）", "拒绝率占比偏差 |ŝ−s_obs|", "错值日志样例（seq/形态/解析值≠真值）"], rows))
    L.append("")

    # T5 策略对比
    sc = audit["strategy_costs"]
    rows = []
    name_cn = {"all_strict": "全严格", "all_lenient": "全宽松", "prefix_deployed": "前缀严格(校准部署)",
               "prefix_expost_eval": "前缀严格(eval 事后最优)"}
    for k in ["all_strict", "all_lenient", "prefix_deployed", "prefix_expost_eval"]:
        v = sc[k]
        rows.append([name_cn[k],
                     f"{v.get('call_reject_calls', '—')}" if "call_reject_calls" in v else "—",
                     f"{v.get('call_reject_rate', 0):.3f}" if "call_reject_rate" in v else "—",
                     f"{v.get('call_wrong_calls', '—')}" if "call_wrong_calls" in v else "—",
                     f"{v.get('call_wrong_rate', 0):.3f}" if "call_wrong_rate" in v else "—",
                     f"{v['eval_field_cost']:.3f}", f"{v['calib_field_cost']:.3f}"])
    L.append(f"## T5 三种（+事后最优）策略对比（权重 wR=1, wW=ρ={audit['rho']}；字段级代价 C=Σ[严格 s_i 或 宽松 l_i+ρe_i]）\n")
    L.append(md_table(["策略", "调用拒绝数", "调用拒绝率", "调用错值数", "调用错值率", "eval 字段代价", "calib 字段代价"], rows))
    L.append("")
    L.append(f"部署前缀相对 eval 事后最优的代价遗憾 regret = {audit['regret_deployed_vs_expost']:.4f}（字段级、rate 单位）。\n")

    # T6 代价曲线
    rows = [[c["k"], ", ".join(c["strict_fields"]) or "（全宽松）", f"{c['cost_eval_rates']:.3f}",
             f"{c['cost_calib_rates']:.3f}"] for c in audit["curve"]]
    L.append(f"## T6 沿校准风险序的前缀长度 k 代价曲线（k={audit['k_star_calib']} 为校准边界）\n")
    L.append(md_table(["k（前 k 个严格）", "严格前缀字段", "C(k) eval 率", "C(k) calib 率"], rows))
    L.append("")

    # T7 扫描
    rows = [[s["rho"], s["k_calib"], s["k_eval"], s["k_designed"], ", ".join(s["prefix_calib"]) or "—"]
            for s in audit["sweep"]]
    L.append("## T7 反解边界：前缀长度 k* 随权重比 ρ=wW/wR 移动\n")
    L.append(md_table(["ρ", "k*(校准 τ̂)", "k*(eval τ_obs)", "k*(设计 τ*)", "校准严格前缀"], rows))
    L.append("")

    # T8 网格
    g8 = audit["grid_n8"]
    rows = []
    for label, key in [("设计真值 τ*", "designed"), ("校准估计 τ̂", "calib_hat"), ("eval 实测 τ_obs", "eval_obs")]:
        d = g8[key]
        rows.append([label, " < ".join(f"{n}({d['tau'][n]:.2f})" for n in d["order"]),
                     ", ".join(f"{x:.3f}" for x in d["gaps"]), f"{d['min_gap']:.3f}"])
    L.append("## T8 n=8 的风险阈值网格与相邻格宽\n")
    L.append(md_table([" ladder", "升序阈值", "相邻格宽", "最小格(一个格)"], rows))
    L.append("")
    te = g8["tau_error_vs_design"]
    L.append("校准 τ̂ 相对设计 τ* 的误差：" + ", ".join(f"{n} {v:+.2f}" for n, v in te.items()) + "。\n")

    # T9 缩放
    rows = [[r["n"], r["k_boundary"], f"{r['grid_cell_delta']:.4f}", f"{r['gap_strict_side']:.3f}",
             f"{r['gap_lenient_side']:.3f}", f"{r['gap_per_n_strict']:.4f}", f"{r['gap_per_n_lenient']:.4f}",
             f"{r['local_one_field_flip_gap']:.5f}", r["m_samples_for_one_cell_p01"]]
            for r in audit["scaling_rows"]]
    fit = audit["scaling_fit"]
    L.append("## T9 字段数缩放族（均匀网格 τ_j=j/n，ρ=0.5 边界居中）\n")
    L.append(md_table(["n", "边界 k", "格宽 Δ=1/n", "严格侧代价差 G_S", "宽松侧代价差 G_L",
                       "G_S/n", "G_L/n", "边界单字段翻转代价", "ε<Δ 所需每字段样本 m≈0.09n²"], rows))
    L.append("")
    L.append(f"线性拟合：G_S ≈ {fit['strict_side']['slope']:.4f}·n + {fit['strict_side']['intercept']:.4f} "
             f"(R²={fit['strict_side']['r2']:.6f})；G_L ≈ {fit['lenient_side']['slope']:.4f}·n + "
             f"{fit['lenient_side']['intercept']:.4f} (R²={fit['lenient_side']['r2']:.6f})。\n")

    # T10 MC
    rows = [[m["n"], m["sigma_tau"], f"{m['grid_cell']:.4f}", f"{m['sigma_over_cell']:.2f}",
             m["k_true"], f"{m['boundary_misplace_prob']:.3f}"] for m in audit["mc_rows"]]
    L.append("## T10 蒙特卡洛：固定 τ 估计噪声 σ 下边界错位概率（4000 次/格，种子 20261202）\n")
    L.append(md_table(["n", "σ(τ 绝对噪声)", "格宽 Δ", "σ/Δ", "真边界 k", "边界错位概率"], rows))
    L.append("")
    L.append("> 解读：σ 固定时 n 越大、Δ=1/n 越小，σ/Δ 越大，边界越容易错位；要把错位概率压下去，"
             "风险估计误差必须小于一个格 Δ，且每字段校准样本量随 n² 增长。\n")

    with open(os.path.join(LOGDIR, "tables.md"), "w", encoding="utf-8") as fh:
        fh.write("\n".join(L))


if __name__ == "__main__":
    main()
