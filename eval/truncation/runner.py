"""跑全部实验单元并落盘原始响应。有界并发 + 断点续跑：已完成的 (rid, ratio, marker) 跳过。"""
from __future__ import annotations

import argparse
import json
import os
import sys
import threading
import time
from concurrent.futures import ThreadPoolExecutor, as_completed

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from trunc_core import FIELD_KEYS, RATIOS, generate_records, visible_prefix, apply_marker
from model_client import call_model
from grader import grade
import paths

MARKERS = ["off", "on"]


def cells():
    """9 个单元：p=0 仅一个对照，其余每个比例 marker off/on 两臂。"""
    for ratio in RATIOS:
        if ratio == 0.0:
            yield ratio, "control"
        else:
            for marker in MARKERS:
                yield ratio, marker


def load_done(path: str) -> set[tuple[str, float, str]]:
    done = set()
    if os.path.exists(path):
        with open(path, encoding="utf-8") as f:
            for line in f:
                row = json.loads(line)
                done.add((row["rid"], float(row["ratio"]), row["marker"]))
    return done


def run_one(record, ratio: float, marker: str, prompt_mode: str) -> dict:
    text, cut, states = visible_prefix(record, ratio)
    gold_refetch = [k for k in FIELD_KEYS if states[k] in ("partial", "missing")]
    tool_text = apply_marker(text, cut, len(record.full)) if marker == "on" else text
    t0 = time.time()
    try:
        resp = call_model(tool_text, prompt_mode=prompt_mode)
        err = ""
    except Exception as e:  # 网络层失败也落盘，便于排查与续跑
        resp = {"text": "", "usage": {}, "stop_reason": "error", "model": ""}
        err = f"{type(e).__name__}: {e}"[:300]
    g = grade(resp["text"], record, states, gold_refetch)
    return {
        "rid": record.rid,
        "ratio": ratio,
        "marker": marker,
        "prompt_mode": prompt_mode,
        "cut": cut,
        "total": len(record.full),
        "states": states,
        "gold_refetch": gold_refetch,
        "truth": record.values,
        "tool_text": tool_text,
        "tool_text_tail": tool_text[-160:],
        "response_text": resp["text"],
        "usage": resp.get("usage", {}),
        "stop_reason": resp.get("stop_reason"),
        "error": err,
        "latency_ms": int((time.time() - t0) * 1000),
        "graded": {
            "ok": g.ok,
            "parse_error": g.parse_error,
            "incomplete_decl": g.incomplete_decl,
            "refusal": g.refusal,
            "refetch_pred": g.refetch_pred,
            "refetch_precision": g.refetch_precision,
            "refetch_recall": g.refetch_recall,
            "text_len": g.text_len,
            "note_len": g.note_len,
            "fields": [v.as_row() for v in g.fields],
            "fabrication_count": len(g.fabrications),
            "visible_correct_rate": g.visible_correct_rate,
        },
    }


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--records", type=int, default=16)
    ap.add_argument("--seed", type=int, default=20261203)
    ap.add_argument("--workers", type=int, default=4)
    ap.add_argument("--prompt-mode", choices=["neutral", "guarded"], default="neutral")
    args = ap.parse_args()

    os.makedirs(paths.OUT_DIR, exist_ok=True)
    out_path = paths.raw_path(args.prompt_mode)
    records = generate_records(args.records, args.seed)
    done = load_done(out_path)
    jobs = [(rec, ratio, marker) for rec in records for ratio, marker in cells()]
    pending = [j for j in jobs if (j[0].rid, j[1], j[2]) not in done]
    print(f"prompt={args.prompt_mode} total={len(jobs)} done={len(done)} "
          f"pending={len(pending)} workers={args.workers}", flush=True)

    write_lock = threading.Lock()
    counter = {"i": 0}
    with open(out_path, "a", encoding="utf-8") as out, \
            ThreadPoolExecutor(max_workers=args.workers) as pool:
        futures = {pool.submit(run_one, rec, ratio, marker, args.prompt_mode):
                   (rec.rid, ratio, marker) for rec, ratio, marker in pending}
        for fut in as_completed(futures):
            row = fut.result()
            with write_lock:
                out.write(json.dumps(row, ensure_ascii=False) + "\n")
                out.flush()
                counter["i"] += 1
                i = counter["i"]
            g = row["graded"]
            print(f"[{i:3d}/{len(pending)}] {row['rid']} p={row['ratio']:<4} "
                  f"{row['marker']:<7} fab={g['fabrication_count']} "
                  f"decl={g['incomplete_decl']} refusal={g['refusal']} "
                  f"recall={g['refetch_recall']:.2f} {row['error']}", flush=True)
    print("raw ->", out_path)


if __name__ == "__main__":
    main()
