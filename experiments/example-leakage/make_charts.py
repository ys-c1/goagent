#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
生成报告图表（静态 PNG，matplotlib）。色板取自 dataviz 技能验证过的默认分类色序：
W1 #2a78d6 蓝 / W2 #eb6834 橙 / W3 #1baf7a 青 / W4 #eda100 黄；
贴近度趋势用单一蓝色色相。浅色表面 #fcfcfb，墨色 #0b0b0b / #52514e。
用法：python3 make_charts.py --tag full
"""
from __future__ import annotations

import argparse
import csv
import json
import sys
from pathlib import Path

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager
import numpy as np

sys.path.insert(0, str(Path(__file__).resolve().parent))
import lib  # noqa: E402

# 中文字体
for cand in ["Noto Sans CJK SC", "Noto Sans CJK JP", "WenQuanYi Zen Hei", "Droid Sans Fallback"]:
    if any(f.name == cand for f in font_manager.fontManager.ttflist):
        plt.rcParams["font.family"] = cand
        break
plt.rcParams["axes.unicode_minus"] = False
plt.rcParams["font.size"] = 11

SURFACE = "#fcfcfb"
INK = "#0b0b0b"
INK2 = "#52514e"
MUTED = "#898781"
GRID = "#e1e0d9"
CATS = ["#2a78d6", "#eb6834", "#1baf7a", "#eda100"]
BLUE = "#2a78d6"
ORANGE = "#eb6834"

XLABELS = ["W1\n写实·近距", "W2\n写实·远距", "W3\n全占位符", "W4\n占位符+契约"]


def style_ax(ax):
    ax.set_facecolor(SURFACE)
    for s in ("top", "right"):
        ax.spines[s].set_visible(False)
    for s in ("left", "bottom"):
        ax.spines[s].set_color("#c3c2b7")
    ax.tick_params(colors=INK2, length=0)
    ax.yaxis.label.set_color(INK)
    ax.xaxis.label.set_color(INK)
    ax.title.set_color(INK)
    ax.grid(axis="y", color=GRID, linewidth=0.8, zorder=0)
    ax.set_axisbelow(True)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--tag", default="full")
    args = ap.parse_args()
    tag = args.tag
    summ = json.loads((lib.OUT_DIR / f"group_summary_{tag}.json").read_text(encoding="utf-8"))
    stats = json.loads((lib.OUT_DIR / f"stats_{tag}.json").read_text(encoding="utf-8"))

    vids = lib.VARIANT_IDS
    rates = [summ[v]["copy_run_rate"] or 0 for v in vids]
    ns = [summ[v]["runs"] for v in vids]
    ks = [summ[v]["copied_runs"] for v in vids]
    lo = [summ[v]["copy_run_rate_wilson95"][0] for v in vids]
    hi = [summ[v]["copy_run_rate_wilson95"][1] for v in vids]
    fmt = [summ[v]["format_score_mean"] or 0 for v in vids]
    flo = [summ[v]["format_score_ci95"][0] for v in vids]
    fhi = [summ[v]["format_score_ci95"][1] for v in vids]

    # ---------- 图1：四组抄袭率 + 格式分 ----------
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(11.2, 4.6), facecolor=SURFACE)
    x = np.arange(4)
    bars1 = ax1.bar(x, [r * 100 for r in rates], width=0.62, color=CATS, zorder=3,
                    edgecolor="white", linewidth=1.2)
    err_lo = [(r - l) * 100 for r, l in zip(rates, lo)]
    err_hi = [(h - r) * 100 for r, h in zip(rates, hi)]
    ax1.errorbar(x, [r * 100 for r in rates], yerr=[err_lo, err_hi], fmt="none",
                 ecolor=INK2, elinewidth=1.4, capsize=4, zorder=4)
    ax1.set_xticks(x)
    ax1.set_xticklabels(XLABELS, fontsize=10)
    ax1.set_ylabel("抄袭 run 占比（%）")
    ax1.set_ylim(0, max(45, max(h * 100 for h in hi) + 12))
    ax1.set_title("① 四组示例写法的数字抄袭率\n（误差棒=Wilson 95% CI）", fontsize=12, loc="left", pad=10)
    style_ax(ax1)
    for i, (k, n, r) in enumerate(zip(ks, ns, rates)):
        ytop = max(r * 100, (hi[i] * 100 if hi[i] else 0))
        ax1.text(i, ytop + 2.2, f"{k}/{n}\n{r * 100:.0f}%",
                 ha="center", va="bottom", fontsize=9.5, color=INK, fontweight="bold")

    bars2 = ax2.bar(x, fmt, width=0.62, color=CATS, zorder=3, edgecolor="white", linewidth=1.2)
    ferr_lo = [f - l for f, l in zip(fmt, flo)]
    ferr_hi = [h - f for f, h in zip(fmt, fhi)]
    ax2.errorbar(x, fmt, yerr=[ferr_lo, ferr_hi], fmt="none", ecolor=INK2,
                 elinewidth=1.4, capsize=4, zorder=4)
    ax2.set_xticks(x)
    ax2.set_xticklabels(XLABELS, fontsize=10)
    ax2.set_ylabel("格式检查得分（0–100）")
    ax2.set_ylim(0, 112)
    ax2.set_title("② 格式示范力（12 项结构/渲染检查均分）\n（误差棒=bootstrap 95% CI）",
                  fontsize=12, loc="left", pad=10)
    style_ax(ax2)
    for i, f in enumerate(fmt):
        ax2.text(i, f + 2.5, f"{f:.1f}", ha="center", va="bottom", fontsize=10,
                 color=INK, fontweight="bold")
    fig.tight_layout(w_pad=3.0)
    p1 = lib.OUT_DIR / f"fig_group_{tag}.png"
    fig.savefig(p1, dpi=160, facecolor=SURFACE)
    plt.close(fig)
    print("wrote", p1)

    # ---------- 图2：贴近度-抄袭率剂量反应 ----------
    cc = stats.get("closeness_copy")
    if cc:
        bins = cc["bins"]
        names = ["极近\nd≤5%", "近\n5–15%", "中\n15–30%", "远\n>30%"]
        br = [b["copy_rate"] or 0 for b in bins]
        bn = [b["field_obs"] for b in bins]
        bk = [b["copied"] for b in bins]
        mc = [b["mean_closeness"] or 0 for b in bins]
        fig, (ax3, ax4) = plt.subplots(1, 2, figsize=(11.2, 4.4), facecolor=SURFACE,
                                       gridspec_kw={"width_ratios": [1.05, 1.2]})
        xb = np.arange(4)
        ax3.bar(xb, [r * 100 for r in br], width=0.6, color=BLUE, zorder=3,
                edgecolor="white", linewidth=1.2)
        ax3.set_xticks(xb)
        ax3.set_xticklabels(names, fontsize=10)
        ax3.set_ylabel("字段级抄袭率（%）")
        ax3.set_xlabel("示例值与真实值的相对距离 d（越左越贴近）")
        ax3.set_ylim(0, max(45, max(br) * 100 + 18))
        ax3.set_title("③ 抄袭率随示例-真实贴近度上升（W1+W2）", fontsize=12, loc="left", pad=10)
        style_ax(ax3)
        for i, (k, n, r) in enumerate(zip(bk, bn, br)):
            ax3.text(i, r * 100 + 1.5, f"{k}/{n}\n{r*100:.1f}%", ha="center",
                     va="bottom", fontsize=9.5, color=INK, fontweight="bold")

        #  logistic 拟合曲线 + 分箱点
        b0, b1 = cc["logistic_intercept"], cc["logistic_slope_c"]
        cgrid = np.linspace(0, 1, 200)
        p = 1 / (1 + np.exp(-(b0 + b1 * cgrid)))
        ax4.plot(cgrid, p * 100, color=BLUE, linewidth=2.2, zorder=3,
                 label=f"Logistic 拟合 y~贴近度 c（斜率 {b1:+.2f}）")
        ax4.scatter(mc, [r * 100 for r in br], s=90, color=ORANGE, zorder=4,
                    edgecolor="white", linewidth=1.4, label="距离分箱实测率")
        for i, (cx, r) in enumerate(zip(mc, br)):
            ax4.annotate(f"{bk[i]}/{bn[i]}", (cx, r * 100), textcoords="offset points",
                         xytext=(0, 10), ha="center", fontsize=9, color=INK2)
        ax4.set_xlabel("贴近度 c = 1/(1+d)（越大越贴近）")
        ax4.set_ylabel("字段级抄袭率（%）")
        ax4.set_ylim(0, max(45, max(br) * 100 + 18))
        ax4.set_xlim(-0.02, 1.02)
        ax4.set_title(f"④ 正相关检验：Spearman ρ={cc['spearman_rho_closeness_vs_copied']}, "
                      f"p={cc['spearman_p']:.2g}", fontsize=12, loc="left", pad=10)
        style_ax(ax4)
        leg = ax4.legend(loc="upper left", frameon=False, fontsize=9.5)
        for t in leg.get_texts():
            t.set_color(INK)
        fig.tight_layout(w_pad=3.0)
        p2 = lib.OUT_DIR / f"fig_closeness_{tag}.png"
        fig.savefig(p2, dpi=160, facecolor=SURFACE)
        plt.close(fig)
        print("wrote", p2)

    # ---------- 图3（可选）：六字段各自的抄袭条数（W1/W2 合并）----------
    obs_path = lib.OUT_DIR / f"field_observations_{tag}.csv"
    if obs_path.exists():
        rows = list(csv.DictReader(obs_path.open(encoding="utf-8-sig")))
        field_order = lib.FIELD_KEYS
        labels = [lib.FIELD_BY_KEY[k]["label"] for k in field_order]
        w1 = {k: [0, 0] for k in field_order}  # copied, total
        w2 = {k: [0, 0] for k in field_order}
        for r in rows:
            tgt = w1 if r["variant"] == "W1" else w2 if r["variant"] == "W2" else None
            if tgt is None:
                continue
            tgt[r["field"]][1] += 1
            tgt[r["field"]][0] += int(r["copied"])
        y = np.arange(len(field_order))
        h = 0.38
        fig, ax = plt.subplots(figsize=(9.6, 4.8), facecolor=SURFACE)
        ax.barh(y + h / 2, [w1[k][0] for k in field_order], height=h, color=CATS[0],
                label="W1 写实近距（抄袭字段数）", edgecolor="white")
        ax.barh(y - h / 2, [w2[k][0] for k in field_order], height=h, color=CATS[1],
                label="W2 写实远距（抄袭字段数）", edgecolor="white")
        ax.set_yticks(y)
        ax.set_yticklabels(labels, fontsize=11)
        ax.invert_yaxis()
        ax.set_xlabel("被抄袭的字段条数（run×field 观测中命中示例值的次数）")
        ax.set_title("⑤ 六个必脱敏字段的被抄分布（W1/W2 具体示例臂）", fontsize=12, loc="left", pad=10)
        style_ax(ax)
        ax.grid(axis="x", color=GRID, linewidth=0.8)
        ax.grid(axis="y", visible=False)
        xmax = max(max(w1[k][0] for k in field_order), max(w2[k][0] for k in field_order), 1)
        ax.set_xlim(0, xmax + 1.2)
        for i, k in enumerate(field_order):
            if w1[k][0]:
                ax.text(w1[k][0] + 0.05, i + h / 2, str(w1[k][0]), va="center", fontsize=9.5, color=INK)
            if w2[k][0]:
                ax.text(w2[k][0] + 0.05, i - h / 2, str(w2[k][0]), va="center", fontsize=9.5, color=INK)
        leg = ax.legend(loc="lower right", frameon=False, fontsize=10)
        for t in leg.get_texts():
            t.set_color(INK)
        fig.tight_layout()
        p3 = lib.OUT_DIR / f"fig_fields_{tag}.png"
        fig.savefig(p3, dpi=160, facecolor=SURFACE)
        plt.close(fig)
        print("wrote", p3)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
