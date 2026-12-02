#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
stats.py — 读取 analysis/results 下 Go 实验台产出的 JSON，
计算：
  1) Exp1 疑问词占比 vs 排序主导度的相关（Pearson/Spearman，含去极值稳健性）；
  2) 四组问句类型 × 配置的误召条数（人工标注金标）与机器疑问归因比对、占比偏差；
  3) 六示例问句与全部 50 条问句的 M0→M2 降噪/误伤指标；
  4) 生成 results/tables.md、results/stats.json 与 results/figures/*.svg。
仅用标准库 + numpy/pandas（环境已装）；用 `python3 -I` 运行。
"""
import json
import math
from pathlib import Path

import numpy as np
import pandas as pd

ROOT = Path(__file__).resolve().parent.parent
DATA = ROOT / "analysis" / "data"
RES = ROOT / "analysis" / "results"
FIG = RES / "figures"
FIG.mkdir(parents=True, exist_ok=True)

C_M0 = "#2a78d6"   # categorical slot1 blue  —— 原始无停用
C_M1 = "#eb6834"   # slot2 orange            —— 旧虚词表
C_M2 = "#1baf7a"   # slot3 aqua              —— 200 词规则表
C_INK = "#0b0b0b"
C_INK2 = "#52514e"
C_MUT = "#898781"
C_GRID = "#e1e0d9"
C_SURF = "#fcfcfb"
C_BASE = "#c3c2b7"

STORY_CONFIGS = ["M0-raw", "M1-legacy-seg", "M2-rules-seg"]
CONFIG_LABEL = {
    "M0-raw": "M0 无停用词",
    "M1-legacy-seg": "M1 旧虚词表(54)",
    "M2-rules-seg": "M2 规则词表(200)",
    "M1-legacy-termfilter": "M1t 旧表·词项过滤",
    "M2-rules-termfilter": "M2t 全表·词项过滤",
}
GROUPS = ["G1", "G2", "G3", "G4"]
GROUP_NAME = {
    "G1": "G1 方式方法型（怎么/如何）",
    "G2": "G2 原因内容型（为什么/什么/哪/谁）",
    "G3": "G3 数量时间型（多少/多久/几）",
    "G4": "G4 语气反复问型（吗/呢/是不是/能不能）",
}
GROUP_RULE = {"G1": "R1", "G2": "R2+R3/R4", "G3": "R5", "G4": "R6+R7"}

runs = json.loads((RES / "runs.json").read_text(encoding="utf-8"))
exp1 = json.loads((RES / "exp1.json").read_text(encoding="utf-8"))["variants"]
rules = json.loads((DATA / "stopwords_rules.json").read_text(encoding="utf-8"))
queries = runs["queries"]
QBY = {q["id"]: q for q in queries}


def pearson(xs, ys):
    n = len(xs)
    if n < 3:
        return None
    r = np.corrcoef(np.asarray(xs, float), np.asarray(ys, float))[0, 1]
    return None if math.isnan(r) else float(r)


def _avg_ranks(v):
    v = np.asarray(v, float)
    order = np.argsort(v, kind="mergesort")
    ranks = np.empty(len(v))
    i = 0
    while i < len(v):
        j = i + 1
        while j < len(v) and v[order[j]] == v[order[i]]:
            j += 1
        avg = (i + 1 + j) / 2.0  # 1 基平均名次
        ranks[order[i:j]] = avg
        i = j
    return ranks


def spearman(xs, ys):
    if len(xs) < 3:
        return None
    rx, ry = _avg_ranks(xs), _avg_ranks(ys)
    if rx.std() == 0 or ry.std() == 0:
        return None
    return float(np.corrcoef(rx, ry)[0, 1])


# ---------- 1. Exp1 相关性 ----------
exp_rows = []
for v in exp1:
    exp_rows.append({
        "id": v["id"], "family": v["family"], "text": v["text"],
        "qw": v["q_word_ratio"], "qm": v["q_morph_ratio"],
        "qshare": v["qshare_agg10"], "ovQ": v["overlap_q_only_at10"],
        "ovC": v["overlap_content_only_at10"],
        "rho": v["spearman_full_qonly"],
        "grFull": v["gold_rank_full"], "grQ": v["gold_rank_qonly"], "grC": v["gold_rank_contentonly"],
    })
edf = pd.DataFrame(exp_rows)

corr = {}
for xcol, xname in [("qw", "疑问词占比(词级)"), ("qm", "疑问语素占比(字级)")]:
    for ycol, yname in [("qshare", "top10疑问得分占比"), ("ovQ", "与纯疑问排序top10重叠"), ("ovC", "与纯内容排序top10重叠")]:
        sub = edf.dropna(subset=[ycol])
        corr[f"{xcol}__{ycol}"] = {
            "x": xname, "y": yname, "n": int(len(sub)),
            "pearson": pearson(sub[xcol], sub[ycol]),
            "spearman": spearman(sub[xcol], sub[ycol]),
        }
rho_sub = edf.dropna(subset=["rho"])
corr["qw__rho"] = {"x": "疑问词占比(词级)", "y": "全分 vs 纯疑问分 Spearman", "n": int(len(rho_sub)),
                   "pearson": pearson(rho_sub["qw"], rho_sub["rho"]),
                   "spearman": spearman(rho_sub["qw"], rho_sub["rho"])}
# 去极值 X15（纯「怎么」，x=1）稳健性
edf_no15 = edf[edf["id"] != "X15"]
corr_robust = {}
for ycol in ["qshare", "ovQ"]:
    sub = edf_no15
    corr_robust[ycol] = {"pearson_qw": pearson(sub["qw"], sub[ycol]),
                         "spearman_qw": spearman(sub["qw"], sub[ycol])}
# L 族：固定「智能看板」内容锚点、单调叠加疑问成分的控制梯度
ldf = edf[edf["family"].str.startswith("L")].sort_values("qw")
corr_ladder = {
    "n": int(len(ldf)),
    "pearson_qw_qshare": pearson(ldf["qw"], ldf["qshare"]),
    "spearman_qw_qshare": spearman(ldf["qw"], ldf["qshare"]),
    "pearson_qw_ovQ": pearson(ldf["qw"], ldf["ovQ"]),
    "series": [{"id": r["id"], "qw": round(r["qw"], 3), "qshare": round(r["qshare"], 3),
                "ovQ": round(r["ovQ"], 3)} for _, r in ldf.iterrows()],
}

# ---------- 2. 四组 × 配置 汇总 ----------
def group_aggregate(g, cfg):
    qs = [q for q in queries if q["id"].startswith(g + "-")]
    slots = sum(q["configs"][cfg]["returned10"] for q in qs)
    f10 = sum(q["configs"][cfg]["false10"] for q in qs)
    f3 = sum(q["configs"][cfg]["false3"] for q in qs)
    fq = sum(q["configs"][cfg]["fq10"] for q in qs)
    qnoise_score = 0.0
    for q in qs:
        r = q["configs"][cfg]
        for h in r["hits"]:
            if not h["relevant"]:
                qnoise_score += h["score"] * h["qshare_morph"]
    mrr = float(np.mean([q["configs"][cfg]["mrr10"] for q in qs]))
    rec = float(np.mean([q["configs"][cfg]["recall10"] for q in qs]))
    qratio = float(np.mean([q["q_word_ratio"] for q in qs]))
    return {
        "group": g, "n_q": len(qs), "slots10": slots,
        "false10_human": f10, "false_rate10": f10 / slots if slots else 0,
        "false3_human": f3, "false_rate3": f3 / (3 * len(qs)),
        "fq10_machine": fq,
        "fq_rate": fq / slots if slots else 0,
        "qnoise_score": qnoise_score,
        "mrr": mrr, "recall10": rec, "q_word_ratio_mean": qratio,
        "delta_annot_pp": 100 * abs(fq - f10) / slots if slots else 0,
        "delta_q_fq_pp": 100 * abs(qratio - (fq / slots if slots else 0)),
        "delta_q_vs_noise_pp": 100 * abs(qratio - (f10 / slots if slots else 0)),
    }

group_tables = {}
for cfg in STORY_CONFIGS + ["M1-legacy-termfilter", "M2-rules-termfilter"]:
    group_tables[cfg] = [group_aggregate(g, cfg) for g in GROUPS]

# 50 条全量（E1-6 + G1-40 + P1-4）配置总览
def overall(cfg, ids=None):
    qs = queries if ids is None else [QBY[i] for i in ids]
    slots = sum(q["configs"][cfg]["returned10"] for q in qs)
    f10 = sum(q["configs"][cfg]["false10"] for q in qs)
    f3 = sum(q["configs"][cfg]["false3"] for q in qs)
    fq = sum(q["configs"][cfg]["fq10"] for q in qs)
    mrr = float(np.mean([q["configs"][cfg]["mrr10"] for q in qs]))
    rec = float(np.mean([q["configs"][cfg]["recall10"] for q in qs]))
    zero = sum(1 for q in qs if q["configs"][cfg]["returned10"] == 0)
    return {"n": len(qs), "slots10": slots, "false10": f10, "false_rate10": f10 / slots,
            "false3": f3, "mrr": mrr, "recall10": rec, "fq10": fq, "empty_results": zero}

ALL_IDS = [q["id"] for q in queries]
EX_IDS = [f"E{i}" for i in range(1, 7)]
overall_all = {cfg: overall(cfg) for cfg in STORY_CONFIGS + ["M1-legacy-termfilter", "M2-rules-termfilter"]}
overall_ex = {cfg: overall(cfg, EX_IDS) for cfg in STORY_CONFIGS}

# ---------- 3. M0→M2 误伤/改善逐条 ----------
tradeoff = []
for q in queries:
    m0, m2 = q["configs"]["M0-raw"], q["configs"]["M2-rules-seg"]
    g0, g2 = m0["gold_rank"], m2["gold_rank"]
    g0d = 11 if g0 >= 999 else g0
    g2d = 11 if g2 >= 999 else g2
    gbs0, gbs2 = m0["gold_best_score"], m2["gold_best_score"]
    erosion = (1 - gbs2 / gbs0) if gbs0 > 1e-9 else (0.0 if gbs2 <= 1e-9 else 1.0)
    injured = (m2["mrr10"] < m0["mrr10"] - 1e-9) or (g2d > g0d) or (m2["recall10"] < m0["recall10"] - 1e-9)
    helped = (m2["false10"] < m0["false10"]) and not injured
    tradeoff.append({
        "id": q["id"], "group": q["group"], "text": q["text"],
        "qword": q["q_word_ratio"],
        "false0": m0["false10"], "false2": m2["false10"],
        "mrr0": m0["mrr10"], "mrr2": m2["mrr10"],
        "rank0": g0, "rank2": g2,
        "gbs0": gbs0, "gbs2": gbs2, "score_erosion": erosion,
        "injured": injured, "helped": helped,
        "masked2": m2.get("masked", ""),
    })
injured_rows = [t for t in tradeoff if t["injured"] or t["score_erosion"] > 0.25]
helped_n = sum(1 for t in tradeoff if t["false2"] < t["false0"])
injured_n = sum(1 for t in tradeoff if t["injured"])
erosion_rows = sorted([t for t in tradeoff if t["score_erosion"] > 0.05],
                      key=lambda t: -t["score_erosion"])

# ---------- 4. 输出 stats.json ----------
stats = {"corr": corr, "corr_robust_noX15": corr_robust, "corr_ladder_L": corr_ladder,
         "group_tables": group_tables, "overall_all": overall_all,
         "overall_examples": overall_ex,
         "tradeoff": tradeoff, "injured_n": injured_n, "helped_n": helped_n}
(RES / "stats.json").write_text(json.dumps(stats, ensure_ascii=False, indent=2), encoding="utf-8")

# ---------- 5. tables.md ----------
def md_table(headers, rows):
    out = ["| " + " | ".join(headers) + " |",
           "|" + "|".join(["---"] * len(headers)) + "|"]
    for r in rows:
        out.append("| " + " | ".join(str(x) for x in r) + " |")
    return "\n".join(out)

md = []
md.append("# 实验结果表（由 analysis/stats.py 自动生成）\n")
md.append("## 5.1 Exp1 疑问词占比 × 排序主导度 相关性（16 个梯度变体）\n")
md.append(md_table(
    ["自变量 x", "因变量 y", "n", "Pearson r", "Spearman ρ"],
    [[c["x"], c["y"], c["n"],
      f"{c['pearson']:.3f}" if c["pearson"] is not None else "—",
      f"{c['spearman']:.3f}" if c["spearman"] is not None else "—"]
     for c in corr.values()]))
md.append("\n去掉极端点 X15（纯疑问词「怎么」，占比=1.0）后的稳健性：\n")
md.append(md_table(
    ["因变量", "Pearson r(x=疑问词占比)", "Spearman ρ"],
    [[y, f"{v['pearson_qw']:.3f}", f"{v['spearman_qw']:.3f}"] for y, v in corr_robust.items()]))
md.append(f"\nL 族控制梯度（固定内容锚点「智能看板」，仅递增疑问成分，n={corr_ladder['n']}）："
          f"疑问词占比 vs 疑问得分占比 Pearson r={corr_ladder['pearson_qw_qshare']:.3f}、"
          f"Spearman ρ={corr_ladder['spearman_qw_qshare']:.3f}；vs 纯疑问排序重叠 r={corr_ladder['pearson_qw_ovQ']:.3f}。\n")
md.append(md_table(["变体", "疑问词占比", "疑问得分占比", "与纯疑问排序top10重叠"],
                   [[s["id"], f"{s['qw']:.2f}", f"{s['qshare']:.2f}", f"{s['ovQ']:.2f}"]
                    for s in corr_ladder["series"]]))

md.append("\n## 5.2 四组问句类型 × 配置：误召条数（人工金标比对，K=10，每组 10 条=100 槽位）\n")
for cfg in STORY_CONFIGS:
    rows = []
    for g in group_tables[cfg]:
        rows.append([g["group"], GROUP_NAME[g["group"]].split("（")[0], GROUP_RULE[g["group"]],
                     g["false10_human"], f"{g['false_rate10']*100:.0f}%",
                     g["false3_human"], f"{g['mrr']:.2f}", f"{g['recall10']:.2f}",
                     g["fq10_machine"], f"{g['delta_annot_pp']:.1f}pp",
                     f"{g['q_word_ratio_mean']:.2f}", f"{g['delta_q_fq_pp']:.1f}pp",
                     f"{g['delta_q_vs_noise_pp']:.1f}pp"])
    tot_f = sum(g["false10_human"] for g in group_tables[cfg])
    tot_f3 = sum(g["false3_human"] for g in group_tables[cfg])
    md.append(f"### {CONFIG_LABEL[cfg]}\n")
    md.append(md_table(
        ["组", "类型", "对应规则", "人工误召@10(条)", "误召率", "人工误召@3(条)",
         "平均MRR", "Recall@10", "机器疑问归因(条)", "标注偏差δ_anno", "组内疑问词占比",
         "占比偏差δ_qFq", "占比偏差δ_qFh"],
        rows + [["合计", "—", "—", tot_f, f"{tot_f/400*100:.0f}%", tot_f3, "—", "—",
                 sum(g["fq10_machine"] for g in group_tables[cfg]), "—", "—", "—", "—"]]))
    md.append("")

md.append("## 5.3 五种配置全量 50 条问句总览（6 示例 + 40 评测 + 4 探针）\n")
md.append(md_table(
    ["配置", "召回槽位", "人工误召@10", "误召率", "误召@3", "平均MRR", "Recall@10", "机器归因误召", "空结果问句"],
    [[CONFIG_LABEL[c], o["slots10"], o["false10"], f"{o['false_rate10']*100:.1f}%",
      o["false3"], f"{o['mrr']:.3f}", f"{o['recall10']:.3f}", o["fq10"], o["empty_results"]]
     for c, o in overall_all.items()]))

md.append("\n## 5.4 六种示例问句：M0 vs M1 vs M2\n")
rows = []
for i in range(1, 7):
    q = QBY[f"E{i}"]
    r0, r1, r2 = q["configs"]["M0-raw"], q["configs"]["M1-legacy-seg"], q["configs"]["M2-rules-seg"]
    rows.append([q["id"], q["text"], q["group"], f"{q['q_word_ratio']:.2f}",
                 f"{r0['false10']}/{r0['mrr10']:.2f}/#{r0['gold_rank'] if r0['gold_rank']<999 else '>10'}",
                 f"{r1['false10']}/{r1['mrr10']:.2f}/#{r1['gold_rank'] if r1['gold_rank']<999 else '>10'}",
                 f"{r2['false10']}/{r2['mrr10']:.2f}/#{r2['gold_rank'] if r2['gold_rank']<999 else '>10'}",
                 r2.get("masked", "")])
md.append(md_table(["ID", "示例问句", "组", "疑问占比", "M0 误召/MRR/金排", "M1 同", "M2 同", "M2 裁剪后"], rows))

md.append("\n## 5.5 误伤与锚点：M0→M2 金标文档得分侵蚀（score_erosion>5%）或排名退化\n")
rows = []
for t in erosion_rows:
    flag = "★排名/MRR退化" if t["injured"] else "得分侵蚀"
    rows.append([t["id"], t["group"], t["text"][:22], f"{t['qword']:.2f}",
                 t["false0"], t["false2"], f"{t['mrr0']:.2f}→{t['mrr2']:.2f}",
                 f"#{t['rank0'] if t['rank0']<999 else '>10'}→#{t['rank2'] if t['rank2']<999 else '>10'}",
                 f"{t['gbs0']:.2f}→{t['gbs2']:.2f}", f"{t['score_erosion']*100:.0f}%", flag])
md.append(md_table(["ID", "组", "问句", "疑问占比", "误召0→2", "误召2", "MRR", "金文档排名", "金文档最佳BM25", "得分侵蚀", "判定"], rows))
md.append(f"\n全量 50 条中：M2 使误召下降的问句 **{helped_n}** 条；出现 MRR/排名/Recall 退化的 **{injured_n}** 条。\n")

(RES / "tables.md").write_text("\n".join(md), encoding="utf-8")
print("\n".join(md[:0]))  # noop
print("=== 相关性 ===")
for k, v in corr.items():
    print(f"{k:16s} n={v['n']:2d} pearson={v['pearson'] if v['pearson'] is None else round(v['pearson'],3)} spearman={v['spearman'] if v['spearman'] is None else round(v['spearman'],3)}")
print("robust(no X15):", {k: (round(v['pearson_qw'],3), round(v['spearman_qw'],3)) for k, v in corr_robust.items()})
print("\n=== 四组 M0/M1/M2 误召@10 ===")
for cfg in STORY_CONFIGS:
    print(cfg, [(g["group"], g["false10_human"], f"fq={g['fq10_machine']}", f"dAnn={g['delta_annot_pp']:.1f}", f"dq={g['delta_q_vs_noise_pp']:.1f}", f"mrr={g['mrr']:.2f}") for g in group_tables[cfg]])
print("\n=== overall ===")
for c, o in overall_all.items():
    print(c, o)
print(f"\nhelped={helped_n} injured={injured_n}")
print("erosion rows:", [(t["id"], round(t["score_erosion"],2), t["injured"]) for t in erosion_rows[:12]])

# ---------- 6. SVG 图 ----------
def svg_header(w, h, title):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" viewBox="0 0 {w} {h}" '
            f'font-family="system-ui,-apple-system,\'Segoe UI\',sans-serif">\n'
            f'<rect width="{w}" height="{h}" fill="{C_SURF}"/>\n'
            f'<text x="{w/2}" y="28" text-anchor="middle" font-size="17" font-weight="700" fill="{C_INK}">{title}</text>\n')

def save_svg(name, svg):
    (FIG / name).write_text(svg + "</svg>\n", encoding="utf-8")
    print("wrote", FIG / name)

# fig1: 单面板散点 + 回归（x=疑问词占比, y=top10 疑问得分占比）
W, H = 820, 520
svg = svg_header(W, H, "图1 疑问词占比越高，疑问项对排序得分的主导越强（24 个控制变体，真实 BM25）")
x0, y0, pw, ph = 90, 80, 600, 320
ymin, ymax = 0.0, 1.0
for t in np.linspace(0, 1, 6):
    yy = y0 + ph - t * ph
    svg += f'<line x1="{x0}" y1="{yy:.1f}" x2="{x0+pw}" y2="{yy:.1f}" stroke="{C_GRID}"/>\n'
    svg += f'<text x="{x0-10}" y="{yy+4:.1f}" text-anchor="end" font-size="11" fill="{C_MUT}">{t:.1f}</text>\n'
for t in [0, .25, .5, .75, 1.0]:
    xx = x0 + t * pw
    svg += f'<line x1="{xx:.1f}" y1="{y0}" x2="{xx:.1f}" y2="{y0+ph}" stroke="{C_GRID}"/>\n'
    svg += f'<text x="{xx:.1f}" y="{y0+ph+18}" text-anchor="middle" font-size="11" fill="{C_MUT}">{t:.2f}</text>\n'
svg += f'<line x1="{x0}" y1="{y0+ph}" x2="{x0+pw}" y2="{y0+ph}" stroke="{C_BASE}" stroke-width="1.5"/>\n'
svg += f'<line x1="{x0}" y1="{y0}" x2="{x0}" y2="{y0+ph}" stroke="{C_BASE}" stroke-width="1.5"/>\n'
svg += f'<text x="{x0+pw/2}" y="{y0+ph+42}" text-anchor="middle" font-size="13" fill="{C_INK2}">疑问词在问句中的字数占比（词级最长匹配）</text>\n'
svg += f'<text x="26" y="{y0+ph/2}" font-size="13" fill="{C_INK2}" transform="rotate(-90 26 {y0+ph/2})" text-anchor="middle">top10 命中块中疑问项 BM25 得分占比</text>\n'
xs = edf["qw"].values; ys = edf["qshare"].values
k_, b_ = np.polyfit(xs, ys, 1)
Xa, Ya = x0, y0 + ph - min(max(b_, 0), 1) * ph
Xb, Yb = x0 + pw, y0 + ph - min(max(k_ + b_, 0), 1) * ph
svg += f'<line x1="{Xa:.1f}" y1="{Ya:.1f}" x2="{Xb:.1f}" y2="{Yb:.1f}" stroke="{C_INK}" stroke-width="2" stroke-dasharray="7 5" opacity="0.8"/>\n'
r_all = pearson(xs, ys)
r_L = corr_ladder["pearson_qw_qshare"]
svg += (f'<rect x="{x0+14}" y="{y0+12}" width="250" height="52" rx="6" fill="{C_SURF}" stroke="{C_GRID}"/>\n'
        f'<text x="{x0+26}" y="{y0+33}" font-size="12.5" font-weight="700" fill="{C_INK}">全变体 Pearson r={r_all:.2f}（n=24）</text>\n'
        f'<text x="{x0+26}" y="{y0+53}" font-size="12" fill="{C_INK2}">L 控制梯度内 r={r_L:.2f}（n=8，单调叠加）</text>\n')
fam_color = {"A": C_M0, "B": C_M1, "L": C_M2}
label_offset = {"X15": (-12, -12, "end"), "L7": (10, 20, "start"),
                "L0": (10, -10, "start"), "X13": (10, -10, "start")}
for _, row in edf.iterrows():
    cx = x0 + row["qw"] * pw
    cy = y0 + ph - row["qshare"] * ph
    key = row["family"][0]
    color = fam_color.get(key, C_MUT)
    rad = 7 if row["id"] in ("X15", "L7") else 5
    svg += (f'<circle cx="{cx:.1f}" cy="{cy:.1f}" r="{rad}" fill="{color}" stroke="{C_SURF}" stroke-width="2">'
            f'<title>{row["id"]} [{row["family"]}] {row["text"]}｜占比 {row["qw"]:.2f}｜疑问得分占比 {row["qshare"]:.2f}</title></circle>\n')
    if row["id"] in label_offset:
        dx, dy, anchor = label_offset[row["id"]]
        svg += f'<text x="{cx+dx:.1f}" y="{cy+dy:.1f}" text-anchor="{anchor}" font-size="11.5" font-weight="700" fill="{C_INK2}">{row["id"]}</text>\n'
# 图例（底部横排）
legend_items = [("A", "A 族 · 导出报表意图", C_M0, "circle"),
                ("B", "B 族 · 看板变体", C_M1, "circle"),
                ("L", "L 族 · 看板疑问梯度", C_M2, "circle"),
                ("fit", "虚线 · 线性拟合", C_INK, "line")]
lx_positions = [60, 250, 420, 620]
for (key, lab, col, kind), lx in zip(legend_items, lx_positions):
    ly = 486
    if kind == "circle":
        svg += f'<circle cx="{lx}" cy="{ly}" r="6" fill="{col}"/>'
        svg += f'<text x="{lx+14}" y="{ly+4}" font-size="12" fill="{C_INK2}">{lab}</text>\n'
    else:
        svg += f'<line x1="{lx-6}" y1="{ly}" x2="{lx+16}" y2="{ly}" stroke="{col}" stroke-width="2" stroke-dasharray="6 4"/>'
        svg += f'<text x="{lx+24}" y="{ly+4}" font-size="12" fill="{C_INK2}">{lab}</text>\n'
save_svg("fig1_correlation.svg", svg)

# fig2: 四组分组柱状（false10，三配置）
W, H = 860, 440
svg = svg_header(W, H, "图2 四组问句类型的人工标注误召条数（K=10，每组 10 条问句 / 100 槽位）")
x0, y0, pw, ph = 80, 70, 720, 300
ymax = 100
for t in range(0, 101, 20):
    yy = y0 + ph - t / ymax * ph
    svg += f'<line x1="{x0}" y1="{yy:.1f}" x2="{x0+pw}" y2="{yy:.1f}" stroke="{C_GRID}"/>\n'
    svg += f'<text x="{x0-10}" y="{yy+4:.1f}" text-anchor="end" font-size="11" fill="{C_MUT}">{t}</text>\n'
svg += f'<line x1="{x0}" y1="{y0+ph}" x2="{x0+pw}" y2="{y0+ph}" stroke="{C_BASE}" stroke-width="1.5"/>\n'
svg += f'<text x="24" y="{y0+ph/2}" font-size="12" fill="{C_INK2}" transform="rotate(-90 24 {y0+ph/2})" text-anchor="middle">误召条数（人工金标）</text>\n'
group_w = pw / 4
bar_w = 34
for gi, g in enumerate(GROUPS):
    gx = x0 + gi * group_w + group_w / 2
    vals = [group_tables[c][gi]["false10_human"] for c in STORY_CONFIGS]
    for bi, (c, v, col) in enumerate(zip(STORY_CONFIGS, vals, [C_M0, C_M1, C_M2])):
        bx = gx + (bi - 1) * (bar_w + 6) - bar_w / 2
        bh = v / ymax * ph
        by = y0 + ph - bh
        svg += (f'<rect x="{bx:.1f}" y="{by:.1f}" width="{bar_w}" height="{bh:.1f}" rx="3" fill="{col}">'
                f'<title>{GROUP_NAME[g]}｜{CONFIG_LABEL[c]}｜人工误召 {v} 条</title></rect>\n')
        svg += f'<text x="{bx+bar_w/2:.1f}" y="{by-6:.1f}" text-anchor="middle" font-size="11.5" font-weight="700" fill="{C_INK}">{v}</text>\n'
    svg += f'<text x="{gx:.1f}" y="{y0+ph+22}" text-anchor="middle" font-size="13" font-weight="700" fill="{C_INK}">{g}</text>\n'
    svg += f'<text x="{gx:.1f}" y="{y0+ph+40}" text-anchor="middle" font-size="11" fill="{C_MUT}">{GROUP_RULE[g]}</text>\n'
# legend
lx = x0 + 40
for bi, (c, col) in enumerate(zip(STORY_CONFIGS, [C_M0, C_M1, C_M2])):
    lx2 = lx + bi * 250
    svg += f'<rect x="{lx2}" y="40" width="14" height="14" rx="3" fill="{col}"/>'
    svg += f'<text x="{lx2+20}" y="52" font-size="12.5" fill="{C_INK2}">{CONFIG_LABEL[c]}</text>\n'
save_svg("fig2_group_false.svg", svg)

# fig3: 六示例 dumbbell M0 vs M2 false10
W, H = 880, 420
svg = svg_header(W, H, "图3 六种示例问句：扩充规则词表前后误召条数（K=10）")
x0, y0, pw, ph = 180, 70, 590, 280
xmax = 10
for t in range(0, 11, 2):
    xx = x0 + t / xmax * pw
    svg += f'<line x1="{xx:.1f}" y1="{y0}" x2="{xx:.1f}" y2="{y0+ph}" stroke="{C_GRID}"/>\n'
    svg += f'<text x="{xx:.1f}" y="{y0+ph+18}" text-anchor="middle" font-size="11" fill="{C_MUT}">{t}</text>\n'
svg += f'<line x1="{x0}" y1="{y0+ph}" x2="{x0+pw}" y2="{y0+ph}" stroke="{C_BASE}" stroke-width="1.5"/>\n'
labels = {"E1": "E1 这个功能怎么用啊", "E2": "E2 如何导出月度报表", "E3": "E3 为什么返回 429",
          "E4": "E4 什么是幂等键", "E5": "E5 限流多久恢复", "E6": "E6 验证码换验证方式"}
row_h = ph / 6
for i, eid in enumerate(EX_IDS):
    q = QBY[eid]
    r0 = q["configs"]["M0-raw"]; r2 = q["configs"]["M2-rules-seg"]
    ry = y0 + i * row_h + row_h / 2
    x0v = x0 + r0["false10"] / xmax * pw
    x2v = x0 + r2["false10"] / xmax * pw
    svg += f'<text x="{x0-14}" y="{ry+4}" text-anchor="end" font-size="12" fill="{C_INK}">{labels[eid]}</text>\n'
    svg += f'<line x1="{x0v:.1f}" y1="{ry}" x2="{x2v:.1f}" y2="{ry}" stroke="{C_BASE}" stroke-width="2.5"/>\n'
    svg += f'<circle cx="{x0v:.1f}" cy="{ry}" r="7" fill="{C_M0}" stroke="{C_SURF}" stroke-width="2"><title>{eid} M0 误召 {r0["false10"]}，MRR {r0["mrr10"]:.2f}，金排 {r0["gold_rank"]}</title></circle>\n'
    svg += f'<circle cx="{x2v:.1f}" cy="{ry}" r="7" fill="{C_M2}" stroke="{C_SURF}" stroke-width="2"><title>{eid} M2 误召 {r2["false10"]}，MRR {r2["mrr10"]:.2f}，金排 {r2["gold_rank"]}</title></circle>\n'
    svg += f'<text x="{x0v-12:.1f}" y="{ry-10}" text-anchor="middle" font-size="11" font-weight="700" fill="{C_M0}">{r0["false10"]}</text>\n'
    svg += f'<text x="{x2v+12:.1f}" y="{ry-10}" text-anchor="middle" font-size="11" font-weight="700" fill="{C_M2}">{r2["false10"]}</text>\n'
lx = x0 + 60
svg += f'<circle cx="{lx}" cy="42" r="7" fill="{C_M0}"/><text x="{lx+12}" y="46" font-size="12.5" fill="{C_INK2}">M0 无停用词</text>\n'
svg += f'<circle cx="{lx+170}" cy="42" r="7" fill="{C_M2}"/><text x="{lx+182}" y="46" font-size="12.5" fill="{C_INK2}">M2 200 词规则表</text>\n'
save_svg("fig3_examples_dumbbell.svg", svg)

print("stats.py done")
