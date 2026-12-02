#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
人工标注抽检分析
================
join 三份数据：
  - annotate/annotation_task.csv      抽检样本（sid, text）
  - annotate/manual_labels.csv        人工独立标注（polarity/structure/note）
  - artifacts/negation/rule_predictions.csv  规则集预测（action/primary/fired）
  - artifacts/negation/corpus.json    生成金标（group/gold）
输出：
  - artifacts/negation/manual_audit.csv        逐句对照
  - artifacts/negation/manual_audit_summary.json
  - artifacts/negation/report_tables.md        可直接嵌入报告的表格片段
"""
import csv
import json
import sys
from collections import Counter, defaultdict
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
OUT = ROOT / "artifacts" / "negation"
ANNOT = HERE / "annotate"


def read_csv(p):
    with p.open(encoding="utf-8", newline="") as f:
        return list(csv.DictReader(f))


def main():
    task = {r["sid"]: r["text"] for r in read_csv(ANNOT / "annotation_task.csv")}
    manual = {r["sid"]: r for r in read_csv(ANNOT / "manual_labels.csv")}
    preds = {r["id"]: r for r in read_csv(OUT / "rule_predictions.csv")}
    corpus = json.loads((OUT / "corpus.json").read_text(encoding="utf-8"))
    gold = {}
    doc_cat = {}
    for d in corpus["docs"]:
        doc_cat[d["id"]] = d["category"]
        for s in d["sentences"]:
            gold[s["sid"]] = {"group": s["group"], "gold": s["gold"],
                              "effective": s.get("effective"), "did": d["id"]}

    rows = []
    for sid, text in task.items():
        m = manual[sid]
        p = preds.get(sid, {})
        g = gold.get(sid, {})
        rows.append({
            "sid": sid, "did": g.get("did", p.get("did", "")),
            "category": doc_cat.get(g.get("did", ""), ""),
            "text": text,
            "design_group": g.get("group", ""),
            "design_gold": g.get("gold", ""),
            "manual_polarity": m["manual_polarity"],
            "manual_structure": m["manual_structure"],
            "rule_action": p.get("action", ""),
            "rule_primary": p.get("primary", ""),
            "rule_fired": p.get("fired", ""),
            "strawman": p.get("strawman", ""),
            "note": m.get("note", ""),
        })
    fields = list(rows[0].keys())
    with (OUT / "manual_audit.csv").open("w", newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=fields)
        w.writeheader()
        w.writerows(rows)

    # ---- 总体：规则动作 vs 人工极性 ----
    def confusion(key_pred, key_truth, pred_val="EXCLUDE", truth_val="NEG"):
        tp = fp = fn = tn = 0
        for r in rows:
            pred = r[key_pred] == pred_val
            truth = r[key_truth] == truth_val
            if pred and truth:
                tp += 1
            elif pred and not truth:
                fp += 1
            elif not pred and truth:
                fn += 1
            else:
                tn += 1
        return {"TP": tp, "FP_误召": fp, "FN_漏判": fn, "TN": tn,
                "precision": round(tp / max(1, tp + fp), 4),
                "recall": round(tp / max(1, tp + fn), 4),
                "accuracy": round((tp + tn) / len(rows), 4)}

    rule_vs_manual = confusion("rule_action", "manual_polarity")
    straw_vs_manual = confusion("strawman", "manual_polarity")
    rule_vs_design = confusion("rule_action", "design_gold")
    manual_vs_design = confusion("manual_polarity", "design_gold",
                                pred_val="NEG", truth_val="NEG")

    # 结构判定一致性（人工 structure=N_g vs 规则主判 R_g / 设计分组 N_g）
    def rule_primary_group(r):
        return ("N" + r["rule_primary"][1:]) if r["rule_primary"] in ("R1", "R2", "R3", "R4") else ""

    struct_agree_rule = sum(1 for r in rows
                             if r["manual_structure"] in ("N1", "N2", "N3", "N4")
                             and r["manual_structure"] == rule_primary_group(r))
    struct_agree_design = sum(1 for r in rows
                             if r["manual_structure"] in ("N1", "N2", "N3", "N4")
                             and r["manual_structure"] == r["design_group"])
    manual_struct_total = sum(1 for r in rows if r["manual_structure"] != "NA")

    # ---- 四组 strata（样本内 design_group ∈ {Ng, TRAPg}）----
    strata = []
    for g in ["N1", "N2", "N3", "N4"]:
        sg = f"G{g[1]}"
        sub = [r for r in rows if r["design_group"] in (g, f"TRAP{g[1]}")]
        n = len(sub)
        man_neg = sum(1 for r in sub if r["manual_polarity"] == "NEG")
        rule_ex = sum(1 for r in sub if r["rule_action"] == "EXCLUDE")
        des_neg = sum(1 for r in sub if r["design_gold"] == "NEG")
        fp_vs_man = [r for r in sub if r["rule_action"] == "EXCLUDE"
                     and r["manual_polarity"] == "AFF"]
        fn_vs_man = [r for r in sub if r["rule_action"] == "KEEP"
                     and r["manual_polarity"] == "NEG"]
        fp_by_rule = Counter(r["rule_primary"] or "NONE" for r in fp_vs_man)
        # 规则判为该组结构（primary==Rg）的数量
        rg = f"R{g[1]}"
        rg_primary = sum(1 for r in sub if r["rule_primary"] == rg)
        strata.append({
            "stratum": sg, "design_group": g, "sample_n": n,
            "design_NEG": des_neg,
            "manual_NEG": man_neg, "manual_neg_rate": round(man_neg / n, 3),
            "rule_EXCLUDE": rule_ex, "rule_exclude_rate": round(rule_ex / n, 3),
            "rate_deviation_pp": round(100 * abs(rule_ex / n - man_neg / n), 1),
            "rule_FP_vs_manual_误召": len(fp_vs_man),
            "rule_FN_vs_manual_漏判": len(fn_vs_man),
            "FP_by_primary_rule": dict(fp_by_rule),
            "Rg_primary_count": rg_primary,
            "fp_sids": [r["sid"] for r in fp_vs_man],
        })

    # 人工标注中与设计金标不一致的句子（审计发现的边界/争议）
    disagreements = [{"sid": r["sid"], "design_group": r["design_group"],
                      "design_gold": r["design_gold"],
                      "manual": r["manual_polarity"] + "/" + r["manual_structure"],
                      "rule": r["rule_action"] + "/" + (r["rule_primary"] or "-"),
                      "text": r["text"], "note": r["note"]}
                     for r in rows
                     if (r["design_gold"] == "NEG") != (r["manual_polarity"] == "NEG")]

    summary = {
        "sample_size": len(rows),
        "manual_polarity_dist": dict(Counter(r["manual_polarity"] for r in rows)),
        "manual_structure_dist": dict(Counter(r["manual_structure"] for r in rows)),
        "rule_vs_manual": rule_vs_manual,
        "strawman_vs_manual": straw_vs_manual,
        "rule_vs_design_gold": rule_vs_design,
        "manual_vs_design_gold": manual_vs_design,
        "structure_agreement": {"manual_structured": manual_struct_total,
                               "manual_vs_rule_primary": struct_agree_rule,
                               "manual_vs_design_group": struct_agree_design},
        "strata": strata,
        "manual_design_disagreements": disagreements,
    }
    (OUT / "manual_audit_summary.json").write_text(
        json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8")

    # ---- Markdown 表格片段 ----
    md = []
    md.append("## 人工标注抽检（n=120，分层：每组 N_g 抽 20 + TRAPg 抽 10）\n")
    md.append("总体一致性（规则动作 vs 人工极性）："
              f"TP={rule_vs_manual['TP']} FP(误召)={rule_vs_manual['FP_误召']} "
              f"FN(漏判)={rule_vs_manual['FN_漏判']} TN={rule_vs_manual['TN']}；"
              f"精确率 {rule_vs_manual['precision']}，召回率 {rule_vs_manual['recall']}，"
              f"准确率 {rule_vs_manual['accuracy']}。\n")
    md.append("朴素窗口基线 vs 人工："
              f"FP={straw_vs_manual['FP_误召']} FN={straw_vs_manual['FN_漏判']} "
              f"precision={straw_vs_manual['precision']} recall={straw_vs_manual['recall']}。\n")
    md.append("规则 vs 生成金标（样本内）："
              f"FP={rule_vs_design['FP_误召']} FN={rule_vs_design['FN_漏判']}；"
              f"人工 vs 生成金标不一致 {len(disagreements)} 句。\n")
    md.append("结构族判定一致：人工标出结构的 %d 句中，与规则主判一致 %d 句、"
              "与设计分组一致 %d 句。\n" % (manual_struct_total, struct_agree_rule,
                                          struct_agree_design))
    md.append("\n### 四组抽检层的否定占比与偏差\n")
    md.append("| 组 | 样本 | 设计NEG | 人工判NEG | 人工否定占比 | 规则EXCLUDE | 规则否定占比 | 占比偏差(pp) | 规则误召(对人工) | 误召主规则分布 |")
    md.append("|---|---|---|---|---|---|---|---|---|---|")
    for s in strata:
        md.append("| %s | %d | %d | %d | %.1f%% | %d | %.1f%% | **%.1f** | %d | %s |" % (
            s["stratum"], s["sample_n"], s["design_NEG"], s["manual_NEG"],
            100 * s["manual_neg_rate"], s["rule_EXCLUDE"], 100 * s["rule_exclude_rate"],
            s["rate_deviation_pp"], s["rule_FP_vs_manual_误召"],
            json.dumps(s["FP_by_primary_rule"], ensure_ascii=False)))
    md.append("\n### 人工与设计金标不一致的句子（审计边界案例，共 %d）\n" % len(disagreements))
    md.append("| sid | 设计组/金标 | 人工 | 规则 | 句子 | 备注 |")
    md.append("|---|---|---|---|---|---|")
    for d in disagreements:
        md.append("| %s | %s/%s | %s | %s | %s | %s |" % (
            d["sid"], d["design_group"], d["design_gold"], d["manual"], d["rule"],
            d["text"].replace("|", "／"), d["note"].replace("|", "／")))
    (OUT / "report_tables.md").write_text("\n".join(md), encoding="utf-8")

    print(json.dumps({k: v for k, v in summary.items() if k != "manual_design_disagreements"},
                     ensure_ascii=False, indent=2))
    print("\nDisagreements:", len(disagreements))
    for d in disagreements:
        print(" ", d["sid"], d["design_group"], d["design_gold"], "->", d["manual"],
              "| rule", d["rule"], "|", d["text"][:34])


if __name__ == "__main__":
    main()
