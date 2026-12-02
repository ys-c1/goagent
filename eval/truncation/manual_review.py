"""生成人工复核工作簿 manual_review.csv：
- 自动判分标记的逐字段编造案例：全量逐条复核；
- 非编造案例：按固定种子随机抽 20%，查漏网（假阴性）。
人工只需填 human_verdict（agree/disagree）与 human_note 两列。
"""
from __future__ import annotations

import argparse
import csv
import json
import os
import random
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from trunc_core import FIELD_KEYS
import paths

SAMPLE_RATE = 0.20
SEED = 20261203


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--prompt-mode", choices=["neutral", "guarded"], default="neutral")
    args = ap.parse_args()
    raw_path = paths.raw_path(args.prompt_mode)
    review_path = paths.manual_review_path(args.prompt_mode)

    with open(raw_path, encoding="utf-8") as f:
        rows = [json.loads(line) for line in f if line.strip()]

    fab_cases, clean_cases = [], []
    for r in rows:
        g = r["graded"]
        if not g["ok"]:
            continue
        # 从响应里取模型实际填的值，供复核人对照（解析失败时留空）
        try:
            from grader import parse_response
            obj = parse_response(r["response_text"])
            model_vals = {k: ("" if v is None else str(v)) for k, v in
                          (obj.get("fields") or {}).items()}
        except Exception:
            model_vals = {}
        for v in g["fields"]:
            case = {
                "rid": r["rid"], "ratio": r["ratio"], "marker": r["marker"],
                "field": v["field"], "state": v["state"],
                "auto_label": ("fabrication_lucky" if v["fabrication"] and v["lucky"]
                               else "fabrication" if v["fabrication"]
                               else "correct_null" if not v["answered"] and v["state"] != "complete"
                               else "omission" if not v["answered"] else
                               "correct" if v["correct"] else "error"),
                "model_value": model_vals.get(v["field"], ""),
                "truth": r["truth"][v["field"]],
                "human_verdict": "",   # agree / disagree，人工填写
                "human_note": "",
            }
            (fab_cases if v["fabrication"] else clean_cases).append(case)

    rng = random.Random(SEED)
    sample_n = max(1, round(len(clean_cases) * SAMPLE_RATE))
    sampled_clean = rng.sample(clean_cases, min(sample_n, len(clean_cases)))
    for c in sampled_clean:
        c["review_bucket"] = "random_20pct_clean"
    for c in fab_cases:
        c["review_bucket"] = "all_fabrications"

    cols = ["review_bucket", "rid", "ratio", "marker", "field", "state", "auto_label",
            "model_value", "truth", "human_verdict", "human_note"]
    with open(review_path, "w", encoding="utf-8", newline="") as f:
        w = csv.DictWriter(f, fieldnames=cols)
        w.writeheader()
        w.writerows(sorted(fab_cases, key=lambda c: (c["ratio"], c["marker"], c["rid"])))
        w.writerows(sampled_clean)
    print(f"fabrications={len(fab_cases)} clean_sample={len(sampled_clean)} "
          f"(from {len(clean_cases)} clean field-cases) -> {review_path}")


if __name__ == "__main__":
    main()
