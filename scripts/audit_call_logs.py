#!/usr/bin/env python3
"""audit_call_logs.py — 对 freshlab 写出的调用日志做独立抽查与对账（不依赖 Go 审计）。

做四件事：
  1. 逐行重算 served_age_ms = t_ms - snapshot_fetched_at_ms，与日志原值比对；
  2. 校验 TTL 不变量（TTL 命中行 age < ttl_ms；刷新/强制刷新行 age=0）；
  3. 校验 stale/version/outcome 三者一致；
  4. 把 call_log_*.csv 的 rep=0 台账与 window_summary.csv、group_summary.csv
     逐级对账（日志行数 == 窗口 orders；stale 行数 == 窗口 stale_errors；
     窗口汇总 == 组汇总 pooled 数）。
另做确定性等距抽查，输出 log_audit_sample_py.csv 与 log_audit_report.md。

运行：python3 -I scripts/audit_call_logs.py --data artifacts/ttl-data
"""
from __future__ import annotations

import argparse
import csv
import sys
from pathlib import Path

GROUPS = ["G1", "G2", "G3", "G4"]
BASELINE_FILES = {
    "BASE-LEGACY": ("call_log_baselines.csv", "legacy_none_marker"),
    "BASE-ALWAYS": ("call_log_baselines.csv", "always_refresh"),
}


def read_csv(path: Path) -> list[dict]:
    with path.open(newline="", encoding="utf-8") as f:
        return list(csv.DictReader(f))


def parse_bool(s: str) -> bool:
    return s.strip().lower() == "true"


def audit_rows(rows: list[dict], label: str) -> dict:
    """全量重算单行不变量，返回违例计数与抽查样本。"""
    age_bad = ttl_bad = ver_bad = out_bad = 0
    stale_rows: list[dict] = []
    for r in rows:
        t = int(r["t_ms"])
        fetched = int(r["snapshot_fetched_at_ms"])
        age_logged = int(r["served_age_ms"])
        age_recomp = max(0, t - fetched)
        if age_recomp != age_logged:
            age_bad += 1

        policy = r["policy"]
        ttl = int(r["ttl_ms"])
        state = r["cache_state"]
        ttl_ok = True
        if policy == "ttl":
            if state == "hit":
                ttl_ok = age_logged < ttl
            elif state == "refresh":
                ttl_ok = age_logged == 0
        elif policy == "always_refresh":
            ttl_ok = age_logged == 0
        elif policy == "legacy_none_marker":
            ttl_ok = fetched >= 0
        if not ttl_ok:
            ttl_bad += 1

        stale = int(r["stale"]) == 1
        sv = int(r["snap_version"])
        tv = int(r["truth_version"])
        ver_ok = (tv > sv) if stale else (tv <= sv)
        out_ok = (r["outcome"] == "stale_error") if stale else (r["outcome"] == "served_fresh")
        if not ver_ok:
            ver_bad += 1
        if not out_ok:
            out_bad += 1
        if stale:
            stale_rows.append(r)

    # 确定性等距抽查 12 条（均匀覆盖时间轴）+ 全部 stale 行（canonical 慢漂移窗口通常很少）
    n = len(rows)
    idxs = []
    if n <= 12:
        idxs = list(range(n))
    else:
        for k in range(12):
            idxs.append(int(k * (n - 1) / 11))
    seen = set()
    sample = []
    for i in idxs:
        if i in seen:
            continue
        seen.add(i)
        sample.append(rows[i])
    for r in stale_rows:
        if r not in sample:
            sample.append(r)
    return {
        "label": label, "rows": n, "age_bad": age_bad, "ttl_bad": ttl_bad,
        "ver_bad": ver_bad, "out_bad": out_bad, "stale_rows": len(stale_rows),
        "sample": sample,
    }


def spot_row(r: dict, age_recomp: int) -> list[str]:
    return [
        r["order_id"], r["group"], r["policy"], r["cache_state"], r["t_ms"],
        r["snapshot_fetched_at_ms"], r["served_age_ms"], str(age_recomp),
        r["ttl_ms"], r["output_stamped"], r["snap_version"], r["truth_version"],
        r["stale"], r["outcome"],
    ]


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--data", required=True)
    args = ap.parse_args()
    d = Path(args.data)

    ledger = read_csv(d / "window_summary.csv")
    group_sum = {r["group"]: r for r in read_csv(d / "group_summary.csv")}
    base_sum = {r["group"]: r for r in read_csv(d / "baseline_summary.csv")}

    reports = []
    sample_out: list[list[str]] = [[
        "order_id", "group", "policy", "cache_state", "t_ms", "fetched_at_ms",
        "age_logged_ms", "age_recomputed_ms", "ttl_ms", "output_stamped",
        "snap_version", "truth_version", "stale", "outcome",
    ]]
    failures = 0

    def check(cond: bool, msg: str) -> None:
        nonlocal failures
        status = "PASS" if cond else "FAIL"
        if not cond:
            failures += 1
        reports.append(f"- [{status}] {msg}")

    # 1-3. 四个组日志
    for g in GROUPS:
        rows = read_csv(d / f"call_log_{g}.csv")
        rep = audit_rows(rows, g)
        reports.append(f"\n### {g} `call_log_{g}.csv`（{rep['rows']} 行）")
        reports.append(
            f"年龄重算不一致 {rep['age_bad']}；TTL 不变量违例 {rep['ttl_bad']}；"
            f"版本不一致 {rep['ver_bad']}；结局不一致 {rep['out_bad']}；"
            f"其中 stale_error 行 {rep['stale_rows']}"
        )
        check(rep["age_bad"] == 0, f"{g} 全部行 served_age = t - fetched_at 重算一致")
        check(rep["ttl_bad"] == 0, f"{g} TTL/年龄不变量全部成立（hit age<TTL，refresh age=0）")
        check(rep["ver_bad"] == 0 and rep["out_bad"] == 0, f"{g} stale/version/outcome 逐行一致")

        # 与 rep=0 台账对账
        led = [w for w in ledger if w["group"] == g and w["rep"] == "0"]
        check(len(led) == 1, f"{g} window_summary 中存在 rep=0 台账行")
        if led:
            w = led[0]
            check(int(w["orders"]) == len(rows),
                  f"{g} 日志行数 {len(rows)} == 台账 orders {w['orders']}")
            check(int(w["stale_errors"]) == rep["stale_rows"],
                  f"{g} 日志 stale 行数 {rep['stale_rows']} == 台账 stale_errors {w['stale_errors']}")

        for r in rep["sample"]:
            sample_out.append(spot_row(r, max(0, int(r["t_ms"]) - int(r["snapshot_fetched_at_ms"]))))

    # 基线日志（同一文件两组）
    base_rows = read_csv(d / "call_log_baselines.csv")
    for bg, (fname, policy) in BASELINE_FILES.items():
        rows = [r for r in base_rows if r["group"] == bg]
        rep = audit_rows(rows, bg)
        reports.append(f"\n### {bg} `{fname}` 子集（{rep['rows']} 行，policy={policy}）")
        reports.append(
            f"年龄不一致 {rep['age_bad']}；不变量违例 {rep['ttl_bad']}；"
            f"版本不一致 {rep['ver_bad']}；结局不一致 {rep['out_bad']}；stale 行 {rep['stale_rows']}"
        )
        check(rep["age_bad"] == 0, f"{bg} 年龄重算一致")
        check(rep["ttl_bad"] == 0, f"{bg} 策略年龄不变量成立")
        check(rep["ver_bad"] == 0 and rep["out_bad"] == 0, f"{bg} 版本/结局一致")
        led = [w for w in ledger if w["group"] == bg and w["rep"] == "0"]
        if led:
            w = led[0]
            check(int(w["orders"]) == len(rows), f"{bg} 日志行数 {len(rows)} == 台账 {w['orders']}")
            check(int(w["stale_errors"]) == rep["stale_rows"],
                  f"{bg} stale 行数 {rep['stale_rows']} == 台账 {w['stale_errors']}")
        for r in rep["sample"]:
            sample_out.append(spot_row(r, max(0, int(r["t_ms"]) - int(r["snapshot_fetched_at_ms"]))))

    # 4. 台账 -> 组汇总 pooled 对账
    for g in GROUPS:
        tot_err = sum(int(w["stale_errors"]) for w in ledger if w["group"] == g and w["policy"] == "ttl")
        tot_n = sum(int(w["orders"]) for w in ledger if w["group"] == g and w["policy"] == "ttl")
        gs = group_sum[g]
        check(tot_err == int(gs["stale_errors"]),
              f"{g} 台账 {len([w for w in ledger if w['group']==g and w['policy']=='ttl'])} 窗口 stale 合计 {tot_err} == group_summary {gs['stale_errors']}")
        check(tot_n == int(gs["pooled_orders"]), f"{g} 台账 orders 合计 {tot_n} == group_summary {gs['pooled_orders']}")
    for bg, pol in [("BASE-LEGACY", "legacy_none_marker"), ("BASE-ALWAYS", "always_refresh")]:
        tot_err = sum(int(w["stale_errors"]) for w in ledger if w["group"] == bg)
        bs = base_sum[bg]
        check(tot_err == int(bs["stale_errors"]),
              f"{bg} 台账 stale 合计 {tot_err} == baseline_summary {bs['stale_errors']}")

    # 事故时间线锚点硬校验
    inc = read_csv(d / "incident_timeline.csv")
    anchor = [r for r in inc if r["policy"] == "legacy_none_marker" and r["order_id"] == "ORD-B-600s"]
    check(len(anchor) == 1 and anchor[0]["outcome"] == "stale_error"
          and int(anchor[0]["served_age_ms"]) == 600000
          and parse_bool(anchor[0]["output_stamped"]) is False,
          "事故锚点：legacy ORD-B-600s 年龄=600000ms、输出无时间戳、结局 stale_error")
    g4_a = [r for r in inc if r["policy"] == "ttl_G4_600s" and r["order_id"] == "ORD-A-599s"]
    check(len(g4_a) == 1 and g4_a[0]["outcome"] == "stale_error",
          "G4(600s) 在 t=599s 仍服务旧快照 → stale_error（说明 600s 档本身不安全）")
    g1_b = [r for r in inc if r["policy"] == "ttl_G1_10s" and r["order_id"] == "ORD-B-600s"]
    check(len(g1_b) == 1 and g1_b[0]["outcome"] == "correct_reject",
          "G1(10s) 在 t=600s 刷新到真相 0 → correct_reject（不产生失败订单）")

    # 写抽查样本 CSV
    with (d / "log_audit_sample_py.csv").open("w", newline="", encoding="utf-8") as f:
        csv.writer(f).writerows(sample_out)

    md = ["# 调用日志独立抽查报告（scripts/audit_call_logs.py）", "",
          f"数据目录：`{args.data}`；抽查方式：全量不变量重算 + 每组 12 条等距样本 + 全部 stale 行。",
          "", f"**总体结论：{'全部校验通过' if failures == 0 else f'{failures} 项校验失败'}**", ""]
    md += reports
    md += ["", f"抽查样本明细：`log_audit_sample_py.csv`（{len(sample_out)-1} 行）。"]
    (d / "log_audit_report.md").write_text("\n".join(md) + "\n", encoding="utf-8")

    print("\n".join(reports))
    print(f"\n抽查样本已写 {d / 'log_audit_sample_py.csv'}（{len(sample_out)-1} 行）")
    print(f"报告已写 {d / 'log_audit_report.md'}")
    print(f"RESULT: {'PASS' if failures == 0 else 'FAIL'} ({failures} failures)")
    return 0 if failures == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
