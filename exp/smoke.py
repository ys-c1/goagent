#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""冒烟：四个句式各取 depth1 一篇，A/B 两条件各问一次。"""
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import rules  # noqa: E402
import run_experiment as R  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
docs = json.load(open(os.path.join(HERE, "data", "corpus.json"), encoding="utf-8"))
sample = [d for d in docs if d["depth"] == 1 and d["domain"] == "browser"]
for d in sample:
    sp = rules.split_document(d)
    for cond, text in (("A_orig", d["text"]), ("B_split", sp["split_text"])):
        ans = R.call_model(text, d["question"])
        j = R.judge(ans, d)
        print(f"{d['pattern']} {cond} lost={j['lost']} kept={j['exception_kept']} chars={j['chars']}")
        print("  ->", ans.replace("\n", " ")[:150])
