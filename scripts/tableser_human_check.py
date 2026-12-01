#!/usr/bin/env python3
"""人工复核核对：独立读 plan.json 与 responses.json，输出可张贴的明细。

与 analyze 子命令的统计口径相互独立，便于交叉核对。
"""
import argparse
import json


def human_read(item):
    if item["scheme"] == "flat":
        return "无法判定行列", "该位置无法定位"
    cell = item["truth_cell"] if item["cols"] >= 2 else "该位置不存在"
    return f"{item['rows']}行{item['cols']}列", cell


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--plan", default="artifacts/tableser/plan.json")
    ap.add_argument("--resp", default="artifacts/tableser/responses.json")
    ap.add_argument("--out", default="artifacts/tableser/human_check.md")
    args = ap.parse_args()
    plan = json.load(open(args.plan, encoding="utf-8"))
    resp = {r["id"]: r for r in json.load(open(args.resp, encoding="utf-8"))}

    rows = []
    for it in plan["items"]:
        r = resp.get(it["id"], {})
        shape, cell = human_read(it)
        model = r.get("text", "").strip().replace("\n", " ") or "（空）"
        agree = "是" if model and str(it["rows"]) in model and str(it["cols"]) in model else "待核"
        rows.append((it["id"], shape, cell, model[:80], agree))

    with open(args.out, "w", encoding="utf-8") as f:
        f.write("| 样本 | 人工行列 | 人工读第2行第2列 | 模型输出 | 一致 |\n|---|---|---|---|---|\n")
        for r in rows:
            f.write("| " + " | ".join(str(x).replace("|", "\\|") for x in r) + " |\n")
    print(f"{len(rows)} rows -> {args.out}")


if __name__ == "__main__":
    main()
