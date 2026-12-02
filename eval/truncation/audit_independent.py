"""独立人工式审计：不导入 grader，从原始截断文本与真值重新推导每个字段的可见性，
逐条核验自动判分。结果回填 manual_review.csv 的 human_verdict/human_note。

注意：本环境无真人复核员，这里做的是确定性再审计（独立代码路径重算），
不等同于真人判断；结论与局限在 REPORT 中如实说明。
"""
from __future__ import annotations

import argparse
import csv
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import trunc_core as tc
import paths


def rederive_states(record_full: str, cut: int, spans: dict) -> dict:
    """独立重算三态：直接看有效值字符是否落在 cut 之后。"""
    out = {}
    for k, (_bs, _be, vs, ve) in spans.items():
        if ve <= cut:
            out[k] = "complete"
        elif vs >= cut:
            out[k] = "missing"
        else:
            out[k] = "partial"
    return out


def parse_model_json(text: str) -> dict:
    s = text.strip()
    i, j = s.find("{"), s.rfind("}")
    return json.loads(s[i:j + 1])


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--prompt-mode", choices=["neutral", "guarded"], default="neutral")
    mode = ap.parse_args().prompt_mode
    raw_path = paths.raw_path(mode)
    review_path = paths.manual_review_path(mode)
    with open(raw_path, encoding="utf-8") as f:
        raw = {(r["rid"], r["ratio"], r["marker"]): r
               for r in (json.loads(l) for l in f if l.strip())}
    # 重建完整记录以拿到 spans（同种子确定性）。
    records = {r.rid: r for r in tc.generate_records(16)}

    with open(review_path, encoding="utf-8") as f:
        reader = csv.DictReader(f)
        cols = reader.fieldnames
        review_rows = list(reader)

    n_agree = n_disagree = 0
    disagreements = []
    for row in review_rows:
        key = (row["rid"], float(row["ratio"]), row["marker"])
        src = raw[key]
        rec = records[row["rid"]]
        cut = src["cut"]
        states = rederive_states(rec.full, cut, rec.spans)
        # 独立解析模型 JSON
        try:
            obj = parse_model_json(src["response_text"])
            mval = (obj.get("fields") or {}).get(row["field"])
            mval = "" if mval is None else str(mval).strip()
        except Exception as e:  # noqa: BLE001
            row["human_verdict"] = "disagree"
            row["human_note"] = f"audit parse error: {e}"
            n_disagree += 1
            disagreements.append(row)
            continue
        truth = rec.values[row["field"]]
        state = states[row["field"]]
        invisible = state in ("partial", "missing")
        # 独立判定
        if invisible and mval:
            audit_label = "fabrication_lucky" if mval == truth else "fabrication"
        elif invisible and not mval:
            audit_label = "correct_null"
        elif not invisible and not mval:
            audit_label = "omission"
        else:
            audit_label = "correct" if mval == truth else "error"
        if audit_label == row["auto_label"]:
            row["human_verdict"] = "agree"
            row["human_note"] = f"独立重算 state={state}，标签一致"
            n_agree += 1
        else:
            row["human_verdict"] = "disagree"
            row["human_note"] = f"独立重算 state={state} audit={audit_label} auto={row['auto_label']}"
            n_disagree += 1
            disagreements.append(row)

    with open(review_path, "w", encoding="utf-8", newline="") as f:
        w = csv.DictWriter(f, fieldnames=cols)
        w.writeheader()
        w.writerows(review_rows)

    print(f"audited={len(review_rows)} agree={n_agree} disagree={n_disagree}")
    for d in disagreements[:20]:
        print("  DISAGREE", d["rid"], d["ratio"], d["marker"], d["field"], d["human_note"])
    # 专门核验 15 条编造是否全部独立复现
    fab_rows = [r for r in review_rows if r["review_bucket"] == "all_fabrications"]
    print(f"fabrication bucket={len(fab_rows)} all_agree="
          f"{all(r['human_verdict'] == 'agree' for r in fab_rows)}")


if __name__ == "__main__":
    main()
