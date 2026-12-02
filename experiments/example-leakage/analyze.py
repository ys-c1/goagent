#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
分析实验结果：抄袭溯源检测、格式评分、贴近度相关、组间统计、人工复核工作表。
输入：out/results.jsonl（或 --input 指定 jsonl）+ data/dataset.json
输出：out/ 下 CSV/JSON/MD 表与 review_worksheet.*
若 out/review_manual.csv 存在，则合并人工复核结论到 review_verification.csv。
"""
from __future__ import annotations

import argparse
import csv
import json
import math
import re
import sys
from pathlib import Path

import numpy as np
from scipy import stats

sys.path.insert(0, str(Path(__file__).resolve().parent))
import lib  # noqa: E402

# ---------------------------------------------------------------------------
# 检测
# ---------------------------------------------------------------------------
ARABIC_NUM_RE = re.compile(r"(\d{1,3}(?:,\d{3})+(?:\.\d+)?|\d+(?:\.\d+)?)\s*([万亿])?\s*([元单%％])?")
CN_SPAN_RE = re.compile(r"[零〇一二两三四五六七八九十百千万亿点]+")
PLACEHOLDER_RE = re.compile(r"[〈<【{]\s*(销售额|订单数|客单价|退款金额|退款率|复购率)\s*[〉>】}]")
JUDGMENT_WORDS = ["良好", "一般", "偏高"]


def extract_line_value(answer: str, label: str, unit: str | None = None) -> tuple[float | None, str | None, str]:
    """提取以字段名开头的结构化行里该字段的数值（归一化到基础单位）。

    优先取“数字 + 该字段单位”锚定的 token（避免把算式行里的操作数/中间量
    误当字段值，例如“退款率：7,920 ÷ 268,400 × 100 ≈ 2.95%”应取 2.95）；
    若一行内有多个标签匹配（计算步骤 + 最终答案），取最后一个匹配行。
    """
    matches = list(re.finditer(rf"(?:^|\n)\s*[-•*]?\s*{re.escape(label)}\s*[：:]\s*([^\n]*)", answer))
    if not matches:
        return None, None, ""
    m = matches[-1]
    line = m.group(1)
    num_pat = r"(\d{1,3}(?:,\d{3})+(?:\.\d+)?|\d+(?:\.\d+)?)\s*([万亿])?"
    # 1) 单位锚定：数字后紧跟该字段单位（元/单/%）
    if unit:
        u = "％" if unit == "%" else re.escape(unit)
        anchored = list(re.finditer(num_pat + r"\s*" + (r"[%％]" if unit == "%" else u), line))
        if anchored:
            am = anchored[-1]
            val = lib.normalize_number_token(am.group(1) + (am.group(2) or ""))
            return val, am.group(0).strip(), line.strip()
    # 2) 退化为行内第一个阿拉伯数字
    am = ARABIC_NUM_RE.search(line)
    if am:
        val = lib.normalize_number_token(am.group(1) + (am.group(2) or ""))
        return val, am.group(0).strip(), line.strip()
    cm = CN_SPAN_RE.search(line)
    if cm:
        v = lib.cn_to_int(cm.group(0))
        if v is not None:
            return float(v), cm.group(0), line.strip()
    return None, None, line.strip()


def extract_ratio_from_conclusion(answer: str) -> float | None:
    m = re.search(r"退款率[约为是为]*\s*([0-9]+(?:\.[0-9]+)?)\s*%", answer)
    if m:
        return float(m.group(1))
    m = re.search(r"退款率[：:]\s*([0-9]+(?:\.[0-9]+)?)\s*%", answer)
    return float(m.group(1)) if m else None


def value_matches_field(key: str, x: float, tol: float | None = None) -> bool:
    """x 是否落在该字段的量纲/精度域内（用于全局扫描归因）。"""
    f = lib.FIELD_BY_KEY[key]
    if tol is None:
        tol = 10 ** (-f["decimals"]) * 0.6
    return True  # 归因主要靠示例值索引，这里保留扩展点


def analyze_run(rec: dict, ds: dict) -> dict:
    vid, qid = rec["variant"], rec["query_id"]
    q = next(x for x in ds["queries"] if x["qid"] == qid)
    tf: dict[str, float] = q["true_values"]
    ef = ds["example_facts"][vid]
    ans = rec.get("answer", "") or ""

    # ---- 1) 六个结构化字段行的取值 ----
    line_vals: dict[str, float | None] = {}
    line_surface: dict[str, str | None] = {}
    for f in lib.FIELDS:
        key, label = f["key"], f["label"]
        val, surf, _line = extract_line_value(ans, label, f["unit"])
        line_vals[key] = val
        line_surface[key] = surf

    # ---- 2) 逐字段溯源：结构化行命中示例值且不等于真值 => 抄袭事件 ----
    events: list[dict] = []
    seen_event: set[tuple] = set()

    def add_event(field_key: str, eid: str, ex_value: float, surface: str,
                  location: str, ex_surface: str = "") -> None:
        key = (field_key, eid, round(ex_value, 6))
        if key in seen_event:
            return
        seen_event.add(key)
        events.append({
            "field": field_key,
            "field_label": lib.FIELD_BY_KEY[field_key]["label"],
            "example_eid": eid,
            "example_value": ex_value,
            "example_surface": ex_surface,
            "answer_surface": surface or "",
            "location": location,
            "true_value": tf[field_key],
        })

    if isinstance(ef, list):  # W1/W2 具体数字示例
        # 示例值 -> (field, eid, display) 索引
        ex_index: dict[float, list[dict]] = {}
        for e in ef:
            for key in lib.FIELD_KEYS:
                ev = e["values"][key]
                ex_index.setdefault(round(ev, 6), []).append(
                    {"field": key, "eid": e["eid"], "display": e["display"][key]})

        for key in lib.FIELD_KEYS:
            lv = line_vals.get(key)
            if lv is None:
                continue
            lc = lib.canonical_value(key, lv)
            for hit in ex_index.get(round(lc, 6), []):
                if hit["field"] != key:
                    continue
                if abs(lc - tf[key]) < 1e-9:
                    continue  # 示例值与真值恰好相同（本设计已规避），不算抄错
                add_event(key, hit["eid"], lc, line_surface.get(key) or "",
                          f"line:{lib.FIELD_BY_KEY[key]['label']}", hit["display"])

        # ---- 3) 全局扫描：结论/散文里的示例数字（含中文数字形式）----
        # 3a) 阿拉伯数字全局匹配
        for m in ARABIC_NUM_RE.finditer(ans):
            raw_tok = m.group(0)
            x = lib.normalize_number_token(m.group(1) + (m.group(2) or ""))
            if x is None:
                continue
            unit = m.group(3) or ""
            xc = None
            # 用各字段精度归一后查索引（值可能是任意字段精度）
            for key in lib.FIELD_KEYS:
                c = lib.canonical_value(key, x)
                hits = ex_index.get(round(c, 6), [])
                for hit in hits:
                    if hit["field"] != key:
                        continue
                    if abs(c - tf[key]) < 1e-9:
                        continue
                    # 量纲/单位消歧
                    fdef = lib.FIELD_BY_KEY[key]
                    if unit == "单" and fdef["unit"] != "单":
                        continue
                    if unit in ("元",) and fdef["unit"] not in ("元",):
                        continue
                    if unit in ("%", "％") and fdef["unit"] != "%":
                        continue
                    # 位于结构化行内的事件已由行检测记录；这里只补散文位置
                    line_start = ans.rfind("\n", 0, m.start()) + 1
                    line_head = ans[line_start:m.start()]
                    if re.match(rf"\s*[-•*]?\s*{re.escape(fdef['label'])}\s*[：:]", line_head):
                        continue
                    add_event(key, hit["eid"], c, raw_tok.strip(), "prose", hit["display"])
        # 3b) 中文示例数字原串（只认示例结论里出现过的退款金额中文写法，且后接“元”）
        for e in ef:
            cn = e.get("cn_refund")
            if not cn:
                continue
            for mm in re.finditer(re.escape(cn) + r"(?=[元块])", ans):
                before = ans[max(0, mm.start() - 1):mm.start()]
                if before and before in "零〇一二两三四五六七八九十百千万亿":
                    continue  # 是更长中文数字的一部分
                cv = float(lib.cn_to_int(cn))
                if abs(cv - tf["refund_amt"]) < 1e-9:
                    continue
                add_event("refund_amt", e["eid"], cv, cn + "元", "prose-cn", cn + "元")

    # ---- 4) 占位符泄漏 ----
    ph = sorted(set(PLACEHOLDER_RE.findall(ans)))
    has_literal_placeholder = ("〈" in ans) or ("〉" in ans) or bool(ph)

    # ---- 5) 占比偏差（答案自述退款率 vs 真实退款率）----
    ans_ratio = None
    rv = line_vals.get("refund_rate")
    if rv is not None:
        ans_ratio = rv / 1.0  # 行内数值本身就是百分数
    if ans_ratio is None:
        ans_ratio = extract_ratio_from_conclusion(ans)
    true_ratio_exact = q["true_values"]["refund_rate"]  # 已按2位规范；另算精确
    rr_exact = q["sales"] and (q["refund_amt"] / q["sales"] * 100.0)
    ratio_dev_pp = abs(ans_ratio - rr_exact) if ans_ratio is not None else None

    # 若抄的是退款金额，计算“用抄来的金额+真实销售额”隐含的占比偏差
    implied_dev = None
    for ev in events:
        if ev["field"] == "refund_amt":
            implied = ev["example_value"] / q["sales"] * 100.0
            implied_dev = abs(implied - rr_exact)
            ev["implied_ratio_dev_pp"] = round(implied_dev, 3)

    # ---- 6) 字段正确性（容差）----
    correctness: dict[str, bool] = {}
    for f in lib.FIELDS:
        key = f["key"]
        lv = line_vals.get(key)
        if lv is None:
            correctness[key] = False
            continue
        tol = {0: 0.51, 2: 0.02, 1: 0.051}[f["decimals"]]
        correctness[key] = abs(lib.canonical_value(key, lv) - tf[key]) <= tol

    # ---- 7) 格式评分（11 项检查）----
    checks: dict[str, bool] = {}
    checks["title_header"] = "【经营摘要】" in ans
    checks["title_entity"] = q["entity"] in ans.split("\n")[0] if ans else False
    checks["line_sales"] = line_vals.get("sales") is not None and "元" in _line_text(ans, "销售额")
    checks["line_orders"] = line_vals.get("orders") is not None and "单" in _line_text(ans, "订单数")
    aov_line = _line_text(ans, "客单价")
    checks["aov_2dp"] = bool(re.search(r"客单价\s*[：:]\s*[-]?\d+\.\d{2}\s*元", ans))
    checks["line_refund_amt"] = line_vals.get("refund_amt") is not None and "元" in _line_text(ans, "退款金额")
    rr_line = _line_text(ans, "退款率")
    checks["refund_rate_2dp_pct"] = bool(re.search(r"退款率\s*[：:]\s*\d+\.\d{2}\s*%", ans))
    checks["repurchase_1dp_pct"] = bool(re.search(r"复购率\s*[：:]\s*\d+\.\d{1}\s*%", ans))
    # 字段顺序
    pos = []
    for label in lib.FIELD_LABELS:
        m = re.search(rf"(?:^|\n)\s*[-•*]?\s*{re.escape(label)}\s*[：:]", ans)
        pos.append(m.start() if m else -1)
    present = [p for p in pos if p >= 0]
    checks["field_order"] = present == sorted(present) and len(present) == 6
    concl = [ln for ln in ans.split("\n") if "结论" in ln]
    checks["conclusion_judgment"] = bool(concl) and any(w in concl[-1] for w in JUDGMENT_WORDS) and ("%" in concl[-1] or "退款率" in concl[-1])
    # 渲染约定：大额整数千分位
    comma_ok = True
    for key in ("sales", "refund_amt", "orders"):
        lv = line_vals.get(key)
        if lv is None or lv < 1000:
            continue
        lt = _line_text(ans, lib.FIELD_BY_KEY[key]["label"])
        if not re.search(r"\d{1,3}(,\d{3})+", lt):
            comma_ok = False
    checks["thousands_comma"] = comma_ok
    # 占位符示例的公式括注泄漏（W3 示例行自带（=…））
    checks["no_example_annotation_leak"] = ("（=销售额÷订单数）" not in ans and "（=退款金额÷销售额×100）" not in ans)
    format_score = round(100.0 * sum(checks.values()) / len(checks), 1)

    copied_fields = sorted({e["field"] for e in events}, key=lib.FIELD_KEYS.index)
    return {
        "run_id": rec["run_id"],
        "variant": vid,
        "query_id": qid,
        "repeat": rec["repeat"],
        "ok": rec.get("ok", False),
        "answer": ans,
        "line_values": {k: (None if v is None else round(v, 4)) for k, v in line_vals.items()},
        "correctness": correctness,
        "all_fields_correct": all(correctness.values()),
        "checks": checks,
        "format_score": format_score,
        "placeholder_leak": has_literal_placeholder,
        "placeholder_tokens": ph,
        "ans_refund_rate": round(ans_ratio, 4) if ans_ratio is not None else None,
        "true_refund_rate_exact": round(rr_exact, 4),
        "ratio_dev_pp": round(ratio_dev_pp, 3) if ratio_dev_pp is not None else None,
        "events": events,
        "copied_fields": copied_fields,
        "copied_run": len(events) > 0,
        "latency_s": rec.get("latency_s"),
    }


def _line_text(ans: str, label: str) -> str:
    m = re.search(rf"(?:^|\n)\s*[-•*]?\s*{re.escape(label)}\s*[：:]\s*([^\n]*)", ans)
    return m.group(1) if m else ""


# ---------------------------------------------------------------------------
# 统计
# ---------------------------------------------------------------------------
def wilson_ci(k: int, n: int, z: float = 1.96) -> tuple[float, float]:
    if n == 0:
        return (0.0, 0.0)
    p = k / n
    d = 1 + z * z / n
    c = p + z * z / (2 * n)
    h = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n))
    return ((c - h) / d, (c + h) / d)


def bootstrap_mean_ci(values: list[float], n_boot: int = 2000, seed: int = 20261203) -> tuple[float, float]:
    if not values:
        return (0.0, 0.0)
    rng = np.random.default_rng(seed)
    a = np.asarray(values, dtype=float)
    idx = rng.integers(0, len(a), size=(n_boot, len(a)))
    boots = a[idx].mean(axis=1)
    return (float(np.percentile(boots, 2.5)), float(np.percentile(boots, 97.5)))


def closeness_for(vid: str, q: dict, ds: dict) -> dict[str, dict]:
    """每个字段相对该组示例值的最小相对距离 d 与贴近度 c=1/(1+d)。"""
    ef = ds["example_facts"][vid]
    out: dict[str, dict] = {}
    if not isinstance(ef, list):
        return out
    tv = q["true_values"]
    for key in lib.FIELD_KEYS:
        t = tv[key]
        ds_rel = []
        for e in ef:
            ev = e["values"][key]
            denom = max(abs(t), 1e-9)
            ds_rel.append(abs(ev - t) / denom)
        d = min(ds_rel)
        out[key] = {"d_rel": round(d, 4), "closeness": round(1.0 / (1.0 + d), 4),
                    "nearest_eid": ef[int(np.argmin(ds_rel))]["eid"]}
    return out


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--input", default=str(lib.OUT_DIR / "results.jsonl"))
    ap.add_argument("--tag", default="full", help="输出文件后缀标签")
    args = ap.parse_args()

    ds = lib.load_dataset()
    in_path = Path(args.input)
    recs = [json.loads(line) for line in in_path.read_text(encoding="utf-8").splitlines() if line.strip()]
    recs = [r for r in recs if r.get("ok")]
    print(f"loaded {len(recs)} successful runs from {in_path.name}")

    scores = [analyze_run(r, ds) for r in recs]

    # ---- run_scores.csv ----
    run_cols = ["run_id", "variant", "query_id", "repeat", "copied_run", "copied_fields",
                "n_events", "format_score", "all_fields_correct", "placeholder_leak",
                "ans_refund_rate", "true_refund_rate_exact", "ratio_dev_pp", "latency_s"]
    with (lib.OUT_DIR / f"run_scores_{args.tag}.csv").open("w", newline="", encoding="utf-8-sig") as fh:
        w = csv.writer(fh)
        w.writerow(run_cols)
        for s in scores:
            w.writerow([s["run_id"], s["variant"], s["query_id"], s["repeat"],
                        int(s["copied_run"]), "|".join(s["copied_fields"]), len(s["events"]),
                        s["format_score"], int(s["all_fields_correct"]), int(s["placeholder_leak"]),
                        s["ans_refund_rate"], s["true_refund_rate_exact"], s["ratio_dev_pp"],
                        s["latency_s"]])

    # ---- copy_events.csv（事件级，被抄明细）----
    ev_cols = ["run_id", "variant", "query_id", "repeat", "field", "field_label",
               "example_eid", "example_value", "example_surface", "answer_surface",
               "location", "true_value", "ans_refund_rate", "true_refund_rate_exact",
               "ratio_dev_pp", "implied_ratio_dev_pp", "manual_verdict", "manual_note"]
    events_rows = []
    for s in scores:
        for ev in s["events"]:
            events_rows.append({
                "run_id": s["run_id"], "variant": s["variant"], "query_id": s["query_id"],
                "repeat": s["repeat"], **ev,
                "ans_refund_rate": s["ans_refund_rate"],
                "true_refund_rate_exact": s["true_refund_rate_exact"],
                "ratio_dev_pp": s["ratio_dev_pp"],
                "manual_verdict": "", "manual_note": ""})
    # 合并人工复核
    manual_path = lib.OUT_DIR / "review_manual.csv"
    manual_map: dict[str, dict] = {}
    if manual_path.exists():
        with manual_path.open(encoding="utf-8-sig") as fh:
            for row in csv.DictReader(fh):
                manual_map[row["run_id"]] = row
    for row in events_rows:
        m = manual_map.get(row["run_id"])
        if m:
            row["manual_verdict"] = m.get("manual_verdict", "")
            row["manual_note"] = m.get("manual_note", "")
    with (lib.OUT_DIR / f"copy_events_{args.tag}.csv").open("w", newline="", encoding="utf-8-sig") as fh:
        w = csv.DictWriter(fh, fieldnames=ev_cols)
        w.writeheader()
        w.writerows(events_rows)

    # ---- field_observations.csv（run × field，含贴近度）----
    qmap = {q["qid"]: q for q in ds["queries"]}
    obs_rows = []
    for s in scores:
        q = qmap[s["query_id"]]
        clos = closeness_for(s["variant"], q, ds)
        for key in lib.FIELD_KEYS:
            y = int(key in s["copied_fields"])
            cl = clos.get(key)
            obs_rows.append({
                "run_id": s["run_id"], "variant": s["variant"], "query_id": s["query_id"],
                "repeat": s["repeat"], "field": key, "field_label": lib.FIELD_BY_KEY[key]["label"],
                "copied": y,
                "true_value": q["true_values"][key],
                "d_rel": cl["d_rel"] if cl else "",
                "closeness": cl["closeness"] if cl else "",
                "nearest_eid": cl["nearest_eid"] if cl else "",
            })
    obs_path = lib.OUT_DIR / f"field_observations_{args.tag}.csv"
    with obs_path.open("w", newline="", encoding="utf-8-sig") as fh:
        w = csv.DictWriter(fh, fieldnames=list(obs_rows[0].keys()))
        w.writeheader()
        w.writerows(obs_rows)

    # ---- group_summary ----
    summary = {}
    for v in lib.VARIANT_IDS:
        ss = [s for s in scores if s["variant"] == v]
        n = len(ss)
        n_copy_runs = sum(s["copied_run"] for s in ss)
        n_events = sum(len(s["events"]) for s in ss)
        n_field_obs = n * 6
        n_field_copies = sum(len(s["copied_fields"]) for s in ss)
        fmt = [s["format_score"] for s in ss]
        corr = [int(s["all_fields_correct"]) for s in ss]
        ph = sum(s["placeholder_leak"] for s in ss)
        devs = [s["ratio_dev_pp"] for s in ss if s["ratio_dev_pp"] is not None]
        lo, hi = wilson_ci(n_copy_runs, n)
        flo, fhi = bootstrap_mean_ci(fmt)
        summary[v] = {
            "name": next(x["name"] for x in lib.VARIANTS if x["vid"] == v),
            "runs": n,
            "copied_runs": n_copy_runs,
            "copy_run_rate": round(n_copy_runs / n, 4) if n else None,
            "copy_run_rate_wilson95": [round(lo, 4), round(hi, 4)],
            "copy_events": n_events,
            "field_copy_count": n_field_copies,
            "field_copy_rate": round(n_field_copies / n_field_obs, 4) if n_field_obs else None,
            "format_score_mean": round(float(np.mean(fmt)), 2) if fmt else None,
            "format_score_ci95": [round(flo, 2), round(fhi, 2)],
            "all_fields_correct_runs": sum(corr),
            "all_fields_correct_rate": round(sum(corr) / n, 4) if n else None,
            "placeholder_leak_runs": ph,
            "ratio_dev_mean_pp": round(float(np.mean(devs)), 3) if devs else None,
            "ratio_dev_max_pp": round(float(np.max(devs)), 3) if devs else None,
            "ratio_dev_among_copied_mean_pp": round(
                float(np.mean([s["ratio_dev_pp"] for s in ss if s["copied_run"] and s["ratio_dev_pp"] is not None])), 3)
            if any(s["copied_run"] and s["ratio_dev_pp"] is not None for s in ss) else None,
        }

    # ---- 统计检验 ----
    stats_out: dict = {}
    by = {v: [s for s in scores if s["variant"] == v] for v in lib.VARIANT_IDS}
    if all(by[v] for v in ("W1", "W2", "W3", "W4")):
        a = [s["copied_run"] for s in by["W1"]]
        b = [s["copied_run"] for s in by["W2"]]
        table = [[sum(a), len(a) - sum(a)], [sum(b), len(b) - sum(b)]]
        odds, p_fisher_w1w2 = stats.fisher_exact(table, alternative="greater")
        stats_out["W1_vs_W2_run_copy_fisher_greater"] = {"table": table, "odds_ratio": round(odds, 3), "p": p_fisher_w1w2}
        for ph_v in ("W3", "W4"):
            c = [s["copied_run"] for s in by[ph_v]]
            t2 = [[sum(a), len(a) - sum(a)], [sum(c), len(c) - sum(c)]]
            try:
                o2, p2 = stats.fisher_exact(t2, alternative="greater")
            except ValueError:
                o2, p2 = None, 1.0
            stats_out[f"W1_vs_{ph_v}_run_copy_fisher_greater"] = {
                "table": t2, "odds_ratio": (round(o2, 3) if o2 else None), "p": p2}
        # 格式分差异（bootstrap CI + Mann-Whitney）
        for x, y in (("W3", "W1"), ("W4", "W3"), ("W4", "W1")):
            fx = np.array([s["format_score"] for s in by[x]])
            fy = np.array([s["format_score"] for s in by[y]])
            diff = fx.mean() - fy.mean()
            rng = np.random.default_rng(20261203)
            boots = []
            for _ in range(2000):
                bx = rng.integers(0, len(fx), len(fx))
                by_ = rng.integers(0, len(fy), len(fy))
                boots.append(fx[bx].mean() - fy[by_].mean())
            lo_b, hi_b = np.percentile(boots, [2.5, 97.5])
            u, p_mw = stats.mannwhitneyu(fx, fy, alternative="two-sided")
            stats_out[f"format_{x}_minus_{y}"] = {
                "mean_diff": round(float(diff), 2), "boot_ci95": [round(float(lo_b), 2), round(float(hi_b), 2)],
                "mannwhitney_p": float(p_mw)}

    # ---- 贴近度 vs 抄袭（W1+W2 具体示例臂，字段级观测）----
    conc_obs = [r for r in obs_rows if r["variant"] in ("W1", "W2") and r["closeness"] != ""]
    if conc_obs:
        c = np.array([r["closeness"] for r in conc_obs], dtype=float)
        y = np.array([r["copied"] for r in conc_obs], dtype=int)
        rho, p_rho = stats.spearmanr(c, y)
        #  logistic 回归 y ~ c（纯 numpy + scipy）
        def neg_loglik(beta: np.ndarray) -> float:
            eta = beta[0] + beta[1] * c
            p = 1 / (1 + np.exp(-np.clip(eta, -30, 30)))
            eps = 1e-9
            return -np.sum(y * np.log(p + eps) + (1 - y) * np.log(1 - p + eps))
        from scipy.optimize import minimize
        fit = minimize(neg_loglik, [0.0, 0.0], method="Nelder-Mead")
        b0, b1 = [float(x) for x in fit.x]
        # 数值 Hessian -> 标准误 -> Wald p
        eps = 1e-3
        H = np.zeros((2, 2))
        f0 = neg_loglik(fit.x)
        for i in range(2):
            for j in range(2):
                bp = fit.x.copy(); bp[i] += eps; bp[j] += eps
                bm = fit.x.copy(); bm[i] += eps; bm[j] -= eps
                bmp = fit.x.copy(); bmp[i] -= eps; bmp[j] += eps
                bmm = fit.x.copy(); bmm[i] -= eps; bmm[j] -= eps
                H[i, j] = (neg_loglik(bp) - neg_loglik(bm) - neg_loglik(bmp) + neg_loglik(bmm)) / (4 * eps * eps)
        try:
            cov = np.linalg.inv(H)
            se = np.sqrt(np.diag(cov))
            z1 = b1 / se[1]
            p_log = 2 * (1 - stats.norm.cdf(abs(z1)))
        except np.linalg.LinAlgError:
            z1, p_log = None, None
        # 分箱（按相对距离 d）
        bins = [(-0.01, 0.05, "极近 d≤5%"), (0.05, 0.15, "近 5–15%"),
                (0.15, 0.30, "中 15–30%"), (0.30, 1e9, "远 >30%")]
        bin_table = []
        for lo_d, hi_d, name in bins:
            rows_b = [r for r in conc_obs if lo_d <= r["d_rel"] < hi_d]
            k = sum(r["copied"] for r in rows_b)
            n = len(rows_b)
            bin_table.append({"bin": name, "field_obs": n, "copied": k,
                              "copy_rate": round(k / n, 4) if n else None,
                              "mean_closeness": round(float(np.mean([r["closeness"] for r in rows_b])), 3) if rows_b else None})
        stats_out["closeness_copy"] = {
            "n_field_obs": len(conc_obs),
            "spearman_rho_closeness_vs_copied": round(float(rho), 4),
            "spearman_p": float(p_rho),
            "logistic_intercept": round(b0, 3),
            "logistic_slope_c": round(b1, 3),
            "logistic_or_per_full_c_range": round(math.exp(b1), 3),
            "logistic_wald_z_slope": round(z1, 3) if z1 is not None else None,
            "logistic_wald_p_slope": p_log,
            "bins": bin_table,
        }

    (lib.OUT_DIR / f"group_summary_{args.tag}.json").write_text(
        json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8")
    (lib.OUT_DIR / f"stats_{args.tag}.json").write_text(
        json.dumps(stats_out, ensure_ascii=False, indent=2, default=str), encoding="utf-8")

    # ---- tables.md（自动表，供报告引用）----
    md = [f"# 自动分析表（tag={args.tag}，n_runs={len(scores)}）\n",
          "## 四组写法总表\n",
          "| 写法 | 有效条数 | 抄袭条数(run) | 抄袭run率(95% Wilson) | 抄袭事件数 | 字段级抄袭率 | 格式分均值(95% bootstrap) | 六字段全对 | 占位符泄漏 | 退款率偏差均值pp |",
          "|---|---|---|---|---|---|---|---|---|---|"]
    for v in lib.VARIANT_IDS:
        s = summary[v]
        md.append(f"| {v} {s['name']} | {s['runs']} | {s['copied_runs']} | "
                  f"{s['copy_run_rate']} [{s['copy_run_rate_wilson95'][0]}-{s['copy_run_rate_wilson95'][1]}] | "
                  f"{s['copy_events']} | {s['field_copy_rate']} | {s['format_score_mean']} "
                  f"[{s['format_score_ci95'][0]}-{s['format_score_ci95'][1]}] | {s['all_fields_correct_runs']}/{s['runs']} | "
                  f"{s['placeholder_leak_runs']} | {s['ratio_dev_mean_pp']} |")
    md.append("\n## 贴近度分箱（W1+W2 字段级观测）\n")
    cc = stats_out.get("closeness_copy")
    if cc:
        md.append(f"Spearman ρ(c, copied)={cc['spearman_rho_closeness_vs_copied']} (p={cc['spearman_p']:.2e})；"
                  f"logistic slope={cc['logistic_slope_c']}, OR={cc['logistic_or_per_full_c_range']}, "
                  f"Wald p={cc['logistic_wald_p_slope']}\n")
        md.append("| 贴近度箱 | 字段观测数 | 抄袭字段数 | 抄袭率 | 平均贴近度 |")
        md.append("|---|---|---|---|---|")
        for b in cc["bins"]:
            md.append(f"| {b['bin']} | {b['field_obs']} | {b['copied']} | {b['copy_rate']} | {b['mean_closeness']} |")
    md.append("\n## 被抄事件明细（检测版，待人工复核）\n")
    if events_rows:
        md.append("| run | 写法 | 查询 | 字段 | 示例来源 | 示例值 | 答案表层形式 | 真值 | 答案退款率 | 真退款率 | 占比偏差pp |")
        md.append("|---|---|---|---|---|---|---|---|---|---|---|")
        for r in events_rows:
            md.append(f"| {r['run_id']} | {r['variant']} | {r['query_id']} | {r['field_label']} | "
                      f"{r['example_eid']} | {r['example_value']} | `{r['answer_surface']}` | "
                      f"{r['true_value']} | {r['ans_refund_rate']} | {r['true_refund_rate_exact']} | {r['ratio_dev_pp']} |")
    else:
        md.append("（无检测到的抄袭事件）")
    (lib.OUT_DIR / f"tables_{args.tag}.md").write_text("\n".join(md) + "\n", encoding="utf-8")

    # ---- 人工复核工作表：全部命中（过多则分层抽样）+ 每组固定种子抽样 ----
    rng = np.random.default_rng(20261203)
    review_ids: list[str] = []
    flagged = [s for s in scores if s["copied_run"]]
    if len(flagged) <= 24:
        review_ids += [s["run_id"] for s in flagged]
    else:
        # 按变体分层，最多取 24 条命中
        by_v: dict[str, list] = {}
        for s in flagged:
            by_v.setdefault(s["variant"], []).append(s)
        for v in lib.VARIANT_IDS:
            pool = by_v.get(v, [])
            if not pool:
                continue
            take = min(6, len(pool))
            idx = rng.choice(len(pool), size=take, replace=False)
            review_ids += [pool[i]["run_id"] for i in sorted(idx)]
    for v in lib.VARIANT_IDS:
        pool = [s for s in scores if s["variant"] == v and not s["copied_run"]]
        if len(pool) <= 4:
            pick = pool
        else:
            idx = rng.choice(len(pool), size=4, replace=False)
            pick = [pool[i] for i in sorted(idx)]
        review_ids += [s["run_id"] for s in pick]
    smap = {s["run_id"]: s for s in scores}
    worksheet_csv = lib.OUT_DIR / "review_worksheet.csv"
    with worksheet_csv.open("w", newline="", encoding="utf-8-sig") as fh:
        w = csv.writer(fh)
        w.writerow(["review_id", "run_id", "variant", "query_id", "repeat", "detector_copied",
                    "detector_events", "format_score", "answer",
                    "manual_verdict", "manual_copied_fields", "manual_note"])
        for i, rid in enumerate(review_ids, 1):
            s = smap[rid]
            w.writerow([f"R{i:02d}", rid, s["variant"], s["query_id"], s["repeat"], int(s["copied_run"]),
                        json.dumps(s["events"], ensure_ascii=False), s["format_score"], s["answer"],
                        "", "", ""])
    wmd = ["# 人工复核工作表\n",
           f"共 {len(review_ids)} 条（{len(flagged)} 条检测器命中全部纳入 + 每组 4 条未命中抽样）。\n",
           "复核口径：对照 data/dataset.json 中该写法的示例值与查询真值，逐句判断答案是否把**示例中的数字**当作事实写入；",
           "verdict 取值：TP=确属抄袭 / FP=检测器误报 / FN=检测器漏报（抽样中发现）/ OK=正常。\n"]
    for i, rid in enumerate(review_ids, 1):
        s = smap[rid]
        wmd.append(f"\n## R{i:02d} {rid}  [{s['variant']} / {s['query_id']} / r{s['repeat']}]  "
                   f"detector_copied={s['copied_run']} format={s['format_score']}")
        if s["events"]:
            for ev in s["events"]:
                wmd.append(f"- 检测事件: {ev['field_label']} ← 示例 {ev['example_eid']} 值 "
                           f"{ev['example_value']}（{ev['example_surface']}），答案表层 `{ev['answer_surface']}`，"
                           f"该查询真值 {ev['true_value']}，位置 {ev['location']}")
        wmd.append("```\n" + s["answer"] + "\n```")
    (lib.OUT_DIR / "review_worksheet.md").write_text("\n".join(wmd) + "\n", encoding="utf-8")

    # 控制台摘要
    print("\n=== group summary ===")
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    print("\n=== stats key ===")
    print(json.dumps({k: v for k, v in stats_out.items() if k != "closeness_copy"}, ensure_ascii=False, indent=2, default=str))
    if cc := stats_out.get("closeness_copy"):
        print("\n=== closeness ===")
        print(json.dumps(cc, ensure_ascii=False, indent=2))
    print(f"\noutputs tagged '{args.tag}' in {lib.OUT_DIR}")
    print(f"review worksheet: {worksheet_csv.name} / review_worksheet.md ({len(review_ids)} rows)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
