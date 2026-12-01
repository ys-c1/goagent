#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""make_figure.py — 读取 audit.json / scaling.csv / mc_grid.csv，
渲染 2×2 证据图 cost_curves.png（配色取 dataviz 校验过的 light 参考板）。"""
import json
import os

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib.lines import Line2D
from matplotlib.patches import Patch
import numpy as np

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LOGDIR = os.path.join(ROOT, "artifacts", "tolerance")

# dataviz reference light palette（已通过 validate_palette.js）
BLUE = "#2a78d6"
ORANGE = "#eb6834"
AQUA = "#1baf7a"
VIOLET = "#6250d6"
YELLOW = "#eda100"
INK = "#0b0b0b"
SECOND = "#52514e"
GRID = "#e7e6e0"
SURFACE = "#fcfcfb"

plt.rcParams.update({
    "font.sans-serif": ["Noto Sans CJK SC", "DejaVu Sans"],
    "axes.unicode_minus": False,
    "font.size": 11,
    "text.color": INK,
    "axes.labelcolor": INK,
    "xtick.color": SECOND,
    "ytick.color": SECOND,
    "axes.edgecolor": "#c9c8c0",
    "axes.linewidth": 0.9,
    "figure.facecolor": SURFACE,
    "axes.facecolor": SURFACE,
    "savefig.facecolor": SURFACE,
})


def style_ax(ax):
    ax.grid(True, axis="y", color=GRID, linewidth=0.9, zorder=0)
    ax.set_axisbelow(True)
    ax.spines["top"].set_visible(False)
    ax.spines["right"].set_visible(False)
    ax.tick_params(length=3)


def main():
    audit = json.load(open(os.path.join(LOGDIR, "audit.json"), encoding="utf-8"))

    fig, axes = plt.subplots(2, 2, figsize=(13.6, 9.6))
    fig.subplots_adjust(left=0.07, right=0.97, top=0.91, bottom=0.08, hspace=0.38, wspace=0.22)
    fig.suptitle("逐字段严格/宽松容错：前缀最优策略的代价、边界与精度条件（4 工具 · 8 字段 · 400 条评测调用）",
                 fontsize=14.5, color=INK, y=0.975)

    # ---- A. C(k) 代价曲线 ----
    ax = axes[0][0]
    curve = audit["curve"]
    ks = [c["k"] for c in curve]
    ce = [c["cost_eval_rates"] for c in curve]
    cc = [c["cost_calib_rates"] for c in curve]
    kstar = audit["k_star_calib"]
    colors = [ORANGE if k == kstar else BLUE for k in ks]
    ax.bar(ks, ce, width=0.62, color=colors, zorder=3)
    ax.plot(ks, cc, color=SECOND, lw=1.8, marker="o", ms=5, zorder=4)
    ax.axvline(kstar, color=ORANGE, ls="--", lw=1.4, alpha=0.8, zorder=2)
    for k, v in [(0, ce[0]), (kstar, ce[kstar]), (8, ce[8])]:
        ax.annotate(f"{v:.2f}", (k, v), textcoords="offset points", xytext=(0, 7),
                    ha="center", fontsize=10, color=INK,
                    fontweight="bold" if k == kstar else "normal")
    ax.set_xticks(ks)
    ax.get_xticklabels()[kstar].set_color(ORANGE)
    ax.get_xticklabels()[kstar].set_fontweight("bold")
    ax.set_xlabel("严格前缀长度 k（按校准风险阈值 τ 升序）")
    ax.set_ylabel("字段级加权代价（wR=1, wW=ρ=4）")
    ax.set_title("A. 代价沿前缀长度呈内部最小：全严格/全宽松都更贵", fontsize=12, loc="left")
    ax.set_ylim(0, max(ce + cc) * 1.18)
    style_ax(ax)
    handles = [Patch(facecolor=BLUE, label="eval 实测率代价 C(k)（橙柱=最优 k*=2）"),
               Line2D([0], [0], color=SECOND, lw=1.8, marker="o", ms=5, label="calib 估计率代价 C(k)")]
    ax.legend(handles=handles, loc="upper left", frameon=False, fontsize=9.5)

    # ---- B. 边界随权重比移动 ----
    ax = axes[0][1]
    sw = audit["sweep"]
    rho = [s["rho"] for s in sw]
    ax.step(rho, [s["k_calib"] for s in sw], where="post", color=BLUE, lw=2.2,
            label="k*（校准 τ 估计）")
    ax.step(rho, [s["k_eval"] for s in sw], where="post", color=ORANGE, lw=2.0, ls="--",
            label="k*（eval 实测 τ）")
    ax.step(rho, [s["k_designed"] for s in sw], where="post", color=AQUA, lw=1.8, ls=":",
            label="k*（设计 τ*）")
    ax.axvline(4.0, color=SECOND, ls=":", lw=1.6)
    ax.text(4.15, 0.5, "选定 ρ=4", color=SECOND, fontsize=10)
    ax.axvspan(2.3, 2.9, color=YELLOW, alpha=0.16, zorder=0)
    ax.text(2.6, 7.5, "紧格区\n格宽 0.10–0.23", ha="center", fontsize=9.5, color="#8a6200")
    ax.set_xlabel("权重比 ρ = wW / wR（一个错值相对一次拒绝的代价）")
    ax.set_ylabel("严格前缀长度 k*")
    ax.set_title("B. 反解边界：k* 随 ρ 单调移动，紧格区对估计敏感", fontsize=12, loc="left")
    ax.set_yticks(range(0, 9))
    ax.set_ylim(-0.3, 8.2)
    style_ax(ax)
    ax.legend(loc="lower right", frameon=False, fontsize=9.5)

    # ---- C. 线性增长 ----
    ax = axes[1][0]
    rows = audit["scaling_rows"]
    ns = np.array([r["n"] for r in rows], dtype=float)
    gs = np.array([r["gap_strict_side"] for r in rows])
    gl = np.array([r["gap_lenient_side"] for r in rows])
    fit = audit["scaling_fit"]
    xx = np.linspace(ns.min(), ns.max(), 50)
    ax.plot(ns, gs, "o", color=BLUE, ms=7, zorder=4)
    ax.plot(xx, np.polyval([fit["strict_side"]["slope"], fit["strict_side"]["intercept"]], xx),
            color=BLUE, lw=1.8, ls="--",
            label=f"严格侧代价差 G_S（斜率 {fit['strict_side']['slope']:.4f}/字段，R²={fit['strict_side']['r2']:.4f}）")
    ax.plot(ns, gl, "s", color=ORANGE, ms=7, zorder=4)
    ax.plot(xx, np.polyval([fit["lenient_side"]["slope"], fit["lenient_side"]["intercept"]], xx),
            color=ORANGE, lw=1.8, ls="--",
            label=f"宽松侧代价差 G_L（斜率 {fit['lenient_side']['slope']:.4f}/字段，R²={fit['lenient_side']['r2']:.4f}）")
    for n, g in zip(ns, gs):
        ax.annotate(f"{g:.1f}", (n, g), textcoords="offset points", xytext=(0, 8),
                    ha="center", fontsize=8.5, color=BLUE)
    ax.set_xticks(ns.astype(int))
    ax.tick_params(axis="x", labelsize=10)
    ax.set_xlim(0, 272)
    ax.set_xlabel("字段数 n（均匀风险网格 τ_j=j/n）")
    ax.set_ylabel("边界两侧相对端点策略的累计代价差")
    ax.set_title("C. 边界两侧代价差随字段数线性增长（G/n 趋于常数）", fontsize=12, loc="left")
    style_ax(ax)
    ax.legend(loc="upper left", frameon=False, fontsize=9.3)

    # ---- D. MC 边界错位 ----
    ax = axes[1][1]
    mc = audit["mc_rows"]
    sigmas = sorted({m["sigma_tau"] for m in mc})
    style_n = {8: (BLUE, "o"), 32: (ORANGE, "s"), 128: (VIOLET, "^")}
    for n in [8, 32, 128]:
        color, marker = style_n[n]
        ys = [next(m["boundary_misplace_prob"] for m in mc if m["n"] == n and m["sigma_tau"] == s) for s in sigmas]
        ax.plot(range(len(sigmas)), ys, "-", color=color, lw=2.0, zorder=3)
        ax.scatter(range(len(sigmas)), ys, marker=marker, s=46, color=color, zorder=4,
                   label=f"n={n}，格宽 Δ={1/n:.3f}")
        for x, y in zip(range(len(sigmas)), ys):
            ax.annotate(f"{y:.2f}", (x, y), textcoords="offset points", xytext=(0, 8),
                        ha="center", fontsize=9, color=color)
    ax.set_xticks(range(len(sigmas)))
    ax.set_xticklabels([f"{s:.2f}" for s in sigmas])
    ax.set_xlabel("风险阈值估计噪声 σ（τ 轴绝对标准差，固定不变）")
    ax.set_ylabel("边界位置错位概率（4000 次蒙特卡洛）")
    ax.set_ylim(0, 1.02)
    ax.set_title("D. 字段越多格越细：同样的估计误差越容易错边界（ε 必须 < 一个格）", fontsize=12, loc="left")
    style_ax(ax)
    ax.legend(loc="upper left", frameon=False, fontsize=9.5)

    out = os.path.join(LOGDIR, "cost_curves.png")
    fig.savefig(out, dpi=160)
    print("wrote", out)


if __name__ == "__main__":
    main()
