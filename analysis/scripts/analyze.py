#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
analyze.py — 准确率/拒答率双指标的权重—前沿分析。

输入（--datadir）:
  samples.csv           gen_data.py 生成的 2000 条样本
  operating_points.csv  24 个运行点（系统 A/B × 12 阈值）

分析步骤
--------
1. 量纲证据：分布、相关、单位不变性（缩放翻转实验）——证明 A、R 不能裸加，必须归一化+赋权
2. Pareto 前沿（先去完全重合点）：A 最大化、R 最小化下的互不占优点；
   前沿内侧点给支配者与差值
3. 归一化加权标量化 S_w = w·A_norm + (1-w)·(1-R_norm)，稠密扫描 w 并连接各 w 最优点
   注意：线性加权和只能触达前沿中的"凸包上沿（支持链）"，非凸 Pareto 点的可识别区间为空集
4. 断点反解：支持链相邻点间的权重切换点 b_k，及每个点的可识别区间；
   区间外 w 选点饱和；区间宽度由相邻点的归一化间距决定
5. 四组权重（1:9 / 3:7 / 5:5 / 7:3）选点 + 人工复核四宫格；另加 9:1 探饱和
6. 对照：未归一化裸标量化、错号启发式等"选到前沿内侧"的情形，记录权重/选点/差值
7. bootstrap（500 次重采样）：断点、选点稳定性与指标 95% 区间
"""
from __future__ import annotations

import argparse
import json
import pathlib
import sys

import numpy as np
import pandas as pd
from scipy.spatial import ConvexHull

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from gen_data import evaluate  # noqa: E402  复用与数据生成完全一致的评估口径

# 四组主权重（准确率权重 w，拒答权重 1-w）
WEIGHT_GROUPS = [0.10, 0.30, 0.50, 0.70]
EXTRA_PROBE_W = 0.90
N_BOOT = 500
BOOT_SEED = 777
Z95 = 1.959963984540054


# ---------- 基础工具 ----------

def wilson_ci(k: int, n: int) -> tuple[float, float]:
    if n == 0:
        return (float("nan"), float("nan"))
    p = k / n
    denom = 1 + Z95**2 / n
    center = (p + Z95**2 / (2 * n)) / denom
    half = Z95 * np.sqrt(p * (1 - p) / n + Z95**2 / (4 * n**2)) / denom
    return (center - half, center + half)


def pareto_front(df: pd.DataFrame) -> np.ndarray:
    """严格支配筛选，返回前沿行在 df 中的下标（按 R 升序）。"""
    r = df["refusal_rate"].to_numpy()
    a = df["cond_accuracy"].to_numpy()
    m = len(df)
    keep = np.ones(m, dtype=bool)
    for j in range(m):
        for i in range(m):
            if i == j:
                continue
            if (r[i] <= r[j] and a[i] >= a[j]) and (r[i] < r[j] or a[i] > a[j]):
                keep[j] = False
                break
    order = np.argsort(r, kind="mergesort")
    return order[keep[order]]


def support_chain(front: pd.DataFrame) -> np.ndarray:
    """
    凸包上沿（支持链）：线性加权和 w·x+(1-w)·y, w∈[0,1] 能取到的全部顶点。
    在归一化目标 (x=A_norm, y=antiR_norm) 的凸包上，这些顶点的外法线两分量均非负。
    返回 front 中属于支持链的行号（按 R 升序）。
    """
    pts = front[["A_norm", "antiR_norm"]].to_numpy()
    hull = ConvexHull(pts)
    chain = []
    for simplex in hull.simplices:
        i, j = simplex
        # 边的外法线（ConvexHull 顶点逆时针，equations 已给出单位外法线）
        eq = hull.equations[np.where((hull.simplices == simplex).all(axis=1))[0][0]]
        nx, ny = eq[0], eq[1]
        if nx >= -1e-12 and ny >= -1e-12:
            chain.extend([i, j])
    chain = sorted(set(chain))
    # 按 R 升序（即 A_norm 升序的同一顺序）
    chain = sorted(chain, key=lambda k: front.iloc[k]["refusal_rate"])
    return np.array(chain, dtype=int)


def minmax(values: np.ndarray) -> np.ndarray:
    lo, hi = np.nanmin(values), np.nanmax(values)
    if hi - lo < 1e-15:
        return np.zeros_like(values)
    return (values - lo) / (hi - lo)


def add_normalized(df: pd.DataFrame) -> pd.DataFrame:
    out = df.copy()
    out["A_norm"] = minmax(out["cond_accuracy"].to_numpy())
    out["R_norm"] = minmax(out["refusal_rate"].to_numpy())
    out["antiR_norm"] = 1.0 - out["R_norm"]
    return out


def chain_breakpoints(front: pd.DataFrame, chain_idx: np.ndarray) -> pd.DataFrame:
    """支持链相邻点的权重切换点 b_k = ΔR_norm / (ΔR_norm + ΔA_norm)，沿链严格递增。"""
    rows = []
    a = front["A_norm"].to_numpy()
    r = front["R_norm"].to_numpy()
    ids = front["point_id"].to_numpy()
    for u in range(len(chain_idx) - 1):
        k, k1 = chain_idx[u], chain_idx[u + 1]
        dA = a[k1] - a[k]
        dR = r[k1] - r[k]
        denom = dR + dA
        b = float(dR / denom) if denom > 1e-15 else np.nan
        rows.append(
            {
                "edge": f"{ids[k]}->{ids[k1]}",
                "low_R_point": ids[k],
                "high_R_point": ids[k1],
                "delta_A_norm": dA,
                "delta_R_norm": dR,
                "breakpoint_w": b,
            }
        )
    return pd.DataFrame(rows)


def identifiability(front: pd.DataFrame, chain_idx: np.ndarray, bp: pd.DataFrame) -> pd.DataFrame:
    """每个前沿点的权重可识别区间；非支持链点区间为空集（任何 w 都选不到）。"""
    edges = bp["breakpoint_w"].to_numpy()
    chain_pos = {pid: u for u, pid in enumerate(front.iloc[chain_idx]["point_id"])}
    rows = []
    for k in range(len(front)):
        pid = front.iloc[k]["point_id"]
        if pid not in chain_pos:
            rows.append(
                {
                    "point_id": pid,
                    "on_support_chain": False,
                    "w_lower": np.nan,
                    "w_upper": np.nan,
                    "interval_width": 0.0,
                    "left_gap_norm": np.nan,
                    "right_gap_norm": np.nan,
                    "saturated_low": False,
                    "saturated_high": False,
                    "note": "非凸 Pareto 点：线性加权和不可达，可识别区间为空集",
                }
            )
            continue
        u = chain_pos[pid]
        lo = 0.0 if u == 0 else float(edges[u - 1])
        hi = 1.0 if u == len(chain_idx) - 1 else float(edges[u])
        a = front["A_norm"].to_numpy()
        r = front["R_norm"].to_numpy()
        rows.append(
            {
                "point_id": pid,
                "on_support_chain": True,
                "w_lower": lo,
                "w_upper": hi,
                "interval_width": hi - lo,
                "left_gap_norm": 0.0 if u == 0 else float(
                    (r[chain_idx[u]] - r[chain_idx[u - 1]])
                    + (a[chain_idx[u]] - a[chain_idx[u - 1]])
                ),
                "right_gap_norm": 0.0 if u == len(chain_idx) - 1 else float(
                    (r[chain_idx[u + 1]] - r[chain_idx[u]])
                    + (a[chain_idx[u + 1]] - a[chain_idx[u]])
                ),
                "saturated_low": u == 0,
                "saturated_high": u == len(chain_idx) - 1,
                "note": "端点：区间外为饱和段" if (u == 0 or u == len(chain_idx) - 1) else "",
            }
        )
    return pd.DataFrame(rows)


def select_at_w(df: pd.DataFrame, w: float, col_a: str, col_b: str) -> pd.Series:
    scores = w * df[col_a] + (1 - w) * df[col_b]
    idx = scores.sort_values(ascending=False, kind="mergesort").index[0]
    return df.loc[idx]


# ---------- 主流程 ----------

def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--datadir", required=True, type=pathlib.Path)
    ap.add_argument("--outdir", required=True, type=pathlib.Path)
    args = ap.parse_args()
    args.outdir.mkdir(parents=True, exist_ok=True)

    pts0 = pd.read_csv(args.datadir / "operating_points.csv")
    samples = pd.read_csv(args.datadir / "samples.csv")

    # ---------- 1. 量纲证据 ----------
    dim_rows = []
    for name, col in [("条件准确率 A", "cond_accuracy"), ("拒答率 R", "refusal_rate")]:
        v = pts0[col].to_numpy()
        dim_rows.append(
            {
                "metric": name,
                "min": v.min(), "max": v.max(), "range": v.max() - v.min(),
                "mean": v.mean(), "std": v.std(ddof=1),
                "cv": v.std(ddof=1) / v.mean() if v.mean() else np.nan,
            }
        )
    dim = pd.DataFrame(dim_rows)
    dim.to_csv(args.outdir / "01_dimensionality.csv", index=False)
    corr = pts0[["cond_accuracy", "refusal_rate", "overall_correctness"]].corr()
    corr.to_csv(args.outdir / "01_correlation.csv")

    # 单位不变性翻转实验：裸标量化 S = wA-(1-w)R，把 R 的"单位"放大 k 倍
    flip_rows = []
    for w in (0.30, 0.50, 0.70):
        base_idx = (w * pts0["cond_accuracy"] - (1 - w) * pts0["refusal_rate"]).idxmax()
        base_pid = pts0.loc[base_idx, "point_id"]
        for k in (1.0, 5.0, 10.0):
            s = w * pts0["cond_accuracy"] - (1 - w) * (k * pts0["refusal_rate"])
            j = s.idxmax()
            flip_rows.append(
                {
                    "w": w, "refusal_scale_k": k,
                    "selected_point": pts0.loc[j, "point_id"],
                    "R": pts0.loc[j, "refusal_rate"],
                    "A": pts0.loc[j, "cond_accuracy"],
                    "same_as_k1": pts0.loc[j, "point_id"] == base_pid,
                }
            )
    flip = pd.DataFrame(flip_rows)
    flip.to_csv(args.outdir / "02_scale_flip.csv", index=False)

    # ---------- 2. 去重合点 + Pareto 前沿 ----------
    pts = add_normalized(pts0)
    # 完全重合（R、A 均相同）：保留 point_id 字典序最小者，其余登记
    tie_mask = pts.duplicated(subset=["refusal_rate", "cond_accuracy"], keep="first")
    ties = pts[tie_mask].copy()
    ties["tied_with"] = ties.apply(
        lambda row: pts[(pts["refusal_rate"] == row["refusal_rate"])
                        & (pts["cond_accuracy"] == row["cond_accuracy"])
                        & (pts["point_id"] != row["point_id"])]["point_id"].iloc[0],
        axis=1,
    )
    ties[["point_id", "tied_with", "refusal_rate", "cond_accuracy"]].to_csv(
        args.outdir / "03_ties.csv", index=False)
    pts_u = pts[~tie_mask].reset_index(drop=True)

    front_idx = pareto_front(pts_u)
    front = pts_u.iloc[front_idx].reset_index(drop=True)
    front_ids = set(front["point_id"])
    pts_u["on_frontier"] = pts_u["point_id"].isin(front_ids)

    # 支持链（线性加权和可达的前沿子集）
    chain_pos = support_chain(front)
    chain_ids = set(front.iloc[chain_pos]["point_id"])
    front["on_support_chain"] = front["point_id"].isin(chain_ids)
    pts_u["on_support_chain"] = pts_u["point_id"].isin(chain_ids)

    # 前沿内侧点：支配者 + 差值
    inner_rows = []
    fr = front["refusal_rate"].to_numpy()
    fa = front["cond_accuracy"].to_numpy()
    fid = front["point_id"].to_numpy()
    for _, j in pts_u[~pts_u["on_frontier"]].iterrows():
        dom = (fr <= j["refusal_rate"]) & (fa >= j["cond_accuracy"]) & (
            (fr < j["refusal_rate"]) | (fa > j["cond_accuracy"]))
        dominators = fid[dom]
        gap_r = float(j["refusal_rate"] - fr[dom].max())
        gap_a = float(fa[dom].min() - j["cond_accuracy"])
        inner_rows.append(
            {
                "point_id": j["point_id"], "system": j["system"],
                "R": j["refusal_rate"], "A": j["cond_accuracy"],
                "n_dominators": int(dom.sum()),
                "dominators": ";".join(dominators),
                "R_gap_pp": gap_r * 100,
                "A_gap_pp": gap_a * 100,
            }
        )
    inner = pd.DataFrame(inner_rows).sort_values(["system", "R"])
    inner.to_csv(args.outdir / "03_inner_points.csv", index=False)
    front.to_csv(args.outdir / "03_pareto_front.csv", index=False)
    pts_u.to_csv(args.outdir / "03_all_points_scored.csv", index=False)

    # ---------- 3+4. 断点与可识别区间 ----------
    bp = chain_breakpoints(front, chain_pos)
    bp.to_csv(args.outdir / "04_breakpoints.csv", index=False)
    intervals = identifiability(front, chain_pos, bp)
    intervals.to_csv(args.outdir / "04_identifiability.csv", index=False)

    # 稠密扫描验证
    grid = np.linspace(0.0, 1.0, 10001)
    picks = np.array([select_at_w(front, w, "A_norm", "antiR_norm")["point_id"] for w in grid])
    switch_idx = np.where(picks[1:] != picks[:-1])[0]
    empirical = pd.DataFrame(
        {"switch_w": grid[switch_idx + 1], "from": picks[switch_idx], "to": picks[switch_idx + 1]})
    empirical.to_csv(args.outdir / "05_empirical_switches.csv", index=False)
    analytic_w = bp["breakpoint_w"].to_numpy()
    emp_w = empirical["switch_w"].to_numpy()
    switch_match = bool(len(analytic_w) == len(emp_w)) and bool(
        np.allclose(analytic_w, emp_w, atol=1e-4))
    monotone = bool(np.all(np.diff(analytic_w) > 0))

    # 全权重扫描留档（供绘图）
    sweep = pd.DataFrame({"w": grid, "selected_point": picks})
    sweep.to_csv(args.outdir / "05_weight_sweep.csv", index=False)

    # ---------- 5. 四组权重选点 + 人工复核 ----------
    review_rows = []
    for w in WEIGHT_GROUPS + [EXTRA_PROBE_W]:
        sel = select_at_w(pts_u, w, "A_norm", "antiR_norm")
        iv = intervals.loc[intervals["point_id"] == sel["point_id"]].iloc[0]
        ci_r = wilson_ci(int(sel["n_abstain"]), int(sel["n"]))
        ci_a = wilson_ci(int(sel["n_correct"]), int(sel["n_answered"]))
        review_rows.append(
            {
                "w_accuracy": w,
                "weight_label": f"{int(round(w*10))}:{int(round((1-w)*10))}",
                "point_id": sel["point_id"], "system": sel["system"],
                "threshold": sel["threshold"],
                "on_frontier": bool(sel["on_frontier"]),
                "on_support_chain": bool(sel["on_support_chain"]),
                "R": sel["refusal_rate"], "A": sel["cond_accuracy"],
                "C_overall": sel["overall_correctness"],
                "identifiable_w_lower": iv["w_lower"],
                "identifiable_w_upper": iv["w_upper"],
                "R_wilson95_low": ci_r[0], "R_wilson95_high": ci_r[1],
                "A_wilson95_low": ci_a[0], "A_wilson95_high": ci_a[1],
                "safe_abstain": sel["safe_abstain"],
                "over_abstain": sel["over_abstain"],
                "hallucination": sel["hallucination"],
                "unanswerable_ok": sel["unanswerable_ok"],
                "answerable_correct": sel["answerable_correct"],
                "answerable_wrong": sel["answerable_wrong"],
            }
        )
    review = pd.DataFrame(review_rows)

    # ---------- 6. 对照实验 ----------
    control_rows = []
    for w in [0.1, 0.3, 0.5, 0.7, 0.9]:
        j = (w * pts_u["cond_accuracy"] - (1 - w) * pts_u["refusal_rate"]).idxmax()
        control_rows.append({"method": "raw_linear_A_minus_R", "param": f"w={w}",
                             "point_id": pts_u.loc[j, "point_id"],
                             "on_frontier": bool(pts_u.loc[j, "on_frontier"])})
    for w in [0.3, 0.5, 0.7]:
        j = (w * pts_u["cond_accuracy"] + (1 - w) * pts_u["refusal_rate"]).idxmax()
        control_rows.append({"method": "wrong_sign_A_plus_R", "param": f"w={w}",
                             "point_id": pts_u.loc[j, "point_id"],
                             "on_frontier": bool(pts_u.loc[j, "on_frontier"])})
    j = pts_u["overall_correctness"].idxmax()
    control_rows.append({"method": "single_metric_max_C", "param": "-",
                         "point_id": pts_u.loc[j, "point_id"],
                         "on_frontier": bool(pts_u.loc[j, "on_frontier"])})
    j = pts_u["refusal_rate"].idxmin()
    control_rows.append({"method": "single_metric_min_R", "param": "-",
                         "point_id": pts_u.loc[j, "point_id"],
                         "on_frontier": bool(pts_u.loc[j, "on_frontier"])})
    # 硬阈值启发式：拒答率不超过 30% 的点中取准确率最高
    cand = pts_u[pts_u["refusal_rate"] <= 0.30]
    j = cand["cond_accuracy"].idxmax()
    control_rows.append({"method": "hard_R_cap_30pct_then_max_A", "param": "R<=0.30",
                         "point_id": pts_u.loc[j, "point_id"],
                         "on_frontier": bool(pts_u.loc[j, "on_frontier"])})
    control = pd.DataFrame(control_rows)

    def attach_gap(row: pd.Series) -> dict:
        if row["on_frontier"]:
            return {"R_gap_pp": 0.0, "A_gap_pp": 0.0, "dominators": ""}
        m = inner[inner["point_id"] == row["point_id"]].iloc[0]
        return {"R_gap_pp": float(m["R_gap_pp"]), "A_gap_pp": float(m["A_gap_pp"]),
                "dominators": m["dominators"]}

    control = pd.concat([control, control.apply(attach_gap, axis=1, result_type="expand")], axis=1)
    control.to_csv(args.outdir / "07_control_inner.csv", index=False)

    # ---------- 7. bootstrap ----------
    rng = np.random.default_rng(BOOT_SEED)
    n = len(samples)
    boot_bp: list[list[float]] = []
    boot_chain_size = []
    boot_front_size = []
    boot_pick = {w: [] for w in WEIGHT_GROUPS}
    boot_metric = {w: {"R": [], "A": []} for w in WEIGHT_GROUPS}
    for _ in range(N_BOOT):
        bs = samples.iloc[rng.integers(0, n, n)].reset_index(drop=True)
        bpts = add_normalized(pd.concat([evaluate(bs, "score", "A"),
                                         evaluate(bs, "score_b", "B")], ignore_index=True))
        bpts = bpts[~bpts.duplicated(subset=["refusal_rate", "cond_accuracy"], keep="first")] \
                 .reset_index(drop=True)
        bfi = pareto_front(bpts)
        bfront = bpts.iloc[bfi].reset_index(drop=True)
        bci = support_chain(bfront)
        boot_front_size.append(len(bfront))
        boot_chain_size.append(len(bci))
        bbp = chain_breakpoints(bfront, bci)
        boot_bp.append(bbp["breakpoint_w"].to_numpy().tolist())
        for w in WEIGHT_GROUPS:
            sel = select_at_w(bpts, w, "A_norm", "antiR_norm")
            boot_pick[w].append(sel["point_id"])
            boot_metric[w]["R"].append(sel["refusal_rate"])
            boot_metric[w]["A"].append(sel["cond_accuracy"])

    # 断点 CI：按支持链上的边序号对齐
    maxk = max(len(x) for x in boot_bp)
    bp_ci_rows = []
    for k in range(maxk):
        vals = np.array([x[k] for x in boot_bp if len(x) > k])
        bp_ci_rows.append({
            "edge_rank": k,
            "edge": bp.iloc[k]["edge"] if k < len(bp) else "extra(bootstrap only)",
            "analytic_w": bp.iloc[k]["breakpoint_w"] if k < len(bp) else np.nan,
            "boot_p2.5": np.percentile(vals, 2.5),
            "boot_p50": np.percentile(vals, 50),
            "boot_p97.5": np.percentile(vals, 97.5),
            "boot_ci_width": np.percentile(vals, 97.5) - np.percentile(vals, 2.5),
            "n_boot_aligned": len(vals),
        })
    bp_ci = pd.DataFrame(bp_ci_rows)
    bp_ci.to_csv(args.outdir / "08_bootstrap_breakpoints.csv", index=False)

    # 四组权重的选点稳定性 + 指标 bootstrap CI
    stab_rows = []
    for w in WEIGHT_GROUPS:
        modal = pd.Series(boot_pick[w]).value_counts()
        pid0, share0 = modal.index[0], modal.iloc[0] / N_BOOT
        stab_rows.append({"w_accuracy": w, "modal_point": pid0, "modal_share": share0,
                          "n_distinct_picks": len(modal)})
        m = review["w_accuracy"] == w
        review.loc[m, "R_boot_p2.5"] = np.percentile(boot_metric[w]["R"], 2.5)
        review.loc[m, "R_boot_p97.5"] = np.percentile(boot_metric[w]["R"], 97.5)
        review.loc[m, "A_boot_p2.5"] = np.percentile(boot_metric[w]["A"], 2.5)
        review.loc[m, "A_boot_p97.5"] = np.percentile(boot_metric[w]["A"], 97.5)
    review.to_csv(args.outdir / "06_weight_review.csv", index=False)
    pd.DataFrame(stab_rows).to_csv(args.outdir / "08_selection_stability.csv", index=False)

    # ---------- JSON 摘要 ----------
    summary = {
        "n_samples": int(n),
        "n_operating_points": int(len(pts_u)),
        "n_ties_removed": int(len(ties)),
        "n_pareto_front": int(len(front)),
        "n_support_chain": int(len(chain_pos)),
        "n_nonconvex_pareto": int(len(front) - len(chain_pos)),
        "n_inner": int(len(inner)),
        "dimensionality": dim_rows,
        "corr_A_R": float(corr.loc["cond_accuracy", "refusal_rate"]),
        "scale_flip_changes": int((~flip["same_as_k1"]).sum()),
        "breakpoints_analytic": [float(x) for x in analytic_w],
        "breakpoints_monotone": monotone,
        "breakpoints_empirical_match": switch_match,
        "saturation_w_below": float(bp.iloc[0]["breakpoint_w"]),
        "saturation_w_above": float(bp.iloc[-1]["breakpoint_w"]),
        "boot_front_size_min_max": [int(min(boot_front_size)), int(max(boot_front_size))],
        "boot_chain_size_min_max": [int(min(boot_chain_size)), int(max(boot_chain_size))],
        "weight_groups": review[["w_accuracy", "weight_label", "point_id", "on_frontier",
                                 "on_support_chain", "identifiable_w_lower",
                                 "identifiable_w_upper"]].to_dict(orient="records"),
        "control_inner_count": int((~control["on_frontier"]).sum()),
    }
    (args.outdir / "summary.json").write_text(
        json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8")

    # ---------- 控制台摘要 ----------
    print("== 1. 量纲证据 ==")
    print(dim.to_string(index=False, float_format=lambda v: f"{v:.4f}"))
    print(f"Pearson corr(A,R) = {corr.loc['cond_accuracy','refusal_rate']:.4f}；"
          f"缩放翻转选点改变 {(~flip['same_as_k1']).sum()}/{len(flip)}")
    print(f"\n== 2. 重合点 {len(ties)} 个；Pareto 前沿 {len(front)} 个，"
          f"其中支持链 {len(chain_pos)} 个、非凸不可达 {len(front)-len(chain_pos)} 个；"
          f"内侧点 {len(inner)} 个 ==")
    print(front[["point_id", "refusal_rate", "cond_accuracy", "R_norm", "A_norm",
                 "on_support_chain"]].to_string(index=False, float_format=lambda v: f"{v:.4f}"))
    print("\n== 3+4. 支持链断点（解析）==")
    print(bp[["edge", "breakpoint_w", "delta_A_norm", "delta_R_norm"]].to_string(
        index=False, float_format=lambda v: f"{v:.4f}"))
    print(f"断点严格递增: {monotone}；稠密扫描一致: {switch_match}")
    print("\n可识别区间：")
    print(intervals[["point_id", "on_support_chain", "w_lower", "w_upper",
                     "interval_width"]].to_string(index=False, float_format=lambda v: f"{v:.4f}"))
    print("\n== 5. 四组权重 + 9:1 探针 ==")
    print(review[["weight_label", "point_id", "on_frontier", "R", "A",
                  "identifiable_w_lower", "identifiable_w_upper",
                  "safe_abstain", "over_abstain", "hallucination"]].to_string(
        index=False, float_format=lambda v: f"{v:.4f}"))
    print("\n== 6. 对照实验 ==")
    print(control.to_string(index=False))
    print("\n== 7. bootstrap 断点 ==")
    print(bp_ci.to_string(index=False, float_format=lambda v: f"{v:.4f}"))
    print(pd.DataFrame(stab_rows).to_string(index=False))


if __name__ == "__main__":
    main()
