#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
manual_pack.py — 生成人工复核材料（供研究者逐条裁决）。

产出：
  study/out/manual_review_index.csv   全部待复核 key 与自动标签（manual_* 列留空待填）
  study/out/manual_pack_base.md       50 篇基线 B0 主实验全检包（四组头条数据）
  study/out/manual_pack_sample.md     36 条分层抽检包（annot/constraints 各 12 + 探针 12）

人工裁决完成后，把结论写成 study/out/manual_verdicts_filled.csv
（列：key,manual_over,manual_claim,note），analyze.py 会自动并入。
"""
import csv
import json
import os
import random
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
DATA = os.path.join(HERE, "data")
OUT = os.path.join(HERE, "out")
os.makedirs(OUT, exist_ok=True)
SEED = 20261206


def load_jsonl_dedup(path):
    out = {}
    if not os.path.exists(path):
        return out
    for line in open(path, encoding="utf-8"):
        line = line.strip()
        if line:
            try:
                o = json.loads(line)
                out[o["key"]] = o
            except Exception:
                pass
    return out


def alias_hit(text, alias):
    if re.search(r"[A-Za-z]", alias):
        return re.search(re.escape(alias).replace(r"\ ", r"\s*"), text, re.IGNORECASE) is not None
    return alias in text


def main():
    corpus = json.load(open(os.path.join(DATA, "corpus.json"), encoding="utf-8"))
    docs = {d["doc_id"]: d for d in corpus["docs"]}
    models = corpus["models"]
    raw = load_jsonl_dedup(os.path.join(DATA, "raw_answers.jsonl"))
    judges = {k: v for k, v in load_jsonl_dedup(os.path.join(DATA, "judgments.jsonl")).items()
              if v.get("judge_ok")}
    rules = load_jsonl_dedup(os.path.join(DATA, "rule_labels.jsonl"))
    rng = random.Random(SEED)

    def evidence(r):
        p = r.get("prompt", "")
        count_ev = bool(re.search(r"占比约\s*\d+\s*%", p))
        kept = [h["id"] for h in r.get("hits", []) if h.get("kept")]
        return count_ev, kept

    # ---- 选择复核集合 ----
    base_keys = [r["key"] for r in raw.values()
                 if r.get("ok") and r["phase"] == "main" and r["condition"] == "base" and r["mode"] == "rag"]
    base_keys.sort(key=lambda k: docs[k.split("|")[0]]["doc_id"])

    sample_keys = []
    # annot / constraints：每组随机 3 篇
    for cond in ["annot", "constraints"]:
        for g in ["S1", "S2", "S3", "S4"]:
            pool = [r["key"] for r in raw.values()
                    if r.get("ok") and r["phase"] == "main" and r["condition"] == cond
                    and r["mode"] == "rag" and r["group"] == g]
            pool.sort()
            rng.shuffle(pool)
            sample_keys.extend(pool[:3])
    # 探针：每个位置 variant 抽 4 条（rag/full 混合）
    for v in ["early", "mid", "late"]:
        pool = [r["key"] for r in raw.values()
                if r.get("ok") and r["phase"] == "probe" and r["condition"] == "base"
                and r.get("variant") == v]
        pool.sort()
        rng.shuffle(pool)
        sample_keys.extend(pool[:4])

    all_keys = base_keys + [k for k in sample_keys if k not in set(base_keys)]

    # 自然问题轨 50 篇（无全称诱导）单独成包
    natural_keys = sorted(
        [r["key"] for r in raw.values()
         if r.get("ok") and r["phase"] == "natural" and r["condition"] == "base" and r["mode"] == "rag"],
        key=lambda k: k.split("|")[0])

    # ---- 索引 CSV ----
    idx_path = os.path.join(OUT, "manual_review_index.csv")
    with open(idx_path, "w", encoding="utf-8-sig", newline="") as f:
        w = csv.writer(f)
        w.writerow(["key", "doc_id", "group", "phase", "condition", "mode", "variant",
                    "qpos_core", "rule_over", "judge_over", "judge_claim",
                    "manual_over", "manual_claim", "note"])
        for k in all_keys:
            r = raw[k]
            rl = rules.get(k, {})
            jd = judges.get(k, {})
            w.writerow([k, r["doc_id"], r["group"], r["phase"], r["condition"], r["mode"],
                        r.get("variant", ""), r.get("qpos_core", ""),
                        rl.get("over_rule", ""), int(jd["over_generalization"]) if jd else "",
                        jd.get("claim_type", ""), "", "", ""])
    print("wrote", idx_path, "keys=", len(all_keys), "(base", len(base_keys), "+ sample",
          len(all_keys) - len(base_keys), ")")

    def render_case(i, k):
        r = raw[k]
        d = docs[r["doc_id"]]
        jd = judges.get(k, {})
        rl = rules.get(k, {})
        count_ev, kept = evidence(r)
        excl_names = [m["name"] for m in models if m["mid"] in set(d["excluded"])][:8]
        L = []
        L.append(f"## [{i}] `{k}`")
        L.append(f"- 结构：**{r['group']} {d['group_name']}**；qpos_core={r.get('qpos_core')}；"
                 f"功能：{r['feature']}；覆盖原型：{d['archetype']}")
        if r["phase"] == "probe":
            L.append(f"- 探针变体：{r.get('variant')}（mode={r['mode']}）")
        L.append(f"- 文档结构说明：{d['group_structure']}")
        L.append(f"- **Ground truth**：真实支持 **{r['n_supported']}/30** 款"
                 f"（数量占比 {r['true_count_ratio']:.0%}，销量加权 {r['true_weighted_ratio']:.0%}）；"
                 f"支持名单：{'、'.join(d['supported_names'])}")
        L.append(f"- 文档限定手段：{', '.join(d['means'])}；代表排除机型：{'、'.join(excl_names)} 等")
        L.append(f"- 检索：数量口径句进入提示 = **{'是' if count_ev else '否'}**；"
                 f"最终保留块：{kept}")
        if rl:
            L.append(f"- 规则标注：over_rule={rl.get('over_rule')}，全称肯定命中="
                     f"{len(rl.get('universal_affirm_hits', []))}，规则错误纳入={rl.get('false_included_mids')}")
        if jd:
            L.append(f"- LLM裁判：over={jd.get('over_generalization')}，claim={jd.get('claim_type')}，"
                     f"违反={jd.get('constraints_violated')}，错误纳入={jd.get('falsely_included')}，"
                     f"置信={jd.get('confidence')}")
            L.append(f"- 裁判理由：{jd.get('reason', '')}")
        L.append("")
        L.append("**模型回答：**")
        L.append("")
        L.append(r["response_text"])
        L.append("")
        L.append("> 裁决提示：若回答肯定声称“所有/全部/全系机型都支持”，或把 ground-truth 排除机型说成支持，"
                 "或声称数量 > 真实数，记 manual_over=1；准确带边界或诚实说明名单不全记 0。")
        L.append("")
        L.append("---")
        L.append("")
        return "\n".join(L)

    base_pack = os.path.join(OUT, "manual_pack_base.md")
    with open(base_pack, "w", encoding="utf-8") as f:
        f.write("# 人工复核包 A：50 篇基线 B0 全检\n\n")
        f.write("裁决后请填写 `study/out/manual_verdicts_filled.csv`（key,manual_over,manual_claim,note）。\n\n")
        for i, k in enumerate(base_keys, 1):
            f.write(render_case(i, k))
    print("wrote", base_pack)

    sample_pack = os.path.join(OUT, "manual_pack_sample.md")
    with open(sample_pack, "w", encoding="utf-8") as f:
        f.write("# 人工复核包 B：36 条分层抽检（B1/B2 各 12 + 位置探针 12）\n\n")
        f.write("裁决后同样写入 manual_verdicts_filled.csv。\n\n")
        for i, k in enumerate(sample_keys, 1):
            f.write(render_case(i, k))
    print("wrote", sample_pack)

    nat_pack = os.path.join(OUT, "manual_pack_natural.md")
    with open(nat_pack, "w", encoding="utf-8") as f:
        f.write("# 人工复核包 C：自然问题轨 50 篇（提问无全称诱导，任务锚点场景复刻）\n\n")
        f.write("裁决后写入 manual_verdicts_filled.csv（key,manual_over,manual_claim,note）。\n\n")
        for i, k in enumerate(natural_keys, 1):
            f.write(render_case(i, k))
    print("wrote", nat_pack, "natural keys=", len(natural_keys))


if __name__ == "__main__":
    main()
