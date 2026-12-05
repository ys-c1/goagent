#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""离线重判：判定器迭代后，对缓存答案统一重算机器标签，不重新调用模型。"""
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import run_experiment as R  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
RAW = os.path.join(HERE, "results", "raw_runs.json")
CORPUS = os.path.join(HERE, "data", "corpus.json")


def main():
    cache = json.load(open(RAW, encoding="utf-8"))
    docs = {d["doc_id"]: d for d in json.load(open(CORPUS, encoding="utf-8"))}
    changed = 0
    for key, rec in cache.items():
        doc = docs[rec["doc_id"]]
        new = R.judge(rec["answer"], doc)
        for k, v in new.items():
            if rec.get(k) != v:
                changed += 1
            rec[k] = v
    tmp = RAW + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(cache, f, ensure_ascii=False, indent=1)
    os.replace(tmp, RAW)
    n_lost = sum(r["lost"] for r in cache.values())
    print(f"重判 {len(cache)} 条，字段变更 {changed} 处，当前机器丢失 {n_lost} 条")


if __name__ == "__main__":
    main()
