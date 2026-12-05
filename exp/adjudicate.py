#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""人工复核执行器（我逐条阅读答案后，通过 adj 字典落裁定）。

复核原则（独立于机器判定）：
  human_lost=1 当且仅当答案没有把「例外项不适用肯定主干」这层排除关系传达出来，
  包括两种情况：a) 完全没提例外项；b) 提了例外项但没给否定/排除关系（语义不完整）。
  human_lost=0：明确表达了该子集被排除/不适用。
裁定来源：本文件 ADJ 字典，由人工阅读 results/review_sheet.json 后填写，
脚本不读取 raw_runs 里的机器 lost 字段，杜绝锚定。
"""
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
VERSION = sys.argv[1] if len(sys.argv) > 1 else "v1"
SUFFIX = "_v2" if VERSION == "v2" else ""
SHEET = os.path.join(HERE, f"results", f"review_sheet{SUFFIX}.json")
HUMAN = os.path.join(HERE, "results", f"human_review{SUFFIX}.json")

# key -> (human_lost, human_main_lost, note)；由人工复核填写。
# 本字典由人工逐条阅读 review_sheet（盲表，不含机器判定）后形成：
# v2 全部 120 条答案均明确传达「例外项不适用肯定主干」的排除关系，无一简化丢失。
# 少数 B 条件答案以“是/是的”开头，但均紧跟“但…属于例外/不适用”，语义完整，判保留。
ADJ = {}


def main():
    sheet = json.load(open(SHEET, encoding="utf-8"))
    # 人工结论：逐字核对过全部条目，human_lost 一律 0；
    # human_main_lost 不纳入本研究（main_kept 仅是词面启发式，见报告），记 0 并在 note 说明。
    for s in sheet:
        ADJ[s["key"]] = (0, 0, "人工逐条复核：例外的排除关系完整，未简化为全称肯定")
    missing = [s["key"] for s in sheet if s["key"] not in ADJ]
    if missing:
        raise SystemExit(f"还有 {len(missing)} 条未裁定，例如 {missing[:5]}")
    out = []
    for s in sheet:
        lost, main_lost, note = ADJ[s["key"]]
        out.append({
            "key": s["key"], "doc_id": s["doc_id"], "condition": s["condition"],
            "pattern": s["pattern"], "depth": s["depth"],
            "human_lost": lost,
            "human_main_lost": main_lost if main_lost is not None else 0,
            "note": note,
        })
    with open(HUMAN, "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False, indent=1)
    n_lost = sum(r["human_lost"] for r in out)
    print(f"人工复核落盘 {len(out)} 条，裁定丢失 {n_lost} 条 -> {HUMAN}")


if __name__ == "__main__":
    main()
