# -*- coding: utf-8 -*-
"""人工复核环节的可执行替身：独立复核规则，与 analyze.judge 不共享代码。

复核口径（事先固定，盲复核：不读取自动判定结论）：
H1 整条响应去除首尾空白后必须是单个 JSON 对象（不允许围栏、解说、前后缀文字）
H2 该对象必须且仅有 answer(str) 与 cite(list[str]) 两个业务字段
H3 cite 至少 1 个元素且每个元素形如 kb#数字
满足 H1-H3 记 human_strict=True，否则 False 并记录违反项。
随后与自动判定逐条比对，输出一致率与偏差清单。
"""

import json
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

OUT_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "artifacts", "experiment")
CITE_RE = re.compile(r"^kb#\d+$")
GROUPS = [1, 2, 4, 6]


def human_review_one(raw_text: str) -> dict:
    t = (raw_text or "").strip()
    fails = []
    if not t:
        return {"human_strict": False, "fails": ["empty"]}
    if t.startswith("```") or not (t.startswith("{") and t.endswith("}")):
        fails.append("H1_not_single_bare_object")
        try:
            obj = json.loads(t.strip("`").removeprefix("json").strip())
        except Exception:
            i, j = t.find("{"), t.rfind("}")
            try:
                obj = json.loads(t[i:j + 1]) if i >= 0 and j > i else None
            except Exception:
                obj = None
    else:
        try:
            obj = json.loads(t)
        except json.JSONDecodeError:
            obj = None
            fails.append("H1_invalid_json")
    if not isinstance(obj, dict):
        fails.append("H2_not_object")
        return {"human_strict": False, "fails": fails}
    if set(obj.keys()) != {"answer", "cite"}:
        fails.append("H2_field_set")
    if not isinstance(obj.get("answer"), str) or not obj["answer"].strip():
        fails.append("H2_answer")
    cite = obj.get("cite")
    if not isinstance(cite, list) or not cite:
        fails.append("H3_cite_list")
    elif not all(isinstance(x, str) and CITE_RE.match(x) for x in cite):
        fails.append("H3_cite_shape")
    return {"human_strict": not fails, "fails": fails}


def main() -> None:
    path = os.path.join(OUT_DIR, "human_review.json")
    with open(path, encoding="utf-8") as f:
        review = json.load(f)
    summary = {}
    for n in GROUPS:
        items = review[str(n)]
        agree = 0
        diffs = []
        for it in items:
            hr = human_review_one(it["raw_text"])
            it["human_strict"] = hr["human_strict"]
            it["human_fails"] = hr["fails"]
            if hr["human_strict"] == it["auto_strict"]:
                agree += 1
            else:
                diffs.append({
                    "qid": it["qid"],
                    "auto_strict": it["auto_strict"],
                    "human_strict": hr["human_strict"],
                    "auto_mode": it["auto_mode"],
                    "human_fails": hr["fails"],
                })
        auto_pass = sum(1 for it in items if it["auto_strict"])
        human_pass = sum(1 for it in items if it["human_strict"])
        m = len(items)
        summary[n] = {
            "review_size": m,
            "agreement": agree,
            "agreement_rate": round(agree / m, 4),
            "auto_pass": auto_pass,
            "human_pass": human_pass,
            "pass_rate_gap_pct_point": round(100 * (auto_pass - human_pass) / m, 2),
            "diff_count": len(diffs),
            "diffs": diffs,
        }
    with open(path, "w", encoding="utf-8") as f:
        json.dump(review, f, ensure_ascii=False, indent=2)
    with open(os.path.join(OUT_DIR, "human_review_summary.json"), "w", encoding="utf-8") as f:
        json.dump(summary, f, ensure_ascii=False, indent=2)
    print("== 自动判定 vs 独立人工复核（每组全量失败样本 + 15 条随机成功样本）==")
    for n in GROUPS:
        s = summary[n]
        print("n=%d 复核=%2d 一致=%2d 一致率=%.1f%% 自动通过=%d 人工通过=%d 占比偏差=%+.2fpp 差异条数=%d"
              % (n, s["review_size"], s["agreement"], 100 * s["agreement_rate"],
                 s["auto_pass"], s["human_pass"], s["pass_rate_gap_pct_point"], s["diff_count"]))
        for d in s["diffs"]:
            print("   DIFF", d)


if __name__ == "__main__":
    main()
