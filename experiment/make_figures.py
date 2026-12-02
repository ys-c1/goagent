# -*- coding: utf-8 -*-
"""根据 artifacts/analysis.json 生成三张报告图。"""
import json
import os

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager

ART = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "artifacts")
plt.rcParams["font.family"] = "Noto Sans CJK SC"
plt.rcParams["axes.unicode_minus"] = False
plt.rcParams["font.size"] = 11

# 参考色板（light）
BLUE, ORANGE, AQUA, YELLOW = "#2a78d6", "#eb6834", "#1baf7a", "#eda100"
RED, INK2, GRID = "#e34948", "#52514e", "#e3e1dc"
VCOLOR = {"V0": BLUE, "V1": ORANGE, "V2": AQUA, "V3": YELLOW}
VNAME = {"V0": "V0 基线", "V1": "V1 同义膨胀", "V2": "V2 边界条件", "V3": "V3 结构化字段"}

d = json.load(open(os.path.join(ART, "analysis.json"), encoding="utf-8"))
pts = d["correlation"]["points"]

# ---------------- 图1：共有词占比 vs 选错率（24 个 工具对×变体 点） ----------------
fig, ax = plt.subplots(figsize=(8.2, 5.4), dpi=150)
for v in ("V0", "V1", "V2", "V3"):
    xs = [p["shared_ratio"] for p in pts if p["variant"] == v]
    ys = [p["error_rate"] * 100 for p in pts if p["variant"] == v]
    ax.scatter(xs, ys, s=70, color=VCOLOR[v], label=VNAME[v],
               edgecolors="white", linewidths=1.2, zorder=3)
# 变体均值十字
for v in ("V0", "V1", "V2", "V3"):
    mx = d["correlation"]["variant_overlap"][v]
    my = d["correlation"]["variant_error_rate"][v] * 100
    ax.scatter([mx], [my], marker="D", s=150, facecolors="none", edgecolors=VCOLOR[v],
               linewidths=2, zorder=4)
rho = d["correlation"]["spearman_shared_ratio_vs_error_rate_24pts"]
ax.text(0.03, 0.95, f"Spearman ρ = {rho:.3f}（n=24，菱形为变体均值）",
        transform=ax.transAxes, va="top", fontsize=11, color=INK2)
ax.set_xlabel("描述重合度（共有词占比，两工具描述共有词 / 并集词表的均值）")
ax.set_ylabel("工具选错率（%）")
ax.set_title("重合度越高，选错率越高：24 个「工具对 × 描述改法」实测点（720 次真实调用）")
ax.set_ylim(-4, 66)
ax.grid(color=GRID, linewidth=0.8)
ax.set_axisbelow(True)
for s in ("top", "right"):
    ax.spines[s].set_visible(False)
ax.legend(frameon=False, loc="lower right")
fig.tight_layout()
fig.savefig(os.path.join(ART, "fig1_overlap_vs_error.png"))
plt.close(fig)

# ---------------- 图2：四组改法选错率 + 描述长度（双小图，非双轴） ----------------
fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(11, 4.6), dpi=150)
vs = ["V0", "V1", "V2", "V3"]
rates = [d["variant_summary"][v]["selection_error_rate"] * 100 for v in vs]
errs = [d["variant_summary"][v]["selection_errors"] for v in vs]
bars = ax1.bar([VNAME[v] for v in vs], rates, color=[VCOLOR[v] for v in vs],
               width=0.62, zorder=3)
for b, r, e in zip(bars, rates, errs):
    ax1.text(b.get_x() + b.get_width() / 2, r + 1.2, f"{r:.1f}%\n({e}/180)",
             ha="center", va="bottom", fontsize=10, color=INK2)
ax1.set_ylabel("工具选错率（%）")
ax1.set_ylim(0, 34)
ax1.set_title("四组描述改法的选错次数与选错率")
ax1.grid(color=GRID, linewidth=0.8, axis="y")
ax1.set_axisbelow(True)
for s in ("top", "right"):
    ax1.spines[s].set_visible(False)
ax1.tick_params(axis="x", labelsize=9.5)

lens = [d["variant_summary"][v]["avg_desc_chars"] for v in vs]
toks = [d["variant_summary"][v]["avg_input_tokens"] for v in vs]
bars2 = ax2.bar([VNAME[v] for v in vs], lens, color=[VCOLOR[v] for v in vs],
                width=0.62, zorder=3)
for b, l, t in zip(bars2, lens, toks):
    ax2.text(b.get_x() + b.get_width() / 2, l + 3, f"{l:.0f} 字\n均输入 {t:.0f} tok",
             ha="center", va="bottom", fontsize=9.5, color=INK2)
ax2.set_ylabel("单条描述平均长度（字符）")
ax2.set_ylim(0, 205)
ax2.set_title("代价：描述变长与上下文预算占用")
ax2.grid(color=GRID, linewidth=0.8, axis="y")
ax2.set_axisbelow(True)
for s in ("top", "right"):
    ax2.spines[s].set_visible(False)
ax2.tick_params(axis="x", labelsize=9.5)
fig.tight_layout()
fig.savefig(os.path.join(ART, "fig2_variant_cost.png"))
plt.close(fig)

# ---------------- 图3：6 工具对 × 4 改法 选错率热力图 ----------------
pairs = [f"P{i}" for i in range(1, 7)]
mat = [[d["pair_table"][p]["cells"][v]["rate"] * 100 for v in vs] for p in pairs]
cnt = [[d["pair_table"][p]["cells"][v]["selection_errors"] for v in vs] for p in pairs]
fig, ax = plt.subplots(figsize=(8.6, 4.8), dpi=150)
im = ax.imshow(mat, cmap="Reds", vmin=0, vmax=60, aspect="auto")
ax.set_xticks(range(4), [VNAME[v] for v in vs], fontsize=10)
ax.set_yticks(range(6), [f"{p} {d['pair_table'][p]['theme']}" for p in pairs], fontsize=10)
for i in range(6):
    for j in range(4):
        txt = f"{mat[i][j]:.1f}%\n({cnt[i][j]}/30)"
        ax.text(j, i, txt, ha="center", va="center", fontsize=9.5,
                color="white" if mat[i][j] > 32 else "#201f1d")
ax.set_title("各工具对在四组改法下的选错率（单元格内为 选错次数/30 次调用）")
cb = fig.colorbar(im, ax=ax, fraction=0.035, pad=0.02)
cb.set_label("选错率（%）", fontsize=10)
for s in ("top", "right", "bottom", "left"):
    ax.spines[s].set_visible(False)
fig.tight_layout()
fig.savefig(os.path.join(ART, "fig3_pair_heatmap.png"))
plt.close(fig)
print("figures written:", sorted(f for f in os.listdir(ART) if f.endswith(".png")))
