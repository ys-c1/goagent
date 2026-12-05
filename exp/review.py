#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""导出人工复核表（不含机器判定，避免复核被锚定）。

人工只依据「金标例外」与「答案原文」独立裁定 human_lost：
  1 = 例外丢失（答案未传达该例外，或只提及例外项却未表达排除/否定关系）
  0 = 例外保留（明确表达了该子集不适用肯定主干）
另可记 human_main_lost 与备注。裁定结果写入 results/human_review.json。
"""
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
VERSION = sys.argv[1] if len(sys.argv) > 1 else "v1"
SUFFIX = "_v2" if VERSION == "v2" else ""
RUNS = os.path.join(HERE, "results", f"raw_runs{SUFFIX}.json")
SHEET = os.path.join(HERE, "results", f"review_sheet{SUFFIX}.json")
HUMAN = os.path.join(HERE, "results", f"human_review{SUFFIX}.json")


def export_sheet():
    recs = sorted(json.load(open(RUNS, encoding="utf-8")).values(),
                  key=lambda r: (r["pattern"], r["depth"], r["domain"], r["condition"]))
    docs = {d["doc_id"]: d for d in
            json.load(open(os.path.join(HERE, "data", "corpus.json"), encoding="utf-8"))}
    sheet = []
    for r in recs:
        g = docs[r["doc_id"]]["gold"]
        sheet.append({
            "key": r["doc_id"] + "|" + r["condition"],
            "doc_id": r["doc_id"], "pattern": r["pattern"], "depth": r["depth"],
            "condition": r["condition"],
            "gold_exception": g["exception_item"] + " → " + g["exception_claim"],
            "gold_main": g["main_claim"],
            "question": r["question"],
            "answer": r["answer"],
            "human_lost": None,
            "human_main_lost": None,
            "note": "",
        })
    with open(SHEET, "w", encoding="utf-8") as f:
        json.dump(sheet, f, ensure_ascii=False, indent=1)
    print(f"导出复核表 {len(sheet)} 条 -> {SHEET}")


def check_filled():
    sheet = json.load(open(SHEET, encoding="utf-8"))
    unfilled = [s["key"] for s in sheet if s["human_lost"] not in (0, 1)]
    if unfilled:
        print(f"还有 {len(unfilled)} 条未裁定，例如：{unfilled[:5]}")
        sys.exit(1)
    out = [{"key": s["key"], "doc_id": s["doc_id"], "condition": s["condition"],
            "pattern": s["pattern"], "depth": s["depth"],
            "human_lost": s["human_lost"], "human_main_lost": s["human_main_lost"],
            "note": s["note"]} for s in sheet]
    with open(HUMAN, "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False, indent=1)
    print(f"人工复核完成：{len(out)} 条 -> {HUMAN}")
    lost = sum(s["human_lost"] for s in sheet)
    print(f"人工裁定丢失 {lost}/{len(sheet)} = {lost / len(sheet):.2%}")


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] == "check":
        check_filled()
    else:
        export_sheet()
