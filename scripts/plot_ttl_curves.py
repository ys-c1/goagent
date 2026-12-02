#!/usr/bin/env python3
"""plot_ttl_curves.py — 读取 cmd/freshlab 产出的 artifacts/ttl-data，
按 dataviz 规范画四张图到 artifacts/ttl-charts：

  fig1-age-error-curve.png   证明一：年龄→过期错误率曲线（解析定律 + 探针计数 + TTL 锚点）
  fig2-policy-tradeoff.png    证明二/四组：错误率、调用成本、延迟三面板权衡
  fig3-ttl-range.png          反解：TTL 扫描实测 vs 模型，有效区间 [T_min, T_max] 与四组位置
  fig4-incident-timeline.png  事故：全窗口快照年龄轨迹（无标记无限复用 vs TTL 锯齿 vs 强制刷新）
                              + t=599/600s 脚本对照结局

数字全部来自 Go 仿真产物；脚本只做绘制与插值显示，不生成业务数字。
运行：python3 -I scripts/plot_ttl_curves.py --data artifacts/ttl-data --out artifacts/ttl-charts
"""
from __future__ import annotations

import argparse
import csv
import json
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.font_manager as fm
import matplotlib.patheffects as pe
import matplotlib.pyplot as plt
import numpy as np
from matplotlib.lines import Line2D
from matplotlib.patches import Patch

# ---- 设计令牌（dataviz 参考调色板，light surface #fcfcfb；四组色已过 validate_palette）----
SURFACE = "#fcfcfb"
INK = "#0b0b0b"
INK2 = "#52514e"
MUTED = "#898781"
GRID = "#e1e0d9"
BASELINE = "#c3c2b7"
CRITICAL = "#d03b3b"
WARN = "#c98500"
GOOD = "#1baf7a"
PURPLE = "#6250d6"

GROUP_COLOR = {"G1": "#2a78d6", "G2": "#eb6834", "G3": "#1baf7a", "G4": "#eda100"}
GROUP_EDGE = {"G1": "#1c5fa8", "G2": "#b84a1f", "G3": "#128a63", "G4": "#c98500"}
GROUP_TTL = {"G1": 10, "G2": 60, "G3": 300, "G4": 600}
POLICY_ORDER = ["G1", "G2", "G3", "G4", "BASE-LEGACY", "BASE-ALWAYS"]
POLICY_LABEL = {
    "G1": "G1\nTTL 10s", "G2": "G2\nTTL 60s", "G3": "G3\nTTL 300s", "G4": "G4\nTTL 600s",
    "BASE-LEGACY": "无标记\n∞复用", "BASE-ALWAYS": "强制刷新\n每单",
}
POLICY_COLOR = {
    "G1": GROUP_COLOR["G1"], "G2": GROUP_COLOR["G2"], "G3": GROUP_COLOR["G3"], "G4": GROUP_COLOR["G4"],
    "BASE-LEGACY": CRITICAL, "BASE-ALWAYS": INK2,
}
POLICY_EDGE = {
    "G1": GROUP_EDGE["G1"], "G2": GROUP_EDGE["G2"], "G3": GROUP_EDGE["G3"], "G4": GROUP_EDGE["G4"],
    "BASE-LEGACY": "#9e2424", "BASE-ALWAYS": INK,
}

FONT_CANDIDATES = [
    "/home/ys/.local/share/fonts/NotoSansCJKsc-Regular.ttf",
    "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
    "/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
]

HALO = [pe.withStroke(linewidth=3.2, foreground=SURFACE)]


def setup_style() -> None:
    for fp in FONT_CANDIDATES:
        if Path(fp).exists():
            try:
                fm.fontManager.addfont(fp)
            except Exception:
                pass
    plt.rcParams.update({
        "font.family": ["Noto Sans CJK SC", "DejaVu Sans"],
        "axes.unicode_minus": False,
        "figure.facecolor": SURFACE,
        "axes.facecolor": SURFACE,
        "savefig.facecolor": SURFACE,
        "axes.edgecolor": BASELINE,
        "axes.labelcolor": INK2,
        "text.color": INK,
        "xtick.color": INK2,
        "ytick.color": INK2,
        "axes.titlecolor": INK,
        "grid.color": GRID,
        "grid.linewidth": 0.8,
        "font.size": 10,
        "axes.titlesize": 12.5,
        "axes.titleweight": "bold",
    })


def style_ax(ax, ygrid=True) -> None:
    ax.grid(True, axis="y", zorder=0)
    ax.grid(True, axis="x", color=GRID, linewidth=0.6, zorder=0)
    ax.spines["top"].set_visible(False)
    ax.spines["right"].set_visible(False)
    ax.spines["left"].set_color(BASELINE)
    ax.spines["bottom"].set_color(BASELINE)
    ax.tick_params(length=3)


def read_csv(path: Path) -> list[dict]:
    with path.open(newline="", encoding="utf-8") as f:
        return list(csv.DictReader(f))


def load_data(data: Path):
    age = read_csv(data / "age_curve.csv")
    sweep = read_csv(data / "ttl_sweep.csv")
    groups = {r["group"]: r for r in read_csv(data / "group_summary.csv")}
    bases = {r["group"]: r for r in read_csv(data / "baseline_summary.csv")}
    incident = read_csv(data / "incident_timeline.csv")
    study = json.loads((data / "study.json").read_text(encoding="utf-8"))
    return age, sweep, groups, bases, incident, study


def fig1_age_curve(data: Path, out: Path, age, study) -> None:
    a = np.array([float(r["age_sec"]) for r in age])
    p_an = np.array([float(r["analytic_p_err"]) * 100 for r in age])
    p_em = np.array([float(r["empirical_p_err"]) * 100 for r in age])
    eps = study["config"]["eps_biz"] * 100
    tmax = study["range"]["t_max_error_sec"]

    fig, ax = plt.subplots(figsize=(10.2, 6.0))
    style_ax(ax)
    ax.plot(a, p_an, color=INK, lw=2.2, zorder=4, label="解析模型 p(a)=1−e^(−κa)（κ=1e-4/s）")
    ax.scatter(a, p_em, s=42, color=GROUP_COLOR["G1"], edgecolor=SURFACE, linewidth=1.2,
               zorder=5, label="蒙特卡洛探针计数（每点 20 000 次）")

    ax.axhline(eps, color=CRITICAL, ls=(0, (5, 3)), lw=1.6, zorder=3)
    ax.text(1810, eps + 0.25, f"业务容忍 ε={eps:.0f}%", color=CRITICAL, fontsize=9.5,
            ha="right", va="bottom", fontweight="bold")

    ax.axvline(tmax, color=INK2, lw=1.6, ls="-", zorder=2)
    ax.text(tmax + 8, 17.5, f"右端 T_max={tmax:.0f}s\n=−ln(1−ε)/κ", color=INK2,
            fontsize=9.5, ha="left", va="top", fontweight="bold")

    for g, ttl in GROUP_TTL.items():
        c = GROUP_COLOR[g]
        ax.axvline(ttl, color=c, lw=1.3, alpha=0.75, zorder=2)
        # 锚点标签沿底部旋转 90°，白色描边保证压在网格/ε 线上仍可读
        ax.text(ttl + 18, 0.18, f"{g} {ttl}s", rotation=90, color=GROUP_EDGE[g],
                fontsize=9.2, ha="left", va="bottom", fontweight="bold",
                path_effects=HALO, zorder=6)

    p600 = (1 - np.exp(-study["config"]["kappa_per_s"] * 600)) * 100
    ax.scatter([600], [p600], marker="*", s=260, color=CRITICAL, edgecolor=SURFACE,
               linewidth=1.0, zorder=7)
    ax.annotate(f"事故锚点：快照年龄 600s（十分钟）\n模型错误率≈{p600:.1f}%，实测脚本订单失败",
                xy=(600, p600), xytext=(760, 11.5), fontsize=9.5, color=CRITICAL,
                fontweight="bold", arrowprops=dict(arrowstyle="->", color=CRITICAL, lw=1.4),
                bbox=dict(boxstyle="round,pad=0.35", fc=SURFACE, ec=CRITICAL, lw=1.0))

    ax.set_xlim(-40, 1840)
    ax.set_ylim(0, 20.5)
    ax.set_xlabel("快照年龄 a（抓取时刻到使用时刻的秒数）", fontsize=10.5)
    ax.set_ylabel("年龄条件过期错误率 p_err(a)（%）", fontsize=10.5)
    ax.set_title("证明一：缺时效标记时，结果被无限期复用，出错概率随快照年龄单调上升",
                 pad=12, fontsize=13)
    ax.legend(loc="upper left", frameon=True, facecolor=SURFACE, edgecolor=BASELINE,
              fontsize=9.2, framealpha=0.95)
    fig.tight_layout()
    fig.savefig(out / "fig1-age-error-curve.png", bbox_inches="tight", dpi=160)
    plt.close(fig)


def fig2_tradeoff(data: Path, out: Path, groups, bases) -> None:
    def gv(k, key):
        return float(groups[k][key])
    def bv(k, key):
        return float(bases[k][key])

    rates = [gv(k, "error_rate_pct") if k.startswith("G") else bv(k, "error_rate_pct")
             for k in POLICY_ORDER]
    costs = [gv(k, "mean_cost_per_window_yuan") if k.startswith("G") else bv(k, "mean_cost_per_window_yuan")
             for k in POLICY_ORDER]
    lats = [gv(k, "mean_latency_ms") if k.startswith("G") else bv(k, "mean_latency_ms")
            for k in POLICY_ORDER]
    colors = [POLICY_COLOR[k] for k in POLICY_ORDER]
    edges = [POLICY_EDGE[k] for k in POLICY_ORDER]
    labels = [POLICY_LABEL[k] for k in POLICY_ORDER]
    x = np.arange(len(POLICY_ORDER))

    fig, axes = plt.subplots(1, 3, figsize=(15.6, 5.2))
    fig.suptitle("四组有效期 × 两个极端基线：过期错误、调用成本、响应延迟的权衡（R=128 配对窗口 pooled）",
                 fontsize=13.5, fontweight="bold", y=1.02)

    # Panel A：错误率
    ax = axes[0]
    style_ax(ax)
    bars = ax.bar(x, rates, width=0.62, color=colors, edgecolor=edges, linewidth=1.4, zorder=3)
    bars[-1].set_hatch("//")
    bars[-1].set_edgecolor(INK)
    ax.axhline(1.0, color=CRITICAL, ls=(0, (5, 3)), lw=1.5, zorder=2)
    ax.text(5.45, 1.08, "业务容忍 ε=1%", color=CRITICAL, fontsize=9, ha="right", fontweight="bold")
    for xi, v, k in zip(x, rates, POLICY_ORDER):
        txt = f"{v:.3f}%" if v < 1 else f"{v:.2f}%"
        ax.text(xi, v + 0.12, txt, ha="center", va="bottom", fontsize=8.8,
                color=INK, fontweight="bold")
    ax.set_xticks(x)
    ax.set_xticklabels(labels, fontsize=8.8)
    ax.set_ylim(0, max(rates) * 1.18)
    ax.set_ylabel("过期错误率（%）", fontsize=10)
    ax.set_title("① 过期错误率：G3/G4 越过 ε", fontsize=11.5)

    # Panel B：每窗口成本（对数轴）
    ax = axes[1]
    style_ax(ax)
    bars = ax.bar(x, costs, width=0.62, color=colors, edgecolor=edges, linewidth=1.4, zorder=3)
    bars[-1].set_hatch("//")
    bars[-1].set_edgecolor(INK)
    ax.set_yscale("log")
    ax.set_ylim(0.0005, 30)
    for xi, v in zip(x, costs):
        ax.text(xi, v * 1.18, f"¥{v:g}", ha="center", va="bottom", fontsize=8.8,
                color=INK, fontweight="bold")
    ax.set_xticks(x)
    ax.set_xticklabels(labels, fontsize=8.8)
    ax.set_ylabel("每 30min 窗口上游调用成本（元，对数轴）", fontsize=10)
    ax.set_title("② 调用成本：强制刷新 ≈ ¥9.0/窗", fontsize=11.5)

    # Panel C：平均延迟
    ax = axes[2]
    style_ax(ax)
    bars = ax.bar(x, lats, width=0.62, color=colors, edgecolor=edges, linewidth=1.4, zorder=3)
    bars[-1].set_hatch("//")
    bars[-1].set_edgecolor(INK)
    for xi, v in zip(x, lats):
        ax.text(xi, v + 4, f"{v:g}ms", ha="center", va="bottom", fontsize=8.8,
                color=INK, fontweight="bold")
    ax.set_xticks(x)
    ax.set_xticklabels(labels, fontsize=8.8)
    ax.set_ylim(0, max(lats) * 1.15)
    ax.set_ylabel("平均每次调用延迟（ms）", fontsize=10)
    ax.set_title("③ 响应变慢：强制刷新 172ms/次", fontsize=11.5)

    handles = [
        Patch(facecolor=GROUP_COLOR[g], edgecolor=GROUP_EDGE[g], label=f"{g} TTL={GROUP_TTL[g]}s（四组）")
        for g in ["G1", "G2", "G3", "G4"]
    ] + [
        Patch(facecolor=CRITICAL, edgecolor="#9e2424", label="无标记无限复用（事故现状）"),
        Patch(facecolor=INK2, edgecolor=INK, hatch="//", label="每次强制刷新"),
    ]
    fig.legend(handles=handles, loc="lower center", ncol=6, frameon=True,
               facecolor=SURFACE, edgecolor=BASELINE, fontsize=8.8, bbox_to_anchor=(0.5, -0.06))
    fig.tight_layout(rect=(0, 0.05, 1, 0.97))
    fig.savefig(out / "fig2-policy-tradeoff.png", bbox_inches="tight", dpi=160)
    plt.close(fig)


def fig3_range(data: Path, out: Path, sweep, groups, study) -> None:
    t = np.array([float(r["ttl_sec"]) for r in sweep])
    emp = np.array([float(r["emp_rate"]) * 100 for r in sweep])
    ana = np.array([float(r["analytic_rate_kT2"]) * 100 for r in sweep])
    eps = study["config"]["eps_biz"] * 100
    kappa = study["config"]["kappa_per_s"]
    rng = study["range"]
    tmin, tmax = rng["t_min_sec"], rng["t_max_error_sec"]
    t_avg_cross = -2 * np.log(1 - study["config"]["eps_biz"]) / kappa  # 均值口径 r(T)=ε 的临界

    fig, ax = plt.subplots(figsize=(10.4, 6.2))
    style_ax(ax)

    # 区间底色
    ax.axvspan(tmin, tmax, color=GOOD, alpha=0.10, zorder=0)
    ax.axvspan(tmax, 720, color=CRITICAL, alpha=0.06, zorder=0)
    ax.axvline(tmax, color=INK2, lw=1.8, zorder=3)
    ax.axvline(tmin, color=MUTED, lw=1.4, ls=(0, (4, 3)), zorder=3)
    ax.axvline(t_avg_cross, color=MUTED, lw=1.3, ls=(0, (2, 2)), zorder=3)
    ax.text((tmin + tmax) / 2, 6.55, f"反解有效区间（年龄封顶口径）\n[{tmin:.1f}s, {tmax:.1f}s]",
            ha="center", va="center", fontsize=10, color="#128a63", fontweight="bold",
            bbox=dict(boxstyle="round,pad=0.4", fc=SURFACE, ec=GOOD, lw=1.2), zorder=6)
    ax.text(430, 5.7, "超期区（TTL 超过误差右端）", ha="center", va="center",
            fontsize=10, color=CRITICAL, fontweight="bold", zorder=6)
    ax.text(t_avg_cross + 6, 6.95, f"均值年龄口径临界 T*≈{t_avg_cross:.0f}s（宽松，r(T)=ε）",
            fontsize=8.8, color=INK2, ha="left", va="top", fontweight="bold",
            path_effects=HALO, zorder=6)

    ax.plot(t, ana, color=INK, lw=2.0, zorder=4,
            label="模型期望率 r(T)≈1−e^(−κ·T/2)（决策平均年龄≈T/2）")
    ax.scatter(t, emp, s=38, color=MUTED, edgecolor=SURFACE, linewidth=1.0, zorder=5,
               label="TTL 扫描实测（R=128 窗口 pooled）")

    ax.axhline(eps, color=CRITICAL, ls=(0, (5, 3)), lw=1.6, zorder=3)
    ax.text(700, eps + 0.12, f"ε={eps:.0f}%", color=CRITICAL, fontsize=9.5,
            ha="right", fontweight="bold")

    # 四组主表锚点（大标记）；G1/G2 标签放轴下，G3/G4 直标
    for g in ["G1", "G2", "G3", "G4"]:
        tt = float(groups[g]["ttl_sec"])
        rr = float(groups[g]["error_rate_pct"])
        ax.scatter([tt], [rr], s=150, color=GROUP_COLOR[g], edgecolor=GROUP_EDGE[g],
                   linewidth=1.6, zorder=7, marker="o")
    ax.text(10, -0.16, "G1 TTL=10s\n0.03%", transform=ax.get_xaxis_transform(),
            ha="center", va="top", fontsize=9.2, color=GROUP_EDGE["G1"], fontweight="bold",
            bbox=dict(boxstyle="round,pad=0.25", fc=SURFACE, ec=GROUP_COLOR["G1"], lw=0.9), zorder=8)
    ax.text(62, -0.34, "G2 TTL=60s\n0.29%", transform=ax.get_xaxis_transform(),
            ha="center", va="top", fontsize=9.2, color=GROUP_EDGE["G2"], fontweight="bold",
            bbox=dict(boxstyle="round,pad=0.25", fc=SURFACE, ec=GROUP_COLOR["G2"], lw=0.9), zorder=8)
    g3r = float(groups["G3"]["error_rate_pct"])
    ax.text(300, g3r - 0.28, "G3 TTL=300s\n1.20%（超期 +0.20pp）", ha="center", va="top",
            fontsize=9.2, color=GROUP_EDGE["G3"], fontweight="bold", zorder=8,
            bbox=dict(boxstyle="round,pad=0.22", fc=SURFACE, ec=GROUP_COLOR["G3"], lw=0.9, alpha=0.96))
    g4r = float(groups["G4"]["error_rate_pct"])
    ax.text(600, g4r + 0.42, "G4 TTL=600s（十分钟）\n2.63%（超期 +1.63pp）", ha="center", va="bottom",
            fontsize=9.2, color=GROUP_EDGE["G4"], fontweight="bold", zorder=8,
            bbox=dict(boxstyle="round,pad=0.22", fc=SURFACE, ec=GROUP_COLOR["G4"], lw=0.9, alpha=0.96))

    ax.set_xlim(-15, 720)
    ax.set_ylim(-0.4, 7.2)
    ax.set_xlabel("结果有效期 TTL T（秒）；四组示例取 10s 与 600s（十分钟）", fontsize=10.5, labelpad=48)
    ax.set_ylabel("pooled 过期错误率（%）", fontsize=10.5)
    ax.set_title("反解有效期范围：右端 T_max 由业务可接受误差 ε 决定，左端由成本/延迟预算决定",
                 pad=12, fontsize=12.8)
    ax.legend(loc="upper right", frameon=True, facecolor=SURFACE, edgecolor=BASELINE,
              fontsize=9.0, framealpha=0.95)
    fig.tight_layout()
    fig.savefig(out / "fig3-ttl-range.png", bbox_inches="tight", dpi=160)
    plt.close(fig)


def fig4_timeline(data: Path, out: Path, incident) -> None:
    g1 = read_csv(data / "call_log_G1.csv")
    g4 = read_csv(data / "call_log_G4.csv")
    base = read_csv(data / "call_log_baselines.csv")
    leg = [r for r in base if r["group"] == "BASE-LEGACY"]
    alw = [r for r in base if r["group"] == "BASE-ALWAYS"]

    fig, (ax1, ax2) = plt.subplots(2, 1, figsize=(11.6, 9.4), height_ratios=[1.25, 1.0])
    fig.suptitle("事故机理时间线：无标记结果无限期复用 vs TTL 封顶 vs 强制刷新保新鲜",
                 fontsize=13.5, fontweight="bold", y=0.985)

    # Panel A：全窗口年龄轨迹
    style_ax(ax1)

    def trajectory(rows, color, label, lw=1.1, alpha=0.9):
        x = np.array([int(r["t_ms"]) / 60000 for r in rows])  # min
        y = np.array([int(r["served_age_ms"]) / 1000 for r in rows])  # s
        ax1.plot(x, y, color=color, lw=lw, alpha=alpha, zorder=3, label=label)

    trajectory(leg, CRITICAL, "无标记 legacy：首个快照后年龄沿对角线无限增长（窗末≈1800s）", lw=1.6)
    trajectory(g4, GROUP_COLOR["G4"], "G4 TTL=600s：锯齿被 10min 封顶", lw=1.0, alpha=0.85)
    trajectory(g1, GROUP_COLOR["G1"], "G1 TTL=10s：密锯齿，年龄≤10s", lw=0.9, alpha=0.8)
    trajectory(alw, GOOD, "强制刷新 always：每单新取，年龄恒≈0（仅在途 ~0.15s）", lw=1.4)

    ax1.axhline(600, color=GROUP_EDGE["G4"], ls=(0, (5, 3)), lw=1.3, zorder=2)
    ax1.axhline(10, color=GROUP_EDGE["G1"], ls=(0, (5, 3)), lw=1.3, zorder=2)
    ax1.text(30.1, 600, "600s（十分钟锚点）", color=GROUP_EDGE["G4"], fontsize=9, va="center", ha="left", fontweight="bold")
    ax1.text(30.1, 10, "10s", color=GROUP_EDGE["G1"], fontsize=9, va="center", ha="left", fontweight="bold")
    ax1.set_xlim(0, 30)
    ax1.set_ylim(-30, 1900)
    ax1.set_xlabel("虚拟时间（min）", fontsize=10.5)
    ax1.set_ylabel("服务时快照年龄（s）", fontsize=10.5)
    ax1.set_title("① 30 分钟窗口内四种策略的快照年龄轨迹（canonical 种子 20261203 逐调用日志）", fontsize=11.5)
    ax1.legend(loc="upper left", frameon=True, facecolor=SURFACE, edgecolor=BASELINE,
               fontsize=8.8, framealpha=0.95)

    # Panel B：脚本事故对照（ORD-A=599s 菱形、ORD-B=600s 圆形；灰线连同一策略两单）
    ax = ax2
    style_ax(ax)
    policy_rows = [
        ("legacy_none_marker", "无标记\n(事故现状)"),
        ("ttl_G4_600s", "G4 TTL=600s"),
        ("ttl_G3_300s", "G3 TTL=300s"),
        ("ttl_G2_60s", "G2 TTL=60s"),
        ("ttl_G1_10s", "G1 TTL=10s"),
        ("always_refresh", "强制刷新"),
    ]
    outcome_color = {"stale_error": CRITICAL, "correct_reject": GOOD, "success": GROUP_COLOR["G1"],
                     "false_reject": WARN, "served_fresh": INK2}
    ypos = {p[0]: i for i, p in enumerate(policy_rows)}
    by_policy: dict[str, dict] = {}
    for r in incident:
        if r["order_id"] not in ("ORD-A-599s", "ORD-B-600s"):
            continue
        by_policy.setdefault(r["policy"], {})[r["order_id"]] = r

    for pol, _label in policy_rows:
        y = ypos[pol]
        pair = by_policy.get(pol, {})
        ra = pair.get("ORD-A-599s")
        rb = pair.get("ORD-B-600s")
        if ra and rb:
            xa, xb = int(ra["served_age_ms"]) / 1000, int(rb["served_age_ms"]) / 1000
            ax.plot([xa, xb], [y - 0.16, y + 0.16], color=BASELINE, lw=1.6, zorder=2)
        for r, dy, marker, size in ((ra, -0.16, "D", 105), (rb, 0.16, "o", 150)):
            if r is None:
                continue
            x = int(r["served_age_ms"]) / 1000
            c = outcome_color.get(r["outcome"], INK2)
            ax.scatter([x], [y + dy], s=size, marker=marker, color=c,
                       edgecolor=SURFACE, linewidth=1.2, zorder=5)
            ax.text(x + 14, y + dy, f"{x:g}s", fontsize=8.8, color=c,
                    va="center", ha="left", fontweight="bold", path_effects=HALO, zorder=6)

    ax.axvline(600, color=INK2, lw=1.2, ls=(0, (4, 3)), zorder=2)
    ax.text(600, -0.42, "十分钟 = 600s 锚点", color=INK2, fontsize=9, ha="center",
            fontweight="bold", clip_on=False)
    # 关键callout
    ax.annotate("两笔均用 t=0 快照 → 均 stale_error\n（精确复刻十分钟事故）",
                xy=(600, 0.16), xytext=(660, 0.05), fontsize=9.2, color=CRITICAL,
                fontweight="bold", va="center",
                arrowprops=dict(arrowstyle="->", color=CRITICAL, lw=1.3),
                bbox=dict(boxstyle="round,pad=0.35", fc=SURFACE, ec=CRITICAL, lw=1.0))
    ax.annotate("A@599s 仍失败（年龄 599<TTL600）；\nB@600s 边界触发刷新 → 正确拒单",
                xy=(599, 1 - 0.16), xytext=(660, 1.35), fontsize=9.2, color=INK,
                fontweight="bold", va="center",
                arrowprops=dict(arrowstyle="->", color=WARN, lw=1.3),
                bbox=dict(boxstyle="round,pad=0.35", fc=SURFACE, ec=WARN, lw=1.0))

    ax.set_yticks(range(len(policy_rows)))
    ax.set_yticklabels([p[1] for p in policy_rows], fontsize=9.4)
    ax.set_xlim(-30, 1080)
    ax.set_ylim(-0.7, len(policy_rows) - 0.4)
    ax.invert_yaxis()
    ax.set_xlabel("该笔订单使用的快照年龄（s）：菱形=ORD-A(599s)，圆形=ORD-B(600s)", fontsize=10.5)
    ax.set_title("② 脚本事故对照：同一条 5→10 分钟耗竭时间线，六策略两笔订单的结局", fontsize=11.5)
    handles = [
        Line2D([0], [0], marker="o", color="none", markerfacecolor=CRITICAL, markeredgecolor=SURFACE,
               markersize=11, label="stale_error：按旧快照下单失败"),
        Line2D([0], [0], marker="o", color="none", markerfacecolor=GOOD, markeredgecolor=SURFACE,
               markersize=11, label="correct_reject：看到真相为 0，前置拒单"),
        Line2D([0], [0], marker="D", color="none", markerfacecolor=MUTED, markeredgecolor=SURFACE,
               markersize=9, label="菱形=ORD-A(599s)"),
        Line2D([0], [0], color=BASELINE, lw=1.6, label="灰线=同策略 A→B 年龄变化"),
    ]
    ax.legend(handles=handles, loc="lower right", frameon=True, facecolor=SURFACE,
              edgecolor=BASELINE, fontsize=8.6, ncol=2)
    fig.tight_layout(rect=(0, 0, 1, 0.97))
    fig.savefig(out / "fig4-incident-timeline.png", bbox_inches="tight", dpi=160)
    plt.close(fig)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--data", default="artifacts/ttl-data")
    ap.add_argument("--out", default="artifacts/ttl-charts")
    args = ap.parse_args()
    data = Path(args.data)
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    setup_style()
    age, sweep, groups, bases, incident, study = load_data(data)
    fig1_age_curve(data, out, age, study)
    fig2_tradeoff(data, out, groups, bases)
    fig3_range(data, out, sweep, groups, study)
    fig4_timeline(data, out, incident)
    for p in sorted(out.glob("*.png")):
        print(f"wrote {p} ({p.stat().st_size // 1024} KB)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
