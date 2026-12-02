#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
生成报告配图（纯标准库手写 SVG，带 <title> 悬停提示与直接标签）：
  fig1_complexity_dose.svg  复杂度阶梯：否定结构对旧文档的增量打分(单调) + 排名扰动
  fig2_ranking_fix.svg      规则处理前后 Top10 旧版文档数（OldApi@10）
  fig3_falsekill_audit.svg  四组误召次数（全语料）+ 人工抽检占比偏差
数据全部来自 artifacts/negation 下已运行的结果文件。
"""
import csv
import json
import xml.etree.ElementTree as ET
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
OUT = ROOT / "artifacts" / "negation"
FIG = OUT / "figures"
FIG.mkdir(exist_ok=True)

INK = "#0b0b0b"
INK2 = "#52514e"
MUTED = "#898781"
GRID = "#e1e0d9"
BASE = "#c3c2b7"
BLUE = "#2a78d6"
BLUE_RAMP = ["#86b6ef", "#5598e7", "#2a78d6", "#1c5cab"]
ORANGE = "#eb6834"
ORANGE_D = "#d95926"
SURFACE = "#fcfcfb"
FONT = "system-ui, -apple-system, 'Segoe UI', 'Noto Sans CJK SC', sans-serif"


def read_csv(name):
    with (OUT / name).open(encoding="utf-8", newline="") as f:
        return list(csv.DictReader(f))


def esc(s):
    return str(s).replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")


class SVG:
    def __init__(self, w, h, title):
        self.w, self.h = w, h
        self.parts = [
            f'<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" '
            f'viewBox="0 0 {w} {h}" font-family="{FONT}" role="img" '
            f'aria-label="{esc(title)}">',
            f'<rect width="{w}" height="{h}" fill="{SURFACE}"/>',
            f'<title>{esc(title)}</title>']

    def text(self, x, y, s, size=13, fill=INK, anchor="start", weight="400",
             italic=False, title=None):
        style = ' font-style="italic"' if italic else ""
        t = (f'<text x="{x}" y="{y}" font-size="{size}" fill="{fill}" '
             f'text-anchor="{anchor}" font-weight="{weight}"{style}>{esc(s)}</text>')
        if title:
            t = f'<title>{esc(title)}</title>' + t
        self.parts.append(t)

    def line(self, x1, y1, x2, y2, stroke=GRID, w=1, dash=None):
        d = f' stroke-dasharray="{dash}"' if dash else ""
        self.parts.append(f'<line x1="{x1}" y1="{y1}" x2="{x2}" y2="{y2}" '
                          f'stroke="{stroke}" stroke-width="{w}"{d}/>')

    def rect(self, x, y, w, h, fill, rx=3, title=None, stroke=None):
        st = f' stroke="{stroke}" stroke-width="1"' if stroke else ""
        t = f'<rect x="{x:.1f}" y="{y:.1f}" width="{w:.1f}" height="{h:.1f}" ' \
            f'rx="{rx}" fill="{fill}"{st}>'
        if title:
            t += f'<title>{esc(title)}</title>'
        t += "</rect>"
        self.parts.append(t)

    def circle(self, x, y, r, fill, stroke="#ffffff", sw=2, title=None):
        t = f'<circle cx="{x}" cy="{y}" r="{r}" fill="{fill}" stroke="{stroke}" ' \
            f'stroke-width="{sw}">'
        if title:
            t += f'<title>{esc(title)}</title>'
        t += "</circle>"
        self.parts.append(t)

    def path(self, d, stroke, w=2.5, fill="none"):
        self.parts.append(f'<path d="{d}" fill="{fill}" stroke="{stroke}" '
                          f'stroke-width="{w}" stroke-linejoin="round" '
                          f'stroke-linecap="round"/>')

    def save(self, name):
        self.parts.append("</svg>")
        p = FIG / name
        p.write_text("\n".join(self.parts), encoding="utf-8")
        ET.parse(p)  # well-formed check
        return p


def h_grid(svg, x0, x1, y0, y1, ticks, vmax, fmt=lambda v: str(int(v))):
    """y 轴：y0=顶部(值=vmax)，y1=基线(值=0)。"""
    for v in ticks:
        y = y1 - v / vmax * (y1 - y0)
        svg.line(x0, y, x1, y, stroke=GRID, w=1)
        svg.text(x0 - 8, y + 4, fmt(v), size=11, fill=MUTED, anchor="end")
    svg.line(x0, y1, x1, y1, stroke=BASE, w=1.2)


# ---------------------------------------------------------------- Fig 1
def fig1(lad):
    s = SVG(980, 430, "否定结构复杂度阶梯的机制剂量与排名扰动")
    s.text(40, 34, "图1  否定结构复杂度↑：对旧版文档的加权剂量单调上升，排名扰动增强",
           size=17, weight="700")
    s.text(40, 58, "受控阶梯：固定正向控制句「新版接口文档」+ 四级否定后缀，每级 10 个刺激；数据为 100 篇语料上的真实 BM25 运行",
           size=12, fill=INK2)

    # Panel A: added_old bars
    ax0, ax1, ay0, ay1 = 70, 470, 110, 330
    vals = [float(r["added_old_mean"]) for r in lad]
    h_grid(s, ax0, ax1, ay0, ay1, [0, 300, 600, 900, 1200], 1300)
    slot = (ax1 - ax0) / 4
    bw = 58
    for i, (v, lab) in enumerate(zip(vals, ["L1 · N1", "L2 · N2", "L3 · N3", "L4 · N4"])):
        cx = ax0 + slot * (i + 0.5)
        h = v / 1300 * (ay1 - ay0)
        y = ay1 - h
        s.rect(cx - bw / 2, y, bw, h, BLUE_RAMP[i], rx=4,
               title=f"{lab}：否定结构给旧版文档的增量 BM25 得分均值 {v}（组内 10 刺激）")
        s.text(cx, y - 10, f"{v:.0f}", size=13, fill=INK, anchor="middle", weight="700")
        s.text(cx, ay1 + 22, lab, size=13, fill=INK, anchor="middle", weight="600")
    s.text((ax0 + ax1) / 2, 388, "A. 否定结构对 old_api 块的增量打分（addOld，分）",
           size=14, fill=INK, anchor="middle", weight="700")
    s.text((ax0 + ax1) / 2, 412, "组均值 Spearman(复杂度级, addOld) = 1.00；逐句对客观复杂度 Cobj ρ = 0.69",
           size=12, fill=INK2, anchor="middle", italic=True)

    # Panel B: rank spearman line (zoomed 0.5-0.8)
    bx0, bx1, by0, by1 = 560, 940, 110, 330
    rv = [float(r["rank_spearman_mean"]) for r in lad]
    lo, hi = 0.5, 0.8
    ticks = [0.5, 0.6, 0.7, 0.8]
    for v in ticks:
        y = by1 - (v - lo) / (hi - lo) * (by1 - by0)
        s.line(bx0, y, bx1, y, stroke=GRID, w=1)
        s.text(bx0 - 8, y + 4, f"{v:.1f}", size=11, fill=MUTED, anchor="end")
    s.line(bx0, by1, bx1, by1, stroke=BASE, w=1.2)
    pts = []
    slotb = (bx1 - bx0) / 4
    for i, v in enumerate(rv):
        cx = bx0 + slotb * (i + 0.5)
        y = by1 - (v - lo) / (hi - lo) * (by1 - by0)
        pts.append((cx, y))
        s.circle(cx, y, 6, ORANGE, title=f"L{i+1}：与正向控制句排名的 Spearman = {v:.3f}")
        s.text(cx, y - 14, f"{v:.2f}", size=12, fill=INK, anchor="middle", weight="700")
        s.text(cx, by1 + 22, f"L{i+1}", size=13, fill=INK, anchor="middle", weight="600")
    d = "M " + " L ".join(f"{x:.1f},{y:.1f}" for x, y in pts)
    s.path(d, ORANGE, w=2.8)
    s.text((bx0 + bx1) / 2, 388, "B. 与「无否定正向查询」排名的 Spearman 相关",
           size=14, fill=INK, anchor="middle", weight="700")
    s.text((bx0 + bx1) / 2, 412, "相关越低=否定结构造成的排名扰动越大；组级 ρ(C, 相关) = -0.80",
           size=12, fill=INK2, anchor="middle", italic=True)
    return s.save("fig1_complexity_dose.svg")


# ---------------------------------------------------------------- Fig 2
def fig2(exp2):
    s = SVG(900, 420, "规则化否定处理前后 Top10 旧版文档数")
    s.text(40, 36, "图2  识别否定并排除后，Top10 中的旧版接口文档数（OldApi@10，越少越好）",
           size=17, weight="700")
    s.text(40, 60, "同一 BM25 引擎：Python 移植与仓库 Go retrieve 打分最大误差 1.8e-15；文档分数为句子块 max-pool",
           size=12, fill=INK2)
    cats = ["N1\n(5查询)", "N2\n(5查询)", "N3\n(5查询)", "N4\n(5查询)", "Q0\n(原始抱怨句)"]
    naive = [float(r["OldApi_naive"]) for r in exp2 if r["group"] in ("N1", "N2", "N3", "N4", "Q0")]
    fix = [float(r["OldApi_rule_fix"]) for r in exp2 if r["group"] in ("N1", "N2", "N3", "N4", "Q0")]
    # exp2_group_summary rows order is N1..N4,Q0
    x0, x1, y0, y1 = 80, 860, 110, 320
    h_grid(s, x0, x1, y0, y1, [0, 1, 2, 3, 4, 5], 5)
    group_w = (x1 - x0) / 5
    bw = 34
    for i, cat in enumerate(cats):
        cx = x0 + group_w * (i + 0.5)
        for j, (v, color, name) in enumerate([(naive[i], "#52514e", "naive"),
                                                (fix[i], BLUE, "rule-aware")]):
            bx = cx + (j - 0.5) * (bw + 6) - bw / 2
            h = v / 5 * (y1 - y0)
            y = y1 - h
            s.rect(bx, y, bw, max(h, 2 if v > 0 else 0), color, rx=3,
                   title=f"{cat.replace(chr(10),' ')} · {name}：OldApi@10={v:.1f}")
            if v > 0:
                s.text(bx + bw / 2, y - 7, f"{v:.1f}", size=12, fill=INK,
                       anchor="middle", weight="700")
            else:
                s.text(bx + bw / 2, y1 - 6, "0", size=12, fill=BLUE,
                       anchor="middle", weight="700")
        for k, line in enumerate(cat.split("\n")):
            s.text(cx, y1 + 22 + k * 16, line, size=12.5, fill=INK,
                   anchor="middle", weight="600" if k == 0 else "400")
    # legend
    lx, ly = 600, 84
    s.rect(lx, ly - 12, 14, 14, "#52514e", rx=3)
    s.text(lx + 20, ly, "naive BM25（否定词当普通词）", size=12.5, fill=INK)
    s.rect(lx + 250, ly - 12, 14, 14, BLUE, rx=3)
    s.text(lx + 270, ly, "R1–R4 否定处理", size=12.5, fill=INK)
    s.text(40, 398, "21 查询整体：OldApi@10 3.76→0.43，nDCG@10 0.280→0.734；",
           size=12, fill=INK2)
    s.text(40, 416, "原始抱怨句 Q0 经查询改写后 OldApi@10 4→0、nDCG@10 0.232→0.861（Top10 含 9 篇新版文档）",
           size=12, fill=INK2)
    return s.save("fig2_ranking_fix.svg")


# ---------------------------------------------------------------- Fig 3
def fig3(rule_eval, audit):
    s = SVG(980, 430, "四组否定句式误召次数与人工抽检占比偏差")
    s.text(40, 34, "图3  四组否定句式的规则误召与人工抽检占比偏差", size=17, weight="700")
    s.text(40, 58, "左：全语料 1392 句上规则把金标非否定句判为 EXCLUDE 的次数；右：120 句人工抽检中 |规则否定占比−人工否定占比|",
           size=12, fill=INK2)
    groups = ["G1 / R1\n邻接直陈", "G2 / R2\n宽域祈使", "G3 / R3\n双重否定", "G4 / R4\n复句嵌套"]
    fp = [int(r["误召_误杀_FP"]) for r in rule_eval]
    dev = [float(x["rate_deviation_pp"]) for x in audit["strata"]]
    fp_man = [x["rule_FP_vs_manual_误召"] for x in audit["strata"]]

    # Panel A counts
    ax0, ax1, ay0, ay1 = 70, 470, 110, 320
    h_grid(s, ax0, ax1, ay0, ay1, [0, 3, 6, 9, 12], 14)
    slot = (ax1 - ax0) / 4
    bw = 60
    for i, v in enumerate(fp):
        cx = ax0 + slot * (i + 0.5)
        h = v / 14 * (ay1 - ay0)
        y = ay1 - h
        s.rect(cx - bw / 2, y, bw, h, ORANGE, rx=4,
               title=f"{groups[i].replace(chr(10),' ')}：全语料误召 {v} 次（主规则归因见报告）")
        s.text(cx, y - 10, str(v), size=15, fill=INK, anchor="middle", weight="700")
        for k, line in enumerate(groups[i].split("\n")):
            s.text(cx, ay1 + 22 + k * 16, line, size=12, fill=INK, anchor="middle",
                   weight="600" if k == 0 else "400")
        s.text(cx, ay1 + 56, f"抽检误召 {fp_man[i]}", size=11, fill=INK2, anchor="middle")
    s.text((ax0 + ax1) / 2, 92, "A. 全语料误召次数（FP）", size=14, fill=INK,
           anchor="middle", weight="700")

    # Panel B deviation pp
    bx0, bx1, by0, by1 = 560, 940, 110, 320
    h_grid(s, bx0, bx1, by0, by1, [0, 10, 20, 30, 40], 40,
           fmt=lambda v: f"{v:g}")
    slotb = (bx1 - bx0) / 4
    for i, v in enumerate(dev):
        cx = bx0 + slotb * (i + 0.5)
        h = v / 40 * (by1 - by0)
        y = by1 - h
        color = ORANGE_D if v >= 25 else ORANGE
        s.rect(cx - bw / 2, y, bw, h, color, rx=4,
               title=f"{groups[i].replace(chr(10),' ')}：人工抽检占比偏差 {v:.1f} 个百分点")
        s.text(cx, y - 10, f"{v:.1f}pp", size=14, fill=INK, anchor="middle", weight="700")
        for k, line in enumerate(groups[i].split("\n")):
            s.text(cx, by1 + 22 + k * 16, line, size=12, fill=INK, anchor="middle",
                   weight="600" if k == 0 else "400")
    s.text((bx0 + bx1) / 2, 92, "B. 人工抽检占比偏差（百分点）", size=14, fill=INK,
           anchor="middle", weight="700")
    s.text(40, 400, "G2/R2 误召最多且偏差最大：R2 把「不要关闭/删除/断开/暂停旧版组件」等迁移期保留指令误判为排除；",
           size=12, fill=INK2)
    s.text(40, 420, "G4/R4 为跨小句归属误判；G3 误差主要来自 R1 对未收录双重否定构式的跨规则误触发。",
           size=12, fill=INK2)
    return s.save("fig3_falsekill_audit.svg")


def main():
    lad = read_csv("exp1_ladder_summary.csv")
    exp2 = read_csv("exp2_group_summary.csv")
    rule_eval = read_csv("rule_group_eval.csv")
    audit = json.loads((OUT / "manual_audit_summary.json").read_text(encoding="utf-8"))
    p1 = fig1(lad)
    p2 = fig2(exp2)
    p3 = fig3(rule_eval, audit)
    print("written:", p1, p2, p3, sep="\n  ")


if __name__ == "__main__":
    main()
