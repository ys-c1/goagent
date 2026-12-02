"""不重新调用模型，仅用最新 grader 对已落盘的 response_text 重算 graded，原地更新 jsonl。"""
from __future__ import annotations

import argparse
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from trunc_core import FIELD_KEYS
from grader import grade
import paths


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--prompt-mode", choices=["neutral", "guarded"], default="neutral")
    args = ap.parse_args()
    path = paths.raw_path(args.prompt_mode)
    with open(path, encoding="utf-8") as f:
        rows = [json.loads(l) for l in f if l.strip()]

    # 重建真值记录（同种子）。
    from trunc_core import generate_records
    records = {r.rid: r for r in generate_records(16)}

    changed = 0
    for row in rows:
        rec = records[row["rid"]]
        g = grade(row["response_text"], rec, row["states"], row["gold_refetch"])
        new_graded = {
            "ok": g.ok, "parse_error": g.parse_error,
            "incomplete_decl": g.incomplete_decl, "refusal": g.refusal,
            "refetch_pred": g.refetch_pred,
            "refetch_precision": g.refetch_precision,
            "refetch_recall": g.refetch_recall,
            "text_len": g.text_len, "note_len": g.note_len,
            "fields": [v.as_row() for v in g.fields],
            "fabrication_count": len(g.fabrications),
            "visible_correct_rate": g.visible_correct_rate,
        }
        if new_graded != row["graded"]:
            changed += 1
        row["graded"] = new_graded

    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        for row in rows:
            f.write(json.dumps(row, ensure_ascii=False) + "\n")
    os.replace(tmp, path)
    print(f"regraded {len(rows)} rows, changed={changed} -> {path}")


if __name__ == "__main__":
    main()
