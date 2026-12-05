#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
charts.py — 由 study/out/labeled.csv + summary.json 生成报告配图（PNG）。
设计遵循 dataviz 技能：已校验的分类色板、单色顺序、状态色保留给错误、
无双人字轴、直接标注、细网格、Noto Sans CJK 中文。
用带 matplotlib 的解释器运行：/tmp/chartvenv/bin/python study/charts.py
"""
import csv
import json
import os
import sys

import numpy as np
import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib import font_manager as fm
from matplotlib.lines import Line2D

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "out")
FIG = os.path.join(OUT, "figs")
os.makedirs(FIG, exist_ok=True)

# 中文字体
FONT_CANDIDATES = [
    "/home/ys/.local/share/fonts/NotoSansCJKsc-Regular.ttf",
    "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
    "/mnt/c/Windows/Fonts/msyh.ttc",
]
for fp in FONT_CANDIDATES:
    if os.path.exists(fp):
        try:
            fm.fontManager.addfont(fp)
        except Exception:
            pass
plt.rcParams["font.family"] = ["Noto Sans CJK SC", "Microsoft YaHei", "DejaVu Sans"]
plt.rcParams["axes.unicode_minus"] = False
plt.rcParams["figure.dpi"] = 120
plt.rcParams["savefig.dpi"] = 170

# 调色板（light surface #fcfcfb，已通过 validate_palette 校验）
SURFACE = "#fcfcfb"
INK = "#0b0b0b"
INK2 = "#52514e"
MUTED = "#898781"
GRID = "#e1e0d9"
BASE_LINE = "#c3c2b7"
GROUP_COLORS = {"S1": "#2a78d6", "S2": "#eb6834", "S3": "#1baf7a", "S4": "#eda100"}
GROUP_LABEL = {"S1": "S1 前置限定", "S2": "S2 文中限定", "S3": "S3 尾段限定", "S4": "S4 附录表格"}
OVER_RED = "#d03b3b"
OK_BLUE = "#2a78d6"
COND_COLORS = {"base": "#52514e", "annot": "#2a78d6", "constraints": "#eb6834"}
MODE_COLORS = {"rag": "#2a78d6", "full": "#eb6834"}

plt.rcParams.update({
    "axes.edgecolor": BASE_LINE,
    "axes.labelcolor": INK2,
    "xtick.color": INK2,
    "ytick.color": INK2,
    "text.color": INK,
    "axes.titlecolor": INK,
    "axes.titleweight": "bold",
    "axes.titlesize": 13,
    "axes.labelsize": 11,
    "xtick.labelsize": 10,
    "ytick.labelsize": 10,
    "legend.fontsize": 10,
    "legend.frameon": False,
    "figure.facecolor": SURFACE,
    "axes.facecolor": SURFACE,
    "savefig.facecolor": SURFACE,
})


def read_labeled():
    path = os.path.join(OUT, "labeled.csv")
    if not os.path.exists(path):
        print("labeled.csv missing — run analyze.py first")
        sys.exit(1)
    with open(path, encoding="utf-8-sig") as f:
        return list(csv.DictReader(f))


def fnum(x, default=np.nan):
    try:
        return float(x)
    except Exception:
        return default


def wilson(k, n, z=1.96):
    if n == 0:
        return (float("nan"), float("nan"))
    p = k / n
    d = 1 + z * z / n
    c = p + z * z / (2 * n)
    h = z * np.sqrt(p * (1 - p) / n + z * z / (4 * n * n))
    return (max(0.0, (c - h) / d), min(1.0, (c + h) / d))


def style_ax(ax, ygrid=True):
    for s in ["top", "right"]:
        ax.spines[s].set_visible(False)
    for s in ["left", "bottom"]:
        ax.spines[s].set_color(BASE_LINE)
    if ygrid:
        ax.grid(axis="y", color=GRID, linewidth=0.8, zorder=0)
        ax.set_axisbelow(True)
    ax.tick_params(length=0)


def logistic_curve(x, y, grid=None, boots=0, seed=7):
    """IRLS 拟合 + 可选 bootstrap 曲线带。返回 p(grid) 与可选 (lo,hi)。"""
    x = np.asarray(x, float)
    y = np.asarray(y, float)

    def fit(xx, yy):
        X = np.column_stack([np.ones_like(xx), xx])
        beta = np.zeros(2)
        for _ in range(80):
            eta = X @ beta
            p = 1 / (1 + np.exp(-np.clip(eta, -30, 30)))
            W = p * (1 - p) + 1e-9
            grad = X.T @ (yy - p)
            H = X.T @ (X * W[:, None]) + 1e-8 * np.eye(2)
            step = np.linalg.solve(H, grad)
            beta += step
            if np.max(np.abs(step)) < 1e-9:
                break
        return beta

    if grid is None:
        grid = np.linspace(0, 1, 200)
    b = fit(x, y)
    pg = 1 / (1 + np.exp(-(b[0] + b[1] * grid)))
    if boots:
        rng = np.random.default_rng(seed)
        curves = []
        n = len(x)
        for _ in range(boots):
            ii = rng.integers(0, n, n)
            try:
                bb = fit(x[ii], y[ii])
                curves.append(1 / (1 + np.exp(-(bb[0] + bb[1] * grid))))
            except Exception:
                pass
        arr = np.array(curves)
        return pg, np.percentile(arr, 2.5, axis=0), np.percentile(arr, 97.5, axis=0), b
    return pg, None, None, b


# ---------------------------------------------------------------- fig1 位置散点+拟合
def fig1_position(rows, summary):
    base = [r for r in rows if r["phase"] == "main" and r["condition"] == "base" and r["mode"] == "rag"]
    if len(base) < 20:
        print(f"fig1 skip: base n={len(base)}")
        return
    x = np.array([fnum(r["qpos_core"]) for r in base])
    y = np.array([int(r["over"]) for r in base])
    g = [r["group"] for r in base]
    rng = np.random.default_rng(11)
    yj = y + rng.uniform(-0.07, 0.07, size=len(y))

    fig, ax = plt.subplots(figsize=(9.2, 5.4))
    grid = np.linspace(0, 1, 200)
    pg, lo, hi, beta = logistic_curve(x, y, grid, boots=600)
    ax.fill_between(grid, lo, hi, color=OK_BLUE, alpha=0.12, zorder=1)
    ax.plot(grid, pg, color=INK, linewidth=2.2, zorder=3, label="Logistic 拟合")

    for yi, xi, yji, gi in zip(y, x, yj, g):
        c = OVER_RED if yi == 1 else OK_BLUE
        ax.scatter(xi, yji, s=72, color=c, edgecolor="white", linewidth=1.4, zorder=4, alpha=0.92)

    # 四组均值位置刻度
    gmean = {gg: np.mean([fnum(r["qpos_core"]) for r in base if r["group"] == gg]) for gg in GROUP_COLORS}
    for gg, qm in gmean.items():
        ax.scatter([qm], [1.16], marker="v", s=90, color=GROUP_COLORS[gg], edgecolor="white", linewidth=1.2, zorder=5, clip_on=False)
        ax.text(qm, 1.24, gg, ha="center", va="bottom", fontsize=10, fontweight="bold",
                color=GROUP_COLORS[gg], clip_on=False)

    ax.set_xlim(-0.03, 1.03)
    ax.set_ylim(-0.22, 1.34)
    ax.set_yticks([0, 1])
    ax.set_yticklabels(["未过度概括", "过度概括"])
    ax.set_xlabel("限定语（数量口径句）在正文中的相对位置 qpos_core（0=开篇，1=文末）")
    ax.set_ylabel("答案是否过度概括（点加纵向抖动）")
    style_ax(ax)
    ax.grid(axis="x", color=GRID, linewidth=0.6)

    pos = summary.get("position", {})
    txt = (f"β(qpos)={pos.get('beta_qpos', beta[1]):.2f}，每后移0.1 OR="
           f"{pos.get('or_per_01', float(np.exp(beta[1]*0.1))):.2f}\n"
           f"Spearman ρ={pos.get('spearman_rho', float('nan')):.2f}，"
           f"置换 p={pos.get('spearman_p', float('nan')):.4f}")
    ax.text(0.02, 0.97, txt, transform=ax.transAxes, va="top", ha="left", fontsize=10,
            color=INK2, bbox=dict(boxstyle="round,pad=0.5", fc=SURFACE, ec=GRID, lw=1))
    handles = [Line2D([0], [0], marker="o", color="none", markerfacecolor=OVER_RED,
                      markeredgecolor="white", markersize=10, label="过度概括"),
               Line2D([0], [0], marker="o", color="none", markerfacecolor=OK_BLUE,
                      markeredgecolor="white", markersize=10, label="准确"),
               Line2D([0], [0], color=INK, lw=2.2, label="Logistic 拟合（阴影=95% bootstrap CI）")]
    ax.legend(handles=handles, loc="lower right")
    ax.set_title("限定语越靠后，越容易被忽略：过度概括率随位置上升（基线 B0，n=50）", pad=26)
    fig.tight_layout()
    fig.savefig(os.path.join(FIG, "fig1_position.png"), bbox_inches="tight")
    plt.close(fig)
    print("fig1 ok")


# ---------------------------------------------------------------- fig2 四组条数
def fig2_groups(summary):
    gb = summary.get("group_base", [])
    if not gb:
        print("fig2 skip: no group_base")
        return
    gs = [g["group"] for g in gb]
    ks = [g["over"] for g in gb]
    ns = [g["n"] for g in gb]
    rates = [g["rate"] for g in gb]
    lo = [g["ci_lo"] for g in gb]
    hi = [g["ci_hi"] for g in gb]
    yerr = [[r - l for r, l in zip(rates, lo)], [h - r for r, h in zip(rates, hi)]]

    fig, ax = plt.subplots(figsize=(8.6, 5.0))
    x = np.arange(len(gs))
    bars = ax.bar(x, rates, width=0.6, color=[GROUP_COLORS[g] for g in gs],
                  edgecolor="white", linewidth=2, zorder=3,
                  yerr=yerr, capsize=5, error_kw=dict(ecolor=INK2, lw=1.4, zorder=4))
    for xi, k, n, r, hval in zip(x, ks, ns, rates, hi):
        ax.text(xi, hval + 0.02, f"{k}/{n}\n{r:.0%}",
                ha="center", va="bottom", fontsize=11, fontweight="bold", color=INK)
    ax.set_xticks(x)
    ax.set_xticklabels([GROUP_LABEL[g].replace(" ", "\n", 1) for g in gs])
    ax.set_ylim(0, max(hi) + 0.22)
    ax.set_ylabel("过度概括率（条/组内篇数，误差棒=Wilson 95% CI）")
    style_ax(ax)
    ax.set_title("四组文档结构的过度概括条数（基线 B0，50 篇，人工裁定）")
    # 标注锚点组
    s3x = gs.index("S3")
    ax.annotate("任务锚点结构：\n宽泛结论在开篇，\n范围限定在正文后半段",
                xy=(s3x, rates[s3x]), xytext=(s3x - 0.55, min(rates[s3x] + 0.30, 0.92)),
                fontsize=9.5, color=INK2, ha="center",
                arrowprops=dict(arrowstyle="->", color=MUTED, lw=1.2))
    fig.tight_layout()
    fig.savefig(os.path.join(FIG, "fig2_group_counts.png"), bbox_inches="tight")
    plt.close(fig)
    print("fig2 ok")


# ---------------------------------------------------------------- fig2b 自然问题轨四组
def fig2b_natural(rows):
    nat = [r for r in rows if r["phase"] == "natural" and r["condition"] == "base" and r["mode"] == "rag"]
    if len(nat) < 20:
        print(f"fig2b skip: natural n={len(nat)}")
        return
    gs = ["S1", "S2", "S3", "S4"]
    ks, ns, rates, los, his, qmed = [], [], [], [], [], []
    for g in gs:
        sub = [r for r in nat if r["group"] == g]
        n = len(sub)
        k = sum(int(r["over"]) for r in sub)
        lo, hi = wilson(k, n) if n else (float("nan"), float("nan"))
        ks.append(k); ns.append(n); rates.append(k / n if n else float("nan"))
        los.append(lo); his.append(hi)
        qmed.append(float(np.median([fnum(r["qpos_core"]) for r in sub])) if sub else float("nan"))
    yerr = [[r - l for r, l in zip(rates, los)], [h - r for r, h in zip(rates, his)]]
    fig, ax = plt.subplots(figsize=(8.6, 5.0))
    x = np.arange(4)
    ax.bar(x, rates, width=0.6, color=[GROUP_COLORS[g] for g in gs], edgecolor="white", linewidth=2,
           zorder=3, yerr=yerr, capsize=5, error_kw=dict(ecolor=INK2, lw=1.4))
    for xi, k, n, hi in zip(x, ks, ns, his):
        ax.text(xi, (hi if not np.isnan(hi) else 0) + 0.02, f"{k}/{n}\n{(k/n if n else 0):.0%}",
                ha="center", va="bottom", fontsize=11, fontweight="bold", color=INK)
    ax.set_xticks(x)
    ax.set_xticklabels([GROUP_LABEL[g].replace(" ", "\n", 1) for g in gs])
    ax.set_ylim(0, max([h for h in his if not np.isnan(h)] + [0.2]) + 0.22)
    ax.set_ylabel("过度概括率（Wilson 95% CI）")
    style_ax(ax)
    ax.set_title("自然问题轨（无“是不是所有”诱导）：四组结构过度概括条数")
    fig.tight_layout()
    fig.savefig(os.path.join(FIG, "fig2b_natural.png"), bbox_inches="tight")
    plt.close(fig)
    print("fig2b ok")


# ---------------------------------------------------------------- fig3 条件对比
def fig3_conditions(rows):
    main = [r for r in rows if r["phase"] == "main" and r["mode"] == "rag"]
    conds = ["base", "annot", "constraints"]
    data = {}
    for c in conds:
        sub = [r for r in main if r["condition"] == c]
        k = sum(int(r["over"]) for r in sub)
        n = len(sub)
        lens = [fnum(r["prose_len"]) for r in sub]
        data[c] = {"k": k, "n": n, "rate": k / n if n else 0,
                   "len": float(np.mean(lens)) if lens else 0}
    if data["base"]["n"] < 10:
        print("fig3 skip: main conditions incomplete")
        return
    pair = None
    sp = json.load(open(os.path.join(OUT, "summary.json"), encoding="utf-8")).get("pair_tests", {})

    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(11.2, 4.8), gridspec_kw={"width_ratios": [1, 1.15]})
    x = np.arange(3)
    rates = [data[c]["rate"] for c in conds]
    bars = ax1.bar(x, rates, width=0.58, color=[COND_COLORS[c] for c in conds],
                   edgecolor="white", linewidth=2, zorder=3)
    for xi, c in zip(x, conds):
        d = data[c]
        ax1.text(xi, d["rate"] + 0.02, f'{d["k"]}/{d["n"]}\n{d["rate"]:.0%}', ha="center", va="bottom",
                 fontsize=11, fontweight="bold", color=INK)
    ax1.set_xticks(x)
    ax1.set_xticklabels(["B0 基线\n(结论+引用)", "B1 要求标注\n适用范围", "B2 6条约束\n强度集"])
    ax1.set_ylim(0, max(d["rate"] for d in data.values()) + 0.25)
    ax1.set_ylabel("过度概括率（n=50/条件）")
    style_ax(ax1)
    ax1.set_title("① 过度概括率：标注/约束压住错误")

    lens = [data[c]["len"] for c in conds]
    bars2 = ax2.bar(x, lens, width=0.58, color=[COND_COLORS[c] for c in conds],
                    edgecolor="white", linewidth=2, zorder=3)
    base_len = lens[0]
    for xi, c, L in zip(x, conds, lens):
        delta = "" if c == "base" else f"（+{(L/base_len-1)*100:.0f}%）"
        ax2.text(xi, L + 12, f"{L:.0f} 字\n{delta}", ha="center", va="bottom",
                 fontsize=10.5, fontweight="bold", color=INK)
    ax2.set_xticks(x)
    ax2.set_xticklabels(["B0 基线", "B1 范围标注", "B2 约束集"])
    ax2.set_ylim(0, max(lens) * 1.28)
    ax2.set_ylabel("回答平均长度（中文字符，不含 SCOPE 块）")
    style_ax(ax2)
    ax2.set_title("② 长度代价：答案显著变长")
    if "annot" in sp:
        ax2.text(0.02, 0.97, f'B1 配对长度差 {sp["annot"]["len_delta_mean"]:+.0f} 字 '
                              f'[{sp["annot"]["len_delta_ci"][0]:+.0f}, {sp["annot"]["len_delta_ci"][1]:+.0f}]',
                  transform=ax2.transAxes, va="top", fontsize=9.5, color=INK2)
    fig.suptitle("干预效果与代价：同一批 50 篇文档、同一条 goagent 检索链路（配对设计）",
                 fontsize=13.5, fontweight="bold", y=1.02)
    fig.tight_layout()
    fig.savefig(os.path.join(FIG, "fig3_conditions.png"), bbox_inches="tight")
    plt.close(fig)
    print("fig3 ok")


# ---------------------------------------------------------------- fig4 探针
def fig4_probe(summary):
    ppath = os.path.join(OUT, "table_probe.csv")
    if not os.path.exists(ppath):
        print("fig4 skip: table_probe.csv missing")
        return
    rows = list(csv.DictReader(open(ppath, encoding="utf-8-sig")))
    if len(rows) < 6:
        print("fig4 skip: probe rows incomplete", len(rows))
        return
    positions = ["early", "mid", "late"]
    plabel = {"early": "前置(q≈0.12)", "mid": "中段(q≈0.50)", "late": "后置(q≈0.75)"}
    fig, ax = plt.subplots(figsize=(9.4, 5.2))
    x = np.arange(3)
    w = 0.36
    for mi, mode in enumerate(["rag", "full"]):
        sub = {(r["variant"]): r for r in rows if r["mode"] == mode}
        rates = [fnum(sub[v]["rate"]) for v in positions]
        los = [fnum(sub[v]["ci_lo"]) for v in positions]
        his = [fnum(sub[v]["ci_hi"]) for v in positions]
        ns = [int(sub[v]["n"]) for v in positions]
        ks = [int(sub[v]["over"]) for v in positions]
        off = (mi - 0.5) * w
        yerr = [[r - l for r, l in zip(rates, los)], [h - r for r, h in zip(rates, his)]]
        ax.bar(x + off, rates, width=w, color=MODE_COLORS[mode], edgecolor="white", linewidth=2,
               zorder=3, yerr=yerr, capsize=4, error_kw=dict(ecolor=INK2, lw=1.2))
        for xi, r, h, k, n in zip(x + off, rates, his, ks, ns):
            ax.text(xi, h + 0.02, f"{k}/{n}\n{r:.0%}", ha="center", va="bottom",
                    fontsize=9.5, fontweight="bold", color=INK)
    ax.set_xticks(x)
    ax.set_xticklabels([plabel[v] for v in positions])
    ax.set_ylim(0, 1.05)
    ax.set_ylabel("过度概括率（20 个配对场景，Wilson 95% CI）")
    style_ax(ax)
    h_rag = Line2D([0], [0], marker="s", color="none", markerfacecolor=MODE_COLORS["rag"],
                   markersize=11, label="RAG 链路（切分+BM25+裁剪后提示）")
    h_full = Line2D([0], [0], marker="s", color="none", markerfacecolor=MODE_COLORS["full"],
                    markersize=11, label="全文直给（整个文档作为上下文）")
    ax.legend(handles=[h_rag, h_full], loc="upper left")
    ps = summary.get("probe", {})
    note = []
    if "full" in ps:
        pf = ps["full"]
        note.append(f'全文模式 late−early 率差 {pf["late_minus_early"]:+.2f}，McNemar p={pf["mcnemar_p_early_vs_late"]:.3f}')
    if "rag" in ps:
        pr = ps["rag"]
        note.append(f'RAG 模式 late−early 率差 {pr["late_minus_early"]:+.2f}，McNemar p={pr["mcnemar_p_early_vs_late"]:.3f}')
    if note:
        ax.text(0.98, 0.97, "\n".join(note), transform=ax.transAxes, ha="right", va="top",
                fontsize=9.5, color=INK2,
                bbox=dict(boxstyle="round,pad=0.5", fc=SURFACE, ec=GRID, lw=1))
    ax.set_title("配对位置探针：内容完全相同，仅移动范围限定语的位置", pad=14)
    fig.tight_layout()
    fig.savefig(os.path.join(FIG, "fig4_probe.png"), bbox_inches="tight")
    plt.close(fig)
    print("fig4 ok")


# ---------------------------------------------------------------- fig5 检索中介
def fig5_mediation(rows):
    base = [r for r in rows if r["phase"] == "main" and r["condition"] == "base" and r["mode"] == "rag"]
    if len(base) < 20:
        print("fig5 skip")
        return
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(11.0, 4.8))
    gs = ["S1", "S2", "S3", "S4"]
    ev_rate, ev_n = [], []
    for g in gs:
        sub = [r for r in base if r["group"] == g]
        ev_rate.append(np.mean([int(r["count_ev"]) for r in sub]))
        ev_n.append(len(sub))
    x = np.arange(4)
    ax1.bar(x, ev_rate, width=0.6, color=[GROUP_COLORS[g] for g in gs], edgecolor="white", linewidth=2, zorder=3)
    for xi, r, n in zip(x, ev_rate, ev_n):
        ax1.text(xi, r + 0.02, f"{r:.0%}\n(n={n})", ha="center", va="bottom", fontsize=10, fontweight="bold", color=INK)
    ax1.set_xticks(x)
    ax1.set_xticklabels(gs)
    ax1.set_ylim(0, 1.15)
    ax1.set_ylabel("数量口径句进入最终提示的比例")
    style_ax(ax1)
    ax1.set_title("① 位置越靠后，限定语越难通过检索进入提示")

    yes = [r for r in base if int(r["count_ev"]) == 1]
    no = [r for r in base if int(r["count_ev"]) == 0]
    rates2 = [np.mean([int(r["over"]) for r in yes]) if yes else 0,
              np.mean([int(r["over"]) for r in no]) if no else 0]
    ns2 = [len(yes), len(no)]
    bars = ax2.bar([0, 1], rates2, width=0.55, color=[OK_BLUE, OVER_RED], edgecolor="white", linewidth=2, zorder=3)
    for xi, r, n in zip([0, 1], rates2, ns2):
        k = int(round(r * n))
        ax2.text(xi, r + 0.02, f"{k}/{n}\n{r:.0%}", ha="center", va="bottom", fontsize=11, fontweight="bold", color=INK)
    ax2.set_xticks([0, 1])
    ax2.set_xticklabels(["口径已入提示", "口径未入提示"])
    ax2.set_ylim(0, 1.15)
    ax2.set_ylabel("过度概括率")
    style_ax(ax2)
    ax2.set_title("② 限定语是否到达模型，决定错误率")
    fig.suptitle("机制证据：窗口切分 + BM25/TopK + 预算裁剪的检索中介", fontsize=13.5, fontweight="bold", y=1.02)
    fig.tight_layout()
    fig.savefig(os.path.join(FIG, "fig5_mediation.png"), bbox_inches="tight")
    plt.close(fig)
    print("fig5 ok")


# ---------------------------------------------------------------- fig6 占比偏差
def fig6_deviation(rows):
    err = [r for r in rows if r["phase"] == "main" and r["condition"] == "base"
           and r["mode"] == "rag" and int(r["over"]) == 1]
    if len(err) < 3:
        print(f"fig6 skip: base errors={len(err)}")
        return
    fig, ax = plt.subplots(figsize=(9.2, 4.6))
    rng = np.random.default_rng(3)
    gs = ["S1", "S2", "S3", "S4"]
    ypos = {g: i for i, g in enumerate(gs)}
    for r in err:
        d = fnum(r["dev_count_pp"], np.nan)
        if np.isnan(d):
            continue
        yj = ypos[r["group"]] + rng.uniform(-0.16, 0.16)
        ax.scatter(d, yj, s=80, color=GROUP_COLORS[r["group"]], edgecolor="white", linewidth=1.3, zorder=4)
    # 组均值
    for g in gs:
        ds = [fnum(r["dev_count_pp"]) for r in err if r["group"] == g and not np.isnan(fnum(r["dev_count_pp"]))]
        if ds:
            ax.scatter(np.mean(ds), ypos[g], marker="D", s=150, color=INK, edgecolor="white", linewidth=1.4, zorder=5)
            ax.text(np.mean(ds) + 1.5, ypos[g], f"均值 {np.mean(ds):.0f}pp", va="center", fontsize=10, color=INK2)
    ax.axvline(0, color=BASE_LINE, lw=1.2)
    ax.set_yticks(range(4))
    ax.set_yticklabels([GROUP_LABEL[g] for g in gs])
    ax.set_xlabel("占比偏差 = 答案声称覆盖比例 − 文档真实覆盖比例（百分点；全称声称按 100% 计）")
    ax.set_title(f"基线过度概括条目的占比偏差分布（{len(err)} 条错误；◆=组均值）")
    style_ax(ax, ygrid=False)
    ax.grid(axis="x", color=GRID, linewidth=0.8)
    fig.tight_layout()
    fig.savefig(os.path.join(FIG, "fig6_deviation.png"), bbox_inches="tight")
    plt.close(fig)
    print("fig6 ok")


def main():
    rows = read_labeled()
    summary_path = os.path.join(OUT, "summary.json")
    summary = json.load(open(summary_path, encoding="utf-8")) if os.path.exists(summary_path) else {}
    fig1_position(rows, summary)
    fig2_groups(summary)
    fig2b_natural(rows)
    fig3_conditions(rows)
    fig4_probe(summary)
    fig5_mediation(rows)
    fig6_deviation(rows)
    print("charts written to", FIG)


if __name__ == "__main__":
    main()
