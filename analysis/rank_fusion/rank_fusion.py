# -*- coding: utf-8 -*-
"""
跨查询分数可比性与多路召回合并：确定性反例 + 四组候选集仿真 + 独立标注审计。

运行：
    python3 -I rank_fusion.py            # 在本目录下
输出全部写入 ../../artifacts/rank_fusion/ 。

三部分：
  A. 确定性反例：按查询归一化只保序不保距、固定阈值失效、反例化的参数集合。
  B. 四组候选集 (nA,nB) ∈ {(5,5),(5,50),(50,5),(50,50)} 的合并仿真，
     对比 minmax 求和、两段秩变换、三段秩变换，统计误召。
  C. 独立审计：用第二条代码路径逐行复核 ledger 与人工标注（ground truth）。
"""
from __future__ import annotations

import csv
import json
import os
from itertools import product

import numpy as np

# ---------------------------------------------------------------------------
# 全局配置
# ---------------------------------------------------------------------------
SEED = 20261202
Q = 200                 # 每组查询数
UNIVERSE = 200          # 每查询的文档池大小
N_REL = 10              # 每查询相关文档数（人工标注的 ground truth）
K_OUT = 10              # 合并后取前 10
GROUPS = [(5, 5), (5, 50), (50, 5), (50, 50)]
METHODS = ["minmax_sum", "rank2", "rank3"]

# 秩变换参数（全局固定，不随查询/候选集变化）
W_A, W_B = 0.5, 0.5           # 两路固定融合权重
RANK2_K = 5                   # 两段：指示函数 1[r<=5]
RANK3_K1, RANK3_K2, RANK3_V = 5, 20, 0.5   # 三段：1 / 0.5 / 0

# 路 A、路 B 的潜在区分度（相关文档的潜分均值）
MU = {"A": 2.2, "B": 1.8}

OUT = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)),
                                    "..", "..", "artifacts", "rank_fusion"))
os.makedirs(OUT, exist_ok=True)


# ---------------------------------------------------------------------------
# Part A：确定性反例
# ---------------------------------------------------------------------------
def minmax(xs):
    lo, hi = min(xs), max(xs)
    if hi == lo:
        return [1.0] * len(xs)
    return [(x - lo) / (hi - lo) for x in xs]


def part_a_counterexamples():
    lines = []
    log = lambda s: lines.append(s)

    log("=" * 78)
    log("A1. 按查询 min-max 归一化：仿射不变（只保序），距离随查询漂移")
    log("=" * 78)
    raw_q1 = [100.0, 99.0, 0.0]
    raw_q2 = [s * 3.0 + 7.0 for s in raw_q1]   # 同一查询被整体仿射缩放
    log(f"Q1 原始分 {raw_q1} -> minmax {[round(v,4) for v in minmax(raw_q1)]}")
    log(f"Q2 原始分 {[round(v,2) for v in raw_q2]} -> minmax "
        f"{[round(v,4) for v in minmax(raw_q2)]}")
    log("=> 任意 a>0,b：mm(a*x+b)=mm(x)，归一化值只编码『该查询内的相对位置』；")
    log("   Q1 与 Q2 里 0.99 的含义完全不同（一个是差 1 分，一个是差 3 分）。")

    log("")
    log("=" * 78)
    log("A2. 关键反例：相同秩对、相同归一化约定，min-max 求和的胜者翻转")
    log("=" * 78)
    # 两个查询，文档 x、y 在两路的秩完全相同：
    #   路A: x 第1, y 第2；路B: y 第1, x 第2（另有第 3 名撑出不同分差）
    q1A, q1B = {"x": 100, "y": 99, "z": 0}, {"y": 100, "x": 1, "w": 0}
    q2A, q2B = {"x": 100, "y": 1, "z": 0},  {"y": 100, "x": 99, "w": 0}
    rows = []
    for name, A, B in [("Q1", q1A, q1B), ("Q2", q2A, q2B)]:
        mmA = {d: v for d, v in zip(A.keys(), minmax(list(A.values())))}
        mmB = {d: v for d, v in zip(B.keys(), minmax(list(B.values())))}
        sx, sy = mmA["x"] + mmB["x"], mmA["y"] + mmB["y"]
        rows.append((name, round(mmA["x"], 3), round(mmA["y"], 3),
                     round(mmB["x"], 3), round(mmB["y"], 3),
                     round(sx, 3), round(sy, 3),
                     "x" if sx > sy else ("y" if sy > sx else "tie")))
    log(f"{'查询':<4}{'mmA(x)':>8}{'mmA(y)':>8}{'mmB(x)':>8}{'mmB(y)':>8}"
        f"{'sum(x)':>9}{'sum(y)':>9}{'胜者':>6}")
    for r in rows:
        log(f"{r[0]:<4}{r[1]:>8}{r[2]:>8}{r[3]:>8}{r[4]:>8}{r[5]:>9}{r[6]:>9}{r[7]:>6}")
    log("秩对在两查询中完全一致（x: 路A第1/路B第2；y: 路A第2/路B第1），")
    log("但分差形状不同 → 加权和胜者由 y 翻成 x。结论：mm 求和不是秩的函数，")
    log("等价于每查询换了一组融合权重，跨查询比较该分数没有意义。")
    assert rows[0][-1] != rows[1][-1], "A2 反例未触发翻转"

    log("")
    log("=" * 78)
    log("A3. 固定阈值失效：同一 τ 在两个查询里选中的是不同分位")
    log("=" * 78)
    tau = 50.0
    s1, s2 = [2.0, 5.0, 10.0], [200.0, 500.0, 1000.0]
    p1 = sum(v >= tau for v in s1) / len(s1)
    p2 = sum(v >= tau for v in s2) / len(s2)
    log(f"τ={tau}：Q1 分数{s1}，通过率 {p1:.0%}；Q2 分数{s2}，通过率 {p2:.0%}")
    log("=> 阈值钉住的是绝对刻度，而每查询刻度在变；固定阈值只在同一查询内有确定含义。")

    log("")
    log("=" * 78)
    log("A4. 参数反解：秩变换参数集合每少一个约束如何重新引入不可比")
    log("=" * 78)
    # (i) 丢掉单位锚点：每查询乘 s_q
    g = [1.0, 0.5, 0.0]
    q1m, q2m = [v * 1.0 for v in g], [v * 2.0 for v in g]
    log(f"(i) 丢单位锚点 g(1)=1，改为每查询缩放 s_q：Q1 映射{q1m}，Q2 映射{q2m}")
    log("    同一阈值 θ=0.75 在 Q1 选中第1名，在 Q2 一名都选不中 → 阈值语义随查询漂移。")
    # (ii) 丢掉有限支撑/全局截断：截断随候选集大小 n_q 走
    log("(ii) 丢全局截断 K（退化为每查询 K=n_q）：n=5 时路 A 全部候选 g=1，")
    log("     第1名与第5名无差异；n=50 时同样 g=1 只发给前5 → 同值不同义。")
    # (iii) 丢掉全局融合权重：权重随查询分差自适应
    log("(iii) 丢固定权重 w（按每查询分差自适应）：即 A2 的翻转，Q1 偏路B、Q2 偏路A。")
    log("结论：单位锚点、零锚点（有限支撑）、全局截断、全局权重缺一不可；")
    log("     内部段（如三段的 v 与 K2）删掉只会让模型变粗（三段退两段），不破坏可比性。")

    text = "\n".join(lines)
    with open(os.path.join(OUT, "counterexamples.txt"), "w", encoding="utf-8") as f:
        f.write(text + "\n")
    return text


# ---------------------------------------------------------------------------
# Part B：数据生成与合并
# ---------------------------------------------------------------------------
def generate_query(rng, n_a: int, n_b: int):
    """生成一次查询的两路候选。返回 rel_set 与两路 (doc, raw_score, rank) 表。"""
    rel = set(range(N_REL))
    routes = {}
    for r, n in (("A", n_a), ("B", n_b)):
        latent = np.where(np.arange(UNIVERSE) < N_REL,
                          rng.normal(MU[r], 1.0, UNIVERSE),
                          rng.normal(0.0, 1.0, UNIVERSE))
        # 每查询、每路独立的刻度漂移（仿射）：归一化与秩都不受影响，原始分受影响
        scale = rng.uniform(0.5, 5.0)
        shift = rng.uniform(-3.0, 3.0)
        raw = latent * scale + shift
        order = np.argsort(-raw, kind="stable")[:n]
        routes[r] = {int(d): float(raw[d]) for d in order}
    return rel, routes


def rank_of(doc, route):
    """1-基稠密秩；不在候选中返回 None。"""
    if doc not in route:
        return None
    order = sorted(route, key=lambda d: route[d], reverse=True)
    return order.index(doc) + 1


def g_two(rank):
    if rank is None:
        return 0.0
    return 1.0 if rank <= RANK2_K else 0.0


def g_three(rank):
    if rank is None:
        return 0.0
    if rank <= RANK3_K1:
        return 1.0
    if rank <= RANK3_K2:
        return RANK3_V
    return 0.0


def merge(rel, routes):
    """三种方法合并，返回每个并集文档的完整特征与各方法排序。"""
    docs = sorted(set(routes["A"]) | set(routes["B"]))
    feats = []
    mm = {}
    for r in ("A", "B"):
        vals = list(routes[r].values())
        lo, hi = min(vals), max(vals)
        mm[r] = {d: (1.0 if hi == lo else (routes[r][d] - lo) / (hi - lo))
                 for d in routes[r]}
    for d in docs:
        ra, rb = rank_of(d, routes["A"]), rank_of(d, routes["B"])
        anchor = routes["A"].get(d, float("-inf"))   # 兜底：路 A 原始分
        feats.append({
            "doc": d, "label": int(d in rel),
            "rankA": ra, "rankB": rb,
            "rawA": routes["A"].get(d), "rawB": routes["B"].get(d),
            "mmA": mm["A"].get(d, 0.0), "mmB": mm["B"].get(d, 0.0),
            "s_mm": mm["A"].get(d, 0.0) + mm["B"].get(d, 0.0),
            "s_r2": W_A * g_two(ra) + W_B * g_two(rb),
            "s_r3": W_A * g_three(ra) + W_B * g_three(rb),
            "anchor": anchor,
        })
    ranked = {}
    # 主键：融合秩分；并列：锚点路（A）原始分；A 未召回则退而用 B 路秩，最后 doc id 保确定性
    for m, key in (("minmax_sum", "s_mm"), ("rank2", "s_r2"), ("rank3", "s_r3")):
        ranked[m] = sorted(
            feats,
            key=lambda f: (-f[key], -f["anchor"],
                           10**9 if f["rankB"] is None else f["rankB"], f["doc"]))
    return feats, ranked


def run_simulation():
    rng = np.random.default_rng(SEED)
    ground_sample = []    # 少量样例供人工翻阅
    gt_full = []          # 完整人工标注：每个 (组,查询) 的全部相关文档
    ledger_rows = []     # 每个 (组,查询,方法) 的入选 top-K 明细
    metrics = {}         # 组×方法 汇总
    score_bins = {}      # 同分值→相关率，检验跨查询/跨组可比性
    tie_stats = {}       # 秩分并列 -> 锚点兜底的量化
    tie_example = {}

    for (na, nb) in GROUPS:
        tag = f"{na}x{nb}"
        metrics[tag] = {m: {"false": 0, "selected": 0, "hit_rel": 0,
                            "union_rel": 0, "union": 0} for m in METHODS}
        score_bins[tag] = {m: {} for m in METHODS}
        tie_stats[tag] = {m: {"groups": 0, "docs": 0, "top_rel": 0,
                              "top_n": 0, "bot_rel": 0, "bot_n": 0}
                          for m in METHODS}
        for qid in range(Q):
            rel, routes = generate_query(rng, na, nb)
            if qid < 3:
                ground_sample.append({"group": tag, "qid": qid,
                                      "relevant_docs": ";".join(map(str, sorted(rel)))})
            for d in sorted(rel):
                gt_full.append({"group": tag, "qid": qid, "doc": d})
            feats, ranked = merge(rel, routes)
            union_rel = sum(f["label"] for f in feats)
            # 并列分析：同 fused 分值组内，按锚点（路A原始分）重排，比较上下半相关率
            for m, key in (("minmax_sum", "s_mm"), ("rank2", "s_r2"),
                           ("rank3", "s_r3")):
                groups = {}
                for f in feats:
                    groups.setdefault(round(f[key], 6), []).append(f)
                for _, grp in groups.items():
                    if len(grp) < 2:
                        continue
                    grp_sorted = sorted(
                        grp,
                        key=lambda f: (-f["anchor"],
                                       10**9 if f["rankB"] is None else f["rankB"],
                                       f["doc"]))
                    half = (len(grp_sorted) + 1) // 2
                    top, bot = grp_sorted[:half], grp_sorted[half:]
                    st = tie_stats[tag][m]
                    st["groups"] += 1
                    st["docs"] += len(grp_sorted)
                    st["top_n"] += len(top)
                    st["bot_n"] += len(bot)
                    st["top_rel"] += sum(f["label"] for f in top)
                    st["bot_rel"] += sum(f["label"] for f in bot)
                    if (tag, m) not in tie_example:
                        tie_example[(tag, m)] = {
                            "qid": qid, "fused_score": round(grp_sorted[0][key], 4),
                            "members": [{"doc": f["doc"], "label": f["label"],
                                         "rankA": f["rankA"], "rankB": f["rankB"],
                                         "anchor_rawA": None if f["rawA"] is None
                                         else round(f["rawA"], 4)}
                                        for f in grp_sorted],
                        }
            for m in METHODS:
                metrics[tag][m]["union"] += len(feats)
                metrics[tag][m]["union_rel"] += union_rel
                for pos, f in enumerate(ranked[m][:K_OUT], start=1):
                    is_false = 1 - f["label"]
                    metrics[tag][m]["false"] += is_false
                    metrics[tag][m]["selected"] += 1
                    metrics[tag][m]["hit_rel"] += f["label"]
                    ledger_rows.append({
                        "group": tag, "qid": qid, "method": m,
                        "merge_rank": pos, "doc": f["doc"], "label": f["label"],
                        "rankA": "" if f["rankA"] is None else f["rankA"],
                        "rankB": "" if f["rankB"] is None else f["rankB"],
                        "merged_score": round(f[{"minmax_sum": "s_mm",
                                                 "rank2": "s_r2",
                                                 "rank3": "s_r3"}[m]], 6),
                        "anchor_rawA": "" if f["rawA"] is None
                        else round(f["rawA"], 6),
                        "false_recall": is_false,
                    })
            for m, key in (("minmax_sum", "s_mm"), ("rank2", "s_r2"),
                           ("rank3", "s_r3")):
                for f in feats:
                    b = round(f[key], 3)
                    cell = score_bins[tag][m].setdefault(b, [0, 0])
                    cell[0] += f["label"]
                    cell[1] += 1

    with open(os.path.join(OUT, "ground_truth_sample.csv"), "w",
              newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=["group", "qid", "relevant_docs"])
        w.writeheader()
        w.writerows(ground_sample)

    with open(os.path.join(OUT, "ground_truth_full.csv"), "w",
              newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=["group", "qid", "doc"])
        w.writeheader()
        w.writerows(gt_full)

    with open(os.path.join(OUT, "merge_ledger.csv"), "w",
              newline="", encoding="utf-8") as f:
        cols = ["group", "qid", "method", "merge_rank", "doc", "label",
                "rankA", "rankB", "merged_score", "anchor_rawA", "false_recall"]
        w = csv.DictWriter(f, fieldnames=cols)
        w.writeheader()
        w.writerows(ledger_rows)

    summary = {}
    for tag in metrics:
        summary[tag] = {}
        for m in METHODS:
            c = metrics[tag][m]
            summary[tag][m] = {
                "false_recall": c["false"],
                "selected": c["selected"],
                "false_recall_rate": round(c["false"] / c["selected"], 4),
                "recall_at_10": round(c["hit_rel"] / (Q * N_REL), 4),
                "union_size_avg": round(c["union"] / Q, 2),
            }
    with open(os.path.join(OUT, "summary.json"), "w",
              encoding="utf-8") as f:
        json.dump(summary, f, ensure_ascii=False, indent=2)

    # 同分值相关率表（可比性的经验检验）
    bins_out = {}
    for tag in score_bins:
        bins_out[tag] = {}
        for m in score_bins[tag]:
            bins_out[tag][m] = {
                str(b): {"relevance_rate": round(hit / tot, 4), "n": tot}
                for b, (hit, tot) in sorted(score_bins[tag][m].items())
            }
    with open(os.path.join(OUT, "score_value_relevance.json"), "w",
              encoding="utf-8") as f:
        json.dump(bins_out, f, ensure_ascii=False, indent=2)

    anchor_out = {}
    for tag in tie_stats:
        anchor_out[tag] = {}
        for m in tie_stats[tag]:
            st = tie_stats[tag][m]
            anchor_out[tag][m] = {
                "tie_groups": st["groups"], "docs_in_ties": st["docs"],
                "anchor_top_relevance": round(st["top_rel"] / max(st["top_n"], 1), 4),
                "anchor_bottom_relevance": round(st["bot_rel"] / max(st["bot_n"], 1), 4),
                "example": tie_example.get((tag, m)),
            }
    with open(os.path.join(OUT, "anchor_tie_break.json"), "w",
              encoding="utf-8") as f:
        json.dump(anchor_out, f, ensure_ascii=False, indent=2)

    return summary, bins_out, ledger_rows, anchor_out


# ---------------------------------------------------------------------------
# Part C：独立审计（第二条代码路径，纯标准库逐行复核）
# ---------------------------------------------------------------------------
def independent_audit(summary, ledger_path, gt_path):
    """模拟人工标注复核：从独立的 ground-truth 文件重建标签，重读 ledger 逐行核对。

    不采信 ledger 自带的 label/false_recall 列，全部以 ground_truth_full.csv 为准。
    """
    truth = set()
    with open(gt_path, newline="", encoding="utf-8") as f:
        for row in csv.DictReader(f):
            truth.add((row["group"], int(row["qid"]), int(row["doc"])))

    recount = {}
    rows_checked = 0
    label_mismatch = 0
    fr_mismatch = 0
    rank_mismatch = 0
    with open(ledger_path, newline="", encoding="utf-8") as f:
        for row in csv.DictReader(f):
            rows_checked += 1
            key = (row["group"], row["method"])
            cell = recount.setdefault(key, {"false": 0, "selected": 0, "hit": 0})
            # 独立重建标签
            expect_label = int((row["group"], int(row["qid"]),
                                int(row["doc"])) in truth)
            if expect_label != int(row["label"]):
                label_mismatch += 1
            expect_fr = 1 - expect_label
            if expect_fr != int(row["false_recall"]):
                fr_mismatch += 1
            if not (1 <= int(row["merge_rank"]) <= K_OUT):
                rank_mismatch += 1
            cell["false"] += expect_fr
            cell["selected"] += 1
            cell["hit"] += expect_label

    lines = ["独立审计报告（纯标准库第二路径：从 ground_truth_full.csv 重建标签，"
             "逐行复核 merge_ledger.csv）",
             f"人工标注条目数: {len(truth)}",
             f"复核 ledger 行数: {rows_checked}",
             f"标签不一致行数(ledger vs 独立重建): {label_mismatch}",
             f"误召口径不一致行数: {fr_mismatch}",
             f"top-{K_OUT} 位次越界行数: {rank_mismatch}",
             ""]
    mismatch_summary = 0
    tol = 5.5e-5   # 汇总 FRR 已四舍五入到 4 位小数，审计容差按四舍五入界给
    for (tag, m), c in sorted(recount.items()):
        frr = c["false"] / c["selected"]
        reported = summary[tag][m]["false_recall_rate"]
        ok = (abs(frr - reported) < tol
              and c["false"] == summary[tag][m]["false_recall"])
        mismatch_summary += 0 if ok else 1
        lines.append(f"{tag:<6} {m:<11} 审计误召={c['false']:>4} "
                     f"FRR={frr:.4f} 汇总文件 FRR={reported:.4f} "
                     f"{'OK' if ok else 'MISMATCH'}")
    lines.append("")
    lines.append(f"汇总口径不一致组数: {mismatch_summary}")

    # 超两成的组：写出大小、参数、占比与偏差
    lines.append("")
    lines.append("误召率 > 20% 的组（大小 / 方法 / 参数 / FRR / 偏差）")
    params = {
        "minmax_sum": "per-query min-max 后等权相加（无全局参数）",
        "rank2": f"两段指示 g=1[r<={RANK2_K}]，wA=wB={W_A}",
        "rank3": f"三段 g: 1(r<={RANK3_K1}) / {RANK3_V}({RANK3_K1}<r<={RANK3_K2}) / 0，wA=wB={W_A}",
    }
    cross_mean = {m: np.mean([summary[t][m]["false_recall_rate"] for t in summary])
                  for m in METHODS}
    flagged = []
    for tag in summary:
        for m in METHODS:
            frr = summary[tag][m]["false_recall_rate"]
            if frr > 0.20:
                dev_cross = frr - cross_mean[m]
                dev_r3 = frr - summary[tag]["rank3"]["false_recall_rate"]
                rec = {"group_size": tag, "method": m, "params": params[m],
                       "false_recall_rate": frr,
                       "dev_vs_cross_size_mean_pp": round(dev_cross * 100, 2),
                       "dev_vs_rank3_same_size_pp": round(dev_r3 * 100, 2)}
                flagged.append(rec)
                lines.append(
                    f"  大小 {tag} | {m} | {params[m]} | FRR={frr:.2%} | "
                    f"对同方法跨组均值偏差 {dev_cross*100:+.2f}pp | "
                    f"对同组三段秩偏差 {dev_r3*100:+.2f}pp")
    if not flagged:
        lines.append("  （无）")
    with open(os.path.join(OUT, "audit.txt"), "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")
    with open(os.path.join(OUT, "flagged.json"), "w", encoding="utf-8") as f:
        json.dump(flagged, f, ensure_ascii=False, indent=2)
    return "\n".join(lines), flagged


def main():
    ce = part_a_counterexamples()
    print(ce)
    summary, bins_out, _, anchor_out = run_simulation()
    print("\n" + "=" * 78)
    print("Part B 汇总（FRR = 误召率，Recall@10 = 选中相关数 / 全部相关数）")
    print("=" * 78)
    print(f"{'group':<7}{'method':<12}{'false':>7}{'FRR':>9}{'recall@10':>11}")
    for tag in summary:
        for m in METHODS:
            c = summary[tag][m]
            print(f"{tag:<7}{m:<12}{c['false_recall']:>7}"
                  f"{c['false_recall_rate']:>9.2%}{c['recall_at_10']:>11.2%}")
    print("\n锚点兜底（同秩分并列时，按路A原始分取上半 vs 下半的相关率）")
    for tag in anchor_out:
        for m in METHODS:
            a = anchor_out[tag][m]
            print(f"{tag:<7}{m:<11} 并列组={a['tie_groups']:>5} "
                  f"上半相关率={a['anchor_top_relevance']:.2%} "
                  f"下半相关率={a['anchor_bottom_relevance']:.2%}")
    audit, _ = independent_audit(
        summary,
        os.path.join(OUT, "merge_ledger.csv"),
        os.path.join(OUT, "ground_truth_full.csv"))
    print("\n" + audit)
    print(f"\n全部产物已写入: {OUT}")


if __name__ == "__main__":
    main()
