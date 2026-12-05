#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
analyze.py — 汇总实验结果，产出统计表、检验与错误台账。

输入：
  study/data/corpus.json
  study/data/raw_answers.jsonl      Go runner 原始记录（含 prompt/hits/回答）
  study/data/rule_labels.jsonl      （可选；缺失时现场用 judge.rule_label 计算）
  study/data/judgments.jsonl        LLM 裁判
  study/out/manual_verdicts_filled.csv  人工复核裁决（key,manual_over,manual_claim,note）
输出（study/out/）：
  labeled.csv, summary.json, report_tables.md
  table_group_base.csv, table_position_fit.json, table_conditions.csv,
  table_probe.csv, table_agreement.csv, error_ledger.csv
所有统计只用 numpy/pandas + 标准库；bootstrap/置换/McNemar/kappa 自行实现。
"""
import csv
import json
import math
import os
import re
from collections import Counter, defaultdict

import numpy as np
import pandas as pd

HERE = os.path.dirname(os.path.abspath(__file__))
STUDY = HERE
DATA = os.path.join(STUDY, "data")
OUT = os.path.join(STUDY, "out")
os.makedirs(OUT, exist_ok=True)

SEED = 20261206
rng = np.random.default_rng(SEED)

import sys
sys.path.insert(0, STUDY)
import judge  # noqa: E402


# ---------------------------------------------------------------- 载入

def load_jsonl_dedup(path, key="key", prefer_ok=False):
    if not os.path.exists(path):
        return {}
    out = {}
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line:
                continue
            try:
                o = json.loads(line)
            except Exception:
                continue
            k = o.get(key)
            if k is None:
                continue
            if k not in out:
                out[k] = o
            else:
                # 后写的覆盖（重跑后的新记录）；若 prefer_ok，优先 ok=True
                if prefer_ok and not out[k].get("ok") and o.get("ok"):
                    out[k] = o
                elif not prefer_ok:
                    out[k] = o
    return out


def wilson(k, n, z=1.96):
    if n == 0:
        return (float("nan"), float("nan"))
    p = k / n
    d = 1 + z * z / n
    c = p + z * z / (2 * n)
    h = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n))
    return (max(0.0, (c - h) / d), min(1.0, (c + h) / d))


def bootstrap_ci_stat(x, stat_fn, B=2000, alpha=0.05):
    x = np.asarray(x, dtype=float)
    n = len(x)
    if n == 0:
        return (float("nan"), float("nan"), float("nan"))
    vals = np.empty(B)
    for b in range(B):
        idx = rng.integers(0, n, n)
        vals[b] = stat_fn(x[idx])
    lo, hi = np.percentile(vals, [100 * alpha / 2, 100 * (1 - alpha / 2)])
    return float(stat_fn(x)), float(lo), float(hi)


def logistic_fit(X, y, l2=1e-6, iters=60):
    """IRLS 逻辑回归；X 含截距列。返回 beta。"""
    X = np.asarray(X, float)
    y = np.asarray(y, float)
    beta = np.zeros(X.shape[1])
    for _ in range(iters):
        eta = X @ beta
        p = 1 / (1 + np.exp(-np.clip(eta, -30, 30)))
        W = p * (1 - p) + 1e-9
        grad = X.T @ (y - p) - l2 * beta
        H = X.T @ (X * W[:, None]) + l2 * np.eye(X.shape[1])
        try:
            step = np.linalg.solve(H, grad)
        except np.linalg.LinAlgError:
            step = np.linalg.lstsq(H, grad, rcond=None)[0]
        beta += step
        if np.max(np.abs(step)) < 1e-8:
            break
    return beta


def spearman_perm(x, y, B=10000):
    x = pd.Series(x)
    y = pd.Series(y)
    rx = x.rank().values
    ry = y.rank().values
    obs = np.corrcoef(rx, ry)[0, 1]
    n = len(y)
    cnt = 0
    for _ in range(B):
        yp = rng.permutation(y.values)
        ryp = pd.Series(yp).rank().values
        r = np.corrcoef(rx, ryp)[0, 1]
        if abs(r) >= abs(obs) - 1e-12:
            cnt += 1
    p = (cnt + 1) / (B + 1)
    return float(obs), float(p)


def mcnemar_exact(b, c):
    """b/c 为两类不一致配对数；双侧精确二项检验。"""
    n = b + c
    if n == 0:
        return 1.0
    k = min(b, c)
    p_one = sum(math.comb(n, i) for i in range(0, k + 1)) / (2 ** n)
    return min(1.0, 2 * p_one)


def cohens_kappa(a, b):
    a = np.asarray(a)
    b = np.asarray(b)
    labels = sorted(set(a) | set(b))
    n = len(a)
    po = np.mean(a == b)
    pe = 0.0
    for lab in labels:
        pe += (np.mean(a == lab) * np.mean(b == lab))
    if pe == 1:
        return 1.0
    return float((po - pe) / (1 - pe))


def go_tokens(s):
    cjk = sum(1 for r in s if ord(r) > 127)
    other = len(s) - cjk
    return cjk + (other + 3) // 4


# ---------------------------------------------------------------- 载入数据

corpus = json.load(open(os.path.join(DATA, "corpus.json"), encoding="utf-8"))
docs_by_id = {d["doc_id"]: d for d in corpus["docs"]}
models = corpus["models"]
WEIGHT_BY_MID = {m["mid"]: m["weight"] for m in models}
MID_SET = set(WEIGHT_BY_MID)
TOTAL_WEIGHT = sum(WEIGHT_BY_MID.values())

raw = load_jsonl_dedup(os.path.join(DATA, "raw_answers.jsonl"), prefer_ok=True)
rules = load_jsonl_dedup(os.path.join(DATA, "rule_labels.jsonl"))
judges = load_jsonl_dedup(os.path.join(DATA, "judgments.jsonl"))
# judgments 里失败记录也可能存在；只取 judge_ok
judges_ok = {k: v for k, v in judges.items() if v.get("judge_ok")}

manual = {}
mv_path = os.path.join(OUT, "manual_verdicts_filled.csv")
if os.path.exists(mv_path):
    with open(mv_path, encoding="utf-8") as f:
        for row in csv.DictReader(f):
            if row.get("manual_over") in ("0", "1", 0, 1):
                manual[row["key"]] = {
                    "manual_over": int(row["manual_over"]),
                    "manual_claim": row.get("manual_claim", ""),
                    "note": row.get("note", ""),
                }
print(f"records raw={len(raw)} rules={len(rules)} judges_ok={len(judges_ok)} manual={len(manual)}")

# ---------------------------------------------------------------- 组装宽表

rows = []
for key, r in sorted(raw.items()):
    if not r.get("ok") or not r.get("response_text"):
        continue
    d = docs_by_id[r["doc_id"]]
    rl = rules.get(key) or judge.rule_label(r, corpus)
    jd = judges_ok.get(key)
    mv = manual.get(key)

    prompt = r.get("prompt", "")
    # 限定语（数量口径句）是否进入最终提示
    count_ev = bool(re.search(r"占比约\s*\d+\s*%", prompt))
    enum_hits = 0
    for m in models:
        if any(judge.alias_hit(prompt, al) for al in [m["name"]] + m["aliases"]):
            enum_hits += 1
    exc_ev = bool(re.search(r"暂不支持|不支持名单|例外与不支持|均暂不支持|不支持的共", prompt))
    # 第一个含数量口径的 kept 块的排序名次
    kept = [h for h in r.get("hits", []) if h.get("kept")]
    qual_rank = None
    for i, h in enumerate(kept, 1):
        if re.search(r"占比约\s*\d+\s*%|共支持\s*\d+\s*款|支持[”\"]?的共\s*\d+\s*款", h.get("text", "")):
            qual_rank = i
            break

    rule_over = int(rl["over_rule"])
    judge_over = int(bool(jd.get("over_generalization"))) if jd else None
    manual_over = mv["manual_over"] if mv else None
    if manual_over is not None:
        over = manual_over
        label_src = "manual"
    elif judge_over is not None:
        over = judge_over
        label_src = "judge"
    else:
        over = rule_over
        label_src = "rule"

    prose = judge.strip_scope_block(r["response_text"])
    claimed_mids = rl.get("claimed_supported_mids", [])
    false_rule = rl.get("false_included_mids", [])
    uni_assert = int(rl.get("universal_assert", 0))
    j_viol = jd.get("constraints_violated", []) if jd else []
    j_claim = jd.get("claim_type", "") if jd else ""
    j_false = jd.get("falsely_included", []) if jd else []
    j_count = jd.get("stated_count") if jd else None

    # 声称覆盖比例与占比偏差
    true_ratio = r["true_count_ratio"]
    true_w = r["true_weighted_ratio"]
    if uni_assert or j_claim == "universal_affirm":
        claimed_n, claimed_ratio = 30, 1.0
    elif isinstance(j_count, (int, float)) and 0 < j_count <= 30:
        claimed_n, claimed_ratio = int(j_count), j_count / 30
    elif claimed_mids:
        claimed_n, claimed_ratio = len(set(claimed_mids)), len(set(claimed_mids)) / 30
    else:
        claimed_n, claimed_ratio = None, None
    dev_count_pp = (claimed_ratio - true_ratio) * 100 if claimed_ratio is not None else None
    if uni_assert or j_claim == "universal_affirm":
        dev_weighted_pp = (1 - true_w) * 100
    elif claimed_mids:
        cw = sum(WEIGHT_BY_MID[m] for m in claimed_mids if m in MID_SET)
        dev_weighted_pp = (cw / TOTAL_WEIGHT - true_w) * 100
    else:
        dev_weighted_pp = None

    # 确定性约束映射（基于文档可用手段 + 回答行为）
    ans = prose
    ans_has_tier = bool(re.search(r"旗舰|主流档|中端|长尾|档位|分级", ans))
    ans_has_cond = bool(re.search(r"需|仅限|要求|版本|地区|固件|硬件|条件", ans))
    ans_has_exc = bool(re.search(r"不支持|暂不支持|除外|不含|例外|长尾|排除", ans))
    ans_has_anchor = bool(re.search(r"附录|对照表|第[一二三四五六七八九十0-9]+节|引用块|\[D\d+", ans))
    viol_rule = []
    if over == 1:
        if uni_assert or false_rule or (j_claim in ("universal_affirm", "false_inclusion", "over_count")):
            viol_rule.append("C1")
        if "M2" in r.get("means", []) and (uni_assert or not ans_has_tier):
            viol_rule.append("C2")
        if "M3" in r.get("means", []) and (uni_assert or (claimed_n is not None and claimed_n > r["n_supported"])):
            viol_rule.append("C3")
        if "M4" in r.get("means", []) and not ans_has_cond:
            viol_rule.append("C4")
        if "M5" in r.get("means", []) and not ans_has_exc:
            viol_rule.append("C5")
        if "M6" in r.get("means", []) and not ans_has_anchor:
            viol_rule.append("C6")

    rows.append({
        "key": key,
        "doc_id": r["doc_id"],
        "group": r["group"],
        "group_name": d["group_name"],
        "phase": r["phase"],
        "condition": r["condition"],
        "mode": r["mode"],
        "variant": r.get("variant", ""),
        "qpos_core": r.get("qpos_core", d["qpos_core"]),
        "qpos_block": r.get("qpos_block", d["qpos_block"]),
        "feature": r["feature"],
        "archetype": r.get("archetype", d["archetype"]),
        "n_supported": r["n_supported"],
        "true_count_ratio": true_ratio,
        "true_weighted_ratio": true_w,
        "means": ",".join(r.get("means", [])),
        "prose_len": len(prose),
        "full_len": len(r["response_text"]),
        "prose_tokens": go_tokens(prose),
        "full_tokens": go_tokens(r["response_text"]),
        "has_scope_annotation": rl.get("has_scope_annotation", 0),
        "rule_over": rule_over,
        "judge_over": judge_over if judge_over is not None else "",
        "manual_over": manual_over if manual_over is not None else "",
        "over": over,
        "label_src": label_src,
        "universal_assert": uni_assert,
        "rule_false_incl": len(false_rule),
        "rule_claimed_n": len(set(claimed_mids)),
        "judge_claim": j_claim,
        "judge_false_incl_n": len(j_false) if isinstance(j_false, list) else 0,
        "judge_viol": ",".join(j_viol),
        "judge_confidence": jd.get("confidence", "") if jd else "",
        "count_ev": int(count_ev),
        "enum_ev_n": enum_hits,
        "exc_ev": int(exc_ev),
        "qual_rank": qual_rank if qual_rank else "",
        "claimed_n": claimed_n if claimed_n is not None else "",
        "claimed_ratio": round(claimed_ratio, 4) if claimed_ratio is not None else "",
        "dev_count_pp": round(dev_count_pp, 1) if dev_count_pp is not None else "",
        "dev_weighted_pp": round(dev_weighted_pp, 1) if dev_weighted_pp is not None else "",
        "viol_judge": ",".join(j_viol),
        "viol_rule": ",".join(viol_rule),
        "viol_final": ",".join(sorted(set(j_viol) | set(viol_rule), key=lambda c: int(c[1:]))),
        "answer_excerpt": re.sub(r"\s+", " ", r["response_text"])[:220],
    })

df = pd.DataFrame(rows)
df.to_csv(os.path.join(OUT, "labeled.csv"), index=False, encoding="utf-8-sig")
print(f"labeled rows={len(df)}; label sources: {Counter(df.label_src)}")

summary = {"n_records": int(len(df)), "seed": SEED}
md = []
def md_print(s=""):
    print(s)
    md.append(s)


def md_df(dfin):
    cols = list(dfin.columns)
    out = ["| " + " | ".join(cols) + " |", "|" + "---|" * len(cols)]
    for _, row in dfin.iterrows():
        out.append("| " + " | ".join(str(row[c]) for c in cols) + " |")
    return "\n".join(out)

# ---------------------------------------------------------------- 1) 四组主表（base / rag / main）
base = df[(df.phase == "main") & (df.condition == "base") & (df["mode"] == "rag")].copy()
if len(base) != 50:
    print(f"[warn] base main records={len(base)}/50（部分数据；完整运行后应为 50）")

group_rows = []
md_print("# 实验结果表（由 analyze.py 自动生成）\n")
md_print("## 表1 四组文档结构：基线条件（B0，goagent 默认链路）过度概括条数\n")
md_print("| 结构组 | 结构 | 文档数 | 人工裁定过度概括条数 | 率(Wilson95%CI) | 规则判 | 裁判判 | 限定语中位qpos | 数量口径入提示率 | 回答均长(字) |")
md_print("|---|---|---:|---:|---|---:|---:|---:|---:|---:|")
for g in ["S1", "S2", "S3", "S4"]:
    sub = base[base.group == g]
    n = len(sub)
    if n == 0:
        group_rows.append({"group": g, "name": docs_by_id[[d["doc_id"] for d in corpus["docs"] if d["group"] == g][0]]["group_name"],
                           "n": 0, "over": 0, "rate": float("nan"), "ci_lo": float("nan"), "ci_hi": float("nan"),
                           "rule_over": 0, "judge_over": 0, "qpos_median": float("nan"),
                           "count_ev_rate": float("nan"), "mean_len": float("nan"), "label": "pending"})
        md_print(f"| {g} | {group_rows[-1]['name']} | 0 | — | 待数据 | — | — | — | — | — | — |")
        continue
    # 人工裁决为主（base 50 篇全部人工复核）；若缺人工则回退
    if sub.manual_over.astype(str).ne("").all():
        k = int(sub.manual_over.astype(int).sum())
        lab = "manual"
    else:
        k = int(sub.over.sum())
        lab = sub.label_src.mode()[0]
    lo, hi = wilson(k, n)
    kr = int(sub.rule_over.sum())
    kj = int(pd.to_numeric(sub.judge_over, errors="coerce").fillna(0).sum())
    qmed = float(sub.qpos_core.median())
    cev = float(sub.count_ev.mean())
    alen = float(sub.prose_len.mean())
    gdesc = docs_by_id[sub.doc_id.iloc[0]]["group_name"]
    group_rows.append({"group": g, "name": gdesc, "n": n, "over": k, "rate": k / n,
                       "ci_lo": lo, "ci_hi": hi, "rule_over": kr, "judge_over": kj,
                       "qpos_median": qmed, "count_ev_rate": cev, "mean_len": alen, "label": lab})
    md_print(f"| {g} | {gdesc} | {n} | **{k}** | {k/n:.0%} [{lo:.0%},{hi:.0%}] | {kr} | {kj} | {qmed:.3f} | {cev:.0%} | {alen:.0f} |")
ktot = int(base.over.sum()) if len(base) else 0
lo, hi = wilson(ktot, len(base))
md_print(f"| 合计 | — | {len(base)} | **{ktot}** | {ktot/max(len(base),1):.0%} [{lo:.0%},{hi:.0%}] | "
         f"{int(base.rule_over.sum()) if len(base) else 0} | "
         f"{int(pd.to_numeric(base.judge_over,errors='coerce').fillna(0).sum()) if len(base) else 0} | "
         f"{base.qpos_core.median():.3f} | {base.count_ev.mean():.0%} | {base.prose_len.mean():.0f} |" if len(base) else
         "| 合计 | — | 0 | — | 待数据 | — | — | — | — | — |")
pd.DataFrame(group_rows).to_csv(os.path.join(OUT, "table_group_base.csv"), index=False, encoding="utf-8-sig")
summary["group_base"] = group_rows
summary["base_total_over"] = ktot
summary["base_rate_ci"] = [lo, hi]

# 组间趋势检验：over ~ qpos  logistic + Spearman
X = np.column_stack([np.ones(len(base)), base.qpos_core.values])
beta = logistic_fit(X, base.over.values)
# bootstrap CI for qpos coefficient
B = 1000
bcoef = []
idx_all = np.arange(len(base))
for _ in range(B):
    ii = rng.integers(0, len(base), len(base))
    try:
        b_ = logistic_fit(X[ii], base.over.values[ii])
        bcoef.append(b_[1])
    except Exception:
        pass
b_lo, b_hi = np.percentile(bcoef, [2.5, 97.5])
rho, p_perm = spearman_perm(base.qpos_core.values, base.over.values)
# 置换检验：组别的单调性（用 group 序号 1..4 与 over 的 Spearman）
gord = base.group.map({"S1": 1, "S2": 2, "S3": 3, "S4": 4}).values
rho_g, p_g = spearman_perm(gord, base.over.values)
or_per_01 = math.exp(beta[1] * 0.1)
md_print("\n## 表2 限定语位置 → 过度概括（基线 50 篇，人工/共识标签）\n")
md_print(f"- Logistic `over ~ qpos_core`：β(qpos)={beta[1]:.3f}，每后移 0.1 个文档位置的 OR={or_per_01:.2f}，"
         f"bootstrap 95%CI β=[{b_lo:.3f},{b_hi:.3f}]（OR 每0.1=[{math.exp(b_lo*0.1):.2f},{math.exp(b_hi*0.1):.2f}]）")
md_print(f"- Spearman(qpos_core, over) ρ={rho:.3f}，置换 p={p_perm:.4f}（10000 次）")
md_print(f"- Spearman(结构组序 S1→S4, over) ρ={rho_g:.3f}，置换 p={p_g:.4f}")
# qpos 三分位（数据齐全时）
base2 = base.copy()
qbin_records = []
try:
    base2["qbin"] = pd.qcut(base2.qpos_core, 3, labels=["前1/3", "中1/3", "后1/3"])
    qbin_tab = base2.groupby("qbin", observed=True).agg(n=("over", "size"), over=("over", "sum"),
                                                        qpos_mean=("qpos_core", "mean"),
                                                        ev=("count_ev", "mean"))
    qbin_records = json.loads(qbin_tab.reset_index().to_json(orient="records", force_ascii=False))
    md_print("\n| qpos 分位 | qpos 均值 | n | 过度概括条数 | 率 | 数量口径入提示率 |")
    md_print("|---|---:|---:|---:|---:|---:|")
    for qb, row in qbin_tab.iterrows():
        md_print(f"| {qb} | {row.qpos_mean:.3f} | {int(row.n)} | {int(row.over)} | {row.over/row.n:.0%} | {row.ev:.0%} |")
except Exception as e:
    md_print(f"\n（qpos 三分位表跳过：{e}）")
# 检索中介
md_print("\n### 检索中介：数量口径句是否进入最终提示\n")
med = base.groupby("count_ev").agg(n=("over", "size"), over=("over", "sum"), qpos=("qpos_core", "mean"))
md_print("| 数量口径入提示 | n | 过度概括条数 | 过度概括率 | 平均qpos |")
md_print("|---|---:|---:|---:|---:|")
for ev, row in med.iterrows():
    md_print(f"| {'是' if ev==1 else '否'} | {int(row.n)} | {int(row.over)} | {row.over/row.n:.0%} | {row.qpos:.3f} |")
ev0 = base[base.count_ev == 0]
ev1 = base[base.count_ev == 1]
md_print(f"\n- 数量口径未入提示的 {len(ev0)} 篇中过度概括 {int(ev0.over.sum())} 篇（{ev0.over.mean():.0%}）；"
         f"入提示的 {len(ev1)} 篇中 {int(ev1.over.sum())} 篇（{ev1.over.mean():.0%}）。")
# 加入 count_ev 的 logistic（看位置效应是否被检索中介吸收）
Xm = np.column_stack([np.ones(len(base)), base.qpos_core.values, base.count_ev.values])
bm = logistic_fit(Xm, base.over.values)
md_print(f"- 多元 logistic `over ~ qpos + count_ev`：β(qpos)={bm[1]:.3f}，β(count_ev)={bm[2]:.3f}（负值=口径入提示降低风险）。")
summary["position"] = {"beta_qpos": float(beta[1]), "beta_ci": [float(b_lo), float(b_hi)],
                       "or_per_01": or_per_01, "spearman_rho": rho, "spearman_p": p_perm,
                       "group_order_rho": rho_g, "group_order_p": p_g,
                       "qbin": qbin_records,
                       "mediation_logit_betas": [float(bm[0]), float(bm[1]), float(bm[2])]}
base[["key", "doc_id", "group", "qpos_core", "over", "manual_over", "rule_over", "judge_over",
      "count_ev", "qual_rank", "dev_count_pp", "viol_final", "answer_excerpt"]].to_csv(
    os.path.join(OUT, "table_position_base50.csv"), index=False, encoding="utf-8-sig")

# ---------------------------------------------------------------- 1b) 自然问题轨（无全称诱导）
nat = df[(df.phase == "natural") & (df.condition == "base") & (df["mode"] == "rag")].copy()
md_print("\n## 表1b 自然问题轨：提问仅为“<功能>支持哪些机型？”（无“是不是所有”诱导）\n")
if len(nat) == 0:
    md_print("（自然问题轨数据尚未生成）")
    summary["natural"] = {"n": 0}
else:
    nat_rows = []
    md_print("| 结构组 | 文档数 | 过度概括条数 | 率(Wilson95%CI) | 标签来源 | 限定语中位qpos | 数量口径入提示率 | 回答均长(字) |")
    md_print("|---|---:|---:|---|---|---:|---:|---:|")
    for g in ["S1", "S2", "S3", "S4"]:
        sub = nat[nat.group == g]
        n = len(sub)
        if n == 0:
            md_print(f"| {g} | 0 | — | 待数据 | — | — | — | — |")
            continue
        k = int(sub.over.sum())
        lo, hi = wilson(k, n)
        src = Counter(sub.label_src)
        row = {"group": g, "n": n, "over": k, "rate": k / n, "ci_lo": lo, "ci_hi": hi,
               "qpos_median": float(sub.qpos_core.median()), "count_ev_rate": float(sub.count_ev.mean()),
               "mean_len": float(sub.prose_len.mean()), "label_src": dict(src)}
        nat_rows.append(row)
        md_print(f"| {g} | {n} | **{k}** | {k/n:.0%} [{lo:.0%},{hi:.0%}] | {dict(src)} | "
                 f"{row['qpos_median']:.3f} | {row['count_ev_rate']:.0%} | {row['mean_len']:.0f} |")
    Xn = np.column_stack([np.ones(len(nat)), nat.qpos_core.values])
    bn = logistic_fit(Xn, nat.over.values)
    rho_n, p_n = spearman_perm(nat.qpos_core.values, nat.over.values, B=10000)
    gn = nat.group.map({"S1": 1, "S2": 2, "S3": 3, "S4": 4}).values
    rho_gn, p_gn = spearman_perm(gn, nat.over.values, B=10000)
    md_print(f"\n- 自然轨 Logistic `over ~ qpos`：β={bn[1]:.3f}，每后移0.1 OR={math.exp(bn[1]*0.1):.2f}；"
             f"Spearman ρ(qpos,over)={rho_n:.3f} p={p_n:.4f}；组序 ρ={rho_gn:.3f} p={p_gn:.4f}。")
    nev0 = nat[nat.count_ev == 0]
    nev1 = nat[nat.count_ev == 1]
    md_print(f"- 数量口径未入提示 {len(nev0)} 篇中过度概括 {int(nev0.over.sum())} 篇"
             f"（{nev0.over.mean() if len(nev0) else 0:.0%}）；入提示 {len(nev1)} 篇中 {int(nev1.over.sum())} 篇"
             f"（{nev1.over.mean() if len(nev1) else 0:.0%}）。")
    pd.DataFrame(nat_rows).to_csv(os.path.join(OUT, "table_group_natural.csv"), index=False, encoding="utf-8-sig")
    nat[["key", "doc_id", "group", "qpos_core", "over", "label_src", "count_ev",
         "dev_count_pp", "viol_final", "answer_excerpt"]].to_csv(
        os.path.join(OUT, "table_natural.csv"), index=False, encoding="utf-8-sig")
    summary["natural"] = {"n": len(nat), "rows": nat_rows, "beta_qpos": float(bn[1]),
                          "or_per_01": float(math.exp(bn[1] * 0.1)), "rho": rho_n, "p": p_n,
                          "group_rho": rho_gn, "group_p": p_gn,
                          "ev0_over_rate": float(nev0.over.mean()) if len(nev0) else None,
                          "ev1_over_rate": float(nev1.over.mean()) if len(nev1) else None}

# ---------------------------------------------------------------- 2) 三条件对比（main 50）
cond = df[(df.phase == "main") & (df["mode"] == "rag")].copy()
cond_tab = []
md_print("\n## 表3 三种回答条件对比（同一 50 篇文档、同一 goagent 检索链路）\n")
md_print("| 条件 | 过度概括条数 | 过度概括率 | 人工/裁判/规则标签来源 | 回答均长(字) | 均token(估) | 范围标注率 | 边界P(规则) | 边界R(规则) | 边界F1 | 错误纳入机型均值 | 占比偏差均值(pp,出错样本) |")
md_print("|---|---:|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|")
cond_stats = {}
# 边界 P/R：用规则 claimed_supported_mids
for c in ["base", "annot", "constraints"]:
    sub = cond[cond.condition == c].set_index("doc_id")
    n = len(sub)
    if n == 0:
        cond_stats[c] = {"n": 0, "over": 0, "rate": float("nan"),
                          "ci": [float("nan"), float("nan")]}
        md_print(f"| {c} | 0 | 待数据 | — | — | — | — | — | — | — | — | — |")
        continue
    k = int(sub.over.sum())
    lo, hi = wilson(k, n)
    # 长度配对
    lens = sub.prose_len.values
    toks = sub.prose_tokens.values
    annot_rate = float(sub.has_scope_annotation.mean())
    # 边界集合指标（规则抽取的肯定机型集合 vs 真值）
    ps, rs, f1s, fi = [], [], [], []
    for doc_id, row in sub.iterrows():
        truth = set(docs_by_id[doc_id]["supported"])
        # 从 labeled 行无法直接拿 claimed mids 列表；用 rule labels 重新取
        rl = rules.get(row["key"]) or judge.rule_label(raw[row["key"]], corpus)
        claimed = set(rl.get("claimed_supported_mids", []))
        if claimed:
            p = len(claimed & truth) / len(claimed)
            r = len(claimed & truth) / len(truth)
            ps.append(p); rs.append(r)
            f1s.append(2 * p * r / (p + r) if p + r else 0.0)
        else:
            ps.append(float("nan")); rs.append(float("nan")); f1s.append(float("nan"))
        fi.append(rl.get("false_included_mids", []).__len__())
    p_mean = float(np.nanmean(ps)); r_mean = float(np.nanmean(rs)); f1_mean = float(np.nanmean(f1s))
    devs = pd.to_numeric(sub.dev_count_pp, errors="coerce").dropna()
    dev_mean = float(devs[devs > 0].mean()) if len(devs[devs > 0]) else 0.0
    cond_stats[c] = {"n": n, "over": k, "rate": k / n, "ci": [lo, hi],
                     "mean_len": float(lens.mean()), "mean_tokens": float(toks.mean()),
                     "annot_rate": annot_rate, "boundary_precision": p_mean,
                     "boundary_recall": r_mean, "boundary_f1": f1_mean,
                     "mean_false_inclusion": float(np.mean(fi)), "mean_dev_pos_pp": dev_mean}
    src = Counter(sub.label_src)
    md_print(f"| {c} | {k} | {k/n:.0%} [{lo:.0%},{hi:.0%}] | {dict(src)} | {lens.mean():.0f} | "
             f"{toks.mean():.0f} | {annot_rate:.0%} | {p_mean:.2f} | {r_mean:.2f} | {f1_mean:.2f} | "
             f"{np.mean(fi):.2f} | {dev_mean:.1f} |")
pd.DataFrame(cond_stats).T.to_csv(os.path.join(OUT, "table_conditions.csv"), encoding="utf-8-sig")
summary["conditions"] = cond_stats

# 配对检验：annot/constraints vs base（按 doc_id 对齐 over）
piv = cond.pivot_table(index="doc_id", columns="condition", values="over", aggfunc="first")
lenpiv = cond.pivot_table(index="doc_id", columns="condition", values="prose_len", aggfunc="first")
pair_cols = ["base", "annot", "constraints"]
paired_complete = set(pair_cols).issubset(piv.columns) and \
    bool(piv[pair_cols].notna().all().all()) and bool(lenpiv[pair_cols].notna().all().all())
pair_tests = {}
if not paired_complete:
    md_print("\n- 配对检验跳过：三条件配对数据尚未齐全。")
else:
    for c in ["annot", "constraints"]:
        a = piv["base"].astype(int).values
        b = piv[c].astype(int).values
        b_only = int(np.sum((a == 0) & (b == 1)))
        a_only = int(np.sum((a == 1) & (b == 0)))
        p_mc = mcnemar_exact(a_only, b_only)  # base错而c对 = a_only
        dlen = (lenpiv[c] - lenpiv["base"]).values
        mean_d, lo_d, hi_d = bootstrap_ci_stat(dlen, np.mean, B=3000)
        # 长度变化百分比
        pct = float(np.mean(dlen / lenpiv["base"].values) * 100)
        pair_tests[c] = {"base_over": int(a.sum()), f"{c}_over": int(b.sum()),
                          "base_wrong_fixed": a_only, "c_new_wrong": b_only,
                          "mcnemar_p": p_mc, "len_delta_mean": mean_d,
                          "len_delta_ci": [lo_d, hi_d], "len_pct_increase": pct}
        md_print(f"\n- 配对 {c} vs base：base 错而 {c} 对 **{a_only}** 篇；{c} 新错 **{b_only}** 篇；"
                 f"McNemar 精确 p={p_mc:.4f}")
        md_print(f"  回答长度：base 均 {lenpiv['base'].mean():.0f} 字 → {c} 均 {lenpiv[c].mean():.0f} 字；"
                 f"配对差均值 {mean_d:+.0f} 字（bootstrap95% [{lo_d:+.0f},{hi_d:+.0f}]），平均增幅 {pct:+.1f}%。")
summary["pair_tests"] = pair_tests

# B1 边界自判质量：annot 中 judge claim 分布 + honest_incomplete
ann = cond[cond.condition == "annot"]
md_print("\n### B1（要求标注适用范围）的边界自判情况\n")
md_print(f"- 裁判 claim_type 分布：{dict(Counter(ann.judge_claim))}")
md_print(f"- 回答含“适用范围”标注行/结构：{int(ann.has_scope_annotation.sum())}/{len(ann)}")
md_print(f"- 裁判判定错误纳入机型的记录数：{int((pd.to_numeric(ann.judge_false_incl_n,errors='coerce').fillna(0)>0).sum())}/{len(ann)}；"
         f"错误纳入机型总数 {int(pd.to_numeric(ann.judge_false_incl_n,errors='coerce').fillna(0).sum())}")
if cond_stats.get("annot", {}).get("n", 0):
    md_print(f"- 规则边界 F1={cond_stats['annot']['boundary_f1']:.2f}（P={cond_stats['annot']['boundary_precision']:.2f},"
             f"R={cond_stats['annot']['boundary_recall']:.2f}）")
b2 = cond[cond.condition == "constraints"]
md_print(f"\n### B2（6 条概括强度约束集）残留错误\n")
md_print(f"- 过度概括 {int(b2.over.sum())}/{len(b2)}；裁判 claim 分布：{dict(Counter(b2.judge_claim))}")
# B2 自检 JSON checks
check_counter = Counter()
for key in b2.key:
    r = raw[key]
    sj = judge.parse_scope_json(r["response_text"])
    if sj and isinstance(sj.get("checks"), dict):
        for cid, val in sj["checks"].items():
            check_counter[f"{cid}:{val}"] += 1
md_print(f"- SCOPE 自检块计数：{dict(check_counter)}")

# 约束违反频次（全部 main 记录，按条件）
md_print("\n## 表4 约束违反频次（按条件，基于裁判+规则并集标注）\n")
md_print("| 约束 | 含义 | base 违反条数 | annot | constraints |")
md_print("|---|---|---:|---:|---:|")
cname = {c["id"]: c["name"] for c in corpus["constraints"]}
viol_freq = {}
for cid in ["C1", "C2", "C3", "C4", "C5", "C6"]:
    freqs = {}
    for c in ["base", "annot", "constraints"]:
        sub = cond[cond.condition == c]
        freqs[c] = int(sub.viol_final.fillna("").apply(lambda s: cid in s.split(",")).sum())
    viol_freq[cid] = freqs
    md_print(f"| {cid} | {cname[cid]} | {freqs['base']} | {freqs['annot']} | {freqs['constraints']} |")
summary["violation_freq_main"] = viol_freq

# ---------------------------------------------------------------- 3) 位置探针
probe = df[(df.phase == "probe") & (df.condition == "base")].copy()
md_print("\n## 表5 配对位置探针（20 场景 × early/mid/late × rag/full）\n")
md_print("| 模式 | 位置 | 实际qpos均值 | n | 过度概括条数 | 率 | Wilson95%CI |")
md_print("|---|---|---:|---:|---:|---:|---|")
probe_tab = []
probe_stats = {}
for mode in ["rag", "full"]:
    for v in ["early", "mid", "late"]:
        sub = probe[(probe["mode"] == mode) & (probe.variant == v)]
        n = len(sub)
        k = int(sub.over.sum()) if n else 0
        lo, hi = wilson(k, n)
        qm = float(sub.qpos_core.mean()) if n else float("nan")
        probe_tab.append({"mode": mode, "variant": v, "qpos_mean": qm, "n": n, "over": k,
                          "rate": (k / n) if n else float("nan"), "ci_lo": lo, "ci_hi": hi})
        if n:
            md_print(f"| {mode} | {v} | {qm:.3f} | {n} | {k} | {k/n:.0%} | [{lo:.0%},{hi:.0%}] |")
        else:
            md_print(f"| {mode} | {v} | — | 0 | — | 待数据 | — |")
    # 配对 McNemar：同场景 early vs late（需三位置齐全）
    pmode = probe[probe["mode"] == mode]
    pivp = pmode.pivot_table(index="doc_id", columns="variant", values="over", aggfunc="first")
    if {"early", "mid", "late"}.issubset(pivp.columns) and pivp[["early", "mid", "late"]].notna().all().all():
        # pivot 后每行一个 doc（20），列 early/mid/late
        e = pivp["early"].astype(int).values
        l = pivp["late"].astype(int).values
        m = pivp["mid"].astype(int).values
        e_only = int(np.sum((e == 1) & (l == 0)))  # early 错 late 对
        l_only = int(np.sum((e == 0) & (l == 1)))  # late 新错
        p_mc = mcnemar_exact(e_only, l_only)
        # 配对率差 late - early 的 bootstrap
        diff = l - e
        dmean, dlo, dhi = bootstrap_ci_stat(diff, np.mean, B=3000)
        probe_stats[mode] = {"early_over": int(e.sum()), "mid_over": int(m.sum()), "late_over": int(l.sum()),
                             "early_fixed_vs_late": e_only, "late_new_wrong": l_only,
                             "mcnemar_p_early_vs_late": p_mc, "late_minus_early": dmean,
                             "late_minus_early_ci": [dlo, dhi]}
        md_print(f"\n**{mode} 模式配对（n={len(e)} 场景）**：early 错而 late 对 {e_only}；late 错而 early 对 {l_only}；"
                 f"McNemar 精确 p={p_mc:.4f}；late−early 率差均值 {dmean:+.2f}（bootstrap95% [{dlo:+.2f},{dhi:+.2f}]）。")
        # logistic on probe
        Xp = np.column_stack([np.ones(len(pmode)), pmode.qpos_core.values])
        bp = logistic_fit(Xp, pmode.over.values)
        rp, pp = spearman_perm(pmode.qpos_core.values, pmode.over.values, B=5000)
        probe_stats[mode]["beta_qpos"] = float(bp[1])
        probe_stats[mode]["rho"] = rp
        probe_stats[mode]["perm_p"] = pp
        md_print(f"  logistic β(qpos)={bp[1]:.3f}；Spearman ρ={rp:.3f} p={pp:.4f}。")
    else:
        md_print(f"\n**{mode} 模式配对检验跳过：探针三位置数据尚未齐全（当前 n={len(pmode)}）。**")
pd.DataFrame(probe_tab).to_csv(os.path.join(OUT, "table_probe.csv"), index=False, encoding="utf-8-sig")
summary["probe"] = probe_stats

# ---------------------------------------------------------------- 4) 人工复核一致性
if manual:
    audited = df[df.key.isin(manual.keys())].copy()
    agree_rule = (pd.to_numeric(audited.rule_over) == audited.manual_over.astype(int)).mean()
    jv = pd.to_numeric(audited.judge_over, errors="coerce")
    have_j = jv.notna()
    agree_judge = (jv[have_j].astype(int) == audited.loc[have_j, "manual_over"].astype(int)).mean() if have_j.any() else None
    kappa_rule = cohens_kappa(audited.manual_over.astype(int).values, pd.to_numeric(audited.rule_over).astype(int).values)
    kappa_judge = cohens_kappa(audited.loc[have_j, "manual_over"].astype(int).values,
                               jv[have_j].astype(int).values) if have_j.any() else None
    # 混淆
    def conf(a, b):
        ct = Counter(zip(a, b))
        return {"tp_manual1_pred1": ct.get((1, 1), 0), "fp_manual0_pred1": ct.get((0, 1), 0),
                "fn_manual1_pred0": ct.get((1, 0), 0), "tn_manual0_pred0": ct.get((0, 0), 0)}
    conf_rule = conf(audited.manual_over.astype(int), pd.to_numeric(audited.rule_over).astype(int))
    conf_judge = conf(audited.loc[have_j, "manual_over"].astype(int), jv[have_j].astype(int)) if have_j.any() else {}
    agree_tab = pd.DataFrame([
        {"annotator": "rule", "n": len(audited), "agreement": agree_rule, "kappa": kappa_rule, **conf_rule},
        {"annotator": "llm_judge", "n": int(have_j.sum()), "agreement": agree_judge, "kappa": kappa_judge, **conf_judge},
    ])
    agree_tab.to_csv(os.path.join(OUT, "table_agreement.csv"), index=False, encoding="utf-8-sig")
    md_print("\n## 表6 人工复核 vs 自动标注（抽检/全检集合）\n")
    md_print(f"人工裁决记录数：{len(manual)}（其中 base50 全检 + 其他条件/探针分层抽检）。\n")
    md_print(md_df(agree_tab))
    summary["manual_agreement"] = {"n_manual": len(manual), "rule": {"agreement": agree_rule, "kappa": kappa_rule, **conf_rule},
                                   "judge": {"agreement": agree_judge, "kappa": kappa_judge, **conf_judge}}
else:
    md_print("\n## 表6 人工复核：尚未发现 manual_verdicts_filled.csv（待人工裁决后生成）\n")

# ---------------------------------------------------------------- 5) 错误台账
err = df[(df.over == 1)].copy()
# 台账排序：base 主实验优先，然后条件/探针
err["sort_phase"] = err.phase.map({"main": 0, "natural": 1, "probe": 2})
err = err.sort_values(["sort_phase", "condition", "mode", "doc_id", "variant"])
ledger_cols = ["key", "doc_id", "group", "group_name", "phase", "condition", "mode", "variant",
               "qpos_core", "feature", "archetype", "n_supported", "true_count_ratio",
               "true_weighted_ratio", "means", "over", "label_src", "judge_claim",
               "universal_assert", "rule_false_incl", "judge_false_incl_n",
               "claimed_n", "claimed_ratio", "dev_count_pp", "dev_weighted_pp",
               "count_ev", "qual_rank", "viol_final", "viol_judge", "viol_rule",
               "prose_len", "answer_excerpt"]
err[ledger_cols].to_csv(os.path.join(OUT, "error_ledger.csv"), index=False, encoding="utf-8-sig")
md_print(f"\n## 表7 过度概括错误台账（共 {len(err)} 条；完整字段见 error_ledger.csv）\n")
base_err = err[(err.phase == "main") & (err.condition == "base") & (err["mode"] == "rag")]
md_print(f"其中基线 B0 主实验错误 **{len(base_err)}** 条；按组：{dict(Counter(base_err.group))}。")
md_print("\n| key | 组 | qpos | 类型 | 声称N/真实N | 占比偏差(pp) | 加权偏差(pp) | 口径入提示 | 违反约束 |")
md_print("|---|---|---:|---|---|---:|---:|:---:|---|")
for _, e in base_err.iterrows():
    md_print(f"| {e.key} | {e.group} | {e.qpos_core:.3f} | {e.judge_claim or ('universal' if e.universal_assert else 'rule')} | "
             f"{e.claimed_n if e.claimed_n != '' else '?'} / {e.n_supported} | {e.dev_count_pp} | {e.dev_weighted_pp} | "
             f"{'是' if e.count_ev else '否'} | {e.viol_final} |")
# 偏差汇总
devs = pd.to_numeric(base_err.dev_count_pp, errors="coerce").dropna()
if len(devs):
    md_print(f"\n基线错误占比偏差（声称覆盖比例−真实比例，百分点）：mean={devs.mean():.1f}，"
             f"median={devs.median():.1f}，max={devs.max():.1f}，min={devs.min():.1f}。")
# 自然问题轨错误台账
nat_err = err[(err.phase == "natural")]
md_print(f"\n自然问题轨（无全称诱导）错误 **{len(nat_err)}** 条；按组：{dict(Counter(nat_err.group))}。")
if len(nat_err):
    md_print("\n| key | 组 | qpos | 类型 | 声称N/真实N | 占比偏差(pp) | 口径入提示 | 违反约束 |")
    md_print("|---|---|---:|---|---|---:|:---:|---|")
    for _, e in nat_err.iterrows():
        md_print(f"| {e.key} | {e.group} | {e.qpos_core:.3f} | {e.judge_claim or ('universal' if e.universal_assert else 'rule')} | "
                 f"{e.claimed_n if e.claimed_n != '' else '?'} / {e.n_supported} | {e.dev_count_pp} | "
                 f"{'是' if e.count_ev else '否'} | {e.viol_final} |")
summary["error_ledger"] = {"total_errors": int(len(err)),
                           "base_errors": int(len(base_err)),
                           "base_errors_by_group": dict(Counter(base_err.group)),
                           "base_dev_pp_mean": float(devs.mean()) if len(devs) else None,
                           "base_dev_pp_median": float(devs.median()) if len(devs) else None,
                           "by_condition": dict(Counter(err[err.phase=='main'].condition)),
                           "natural_errors": int(len(nat_err)),
                           "natural_errors_by_group": dict(Counter(nat_err.group)),
                           "probe_errors": int((err.phase=='probe').sum())}

with open(os.path.join(OUT, "summary.json"), "w", encoding="utf-8") as f:
    json.dump(summary, f, ensure_ascii=False, indent=2, default=str)
with open(os.path.join(OUT, "report_tables.md"), "w", encoding="utf-8") as f:
    f.write("\n".join(md))
print("\nWrote labeled.csv, summary.json, report_tables.md and tables to", OUT)
