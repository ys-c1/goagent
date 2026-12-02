# -*- coding: utf-8 -*-
"""图表模块：五张中文报告图（matplotlib，浅色表面 + 已校验配色）。"""
from __future__ import annotations
from pathlib import Path
import numpy as np
import pandas as pd
import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager
from matplotlib.colors import LinearSegmentedColormap, TwoSlopeNorm
from matplotlib.lines import Line2D
from matplotlib.patches import Rectangle
from study_common import (COLOR_BLUE, COLOR_ORANGE, COLOR_AQUA, COLOR_RED,
                          COLOR_INK, COLOR_SECOND, COLOR_MUTED, COLOR_GRID, COLOR_SURFACE)

_FONT_OK = False

def setup_style():
    global _FONT_OK
    if not _FONT_OK:
        available = {f.name for f in font_manager.fontManager.ttflist}
        for cand in ["Noto Sans CJK SC", "Noto Sans CJK JP", "WenQuanYi Zen Hei"]:
            if cand in available:
                plt.rcParams["font.sans-serif"] = [cand, "DejaVu Sans"]
                break
        plt.rcParams["axes.unicode_minus"] = False
        plt.rcParams.update({
            "font.size": 11, "figure.facecolor": COLOR_SURFACE, "axes.facecolor": COLOR_SURFACE,
            "axes.edgecolor": "#c3c2b7", "axes.labelcolor": COLOR_SECOND,
            "text.color": COLOR_INK, "xtick.color": COLOR_SECOND, "ytick.color": COLOR_SECOND,
            "axes.grid": True, "grid.color": COLOR_GRID, "grid.linewidth": 0.8,
            "axes.grid.axis": "y", "axes.spines.top": False, "axes.spines.right": False,
            "axes.titleweight": "bold", "axes.titlesize": 13, "legend.frameon": False,
        })
        _FONT_OK = True

def _save(fig, path: Path):
    fig.savefig(path, dpi=160, bbox_inches="tight", facecolor=COLOR_SURFACE)
    plt.close(fig)

def fig_group_overview(gdf: pd.DataFrame, path: Path):
    setup_style()
    fig, axes = plt.subplots(1, 2, figsize=(12, 4.7))
    x = np.arange(len(gdf)); w = 0.38
    ax = axes[0]
    b1 = ax.bar(x - w / 2, gdf["auto_mean"] * 100, w, color=COLOR_BLUE, label="自动字面重合率", zorder=3)
    b2 = ax.bar(x + w / 2, gdf["human_mean"], w, color=COLOR_ORANGE, label="人工可用评分", zorder=3)
    ax.axhline(85, color=COLOR_MUTED, ls="--", lw=1.1, zorder=2)
    ax.axhline(60, color=COLOR_MUTED, ls=":", lw=1.3, zorder=2)
    ax.text(3.46, 86.2, "自动高位线 85", color=COLOR_MUTED, fontsize=8.5, ha="right")
    ax.text(3.46, 61.2, "人工及格线 60", color=COLOR_MUTED, fontsize=8.5, ha="right")
    for b in list(b1) + list(b2):
        ax.text(b.get_x() + b.get_width() / 2, b.get_height() + 1.2, f"{b.get_height():.0f}",
                ha="center", va="bottom", fontsize=9, color=COLOR_SECOND)
    ax.set_xticks(x); ax.set_xticklabels(gdf["label"])
    ax.set_ylim(0, 108); ax.set_ylabel("均值（百分制）")
    ax.set_title("四档长度：两条口径的组均值")
    ax.legend(loc="upper right", ncol=1, fontsize=9.5)

    ax2 = axes[1]
    rates = gdf["div_rate"] * 100
    bars = ax2.bar(x, gdf["div_count"], 0.55, color=COLOR_RED, zorder=3)
    for b, d, r in zip(bars, gdf["div_count"], rates):
        ax2.text(b.get_x() + b.get_width() / 2, b.get_height() + 0.4,
                 f"{int(d)}条\n{r:.0f}%", ha="center", va="bottom", fontsize=10, color=COLOR_INK)
    ax2.set_xticks(x); ax2.set_xticklabels(gdf["label"])
    ax2.set_ylim(0, max(gdf["div_count"]) + 9)
    ax2.set_ylabel("背离条数（条）")
    ax2.set_title("背离条数随长度组单调上升")
    fig.tight_layout()
    _save(fig, path)

def fig_scatter(df: pd.DataFrame, r_pearson: float, r_spearman: float, r2: float, path: Path):
    setup_style()
    fig, ax = plt.subplots(figsize=(8.4, 6.3))
    d = df[df["D"]]; nd = df[~df["D"]]
    ax.add_patch(Rectangle((85, 15), 16, 45, color=COLOR_RED, alpha=0.07, zorder=0))
    ax.axvline(85, color=COLOR_MUTED, ls="--", lw=1.2, zorder=2)
    ax.axhline(60, color=COLOR_MUTED, ls="--", lw=1.2, zorder=2)
    ax.scatter(nd["auto"] * 100, nd["human"], s=16 + nd["length"] / 16,
               color=COLOR_BLUE, alpha=0.5, edgecolor="white", linewidth=0.7, zorder=3, label="未判为背离")
    ax.scatter(d["auto"] * 100, d["human"], s=34 + d["length"] / 12,
               color=COLOR_RED, alpha=0.88, edgecolor="white", linewidth=1.2, zorder=5, label="背离样本")
    for sid, dx, dy in [("S001", 14, 26), ("S151", -10, -40)]:
        row = df[df["id"] == sid].iloc[0]
        ax.annotate(f"示例 {sid}（{int(row['length'])}字，{row['cond_str']}）\n偏差 {row['gap_pp']:.0f}pp",
                    xy=(row["auto"] * 100, row["human"]), xytext=(dx, dy), textcoords="offset points",
                    fontsize=9, color=COLOR_INK,
                    arrowprops=dict(arrowstyle="-", color=COLOR_MUTED, lw=0.9),
                    bbox=dict(boxstyle="round,pad=0.3", fc=COLOR_SURFACE, ec=COLOR_GRID, lw=0.8), zorder=6)
    ax.text(0.02, 0.03, f"Pearson r = {r_pearson:.2f}    Spearman ρ = {r_spearman:.2f}\nH ~ A 线性 R² = {r2:.2f}（n=200）",
            transform=ax.transAxes, fontsize=10, color=COLOR_SECOND, va="bottom",
            bbox=dict(boxstyle="round,pad=0.4", fc=COLOR_SURFACE, ec=COLOR_GRID, lw=0.8))
    ax.text(85.6, 22, "背离区：高字面重合 · 低人工可用", color=COLOR_RED, fontsize=10, weight="bold")
    ax.set_xlim(60, 101); ax.set_ylim(15, 100)
    ax.set_xlabel("自动字面重合率（%，字符二元组证据覆盖）")
    ax.set_ylabel("人工可用性评分（0–100，四维量规）")
    ax.set_title("字面重合 × 人工可用：背离集中在右下长答案区")
    ax.legend(loc="upper right", fontsize=10)
    fig.tight_layout()
    _save(fig, path)

def fig_corr(corr: pd.DataFrame, labels: list[str], path: Path):
    setup_style()
    fig, ax = plt.subplots(figsize=(8.8, 7.4))
    cmap = LinearSegmentedColormap.from_list("div", ["#1c5cab", "#86b6ef", "#f0efec", "#ef9a96", COLOR_RED])
    norm = TwoSlopeNorm(vmin=-1, vcenter=0, vmax=1)
    mat = corr.values
    im = ax.imshow(mat, cmap=cmap, norm=norm, aspect="auto")
    ax.set_xticks(range(len(labels))); ax.set_xticklabels(labels, rotation=38, ha="right", fontsize=10)
    ax.set_yticks(range(len(labels))); ax.set_yticklabels(labels, fontsize=10)
    for i in range(mat.shape[0]):
        for j in range(mat.shape[1]):
            v = mat[i, j]
            ax.text(j, i, f"{v:.2f}", ha="center", va="center", fontsize=8.6,
                    color="white" if abs(v) > 0.55 else COLOR_INK)
    ax.grid(False)
    cb = fig.colorbar(im, ax=ax, shrink=0.75, pad=0.02)
    cb.ax.tick_params(labelsize=9, colors=COLOR_SECOND)
    ax.set_title("相关矩阵：字面复制块 与 可用性维度块 相互分离")
    fig.tight_layout()
    _save(fig, path)

def fig_sampling(samp: pd.DataFrame, d_total: int, p_div: float, path: Path):
    setup_style()
    fig, axes = plt.subplots(1, 2, figsize=(12, 4.7))
    ax = axes[0]
    ns = samp["n"].values
    ax.plot(ns, samp["mean_found"], color=COLOR_BLUE, lw=2.2, marker="o", ms=5, zorder=4, label="蒙特卡洛期望发现")
    ax.fill_between(ns, samp["p05"], samp["p95"], color=COLOR_BLUE, alpha=0.15, label="90% 模拟区间")
    ax.axhline(d_total, color=COLOR_RED, ls="--", lw=1.3, label=f"全量背离总数 {d_total} 条")
    for n in (20, 40, 200):
        row = samp[samp["n"] == n].iloc[0]
        ax.annotate(f"n={n}\n{row['mean_found']:.1f}条", (n, row["mean_found"]),
                    textcoords="offset points", xytext=(6, -14 if n != 200 else 8), fontsize=8.8, color=COLOR_SECOND)
    ax.set_xlabel("抽检样本量 n（条）"); ax.set_ylabel("抽检发现的背离条数")
    ax.set_title(f"随机抽检：发现量随 n 线性增长（p={p_div:.2f}）")
    ax.set_xticks(ns); ax.tick_params(axis="x", labelsize=9)
    ax.legend(loc="upper left", fontsize=9)

    ax2 = axes[1]
    cost = samp["cost_min"].values
    ax2.plot(ns, cost, color=COLOR_ORANGE, lw=2.2, marker="s", ms=5, zorder=4)
    slope = np.polyfit(ns, cost, 1)[0]
    ax2.plot(ns, np.polyval(np.polyfit(ns, cost, 1), ns), color=COLOR_SECOND, ls="--", lw=1.2)
    ax2.text(0.04, 0.92, f"成本 C(n) = {slope:.1f}·n 分钟\n线性拟合 R² = 1.000\n（{6:.0f} 分钟/条）",
             transform=ax2.transAxes, fontsize=10.5, color=COLOR_INK, va="top",
             bbox=dict(boxstyle="round,pad=0.4", fc=COLOR_SURFACE, ec=COLOR_GRID, lw=0.8))
    r40 = samp[samp["n"] == 40].iloc[0]; r200 = samp[samp["n"] == 200].iloc[0]
    ax2.annotate("n=40：240 分钟 ≈ 4 工时", (40, r40["cost_min"]), textcoords="offset points",
                 xytext=(10, 6), fontsize=9, color=COLOR_SECOND)
    ax2.annotate("n=200：1200 分钟 = 20 工时", (200, r200["cost_min"]), textcoords="offset points",
                 xytext=(-150, -16), fontsize=9, color=COLOR_SECOND)
    ax2.set_xlabel("抽检样本量 n（条）"); ax2.set_ylabel("人工复核成本（分钟）")
    ax2.set_title("抽检成本随样本量严格线性上升")
    ax2.set_xticks(ns); ax2.tick_params(axis="x", labelsize=9)
    ax2.set_ylim(0, 1320)
    fig.tight_layout()
    _save(fig, path)

def fig_frontier(curve: list[dict], strat: dict, cond: dict, path: Path):
    setup_style()
    fig, ax = plt.subplots(figsize=(8.8, 6.1))
    cx = [c["reviews"] for c in curve]; cy = [c["recall"] for c in curve]
    ax.plot(cx, cy, color=COLOR_BLUE, lw=2.0, marker="o", ms=6, label="随机抽检（n 递增）", zorder=3)
    for c in curve:
        if c["reviews"] in (10, 40, 200):
            off = (8, -15) if c["reviews"] == 40 else (6, 6)
            ax.annotate(f"n={c['reviews']}", (c["reviews"], c["recall"]),
                        textcoords="offset points", xytext=off, fontsize=8.8, color=COLOR_SECOND)
    ax.scatter([strat["reviews"]], [strat["recall"]], marker="s", s=120, color=COLOR_ORANGE,
               edgecolor="white", linewidth=1.2, zorder=5, label=f"长度分层抽检 n={strat['reviews']}")
    ax.annotate(f"长度分层 n=40\n召回 {strat['recall']:.0%}", (strat["reviews"], strat["recall"]),
                textcoords="offset points", xytext=(0, 16), ha="center", fontsize=9.5, color=COLOR_INK,
                bbox=dict(boxstyle="round,pad=0.25", fc=COLOR_SURFACE, ec=COLOR_GRID, lw=0.7))
    ax.scatter([cond["reviews"]], [cond["recall"]], marker="*", s=340, color=COLOR_AQUA,
               edgecolor="white", linewidth=1.0, zorder=6, label=f"四条件预筛（复核 {cond['reviews']} 条）")
    ax.annotate(f"条件集合预筛：复核 {cond['reviews']} 条 · 召回 {cond['recall']:.0%}",
                (cond["reviews"], cond["recall"]), textcoords="offset points",
                xytext=(-12, -34), ha="right", fontsize=9.5, color=COLOR_INK,
                arrowprops=dict(arrowstyle="-", color=COLOR_MUTED, lw=0.9),
                bbox=dict(boxstyle="round,pad=0.3", fc=COLOR_SURFACE, ec=COLOR_GRID, lw=0.8))
    ax.scatter([200], [1.0], marker="D", s=70, color=COLOR_SECOND, zorder=4, label="人工全量 200 条")
    ax.annotate("全量人工", (200, 1.0), textcoords="offset points", xytext=(-10, 10), ha="right",
                fontsize=9, color=COLOR_SECOND)
    ax.set_xlim(0, 215); ax.set_ylim(0, 1.08)
    ax.set_yticks(np.arange(0, 1.01, 0.2)); ax.set_yticklabels([f"{int(v*100)}%" for v in np.arange(0, 1.01, 0.2)])
    ax.set_xlabel("需人工复核的样本数（条）= 成本")
    ax.set_ylabel("对全部背离的召回率")
    ax.set_title("检测策略的成本—收益前沿：条件集合以少量复核捕获多数背离")
    ax.legend(loc="lower right", fontsize=9.5)
    fig.tight_layout()
    _save(fig, path)
