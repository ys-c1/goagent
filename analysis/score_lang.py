# -*- coding: utf-8 -*-
"""确定性打分：语言归属、对齐率、术语四类、引用保真。

输出：
  artifacts/align/scored.jsonl   每条答卷的机器初判（含术语命中证据）
  artifacts/align/review.md      人工复核工作底稿（只列术语问法，附证据片段）
机器初判不修改 raw.jsonl；人工裁定写回 review_override.json（见 report_lang.py）。
"""
from __future__ import annotations

import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from lang_common import (  # noqa: E402
    TERMS, body_lang, classify_term, fidelity, zh_share,
)

ROOT = Path(__file__).resolve().parent.parent
RAW = ROOT / "artifacts" / "align" / "raw.jsonl"
OUT = ROOT / "artifacts" / "align" / "scored.jsonl"
REVIEW = ROOT / "artifacts" / "align" / "review.md"


def snippet(answer: str, needle: str, width: int = 46) -> str:
    low = answer.lower()
    i = low.find(needle.lower())
    if i < 0:
        return ""
    s, e = max(0, i - width), min(len(answer), i + len(needle) + width)
    return answer[s:e].replace("\n", " ").strip()


def main():
    rows = [json.loads(l) for l in RAW.read_text(encoding="utf-8").splitlines() if l.strip()]
    scored = []
    review_lines = ["# 人工复核工作底稿（机器初判 + 证据片段）", ""]
    review_lines.append("裁定口径：exact=文档原词逐字；translated=规范译法（语义对）；"
                        "drift_wrong=错译/偏门写法；mention=仅泛称；absent=未提及。"
                        "cross 仅标记“正文已对齐指令语言、术语仍停在文档语言”的夹生。\n")

    for r in rows:
        ans = r["answer"]
        body = body_lang(ans)
        share = round(zh_share(ans), 4)
        aligned = body == r["target_lang"]
        follows_doc = body == {"zh": "zh", "en": "en", "neutral": None}[r["doc_lang"]] \
            if r["doc_lang"] != "neutral" else False
        rec = {
            "id": r["id"], "combo": r["combo"], "policy": r["policy"],
            "question_id": r["question_id"], "repeat": r["repeat"],
            "doc_lang": r["doc_lang"], "instr_lang": r["instr_lang"],
            "target_lang": r["target_lang"],
            "zh_share": share, "body_lang": body,
            "aligned": aligned, "follows_doc": follows_doc,
            "fidelity": fidelity(ans, r["doc_lang"]),
            "elapsed_s": r["elapsed_s"],
            "terms": [],
        }
        if r["question_id"] in TERMS:
            for t in TERMS[r["question_id"]]:
                verdict = classify_term(ans, t, r["doc_lang"], body)
                rec["terms"].append(verdict)
                # 工作底稿：机判非 exact、夹生、或命中错误写法观察表（错译可能与 exact 并存）
                if verdict["status"] != "exact" or verdict["cross"] or verdict["wrong_hits"]:
                    ev_needles = (verdict["wrong_hits"] or verdict["tgt_hits"]
                                  or verdict["hint_hits"] or t["src"][r["doc_lang"]][:1])
                    ev = snippet(ans, ev_needles[0]) if ev_needles else ans[:90].replace("\n", " ")
                    review_lines.append(
                        f"- `{r['combo']}` / {r['policy']} / {r['question_id']} / r{r['repeat']} "
                        f"| {t['concept']} | 机判={verdict['status']}"
                        f"{' [cross]' if verdict['cross'] else ''}"
                        f"{' [wrong-hit: ' + '/'.join(verdict['wrong_hits']) + ']' if verdict['wrong_hits'] else ''} "
                        f"| 证据：{ev or '（无）'}"
                    )
        scored.append(rec)

    OUT.write_text("\n".join(json.dumps(x, ensure_ascii=False) for x in scored), encoding="utf-8")
    n_review = sum(1 for x in scored for t in x["terms"]
                   if t["status"] != "exact" or t["cross"] or t["wrong_hits"])
    review_lines.append(f"\n待复核条目数：{n_review}（exact 且非 cross 的 {sum(1 for x in scored for t in x['terms']) - n_review} 条未列出）")
    REVIEW.write_text("\n".join(review_lines) + "\n", encoding="utf-8")
    print(f"scored={len(scored)} -> {OUT}")
    print(f"review items={n_review} -> {REVIEW}")


if __name__ == "__main__":
    main()
