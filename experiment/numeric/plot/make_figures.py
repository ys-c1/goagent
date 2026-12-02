#!/usr/bin/env python3
"""读取 metrics.json 渲染两张实验图。

fig1_fp_groups.png  四组 × 三条件的错召条数（topK=20 截断模式）
fig2_complexity.png A 组金标召回率随条件子句数下降 + 无截断命中扩张
配色取自 dataviz 技能 reference palette 的前四个分类槽（已通过 validate_palette.js）。
"""
import csv
import json
import sys
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager

# 中文字体
FONT_PATH = "/home/ys/.local/share/fonts/NotoSansCJKsc-Regular.ttf"
font_manager.fontManager.addfont(FONT_PATH)
plt.rcParams["font.family"] = "Noto Sans CJK SC"
plt.rcParams["axes.unicode_minus"] = False

# dataviz reference palette（light）
SURFACE = "#fcfcfb"
INK = "#0b0b0b"
INK_MUTED = "#898781"
GRID = "#e1e0d9"
BASELINE = "#c3c2b7"
SERIES = ["#2a78d6", "#eb6834", "#1baf7a", "#eda100"]  # A B C D
GROUP_LABEL = {"A": "A 非结构化+文本匹配", "B": "B 结构化+文本匹配",
               "C": "C 结构化+数值过滤", "D": "D 非结构化+抽取过滤"}
COND_LABEL = {"C1": "C1 单条件", "C2": "C2 双条件合取", "C3": "C3 三条件复合"}


def load(metrics_csv: Path):
    rows = list(csv.DictReader(open(metrics_csv, encoding="utf-8")))
    for r in rows:
        for k in ("fp", "fn", "retrieved", "gold", "tp"):
            r[k] = int(r[k])
        for k in ("precision", "recall", "share_bias_pp"):
            r[k] = float(r[k])
    return rows


def style_ax(ax):
    ax.set_facecolor(SURFACE)
    for spine in ("top", "right"):
        ax.spines[spine].set_visible(False)
    for spine in ("left", "bottom"):
        ax.spines[spine].set_color(BASELINE)
    ax.tick_params(colors=INK_MUTED, labelsize=10)
    ax.yaxis.grid(True, color=GRID, linewidth=0.8)
    ax.set_axisbelow(True)
    ax.title.set_color(INK)
    ax.xaxis.label.set_color(INK)
    ax.yaxis.label.set_color(INK)


def fig1(rows, out: Path):
    data = [r for r in rows if r["run"] == "topk20"]
    conds = ["C1", "C2", "C3"]
    groups = ["A", "B", "C", "D"]
    fig, ax = plt.subplots(figsize=(9, 5.2), facecolor=SURFACE)
    width = 0.2
    x = range(len(conds))
    for i, g in enumerate(groups):
        vals = [next(r["fp"] for r in data if r["group"] == g and r["condition"] == c) for c in conds]
        offset = (i - 1.5) * width
        bars = ax.bar([xi + offset for xi in x], vals, width=width,
                      color=SERIES[i], edgecolor=SURFACE, linewidth=1.2,
                      label=GROUP_LABEL[g], zorder=3)
        # 直接标注数值（relief 规则：低对比色也能靠数字辨认）
        for b, v in zip(bars, vals):
            ax.text(b.get_x() + b.get_width() / 2, b.get_height() + 0.4,
                    str(v), ha="center", va="bottom", fontsize=9, color=INK)
    ax.set_xticks(list(x))
    ax.set_xticklabels([COND_LABEL[c] for c in conds])
    ax.set_ylabel("错召条数 FP（topK=20）")
    ax.set_title("纯文本匹配产生大量错召；结构化数值过滤零错召", fontsize=13, pad=12)
    # 图例按柱序 A B C D 排列（颜色槽固定，不循环）
    handles, labels = ax.get_legend_handles_labels()
    order = [groups.index(g) for g in ["A", "B", "C", "D"]]
    ax.legend([handles[i] for i in order], [labels[i] for i in order],
              frameon=False, fontsize=9, ncol=2, loc="upper right")
    style_ax(ax)
    ax.set_ylim(0, max(r["fp"] for r in data) + 4)
    fig.tight_layout()
    fig.savefig(out, dpi=160, facecolor=SURFACE)
    plt.close(fig)


def fig2(rows, out: Path, n_docs: int):
    a_top = [r for r in rows if r["run"] == "topk20" and r["group"] == "A"]
    a_uncut = [r for r in rows if r["run"] == "uncut" and r["group"] == "A"]
    a_top.sort(key=lambda r: r["condition"])
    a_uncut.sort(key=lambda r: r["condition"])
    clauses = [1, 2, 4]

    fig, ax1 = plt.subplots(figsize=(9, 5.2), facecolor=SURFACE)
    style_ax(ax1)
    recall = [r["recall"] for r in a_top]
    line1, = ax1.plot(clauses, recall, color=SERIES[0], linewidth=2,
                      marker="o", markersize=8, markeredgecolor=SURFACE,
                      label="A 组金标召回率（topK=20）", zorder=4)
    for x_, y_ in zip(clauses, recall):
        ax1.text(x_, y_ - 0.03, f"{y_:.3f}", ha="center", va="top",
                 fontsize=9, color=INK)
    ax1.set_xlabel("条件包含的数值子句数")
    ax1.set_ylabel("金标召回率", color=SERIES[0])
    ax1.set_ylim(0, 1.05)
    ax1.set_xticks(clauses)

    # 第二指标放第二张面板会更干净，但同图双 y 轴违反 dataviz 规则；
    # 改用下方次图（small multiples 思路，仍是单轴各自独立）。
    ax2 = ax1.twinx()
    # twinx 会产生双轴——技能明确禁止。拆成两个子图。
    plt.close(fig)

    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(11, 4.8), facecolor=SURFACE)
    style_ax(ax1)
    style_ax(ax2)

    # 左：金标召回率随复杂度下降
    ax1.plot(clauses, recall, color=SERIES[0], linewidth=2,
             marker="o", markersize=9, markeredgecolor=SURFACE, zorder=4)
    for x_, y_ in zip(clauses, recall):
        ax1.text(x_, y_ - 0.04, f"{y_:.3f}", ha="center", va="top", fontsize=10, color=INK)
    ax1.set_title("截断模式：金标召回率随子句数下降", fontsize=12)
    ax1.set_xlabel("数值子句数")
    ax1.set_ylabel("金标召回率")
    ax1.set_xticks(clauses)
    ax1.set_ylim(0, 1.0)

    # 右：无截断非零命中数随复杂度扩张到全召回
    hit_n = [r["retrieved"] for r in a_uncut]
    bars = ax2.bar([str(c) for c in clauses], hit_n, color=SERIES[1],
                   edgecolor=SURFACE, linewidth=1.2, width=0.55, zorder=3)
    for b, v in zip(bars, hit_n):
        ax2.text(b.get_x() + b.get_width() / 2, b.get_height() + 4,
                 str(v), ha="center", va="bottom", fontsize=10, color=INK)
    ax2.axhline(n_docs, color=INK_MUTED, linestyle="--", linewidth=1.2)
    ax2.text(0.0, n_docs + 8, f"全语料 {n_docs} 条 = 全召回", fontsize=9,
             color=INK_MUTED, ha="left")
    ax2.set_title("无截断：词面命中扩张到全召回", fontsize=12)
    ax2.set_xlabel("数值子句数")
    ax2.set_ylabel("非零 BM25 命中文档数")
    ax2.set_ylim(0, n_docs * 1.22)

    fig.suptitle("失效程度与条件复杂度正相关（A 组：非结构化 + 纯文本 BM25）",
                 fontsize=13, color=INK, y=1.02)
    fig.tight_layout()
    fig.savefig(out, dpi=160, facecolor=SURFACE, bbox_inches="tight")
    plt.close(fig)


def main():
    out_dir = Path(sys.argv[1]) if len(sys.argv) > 1 else Path("artifacts/numeric")
    rows = load(out_dir / "metrics.csv")
    n_docs = max(r["retrieved"] for r in rows if r["run"] == "uncut")
    fig1(rows, out_dir / "fig1_fp_groups.png")
    fig2(rows, out_dir / "fig2_complexity.png", n_docs)
    print("figures written:", out_dir / "fig1_fp_groups.png", out_dir / "fig2_complexity.png")


if __name__ == "__main__":
    main()
