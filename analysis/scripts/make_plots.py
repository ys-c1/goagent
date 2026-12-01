#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
make_plots.py — 把 analyze.py 的结果渲染成 4 张图。

图 1 fig1_tradeoff_frontier.png  双指标散点 + Pareto 前沿 + 支持链 + 四组权重选点
图 2 fig2_weight_sweep.png        权重扫描：选点随 w 的分段常数切换（饱和段 + 断点）
图 3 fig3_identifiability.png      各前沿点的权重可识别区间（非凸点为空集）
图 4 fig4_dimensionality.png       量纲证据：分布离散度对比 + 缩放翻转实验
"""
from __future__ import annotations

import argparse
import pathlib

import matplotlib

matplotlib.use("Agg")
import matplotlib.font_manager as fm
import matplotlib.pyplot as plt
import numpy as np
import pandas as pd

# dataviz 校验通过的色板（蓝/橙/青；红仅状态色，全部配形状/直接标注作二次编码）
BLUE, ORANGE, AQUA, RED = "#2a78d6", "#eb6834", "#1baf7a", "#e34948"
INK, MUTED, GRID = "#0b0b0b", "#52514e", "#d9d8d3"
SURFACE = "#fcfcfb"

FONT_PATH = "/home/ys/.local/share/fonts/NotoSansCJKsc-Regular.ttf"
fm.fontManager.addfont(FONT_PATH)
plt.rcParams.update(
    {
        "font.family": "Noto Sans CJK SC",
        "font.size": 10.5,
        "axes.edgecolor": MUTED,
        "axes.labelcolor": INK,
        "text.color": INK,
        "xtick.color": MUTED,
        "ytick.color": MUTED,
        "axes.grid": True,
        "grid.color": GRID,
        "grid.linewidth": 0.7,
        "axes.spines.top": False,
        "axes.spines.right": False,
        "figure.facecolor": SURFACE,
        "axes.facecolor": SURFACE,
        "savefig.facecolor": SURFACE,
        "legend.frameon": False,
    }
)

WEIGHT_LABEL = {0.1: "1:9", 0.3: "3:7", 0.5: "5:5", 0.7: "7:3", 0.9: "9:1"}


def fig1(out: pathlib.Path, pts: pd.DataFrame, front: pd.DataFrame,
         review: pd.DataFrame, inner: pd.DataFrame) -> None:
    fig, ax = plt.subplots(figsize=(9.2, 6.4), dpi=150)

    # 系统 A/B 的全部运行点（形状区分系统，颜色区分前沿身份）
    for sys_, marker in [("A", "o"), ("B", "s")]:
        d = pts[pts.system == sys_]
        ax.scatter(d[~d.on_frontier]["refusal_rate"], d[~d.on_frontier]["cond_accuracy"],
                   s=46, marker=marker, facecolor="white", edgecolor=MUTED, linewidth=1.1,
                   label=f"系统{sys_}·前沿内侧", zorder=3)
        fp = d[d.on_frontier & ~d.on_support_chain]
        ax.scatter(fp["refusal_rate"], fp["cond_accuracy"], s=64, marker=marker,
                   facecolor=ORANGE, edgecolor=INK, linewidth=0.8,
                   label=f"系统{sys_}·非凸 Pareto 点（加权不可达）", zorder=4)
        cp = d[d.on_support_chain]
        ax.scatter(cp["refusal_rate"], cp["cond_accuracy"], s=78, marker=marker,
                   facecolor=BLUE, edgecolor=INK, linewidth=0.8,
                   label=f"系统{sys_}·支持链点（加权可达）", zorder=5)

    # Pareto 前沿连线（含非凸段）与支持链连线
    f = front.sort_values("refusal_rate")
    ax.plot(f["refusal_rate"], f["cond_accuracy"], color=ORANGE, linewidth=1.4,
            linestyle="--", zorder=2, label="Pareto 前沿（含非凸段）")
    ch = f[f.on_support_chain]
    ax.plot(ch["refusal_rate"], ch["cond_accuracy"], color=BLUE, linewidth=2.2,
            zorder=2.5, label="支持链（加权和实际轨迹）")

    # 四组权重选点：红色描边 + 权重直接标注；同一点被多组选中时错开标注
    seen_xy: dict[tuple[float, float], int] = {}
    for _, r in review.iterrows():
        key = (round(r["R"], 6), round(r["A"], 6))
        nth = seen_xy.get(key, 0)
        seen_xy[key] = nth + 1
        ax.scatter(r["R"], r["A"], s=240, marker="*", facecolor=RED, edgecolor=INK,
                   linewidth=0.7, zorder=6)
        ax.annotate(r["weight_label"], (r["R"], r["A"]),
                    textcoords="offset points", xytext=(10, 8 + nth * 13), fontsize=9.5,
                    color=INK, fontweight="bold")

    # 一个被支配点的差值标注（错号启发式选中的 A-t95）
    t95 = pts[pts.point_id == "A-t95"]
    if len(t95):
        x, y = t95.iloc[0]["refusal_rate"], t95.iloc[0]["cond_accuracy"]
        ax.annotate("A-t95：被 A-t85 支配\n多拒 9.45pp，准确率反低 0.91pp",
                    (x, y), textcoords="offset points", xytext=(-150, -34),
                    fontsize=9, color=INK,
                    arrowprops=dict(arrowstyle="->", color=RED, lw=1.0))

    ax.set_xlabel("拒答率 R（2000 条样本中的占比）")
    ax.set_ylabel("条件准确率 A（作答样本中的正确率）")
    ax.set_title("准确率—拒答率权衡：Pareto 前沿、支持链与四组权重选点", pad=12)
    ax.legend(loc="lower right", fontsize=8.6, ncol=1)
    ax.set_xlim(-0.03, 1.05)
    ax.set_ylim(0.58, 0.95)
    fig.tight_layout()
    fig.savefig(out)
    plt.close(fig)


def fig2(out: pathlib.Path, sweep: pd.DataFrame, bp: pd.DataFrame,
         review: pd.DataFrame) -> None:
    fig, ax = plt.subplots(figsize=(9.2, 5.4), dpi=150)
    # 选点映射到沿支持链的序号（按 R 排序），画成分级台阶
    levels = {pid: i for i, pid in enumerate(sweep["selected_point"].unique())}
    y = sweep["selected_point"].map(levels)
    ax.step(sweep["w"], y, where="post", color=BLUE, linewidth=2.0)
    ax.scatter(sweep["w"], y, s=2, color=BLUE, alpha=0.25)

    # 断点竖线（标签交替贴顶/贴底，避免相邻断点重叠；文字用弱色，身份由橙色虚线承载）
    for ei, (_, row) in enumerate(bp.iterrows()):
        b = row["breakpoint_w"]
        ax.axvline(b, color=ORANGE, linestyle="--", linewidth=1.2, zorder=2)
        if ei % 2 == 0:
            ax.annotate(f"b={b:.3f}", (b, len(levels) - 0.45),
                        rotation=90, fontsize=8.2, color=MUTED, va="top", ha="right")
        else:
            ax.annotate(f"b={b:.3f}", (b, 0.35),
                        rotation=90, fontsize=8.2, color=MUTED, va="bottom", ha="left")

    # 四组权重位置（底部标签用墨色，身份由红/青点状参考线承载；横向错位避开断点）
    xoff = {0.1: 0.0, 0.3: 0.022, 0.5: 0.0, 0.7: -0.022, 0.9: 0.0}
    for w in [0.1, 0.3, 0.5, 0.7, 0.9]:
        c = RED if w in (0.1, 0.3, 0.9) else AQUA
        ax.axvline(w, color=c, linestyle=":", linewidth=1.3, zorder=3)
        ax.annotate(WEIGHT_LABEL[w], (w + xoff[w], -0.55), fontsize=9,
                    color=INK, ha="center", fontweight="bold")

    ax.set_yticks(list(levels.values()))
    ax.set_yticklabels(list(levels.keys()), fontsize=9)
    ax.set_xlabel("准确率权重 w（拒答权重为 1−w）")
    ax.set_ylabel("该 w 下选中的运行点")
    ax.set_title("权重扫描：选点是 w 的分段常数函数；越过断点才切换，区间外饱和", pad=12)
    ax.set_xlim(0, 1)
    ax.set_ylim(-0.8, len(levels) - 0.1)
    # 饱和段文字
    b0, b1 = bp["breakpoint_w"].iloc[0], bp["breakpoint_w"].iloc[-1]
    ax.annotate(f"饱和段 w<{b0:.3f}\n恒选最低拒答点", (b0 / 2, 0.2), ha="center",
                fontsize=9, color=MUTED)
    ax.annotate(f"饱和段 w>{b1:.3f}\n恒选最高准确率点", ((b1 + 1) / 2, len(levels) - 1.2),
                ha="center", fontsize=9, color=MUTED)
    fig.tight_layout()
    fig.savefig(out)
    plt.close(fig)


def fig3(out: pathlib.Path, intervals: pd.DataFrame) -> None:
    iv = intervals.sort_values(["on_support_chain", "w_lower"],
                               ascending=[False, True]).reset_index(drop=True)
    fig, ax = plt.subplots(figsize=(9.2, 5.8), dpi=150)
    ypos = np.arange(len(iv))[::-1]
    for y, (_, row) in zip(ypos, iv.iterrows()):
        if not row["on_support_chain"]:
            ax.barh(y, 0.012, left=0.0, color=MUTED, alpha=0.5, height=0.55)
            ax.text(0.02, y, "空集：非凸 Pareto 点，任何权重都选不到", va="center",
                    fontsize=9, color=MUTED)
            continue
        lo, hi = row["w_lower"], row["w_upper"]
        color = AQUA if not (row["saturated_low"] or row["saturated_high"]) else BLUE
        ax.barh(y, hi - lo, left=lo, color=color, height=0.58,
                edgecolor=INK, linewidth=0.6, alpha=0.9)
        ax.text((lo + hi) / 2, y, f"[{lo:.3f}, {hi:.3f}] 宽 {hi-lo:.3f}",
                va="center", ha="center", fontsize=8.8, color=INK)
    ax.set_yticks(ypos)
    ax.set_yticklabels(iv["point_id"], fontsize=9)
    ax.set_xlabel("准确率权重 w")
    ax.set_title("各前沿点的权重可识别区间：宽度由相邻点的归一化间距决定", pad=12)
    ax.set_xlim(0, 1)
    from matplotlib.patches import Patch
    ax.legend(handles=[
        Patch(facecolor=BLUE, label="支持链端点（区间外为饱和段）"),
        Patch(facecolor=AQUA, label="支持链内点（区间内才被选中）"),
        Patch(facecolor=MUTED, alpha=0.5, label="非凸 Pareto 点（空集）"),
    ], loc="lower right", fontsize=9)
    fig.tight_layout()
    fig.savefig(out)
    plt.close(fig)


def fig4(out: pathlib.Path, dim: pd.DataFrame, flip: pd.DataFrame) -> None:
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(10.6, 4.8), dpi=150,
                                   gridspec_kw={"width_ratios": [1, 1.25]})
    # 左：两指标的极差/标准差/CV 对比
    metrics = dim["metric"].tolist()
    x = np.arange(3)
    width = 0.34
    vals = {m: dim[dim.metric == m].iloc[0] for m in metrics}
    for i, m in enumerate(metrics):
        ax1.bar(x + (i - 0.5) * width,
                [vals[m]["range"], vals[m]["std"], vals[m]["cv"]],
                width, color=BLUE if "准确率" in m else ORANGE,
                edgecolor=INK, linewidth=0.6, label=m)
    ax1.set_xticks(x)
    ax1.set_xticklabels(["极差", "标准差", "变异系数 CV"], fontsize=9.5)
    ax1.set_title("量纲证据①：离散尺度不同\n裸加等于让 R 主导", fontsize=10.5)
    ax1.legend(fontsize=9)

    # 右：缩放翻转实验，每个 w 一条
    ax2.set_facecolor(SURFACE)
    markers = {0.3: "o", 0.5: "s", 0.7: "^"}
    colors = {0.3: BLUE, 0.5: ORANGE, 0.7: AQUA}
    for w, g in flip.groupby("w"):
        changed = (~g["same_as_k1"]).astype(int)
        ax2.plot(g["refusal_scale_k"], changed, marker=markers[w], color=colors[w],
                 linewidth=1.8, markersize=8, markeredgecolor=INK, markeredgewidth=0.6,
                 label=f"w={w}（{WEIGHT_LABEL[w]}）")
    ax2.set_xticks([1, 5, 10])
    ax2.set_yticks([0, 1])
    ax2.set_yticklabels(["选点不变", "选点翻转"], fontsize=9.5)
    ax2.set_xlabel("拒答率的单位放大倍数 k（S = wA − (1−w)·kR）")
    ax2.set_title("量纲证据②：内点最优选在 k=5 即翻转\n裸标量化不具单位不变性（零点对缩放免疫）", fontsize=10.5)
    ax2.legend(fontsize=9)
    fig.tight_layout()
    fig.savefig(out)
    plt.close(fig)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--indir", required=True, type=pathlib.Path)
    ap.add_argument("--outdir", required=True, type=pathlib.Path)
    args = ap.parse_args()
    args.outdir.mkdir(parents=True, exist_ok=True)

    pts = pd.read_csv(args.indir / "03_all_points_scored.csv")
    front = pd.read_csv(args.indir / "03_pareto_front.csv")
    review = pd.read_csv(args.indir / "06_weight_review.csv")
    inner = pd.read_csv(args.indir / "03_inner_points.csv")
    sweep = pd.read_csv(args.indir / "05_weight_sweep.csv")
    bp = pd.read_csv(args.indir / "04_breakpoints.csv")
    intervals = pd.read_csv(args.indir / "04_identifiability.csv")
    dim = pd.read_csv(args.indir / "01_dimensionality.csv")
    flip = pd.read_csv(args.indir / "02_scale_flip.csv")

    fig1(args.outdir / "fig1_tradeoff_frontier.png", pts, front, review, inner)
    fig2(args.outdir / "fig2_weight_sweep.png", sweep, bp, review)
    fig3(args.outdir / "fig3_identifiability.png", intervals)
    fig4(args.outdir / "fig4_dimensionality.png", dim, flip)
    for f in sorted(args.outdir.glob("fig*.png")):
        print("wrote", f)


if __name__ == "__main__":
    main()
