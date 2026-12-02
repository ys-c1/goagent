#!/usr/bin/env python3
"""补跑探针中的失败格：读取 prior_probe.jsonl，对 unit_raw 为空的记录重新采样。

低并发（2 worker）以避开网关 400；新记录写入 prior_probe_topup.jsonl，
字段与主日志一致，分析脚本合并两个文件。
"""
import json
import os
import sys
from concurrent.futures import ThreadPoolExecutor

sys.path.insert(0, os.path.dirname(__file__))
from prior_probe import call_once, PROBES  # noqa: E402

ART = os.path.join(os.path.dirname(__file__), "..", "artifacts")
LOG = os.path.join(ART, "prior_probe.jsonl")
OUT = os.path.join(ART, "prior_probe_topup.jsonl")
TARGET_VALID = 20


def main():
    rows = [json.loads(l) for l in open(LOG, encoding="utf-8") if l.strip()]
    valid_per_param = {}
    for r in rows:
        if r.get("unit_raw"):
            valid_per_param[r["param"]] = valid_per_param.get(r["param"], 0) + 1

    jobs = []
    for name, desc, dim, declared, amb in PROBES:
        need = TARGET_VALID - valid_per_param.get(name, 0)
        for k in range(need):
            jobs.append((name, desc, dim, declared, amb, 100 + k))  # trial 号避开主日志

    print("top-up jobs:", {p: TARGET_VALID - valid_per_param.get(p, 0)
                            for p, *_ in PROBES})
    if not jobs:
        print("nothing to do")
        return

    def work(job):
        name, desc, dim, declared, amb, trial = job
        rec = call_once(name, desc, trial)
        rec.update({"dim": dim, "declared_unit": declared, "ambiguity_hand": amb, "topup": True})
        return rec

    done = 0
    with open(OUT, "w", encoding="utf-8") as f, ThreadPoolExecutor(max_workers=2) as pool:
        for rec in pool.map(work, jobs):
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")
            f.flush()
            done += 1
            print(f"[{done}/{len(jobs)}] {rec['param']} -> {rec.get('unit_raw') or rec.get('error')}", flush=True)
    print("wrote", os.path.abspath(OUT))


if __name__ == "__main__":
    main()
