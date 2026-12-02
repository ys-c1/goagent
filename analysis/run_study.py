# -*- coding: utf-8 -*-
"""一键运行：构造 200 条样本 → 统计证明 → 抽检模拟 → 条件评估 → 图表/CSV/报告。

用法：python3 analysis/run_study.py
"""
from __future__ import annotations
import json
import sys
from datetime import date
from pathlib import Path

import numpy as np
import pandas as pd
from scipy import stats
from sklearn.decomposition import PCA
from sklearn.preprocessing import StandardScaler
from sklearn.linear_model import LinearRegression

sys.path.insert(0, str(Path(__file__).resolve().parent))
from study_common import (SEED, N_PER_GROUP, GROUPS, A_GATE, H_PASS, REVIEW_MIN,
                          build_records, COND_INFO)
from study_charts import (fig_group_overview, fig_scatter, fig_corr,
                          fig_sampling, fig_frontier)
from study_report import render_report

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "artifacts" / "metric-divergence"
DATA = OUT / "data"
FIG = OUT / "figures"
for d in (DATA, FIG):
    d.mkdir(parents=True, exist_ok=True)


def cond_str_row(r) -> str:
    names = ["C1", "C2", "C3", "C4"]
    flags = [r["c1"], r["c2"], r["c3"], r["c4"]]
    return "+".join(names[i] for i, f in enumerate(flags) if f) or "—"


def cochran_armitage(d: np.ndarray, n: np.ndarray):
    x = np.arange(len(d), dtype=float)
    n_total = n.sum()
    pbar = d.sum() / n_total
    xbar = (n * x).sum() / n_total
    num = (x * (d - n * pbar)).sum()
    var = pbar * (1 - pbar) * (n * (x - xbar) ** 2).sum()
    z = num / np.sqrt(var)
    return float(z), float(2 * stats.norm.sf(abs(z)))


def main():
    records = build_records()
    df = pd.DataFrame(records)
    df["cond_str"] = df.apply(cond_str_row, axis=1)
    assert len(df) == 200
    assert df[df.id == "S001"].iloc[0]["D"], "短锚点应判为背离"
    assert df[df.id == "S151"].iloc[0]["D"], "长锚点应判为背离"

    # ------------------------------------------------------------ 四组总表
    grow = []
    for gi, g in enumerate(GROUPS):
        x = df[df.group == gi]
        d = int(x["D"].sum())
        grow.append({
            "group": gi, "key": g["key"], "label": g["label"], "target": g["target"],
            "n": len(x), "avg_len": round(x["length"].mean(), 1),
            "auto_mean": round(x["auto"].mean(), 4), "human_mean": round(x["human"].mean(), 1),
            "gap_all": round((x["auto"] * 100 - x["human"]).mean(), 1),
            "div_count": d, "div_rate": round(d / len(x), 4),
            "gap_div": round(x.loc[x["D"], "gap_pp"].mean(), 1) if d else 0.0,
        })
    gdf = pd.DataFrame(grow)

    cg_rows = []
    for gi, g in enumerate(GROUPS):
        x = df[df.group == gi]
        cg_rows.append({
            "label": g["label"], "n": len(x),
            "c1_n": int(x["c1"].sum()), "c2_n": int(x["c2"].sum()),
            "c3_n": int(x["c3"].sum()), "c4_n": int(x["c4"].sum()),
            "cond_n": int(x["cond_any"].sum()), "D_n": int(x["D"].sum()),
        })
    cg = pd.DataFrame(cg_rows)

    # ------------------------------------------------------------ 不同源统计
    r, r_p = stats.pearsonr(df["auto"], df["human"])
    rho, rho_p = stats.spearmanr(df["auto"], df["human"])
    lr = stats.linregress(df["auto"] * 100, df["human"])
    r2 = lr.rvalue ** 2
    b_rng = np.random.default_rng(SEED + 1)
    boot = []
    A = df["auto"].values; H = df["human"].values
    for _ in range(2000):
        idx = b_rng.integers(0, len(df), len(df))
        boot.append(stats.pearsonr(A[idx], H[idx])[0])
    boot_lo, boot_hi = np.percentile(boot, [2.5, 97.5])
    Ad = df["auto"] - df.groupby("group")["auto"].transform("mean")
    Hd = df["human"] - df.groupby("group")["human"].transform("mean")
    r_within = float(stats.pearsonr(Ad, Hd)[0])
    group_rs = [float(stats.pearsonr(x["auto"], x["human"])[0]) for _, x in df.groupby("group")]

    q_feats = ["kp_recall", "action_feat", "c4_ratio", "c1"]
    q_r2 = LinearRegression().fit(df[q_feats], df["human"]).score(df[q_feats], df["human"])
    s_r2 = LinearRegression().fit(df[["verbatim_ratio", "c4_ratio"]], df["auto"]).score(
        df[["verbatim_ratio", "c4_ratio"]], df["auto"])

    pca_feats = ["auto", "human", "hc", "hcomp", "hact", "hrel", "verbatim_ratio", "kp_recall"]
    pca_labels = ["自动重合A", "人工可用H", "正确性", "完整性", "可执行性", "切题冗余", "表层复制率", "要点覆盖"]
    Z = StandardScaler().fit_transform(df[pca_feats])
    pca = PCA(n_components=2, random_state=SEED).fit(Z)
    pca_ev = float(pca.explained_variance_ratio_.sum())
    pca_loadings = [[round(float(v), 2) for v in row] for row in pca.components_.T]

    corr_keys = ["length", "auto", "human", "hc", "hcomp", "hact", "hrel", "verbatim_ratio"]
    corr_labels = ["字数", "自动重合", "人工可用", "事实正确", "要点完整", "可执行性", "切题冗余", "表层复制"]
    corr = df[corr_keys].corr(method="pearson")
    corr.index = corr_labels; corr.columns = corr_labels

    d_counts = gdf["div_count"].values.astype(float)
    n_counts = gdf["n"].values.astype(float)
    ca_z, ca_p = cochran_armitage(d_counts, n_counts)
    chi2 = stats.chi2_contingency(np.array([[int(d), int(n - d)] for d, n in zip(d_counts, n_counts)]))
    chi2_p = float(chi2[1])
    len_rho, len_p = stats.spearmanr(df["length"], df["gap_pp"])

    ha = df[df["auto"] >= A_GATE]
    highA = {"n": int(len(ha)), "min": float(ha["human"].min()), "max": float(ha["human"].max()),
             "r": float(stats.pearsonr(ha["auto"], ha["human"])[0]) if len(ha) > 3 else 0.0}

    d_total = int(df["D"].sum()); p_div = d_total / len(df)

    # ------------------------------------------------------------ 抽检蒙特卡洛 + 成本
    mc_rng = np.random.default_rng(SEED + 11)
    Darr = df["D"].astype(int).values
    ns = [10, 20, 30, 40, 60, 80, 100, 150, 200]
    R_MC = 2000
    samp_rows = []
    for n in ns:
        founds = np.array([Darr[mc_rng.choice(len(df), size=n, replace=False)].sum() for _ in range(R_MC)])
        samp_rows.append({"n": n, "mean_found": round(float(founds.mean()), 2),
                          "p05": float(np.percentile(founds, 5)), "p95": float(np.percentile(founds, 95)),
                          "p_any": round(float((founds >= 1).mean()), 4),
                          "cost_min": n * REVIEW_MIN, "cost_hours": round(n * REVIEW_MIN / 60, 2)})
    samp = pd.DataFrame(samp_rows)
    cost_lr = stats.linregress(samp["n"], samp["cost_min"])
    cost_slope = float(cost_lr.slope); cost_r2 = float(cost_lr.rvalue ** 2)

    alloc = [4, 8, 12, 16]
    grp_idx = [np.where(df["group"].values == g)[0] for g in range(4)]
    R_STRAT = 4000
    strat_founds = []
    for _ in range(R_STRAT):
        f = 0
        for g, a in enumerate(alloc):
            ix = mc_rng.choice(grp_idx[g], size=a, replace=False)
            f += int(Darr[ix].sum())
        strat_founds.append(f)
    strat_recall = float(np.mean(strat_founds) / d_total)

    # ------------------------------------------------------------ 条件检测器评估
    y = df["D"].values; yhat = df["Dcond"].values
    tp = int(((y == 1) & (yhat == 1)).sum())
    fp = int(((y == 0) & (yhat == 1)).sum())
    fn = int(((y == 1) & (yhat == 0)).sum())
    tn = int(((y == 0) & (yhat == 0)).sum())
    prec = tp / (tp + fp) if tp + fp else 0.0
    rec = tp / (tp + fn) if tp + fn else 0.0
    f1 = 2 * prec * rec / (prec + rec) if prec + rec else 0.0
    ce = {"tp": tp, "fp": fp, "fn": fn, "tn": tn, "precision": prec, "recall": rec,
          "f1": f1, "accuracy": (tp + tn) / len(df), "pred_pos": int(yhat.sum()), "gold": d_total}

    n20 = samp[samp.n == 20].iloc[0]; n40 = samp[samp.n == 40].iloc[0]
    n40_found = float(n40["mean_found"])
    auto_gate_n = int((df["auto"] >= A_GATE).sum())
    strat_found = strat_recall * d_total
    strat_df = pd.DataFrame([
        {"strategy": "随机抽检 n=20", "reviews": 20, "cost_min": 20 * REVIEW_MIN,
         "found": round(n20["mean_found"], 1), "recall": n20["mean_found"] / d_total,
         "precision": n20["mean_found"] / 20},
        {"strategy": "随机抽检 n=40", "reviews": 40, "cost_min": 40 * REVIEW_MIN,
         "found": round(n40_found, 1), "recall": n40_found / d_total,
         "precision": n40_found / 40},
        {"strategy": "长度分层抽检 n=40", "reviews": 40, "cost_min": 40 * REVIEW_MIN,
         "found": round(strat_found, 1), "recall": strat_recall, "precision": strat_found / 40},
        {"strategy": "四条件预筛+人工复核", "reviews": ce["pred_pos"], "cost_min": ce["pred_pos"] * REVIEW_MIN,
         "found": tp, "recall": rec, "precision": prec},
        {"strategy": "自动高位全送审 A≥0.85", "reviews": auto_gate_n, "cost_min": auto_gate_n * REVIEW_MIN,
         "found": d_total, "recall": 1.0, "precision": d_total / auto_gate_n},
        {"strategy": "人工全量", "reviews": 200, "cost_min": 200 * REVIEW_MIN,
         "found": d_total, "recall": 1.0, "precision": d_total / 200},
    ])

    curve = [{"reviews": int(r.n), "recall": float(r.mean_found) / d_total} for r in samp.itertuples()]
    strat_point = {"reviews": 40, "recall": strat_recall}
    cond_point = {"reviews": ce["pred_pos"], "recall": rec}

    # ------------------------------------------------------------ 明细与锚点
    feat_short = df[df.id == "S001"].iloc[0]
    feat_long = df[df.id == "S151"].iloc[0]
    div = df[df.D].copy()
    div["auto_pct"] = (div["auto"] * 100).round(1)
    div = div.sort_values(["group", "id"]).reset_index(drop=True)

    # ------------------------------------------------------------ 落盘
    df.drop(columns=[]).to_csv(DATA / "answers_200.csv", index=False, encoding="utf-8-sig")
    gdf.to_csv(DATA / "group_summary.csv", index=False, encoding="utf-8-sig")
    cg.to_csv(DATA / "condition_by_group.csv", index=False, encoding="utf-8-sig")
    div.to_csv(DATA / "divergent_cases.csv", index=False, encoding="utf-8-sig")
    samp.to_csv(DATA / "sampling_cost.csv", index=False, encoding="utf-8-sig")
    strat_df.to_csv(DATA / "strategy_compare.csv", index=False, encoding="utf-8-sig")
    corr.to_csv(DATA / "correlation.csv", encoding="utf-8-sig")

    stats_json = {
        "seed": SEED, "n": len(df), "auto_mean": float(df.auto.mean()),
        "human_mean": float(df.human.mean()), "d_total": d_total, "d_rate": p_div,
        "r": float(r), "r_p": float(r_p), "rho": float(rho), "rho_p": float(rho_p),
        "r2": float(r2), "boot_ci": [float(boot_lo), float(boot_hi)],
        "r_within": r_within, "group_rs": group_rs,
        "q_r2": float(q_r2), "s_r2": float(s_r2), "pca_ev": pca_ev,
        "ca_z": ca_z, "ca_p": ca_p, "chi2_p": chi2_p,
        "len_gap_rho": float(len_rho), "len_gap_p": float(len_p),
        "highA": highA, "cost_slope": cost_slope, "cost_r2": cost_r2,
        "strat_recall": strat_recall, "cond_eval": ce,
        "group_counts": gdf[["label", "div_count", "div_rate", "auto_mean", "human_mean"]].to_dict("records"),
        "anchor_short": {"id": "S001", "length": int(feat_short.length), "auto": float(feat_short.auto),
                         "human": float(feat_short.human), "gap_pp": float(feat_short.gap_pp),
                         "cond": feat_short.cond_str},
        "anchor_long": {"id": "S151", "length": int(feat_long.length), "auto": float(feat_long.auto),
                        "human": float(feat_long.human), "gap_pp": float(feat_long.gap_pp),
                        "cond": feat_long.cond_str},
    }
    with open(DATA / "summary.json", "w", encoding="utf-8") as f:
        json.dump(stats_json, f, ensure_ascii=False, indent=2, default=lambda o: o.item() if hasattr(o, "item") else str(o))

    # ------------------------------------------------------------ 图表
    fig_group_overview(gdf, FIG / "fig1_group_overview.png")
    fig_scatter(df, float(r), float(rho), float(r2), FIG / "fig2_scatter.png")
    fig_corr(corr, corr_labels, FIG / "fig3_correlation.png")
    fig_sampling(samp, d_total, p_div, FIG / "fig4_sampling_cost.png")
    fig_frontier(curve, strat_point, cond_point, FIG / "fig5_frontier.png")

    # ------------------------------------------------------------ 报告
    ctx = {
        "today": date.today().isoformat(), "seed": SEED, "df": df, "gdf": gdf, "samp": samp,
        "cg": cg, "cond_group": cg, "strategy": strat_df, "cond_eval": ce, "stats": {
            "auto_mean": float(df.auto.mean()), "human_mean": float(df.human.mean()),
            "r": float(r), "r_p": float(r_p), "rho": float(rho), "rho_p": float(rho_p),
            "r2": float(r2), "boot_lo": float(boot_lo), "boot_hi": float(boot_hi),
            "r_within": r_within, "group_rs": group_rs,
            "q_r2": float(q_r2), "s_r2": float(s_r2), "pca_ev": pca_ev,
            "ca_z": ca_z, "ca_p": ca_p, "chi2_p": chi2_p,
            "len_gap_rho": float(len_rho), "len_gap_p": float(len_p),
            "highA_n": highA["n"], "highA_min": highA["min"], "highA_max": highA["max"],
            "highA_r": highA["r"], "d_total": d_total, "d_rate": p_div,
            "cost_slope": cost_slope, "cost_r2": cost_r2},
        "pca_names": pca_labels, "pca_loadings": pca_loadings,
        "feat_short": feat_short, "feat_long": feat_long, "divergent": div,
        "anchor_short_note": __import__("study_common").ANCHOR_SHORT["note"],
        "anchor_long_note": __import__("study_common").ANCHOR_LONG["note"],
    }
    report = render_report(ctx)
    report_path = OUT / "背离分析报告.md"
    report_path.write_text(report, encoding="utf-8")

    # ------------------------------------------------------------ 诊断输出
    print("=" * 78)
    print(gdf[["label", "n", "avg_len", "auto_mean", "human_mean", "gap_all",
               "div_count", "div_rate", "gap_div"]].to_string(index=False))
    print("-" * 78)
    print(cg.to_string(index=False))
    print("-" * 78)
    print(f"auto mean={df.auto.mean():.4f} human mean={df.human.mean():.2f} D={d_total} ({p_div:.1%})")
    print(f"Pearson r={r:.3f} p={r_p:.4f} CI=[{boot_lo:.3f},{boot_hi:.3f}] "
          f"Spearman={rho:.3f} R2(H~A)={r2:.3f} Q-R2={q_r2:.3f} S-R2={s_r2:.3f} PCAev={pca_ev:.2f}")
    print(f"CA z={ca_z:.2f} p={ca_p:.2e} chi2 p={chi2_p:.2e} len-gap rho={len_rho:.3f}")
    print(f"detector TP={tp} FP={fp} FN={fn} TN={tn} recall={rec:.3f} prec={prec:.3f} f1={f1:.3f} pred_pos={ce['pred_pos']}")
    print(f"stratified40 recall={strat_recall:.3f}; cost slope={cost_slope:.2f} R2={cost_r2:.4f}")
    for sid in ("S001", "S151"):
        x = df[df.id == sid].iloc[0]
        print(f"ANCHOR {sid}: len={x.length} A={x.auto:.3f} H={x.human} gap={x.gap_pp} "
              f"cond={x.cond_str} D={x.D} c1detail={x.c1_detail} kp={x.kp_recall} af={x.action_feat} c4r={x.c4_ratio}")
    print("-" * 78)
    print(strat_df.to_string(index=False))
    print("=" * 78)
    print("report ->", report_path)
    print("data   ->", DATA)
    print("figs   ->", FIG)


if __name__ == "__main__":
    main()
