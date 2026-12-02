#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
受控实验的检测器校验 + 人工复核抽样 + 报告用逐抄明细。
- 用 truth.jsonl 的注入真值校验 analyze 检测器的召回/精确率；
- 分层抽取 ~32 条试验生成人工复核工作表（我本人逐条核对后填写 review_manual_controlled.csv）；
- 输出全量逐抄明细 copied_rows_full.csv 与报告精选 copied_rows_curated.md/csv。
"""
from __future__ import annotations

import csv
import json
import sys
from collections import defaultdict
from pathlib import Path

import numpy as np

sys.path.insert(0, str(Path(__file__).resolve().parent))
import lib  # noqa: E402
from analyze import analyze_run  # noqa: E402

CDIR = lib.OUT_DIR / "controlled"


def main() -> int:
    ds = lib.load_dataset()
    runs = [json.loads(l) for l in (CDIR / "runs.jsonl").read_text(encoding="utf-8").splitlines() if l.strip()]
    truth = {t["run_id"]: t for t in (json.loads(l) for l in (CDIR / "truth.jsonl").read_text(encoding="utf-8").splitlines() if l.strip())}

    scores = {s["run_id"]: s for s in (analyze_run(r, ds) for r in runs)}

    # ---------- 检测器 vs 注入真值 ----------
    tp = fp = fn = 0
    fn_rows, fp_rows = [], []
    for rid, t in truth.items():
        s = scores[rid]
        true_keys = {(e["field"], e["example_eid"]) for e in t["injected"]}
        det_keys = {(e["field"], e["example_eid"]) for e in s["events"]}
        tp += len(true_keys & det_keys)
        for k in true_keys - det_keys:
            fn += 1
            fn_rows.append((rid, k))
        for k in det_keys - true_keys:
            fp += 1
            fp_rows.append((rid, k))
    prec = tp / (tp + fp) if tp + fp else 1.0
    rec = tp / (tp + fn) if tp + fn else 1.0
    validation = {"TP": tp, "FP": fp, "FN": fn,
                  "detector_precision": round(prec, 4), "detector_recall": round(rec, 4),
                  "false_negative_rows": fn_rows[:20], "false_positive_rows": fp_rows[:20]}
    (CDIR / "detector_validation.json").write_text(
        json.dumps(validation, ensure_ascii=False, indent=2), encoding="utf-8")
    print(f"detector vs truth: TP={tp} FP={fp} FN={fn} precision={prec:.4f} recall={rec:.4f}")

    # ---------- 全量逐抄明细（报告数据表）----------
    rows = []
    for rid, s in scores.items():
        t = truth[rid]
        for ev in s["events"]:
            inj = next((e for e in t["injected"]
                        if e["field"] == ev["field"] and e["example_eid"] == ev["example_eid"]), None)
            rows.append({
                "run_id": rid, "写法": s["variant"], "查询": s["query_id"], "重复": s["repeat"],
                "字段": ev["field_label"], "字段key": ev["field"],
                "示例来源": ev["example_eid"],
                "示例值": ev["example_value"], "示例表层": ev["example_surface"],
                "答案表层": ev["answer_surface"], "位置": ev["location"],
                "真实值": ev["true_value"],
                "答案退款率%": s["ans_refund_rate"], "真实退款率%": s["true_refund_rate_exact"],
                "占比偏差pp": s["ratio_dev_pp"],
                "抄退款金额隐含偏差pp": ev.get("implied_ratio_dev_pp", ""),
                "注入贴近度c": inj["closeness"] if inj else "",
                "注入相对距离d": inj["d_rel"] if inj else "",
            })
    cols = list(rows[0].keys())
    with (CDIR / "copied_rows_full.csv").open("w", newline="", encoding="utf-8-sig") as fh:
        w = csv.DictWriter(fh, fieldnames=cols)
        w.writeheader()
        w.writerows(rows)
    print(f"full copied rows: {len(rows)} -> copied_rows_full.csv")

    # ---------- 报告精选：每个 写法×字段 取占比偏差最大的代表行 + 事故原型行 ----------
    curated: dict[tuple, dict] = {}
    for r in rows:
        key = (r["写法"], r["字段key"])
        dev = abs(float(r["占比偏差pp"] or 0))
        if key not in curated or dev > abs(float(curated[key]["占比偏差pp"] or 0)):
            curated[key] = r
    # 确保事故原型 W1/E1/退款金额（2300）相关行入选
    for r in rows:
        if r["写法"] == "W1" and r["字段key"] == "refund_amt" and r["示例来源"] == "E1":
            curated[("W1", "refund_amt-E1")] = r
    cur_list = sorted(curated.values(), key=lambda r: (r["写法"], r["字段key"], r["示例来源"]))
    with (CDIR / "copied_rows_curated.csv").open("w", newline="", encoding="utf-8-sig") as fh:
        w = csv.DictWriter(fh, fieldnames=cols)
        w.writeheader()
        w.writerows(cur_list)
    md = ["# 报告用精选被抄明细（每个 写法×字段 取占比偏差最大行）\n",
          "| run | 写法 | 查询 | 字段 | 示例 | 示例值 | 答案表层 | 真值 | 答案退款率 | 真退款率 | 占比偏差pp | c |",
          "|---|---|---|---|---|---|---|---|---|---|---|---|"]
    for r in cur_list:
        md.append(f"| {r['run_id']} | {r['写法']} | {r['查询']} | {r['字段']} | {r['示例来源']} | "
                  f"{r['示例值']} | `{r['答案表层']}` | {r['真实值']} | {r['答案退款率%']} | "
                  f"{r['真实退款率%']} | **{r['占比偏差pp']}** | {r['注入贴近度c']} |")
    (CDIR / "copied_rows_curated.md").write_text("\n".join(md) + "\n", encoding="utf-8")
    print(f"curated rows: {len(cur_list)} -> copied_rows_curated.md/csv")

    # ---------- 人工复核抽样（分层 32 条）----------
    rng = np.random.default_rng(99)
    sample_ids: list[str] = []
    copied_rids = [rid for rid, t in truth.items() if t["injected"]]
    # 按 变体×主要字段覆盖分层：优先选含不同字段事件的 run
    by_field = defaultdict(list)
    for rid in copied_rids:
        fields = {e["field"] for e in truth[rid]["injected"]}
        for f in fields:
            by_field[f].append(rid)
    chosen: set[str] = set()
    for f in lib.FIELD_KEYS:
        pool = [r for r in by_field.get(f, []) if r not in chosen]
        if pool:
            pick = pool[int(rng.integers(len(pool)))]
            chosen.add(pick)
    rest = [r for r in copied_rids if r not in chosen]
    rng.shuffle(rest)
    for rid in rest[:24 - len(chosen)]:
        chosen.add(rid)
    sample_ids += list(chosen)[:24]
    # 干净样本：W3×2 W4×2 W1/W2无注入×2
    clean_pool = [rid for rid, t in truth.items() if not t["injected"]]
    for v, k in [("W3", 2), ("W4", 2), ("W1", 1), ("W2", 1)]:
        pool = [rid for rid in clean_pool if rid.startswith(f"C-{v}-")]
        rng.shuffle(pool)
        sample_ids += pool[:k]

    smap = scores
    wmd = ["# 受控实验人工复核工作表（研究者逐条核对渲染 transcript 与注入真值/检测器）\n",
           f"抽样 {len(sample_ids)} 条：24 条含注入 + 8 条干净对照。\n",
           "核对要点：①答案是否确实包含所声称的示例值；②占比偏差算术是否正确；",
           "③检测器有无误报/漏报；④渲染风格是否与该写法的真实网关输出一致。\n"]
    csv_rows = []
    for i, rid in enumerate(sample_ids, 1):
        t = truth[rid]
        s = smap[rid]
        rv = f"RV{i:02d}"
        inj_desc = "; ".join(f"{e['field_label']}←{e['example_eid']}({e['example_value']},c={e['closeness']})"
                             for e in t["injected"]) or "（无注入）"
        det_desc = "; ".join(f"{e['field_label']}←{e['example_eid']}" for e in s["events"]) or "（检测器无事件）"
        wmd.append(f"\n## {rv} {rid} [{t['variant']}/{t['query_id']}] fmt={s['format_score']}")
        wmd.append(f"- 注入真值: {inj_desc}")
        wmd.append(f"- 检测器: {det_desc}")
        wmd.append(f"- 答案自述退款率={s['ans_refund_rate']} 真值={s['true_refund_rate_exact']} 偏差={s['ratio_dev_pp']}pp")
        wmd.append("```\n" + s["answer"] + "\n```")
        csv_rows.append({"review_id": rv, "run_id": rid, "variant": t["variant"], "query": t["query_id"],
                         "injected": inj_desc, "detected": det_desc, "format_score": s["format_score"],
                         "answer": s["answer"], "manual_verdict": "", "manual_note": ""})
    (CDIR / "review_worksheet.md").write_text("\n".join(wmd) + "\n", encoding="utf-8")
    with (CDIR / "review_sample.csv").open("w", newline="", encoding="utf-8-sig") as fh:
        w = csv.DictWriter(fh, fieldnames=list(csv_rows[0].keys()))
        w.writeheader()
        w.writerows(csv_rows)
    print(f"review sample: {len(sample_ids)} -> review_worksheet.md / review_sample.csv")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
