#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""实验图表（matplotlib，品牌中性参考配色，已通过 validate_palette 校验）。

fig1_depth.png      A 条件：总体丢失率×深度（顺序蓝色阶）+ 四句式小多联（单色，避多色冲突）
fig2_condition.png  A 原句 vs B 拆句：例外保留率 + 答案长度（各占一个坐标轴，禁双轴）
fig3_review.png     四句式×两条件：规则判定 vs 人工复核丢失率（仅人工复核存在时生成）
"""
import json
import os

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager

HERE = os.path.dirname(os.path.abspath(__file__))
RESULTS = os.path.join(HERE, "results")

# 参考调色板（light）
SURFACE = "#fcfcfb"
INK = "#0b0b0b"
INK2 = "#52514e"
MUTED = "#898781"
GRID = "#e1e0d9"
BASELINE = "#c3c2b7"
BLUE = "#2a78d6"
ORANGE = "#eb6834"
SEQ_BLUE = ["#86b6ef", "#3987e5", "#1c5cab"]  # 顺序色阶 250/400/550，序数等距

FONT_PATH = "/home/ys/.local/share/fonts/NotoSansCJKsc-Regular.ttf"
if os.path.exists(FONT_PATH):
    font_manager.fontManager.addfont(FONT_PATH)
plt.rcParams.update({
    "font.family": "Noto Sans CJK SC",
    "axes.unicode_minus": False,
    "figure.facecolor": SURFACE,
    "axes.facecolor": SURFACE,
    "savefig.facecolor": SURFACE,
    "text.color": INK,
    "axes.edgecolor": BASELINE,
    "axes.labelcolor": INK2,
    "xtick.color": INK2,
    "ytick.color": INK2,
    "axes.grid": True,
    "grid.color": GRID,
    "grid.linewidth": 0.8,
    "axes.spines.top": False,
    "axes.spines.right": False,
    "font.size": 11,
})

PATTERN_LABEL = {
    "P1_chule": "R1 除了…以外",
    "P2_chuwai": "R2 …除外",
    "P3_jin": "R3 仅…不…",
    "P4_chufei": "R4 除非…否则…",
}


def _style(ax):
    ax.set_axisbelow(True)
    ax.tick_params(length=0)
    for lbl in ax.get_xticklabels() + ax.get_yticklabels():
        lbl.set_fontsize(10)


def fig1(recs, out):
    A = [r for r in recs if r["condition"] == "A_orig"]
    fig = plt.figure(figsize=(10, 5.2))
    gs = fig.add_gridspec(2, 4, hspace=0.55, wspace=0.32,
                          left=0.07, right=0.97, top=0.86, bottom=0.12)
    ax0 = fig.add_subplot(gs[:, :2])
    depths, rates, counts = [], [], []
    for dep in (1, 2, 3):
        rows = [r for r in A if r["depth"] == dep]
        depths.append(dep)
        rates.append(sum(r["lost"] for r in rows) / len(rows) * 100)
        counts.append(len(rows))
    bars = ax0.bar([str(d) for d in depths], rates, width=0.52, color=SEQ_BLUE,
                   edgecolor="none", zorder=3)
    for b, v, n in zip(bars, rates, counts):
        ax0.text(b.get_x() + b.get_width() / 2, v + 2.5, f"{v:.0f}%\n(n={n})",
                 ha="center", va="bottom", fontsize=10, color=INK)
    ax0.set_ylim(0, 100)
    ax0.set_xlabel("从句嵌套深度（层）")
    ax0.set_ylabel("例外丢失率（%）")
    ax0.set_title("总体：三个深度的丢失率均为 0%（无上升趋势）", fontsize=12.5, color=INK, pad=10)
    _style(ax0)

    for i, p in enumerate(PATTERN_LABEL):
        ax = fig.add_subplot(gs[i // 2, 2 + i % 2])
        ys = []
        for dep in (1, 2, 3):
            rows = [r for r in A if r["pattern"] == p and r["depth"] == dep]
            ys.append(sum(r["lost"] for r in rows) / len(rows) * 100)
        ax.plot([1, 2, 3], ys, color=BLUE, linewidth=2, marker="o", markersize=7,
                markerfacecolor=SURFACE, markeredgecolor=BLUE, markeredgewidth=2, zorder=3)
        for x, y in zip((1, 2, 3), ys):
            ax.text(x, y + 6, f"{y:.0f}", ha="center", va="bottom", fontsize=9, color=INK2)
        ax.set_xticks((1, 2, 3))
        ax.set_ylim(-6, 112)
        ax.set_title(PATTERN_LABEL[p], fontsize=10.5, color=INK, pad=6)
        if i % 2 == 0:
            ax.set_ylabel("丢失率%", fontsize=9.5)
        _style(ax)
    fig.suptitle("图1  原句条件下例外丢失率与从句深度的关系（A 条件，n=60；实测三深度均为 0%）",
                 fontsize=13, x=0.07, ha="left", y=0.965)
    fig.savefig(out, dpi=160)
    plt.close(fig)
    return out


def fig2(recs, out):
    A = [r for r in recs if r["condition"] == "A_orig"]
    B = [r for r in recs if r["condition"] == "B_split"]
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(10, 4.6))
    fig.subplots_adjust(left=0.08, right=0.97, top=0.82, bottom=0.14, wspace=0.28)

    # 左：例外保留率（单一量纲，各自独立坐标轴）
    keep_a = sum(not r["lost"] for r in A) / len(A) * 100
    keep_b = sum(not r["lost"] for r in B) / len(B) * 100
    bars = ax1.bar(["A 原句", "B 强制拆句"], [keep_a, keep_b], width=0.5,
                   color=[BLUE, ORANGE], edgecolor="none", zorder=3)
    for b, v in zip(bars, (keep_a, keep_b)):
        ax1.text(b.get_x() + b.get_width() / 2, v + 1.5, f"{v:.1f}%",
                 ha="center", va="bottom", fontsize=11, color=INK)
    ax1.set_ylim(0, 110)
    ax1.set_ylabel("例外信息保留率（%）")
    ax1.set_title("拆句保住例外信息", fontsize=12, pad=8)
    _style(ax1)

    # 右：平均答案长度（token，另一个量纲 → 独立面板而非双轴）
    len_a = sum(r["tokens_est"] for r in A) / len(A)
    len_b = sum(r["tokens_est"] for r in B) / len(B)
    bars = ax2.bar(["A 原句", "B 强制拆句"], [len_a, len_b], width=0.5,
                   color=[BLUE, ORANGE], edgecolor="none", zorder=3)
    for b, v in zip(bars, (len_a, len_b)):
        ax2.text(b.get_x() + b.get_width() / 2, v + 1.2, f"{v:.1f}",
                 ha="center", va="bottom", fontsize=11, color=INK)
    ax2.set_ylim(0, max(len_a, len_b) * 1.25)
    ax2.set_ylabel("平均答案长度（粗估 token）")
    ax2.set_title(f"代价：答案变长（B/A = {len_b / len_a:.2f}×）", fontsize=12, pad=8)
    _style(ax2)

    fig.suptitle("图2  原句 vs 强制拆句：信息保留与长度代价（每组 n=60）",
                 fontsize=13.5, x=0.08, ha="left", y=0.97)
    fig.savefig(out, dpi=160)
    plt.close(fig)
    return out


def fig3(analysis, out):
    e4 = analysis["E4_pattern_review"]
    if not e4.get("human_available"):
        return None
    rows = e4["by_pattern"]
    labels = [PATTERN_LABEL[r["pattern"]] for r in rows[::2]]
    x = range(len(labels))
    w = 0.19
    # 四色经 validate_palette 校验通过；人工复核组加斜纹 hatch 作为第二编码（不依赖颜色区分规则/人工）
    A_RULE, A_HUMAN, B_RULE, B_HUMAN = "#2a78d6", "#1baf7a", "#eb6834", "#eda100"
    fig, ax = plt.subplots(figsize=(10.5, 5))
    fig.subplots_adjust(left=0.075, right=0.98, top=0.84, bottom=0.16)

    def series(cond, key, offset, color, hatch, name):
        vals = [next(r for r in rows if r["pattern"] == p and r["condition"] == cond)[key] * 100
                for p in PATTERN_LABEL]
        b = ax.bar([i + offset for i in x], vals, width=w, color=color, hatch=hatch,
                   edgecolor=SURFACE, linewidth=0.8, zorder=3, label=name)
        for bb, v in zip(b, vals):
            ax.text(bb.get_x() + w / 2, v + 1.2, f"{v:.0f}", ha="center",
                    va="bottom", fontsize=8.5, color=INK)
        return vals

    series("A_orig", "rule_loss_rate", -1.5 * w, A_RULE, "", "A 原句·规则判定")
    series("A_orig", "human_loss_rate", -0.5 * w, A_HUMAN, "//", "A 原句·人工复核")
    series("B_split", "rule_loss_rate", 0.5 * w, B_RULE, "", "B 拆句·规则判定")
    series("B_split", "human_loss_rate", 1.5 * w, B_HUMAN, "//", "B 拆句·人工复核")
    ax.set_xticks(list(x))
    ax.set_xticklabels(labels)
    ax.set_ylabel("例外丢失率（%）")
    ax.set_ylim(0, 108)
    ax.legend(frameon=False, fontsize=9.5, ncol=2, loc="upper left")
    _style(ax)
    fig.suptitle("图3  四句式例外丢失：规则自动判定 vs 人工复核（每组 n=15，共 120 条）",
                 fontsize=13.5, x=0.075, ha="left", y=0.965)
    fig.savefig(out, dpi=160)
    plt.close(fig)
    return out


def main():
    import sys
    version = sys.argv[1] if len(sys.argv) > 1 else "v1"
    suffix = "_v2" if version == "v2" else ""
    recs = list(json.load(open(os.path.join(RESULTS, f"raw_runs{suffix}.json"),
                                encoding="utf-8")).values())

    outs = [
        fig1(recs, os.path.join(RESULTS, f"fig1_depth_{version}.png")),
        fig2(recs, os.path.join(RESULTS, f"fig2_condition_{version}.png")),
    ]
    apath = os.path.join(RESULTS, f"analysis_{version}.json")
    if os.path.exists(apath):
        p3 = fig3(json.load(open(apath, encoding="utf-8")),
                  os.path.join(RESULTS, f"fig3_review_{version}.png"))
        if p3:
            outs.append(p3)
    for p in outs:
        print("wrote", p)


if __name__ == "__main__":
    main()
