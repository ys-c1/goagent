# -*- coding: utf-8 -*-
"""分析四组实验结果。

输出：
1) 每组两级一致率（严格形态 / 下游可解析），含 Wilson 95% 区间
2) 失败形态分类统计
3) 预算反解：示例数可用区间，上界由内容预算决定
4) 人工复核样本清单与自动/人工偏差表
"""

import json
import math
import os
import random
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from materials import build_questions, EXAMPLES
from prompt_budget import estimate_tokens, example_token_sizes, budget_table

RAW_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "raw")
OUT_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "artifacts", "experiment")
GROUPS = [1, 2, 4, 6]
N_SAMPLE = 100
REVIEW_SEED = 20261207


def load(n: int) -> list:
    path = os.path.join(RAW_DIR, "n%d.jsonl" % n)
    rows = []
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if line:
                rows.append(json.loads(line))
    order = {q["qid"]: i for i, q in enumerate(build_questions())}
    rows.sort(key=lambda r: order[r["qid"]])
    return rows


def wilson(k: int, n: int, z: float = 1.96) -> tuple:
    if n == 0:
        return (0.0, 0.0)
    p = k / n
    d = 1 + z * z / n
    c = p + z * z / (2 * n)
    h = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n))
    return ((c - h) / d, (c + h) / d)


def judge(text: str) -> dict:
    """两级判定 + 失败形态。"""
    t = (text or "").strip()
    if not t:
        return {"strict": False, "parseable": False, "mode": "empty_or_error"}
    fenced = t.startswith("```")
    body = t
    if fenced:
        body = body.removeprefix("```json").removeprefix("```").removesuffix("```").strip()
    try:
        obj = json.loads(body)
        valid_obj = isinstance(obj, dict) and isinstance(obj.get("answer"), str) \
            and isinstance(obj.get("cite"), list) and all(isinstance(x, str) for x in obj.get("cite", []))
    except json.JSONDecodeError:
        # 退化到仓库 ExtractJSON 的宽松口径：取首个 { 到末个 }
        i, j = t.find("{"), t.rfind("}")
        if i >= 0 and j > i:
            try:
                obj = json.loads(t[i:j + 1])
                valid_obj = isinstance(obj, dict) and isinstance(obj.get("answer"), str) \
                    and isinstance(obj.get("cite"), list) and all(isinstance(x, str) for x in obj.get("cite", []))
                if valid_obj:
                    return {"strict": False, "parseable": True, "mode": "json_embedded_in_prose"}
            except json.JSONDecodeError:
                pass
        return {"strict": False, "parseable": False, "mode": "unparseable"}
    if not valid_obj:
        return {"strict": False, "parseable": False, "mode": "schema_field_wrong"}
    if fenced:
        return {"strict": False, "parseable": True, "mode": "fenced_json"}
    if t != body or len(t) != len(body):
        return {"strict": False, "parseable": True, "mode": "json_with_surroundings"}
    return {"strict": True, "parseable": True, "mode": "clean_json"}


def group_stats(rows: list) -> dict:
    verdicts = [judge(r["raw_text"]) for r in rows]
    k_strict = sum(v["strict"] for v in verdicts)
    k_parse = sum(v["parseable"] for v in verdicts)
    modes = {}
    for v in verdicts:
        modes[v["mode"]] = modes.get(v["mode"], 0) + 1
    err = sum(1 for r in rows if r.get("error"))
    trunc = sum(1 for r in rows if r.get("stop_reason") == "max_tokens")
    # 剔除输出截断后的条件一致率：隔离“输出预算耗尽”与“格式自由发挥”两个效应
    nontrunc = [r for r in rows if r.get("stop_reason") != "max_tokens"]
    nt_verdicts = [judge(r["raw_text"]) for r in nontrunc]
    nt_strict = sum(v["strict"] for v in nt_verdicts)
    return {
        "n": rows[0]["n"],
        "total": len(rows),
        "strict_k": k_strict,
        "strict_rate": k_strict / len(rows),
        "strict_wilson": wilson(k_strict, len(rows)),
        "parse_k": k_parse,
        "parse_rate": k_parse / len(rows),
        "parse_wilson": wilson(k_parse, len(rows)),
        "nontruncated_n": len(nontrunc),
        "strict_rate_excluding_truncation": (nt_strict / len(nontrunc)) if nontrunc else 0.0,
        "modes": modes,
        "errors": err,
        "output_truncated": trunc,
        "verdicts": verdicts,
    }


def token_stats(rows: list) -> dict:
    est = [r["prompt_est_tokens"] for r in rows]
    # 网关启用 prompt caching：真实输入 = 未命中 input_tokens + 命中读取 cache_read_input_tokens
    total_in, uncached_in, cached_in, out = [], [], [], []
    for r in rows:
        u = r.get("usage")
        if not u:
            continue
        cached = u.get("cache_read_input_tokens", 0) or 0
        uncached_in.append(u["input_tokens"])
        cached_in.append(cached)
        total_in.append(u["input_tokens"] + cached)
        out.append(u["output_tokens"])
    return {
        "est_input_min": min(est), "est_input_max": max(est), "est_input_mean": sum(est) / len(est),
        "real_total_input_min": min(total_in), "real_total_input_max": max(total_in),
        "real_total_input_mean": sum(total_in) / len(total_in),
        "uncached_input_mean": sum(uncached_in) / len(uncached_in),
        "cached_read_mean": sum(cached_in) / len(cached_in),
        "cache_hit_records": sum(1 for x in cached_in if x > 0),
        "output_mean": sum(out) / len(out), "output_max": max(out),
    }


def feasible_interval(total_budget: int, real_question_tokens: int) -> dict:
    """反解 n 的可用区间：累计示例 token + 真实段 <= 总预算。"""
    rows = budget_table(total_budget, real_question_tokens)
    fit_ns = [r["n"] for r in rows if r["fits"]]
    return {
        "total_budget": total_budget,
        "real_question_tokens": real_question_tokens,
        "feasible_n": [min(fit_ns), max(fit_ns)] if fit_ns else None,
        "upper_bound_n": max(fit_ns) if fit_ns else 0,
        "rows": rows,
    }


def build_review_sets(all_stats: dict) -> dict:
    """每组：全部失败样本 + 随机补足到 25 条成功样本，供人工复核。"""
    rng = random.Random(REVIEW_SEED)
    review = {}
    for n in GROUPS:
        rows = load(n)
        verdicts = all_stats[n]["verdicts"]
        fails = [r for r, v in zip(rows, verdicts) if not v["strict"]]
        passes = [r for r, v in zip(rows, verdicts) if v["strict"]]
        pick_pass = rng.sample(passes, min(15, len(passes)))
        chosen = fails + pick_pass
        review[n] = [{
            "qid": r["qid"],
            "auto_mode": judge(r["raw_text"])["mode"],
            "auto_strict": judge(r["raw_text"])["strict"],
            "raw_text": r["raw_text"],
            "gold_cite": r["gold_cite"],
            # 人工列留空，由复核者填 human_strict / human_note
            "human_strict": None,
            "human_note": "",
        } for r in chosen]
    return review


def mcnemar_p(b: int, c: int) -> float:
    """配对二分类的 McNemar 精确检验（对不一致对做二项检验，p=0.5）。"""
    from math import comb
    n = b + c
    if n == 0:
        return 1.0
    k = min(b, c)
    # 双侧：P(X<=k)*2，X~Binomial(n,0.5)
    tail = sum(comb(n, i) for i in range(0, k + 1)) / (2 ** n)
    return min(1.0, 2 * tail)


def paired_transitions(all_rows: dict) -> list:
    """同 qid 相邻组间严格判定的转移矩阵 + McNemar。"""
    out = []
    for a, b in zip(GROUPS, GROUPS[1:]):
        va = {r["qid"]: judge(r["raw_text"])["strict"] for r in all_rows[a]}
        vb = {r["qid"]: judge(r["raw_text"])["strict"] for r in all_rows[b]}
        both1 = sum(1 for q in va if va[q] and vb[q])
        both0 = sum(1 for q in va if not va[q] and not vb[q])
        a0_b1 = sum(1 for q in va if not va[q] and vb[q])  # 失败→成功
        a1_b0 = sum(1 for q in va if va[q] and not vb[q])  # 成功→失败
        out.append({
            "from_n": a, "to_n": b,
            "fail_to_pass": a0_b1, "pass_to_fail": a1_b0,
            "pass_both": both1, "fail_both": both0,
            "mcnemar_p": round(mcnemar_p(a0_b1, a1_b0), 4),
        })
    # 分解 pass->fail：目标组里有多少是输出预算截断导致
    for t in out:
        b_rows = {r["qid"]: r for r in all_rows[t["to_n"]]}
        va = {r["qid"]: judge(r["raw_text"])["strict"] for r in all_rows[t["from_n"]]}
        vb = {r["qid"]: judge(r["raw_text"])["strict"] for r in all_rows[t["to_n"]]}
        p2f_qids = [q for q in va if va[q] and not vb[q]]
        t["pass_to_fail_due_to_truncation"] = sum(
            1 for q in p2f_qids if b_rows[q].get("stop_reason") == "max_tokens")
        t["pass_to_fail_due_to_prose"] = len(p2f_qids) - t["pass_to_fail_due_to_truncation"]
    return out


def main() -> None:
    os.makedirs(OUT_DIR, exist_ok=True)
    all_rows = {n: load(n) for n in GROUPS}
    all_stats = {}
    report = {"groups": {}, "token_stats": {}, "budget": {}, "consistency_trend": []}
    for n in GROUPS:
        rows = all_rows[n]
        assert len(rows) == N_SAMPLE, "n=%d only %d rows" % (n, len(rows))
        st = group_stats(rows)
        all_stats[n] = st
        report["groups"][n] = {k: v for k, v in st.items() if k != "verdicts"}
        report["token_stats"][n] = token_stats(rows)
        report["consistency_trend"].append({
            "n": n,
            "strict_rate": round(st["strict_rate"], 4),
            "strict_ci": [round(st["strict_wilson"][0], 4), round(st["strict_wilson"][1], 4)],
            "parse_rate": round(st["parse_rate"], 4),
        })
    report["paired_transitions"] = paired_transitions(all_rows)

    # 预算反解：真实段取 100 条里最大的（问题+上下文），保证上界是保守上界
    qs = build_questions()
    tight = max(estimate_tokens(q["context"] + q["question"]) for q in qs)
    avg = sum(estimate_tokens(q["context"] + q["question"]) for q in qs) / len(qs)
    report["budget"]["per_example_tokens"] = example_token_sizes()
    report["budget"]["real_segment_tightest"] = tight
    report["budget"]["real_segment_mean"] = round(avg, 1)
    report["budget"]["scenarios"] = {
        "B=400 (repo default)": feasible_interval(400, tight),
        "B=600": feasible_interval(600, tight),
        "B=800": feasible_interval(800, tight),
    }

    review = build_review_sets(all_stats)
    report["human_review_plan"] = {
        str(n): {"review_size": len(review[n]), "all_failures_included": True} for n in GROUPS
    }
    with open(os.path.join(OUT_DIR, "analysis.json"), "w", encoding="utf-8") as f:
        json.dump(report, f, ensure_ascii=False, indent=2)
    with open(os.path.join(OUT_DIR, "human_review.json"), "w", encoding="utf-8") as f:
        json.dump(review, f, ensure_ascii=False, indent=2)

    # 控制台摘要
    print("== 格式一致率（每组 100 条，单次调用，温度 0.3）==")
    for n in GROUPS:
        g = report["groups"][n]
        ci = g["strict_wilson"]
        print("n=%d 严格 %2d/100=%5.1f%%  Wilson95%%=[%.1f%%, %.1f%%]  可解析 %2d/100=%5.1f%%  modes=%s errs=%d"
              % (n, g["strict_k"], 100 * g["strict_rate"], 100 * ci[0], 100 * ci[1],
                 g["parse_k"], 100 * g["parse_rate"], g["modes"], g["errors"]))
    print("\n== 输入 token（真实 usage，含缓存命中读取）==")
    for n in GROUPS:
        t = report["token_stats"][n]
        print("n=%d total_input mean=%.0f range=[%d,%d] cache_hits=%d output_mean=%.0f"
              % (n, t["real_total_input_mean"], t["real_total_input_min"],
                 t["real_total_input_max"], t["cache_hit_records"], t["output_mean"]))
    print("\n== 预算反解（最紧真实段 %d tokens，单示例 token=%s）==" % (tight, report["budget"]["per_example_tokens"]))
    for name, sc in report["budget"]["scenarios"].items():
        print("%s 可行 n 区间=%s 上界=%d" % (name, sc["feasible_n"], sc["upper_bound_n"]))
        for r in sc["rows"]:
            print("   n=%d 示例累计=%4d 真实段=%3d 剩余=%5d fits=%s"
                  % (r["n"], r["example_tokens_cum"], r["real_content_tokens"],
                     r["remaining_for_context_and_output"], r["fits"]))
    print("\n人工复核清单 ->", os.path.join(OUT_DIR, "human_review.json"))


if __name__ == "__main__":
    main()
