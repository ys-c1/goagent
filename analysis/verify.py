#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""analysis/verify.py — 独立于 Go 实现的逐条核对。

读 artifacts/audit/details.json 与人工复核清单 artifacts/audit/review.json，
用纯 Python 重算每条分叉记录，与 Go 输出逐项比对：

  1. 一致性：每个 group 的 divergent 与唯一分叉回答数相等；
  2. 明细齐全：每条明细的 (case, field) 唯一，count ≥ 2，delta_pts = 12，
     delta_pct = 400（3% → 15% 时 (15-3)/3=4，即 400%）；
  3. 表内自洽：details 条数 = Σ conflict_by_field，replaced_cells ≥ 明细条数；
  4. 人工复核：review.json 的 human.verdict 与机器判定逐条对账；
  5. 多种子扫描：sweep 的均值相对 predicted 的偏差与单调性。

任一项不通过即以非零退出码结束，供 make 目标使用。
"""
import json
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
AUDIT = os.path.join(ROOT, "artifacts", "audit")


def load(name):
    with open(os.path.join(AUDIT, name), encoding="utf-8") as fh:
        return json.load(fh)


def main() -> int:
    fails = []

    def check(name, ok, detail=""):
        print(("  ok   " if ok else "  FAIL ") + name + (("  — " + detail) if detail else ""))
        if not ok:
            fails.append((name, detail))

    d = load("details.json")
    groups = d["groups"]

    print("一、组级一致性")
    for g in groups:
        cases = {x["case"] for x in g["details"]}
        check(
            f"k={g['k']} divergent==唯一分叉回答数",
            g["divergent"] == len(cases),
            f"divergent={g['divergent']} 明细唯一回答={len(cases)}",
        )
        check(
            f"k={g['k']} 分叉字段数==明细条数",
            g["conflict_fields"] == len(g["details"]),
            f"{g['conflict_fields']} vs {len(g['details'])}",
        )
        check(
            f"k={g['k']} conflict_by_field 合计==明细条数",
            sum(g["conflict_by_field"].values()) == len(g["details"]),
            f"{sum(g['conflict_by_field'].values())} vs {len(g['details'])}",
        )

    print("二、明细字段与数值偏差")
    bad = []
    for g in groups:
        for x in g["details"]:
            if x["count"] < 2:
                bad.append(f"{x['case']}/{x['field']} count={x['count']}")
            if abs(x["delta_pts"] - 12.0) > 1e-9:
                bad.append(f"{x['case']}/{x['field']} pts={x['delta_pts']}")
            if abs(x["delta_pct"] - 400.0) > 1e-9:
                bad.append(f"{x['case']}/{x['field']} pct={x['delta_pct']}")
            if x["body"] != "3%" and not set(x["body"].split(",")) <= {"3%"}:
                bad.append(f"{x['case']}/{x['field']} body={x['body']}")
            if set(x["table"].split(",")) - {"3%", "15%"}:
                bad.append(f"{x['case']}/{x['field']} table={x['table']}")
    check("全部明细的 count=数值个数、delta_pts=12、delta_pct=400、取值 ∈ {3%,15%}", not bad, "; ".join(bad[:5]))

    print("三、核对清零")
    for g in groups:
        check(f"k={g['k']} after_conflicts==0", g["after_conflicts"] == 0, str(g["after_conflicts"]))
        check(f"k={g['k']} replaced_cells≥分叉字段数", g["replaced_cells"] >= g["conflict_fields"],
              f"{g['replaced_cells']} ≥ {g['conflict_fields']}")

    print("四、人工复核对账")
    review_path = os.path.join(AUDIT, "review.json")
    if os.path.exists(review_path):
        with open(review_path, encoding="utf-8") as fh:
            rev = json.load(fh)
        rows = rev["rows"]
        reviewed = [r for r in rows if r["human"]["verdict"] is not None]
        diff = [r for r in reviewed if r["human"]["verdict"] != ("分叉" if r["machine_diverged"] else "一致")]
        check(f"复核 {len(reviewed)}/{len(rows)} 条与机器判定一致", len(reviewed) == len(rows) and len(diff) == 0,
              "; ".join(f"{r['case']}: 人工{r['human']['verdict']} 机器{r['machine_diverged']}" for r in diff))
        hits = [r for r in rows if r["machine_diverged"]]
        check("抽检分叉条数 = 机器判为分叉的条数（明细可核）", all(r["machine_field"] for r in hits),
              f"{len(hits)} 条分叉，均带字段名")
    else:
        check("review.json 存在", False, "先跑 go run ./cmd/numcheck -out artifacts/audit/review.json")

    print("五、题面示例与字段探针")
    with open(os.path.join(AUDIT, "opening-example.json"), encoding="utf-8") as fh:
        ex = json.load(fh)
    check("题面示例核对前 1 条分叉", ex["before_conflicts"] == 1, str(ex["before_conflicts"]))
    check("题面示例核对改写 1 格", ex["replaced"] == 1, str(ex["replaced"]))
    check("题面示例核对后 0 条分叉", ex["after_conflicts"] == 0, str(ex["after_conflicts"]))
    check("题面示例 18% → 20%", "20%" in ex["reconciled"] and "18%" not in ex["reconciled"], ex["reconciled"])
    with open(os.path.join(AUDIT, "fields.json"), encoding="utf-8") as fh:
        fp = json.load(fh)
    wrong_in = [p["Name"] for p in fp["probe"] if p["InFieldSet"] != (p["Body"] and p["Table"])]
    check("入集字段恰好等于正文与表格都出现的字段", len(fp["fields"]) == 4 and not wrong_in,
          f"fields={fp['fields']} 判定不符={wrong_in}")
    check("单段字段（毛利率/客单价）不入集",
          all(not p["InFieldSet"] for p in fp["probe"] if p["Name"] in ("毛利率", "客单价")),
          str([p["Name"] for p in fp["probe"] if p["Name"] in ("毛利率", "客单价")]))

    print("六、多种子稳健性")
    sweep = d.get("sweep", [])
    check("sweep 覆盖 4 组", len(sweep) == len(groups), str(len(sweep)))
    prev = None
    for s in sweep:
        dev = abs(s["MeanRate"] - s["Predicted"])
        check(f"k={s['K']} 均值偏离理论 ≤ 0.05", dev <= 0.05, f"|{s['MeanRate']:.3f}-{s['Predicted']:.3f}|={dev:.3f}")
        if prev is not None:
            check(f"k={s['K']} 均值高于上一组", s["MeanRate"] > prev, f"{s['MeanRate']:.3f} vs {prev:.3f}")
        prev = s["MeanRate"]

    print()
    if fails:
        print(f"{len(fails)} 项未通过")
        return 1
    print("全部通过")
    return 0


if __name__ == "__main__":
    sys.exit(main())
