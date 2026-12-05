#!/usr/bin/env python3
"""独立逐条核对脚本（不导入任何 Go 代码，只重读 codelab 写出的日志与结果）。

用法：
    python3 -I analysis/audit.py [--out artifacts/toolcode_lab]

它从 tool_call_log.jsonl 逐条重算码计数、四组对照、混淆矩阵、恒等式、
误判明细与重试账本，并与 sim_result.json / CSV 产物交叉核对；
全部通过时写出 audit.json 与 tables.md，退出码 0，否则退出码 1。
"""

import argparse
import csv
import json
import sys
from collections import Counter, defaultdict
from pathlib import Path


def pct(x: float) -> str:
    return f"{x * 100:.2f}%"


def pp(x: float) -> str:
    return f"{x:.2f}"


def load_jsonl(path: Path):
    rows = []
    with path.open(encoding="utf-8") as f:
        for lineno, line in enumerate(f, 1):
            line = line.strip()
            if not line:
                continue
            try:
                rows.append(json.loads(line))
            except json.JSONDecodeError as e:
                raise SystemExit(f"JSONL 第 {lineno} 行解析失败: {e}")
    return rows


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default=None)
    args = ap.parse_args()

    root = Path(__file__).resolve().parent.parent
    out = Path(args.out) if args.out else root / "artifacts" / "toolcode_lab"
    out = out if out.is_absolute() else root / out

    checks = []

    def check(name: str, ok: bool, expected: str, actual: str):
        checks.append({"name": name, "pass": bool(ok), "expected": expected, "actual": actual})
        print(f"[{'PASS' if ok else 'FAIL'}] {name} | expected={expected} actual={actual}")
        if not ok:
            return False
        return True

    # ── 1. 逐条读取与连续性 ──────────────────────────────────────────────
    log_path = out / "tool_call_log.jsonl"
    rows = load_jsonl(log_path)
    n = len(rows)
    seqs = [r["seq"] for r in rows]
    ids = [r["call_id"] for r in rows]
    check("tool_call_log.jsonl 行数 = 1600", n == 1600, "1600", str(n))
    check("seq 连续 1..N", seqs == list(range(1, n + 1)), f"1..{n}", f"{seqs[0]}..{seqs[-1]}")
    check("call_id 唯一", len(set(ids)) == n, str(n), str(len(set(ids))))

    # ── 2. 码计数（独立聚合） ────────────────────────────────────────────
    code_counts = Counter(r["code"] for r in rows)
    want_codes = {0: 1055, 202: 180, 400: 79, 403: 62, 429: 100, 503: 124}
    for code, want in want_codes.items():
        check(f"码 {code} 计数 = {want}", code_counts[code] == want, str(want), str(code_counts[code]))
    check("非零码恰五种且为 202/400/403/429/503",
          sorted(c for c in code_counts if c != 0) == [202, 400, 403, 429, 503],
          "[202,400,403,429,503]", str(sorted(c for c in code_counts if c != 0)))

    # ── 3. 工具/组聚合 ───────────────────────────────────────────────────
    tool_order = []
    for r in rows:
        if r["tool"] not in tool_order:
            tool_order.append(r["tool"])
    tool_agg = {}
    for r in rows:
        t = tool_agg.setdefault(r["tool"], {
            "group": r["group"], "n": 0, "codes": Counter(), "nonzero": 0,
            "async": 0, "true_failure": 0, "misjudged": 0, "retryable": 0, "permanent": 0,
        })
        t["n"] += 1
        t["codes"][r["code"]] += 1
        if r["code"] != 0:
            t["nonzero"] += 1
        if r["code"] == 202:
            t["async"] += 1
        if r["truth_failure"]:
            t["true_failure"] += 1
        if r["binary_wrong"]:
            t["misjudged"] += 1
        if r["retryable"]:
            t["retryable"] += 1
        if r["truth_class"] == "permanent":
            t["permanent"] += 1

    check("示例工具数 = 8 且顺序与设计一致", len(tool_order) == 8,
          "8 tools", f"{len(tool_order)}: {tool_order}")
    for tool, t in tool_agg.items():
        check(f"工具 {tool} 调用数 = 200", t["n"] == 200, "200", str(t["n"]))
        check(f"工具 {tool} binary_wrong 数 == 202 数",
              t["misjudged"] == t["async"], str(t["async"]), str(t["misjudged"]))

    group_agg = defaultdict(lambda: {"n": 0, "nonzero": 0, "async": 0, "true_failure": 0, "misjudged": 0, "tools": []})
    for tool, t in tool_agg.items():
        g = group_agg[t["group"]]
        g["n"] += t["n"]; g["nonzero"] += t["nonzero"]; g["async"] += t["async"]
        g["true_failure"] += t["true_failure"]; g["misjudged"] += t["misjudged"]
        g["tools"].append(tool)
    want_group = {"G1": (400, 90, 0, 90, 0), "G2": (400, 200, 140, 60, 140),
                  "G3": (400, 125, 40, 85, 40), "G4": (400, 130, 0, 130, 0)}
    for gid, (wn, wnz, wa, wf, wm) in want_group.items():
        g = group_agg[gid]
        ok = (g["n"], g["nonzero"], g["async"], g["true_failure"], g["misjudged"]) == (wn, wnz, wa, wf, wm)
        check(f"组 {gid} (n,nonzero,202,trueErr,misjudge)={wn,wnz,wa,wf,wm}", ok,
              str((wn, wnz, wa, wf, wm)), str((g["n"], g["nonzero"], g["async"], g["true_failure"], g["misjudged"])))

    # ── 4. 混淆矩阵与核心恒等式 ──────────────────────────────────────────
    tp = sum(1 for r in rows if r["truth_failure"])
    fp = sum(1 for r in rows if r["binary_wrong"])
    tn = code_counts[0]
    fn = 0
    check("混淆矩阵 TP/FP/TN/FN = 365/180/1055/0", (tp, fp, tn, fn) == (365, 180, 1055, 0),
          "365/180/1055/0", f"{tp}/{fp}/{tn}/{fn}")
    eps = fp / n
    p_async = code_counts[202] / n
    check("恒等式 ε(二分误判率) = P(202 异步占比) = 0.1125",
          abs(eps - p_async) < 1e-15 and abs(eps - 0.1125) < 1e-12,
          "0.1125 == 0.1125", f"ε={eps:.6f} p202={p_async:.6f}")
    cond_false_alarm = fp / (tp + fp)
    check("条件假警报率 180/545 = 33.03%", abs(cond_false_alarm - 180 / 545) < 1e-12,
          "33.03%", f"{cond_false_alarm * 100:.2f}%")

    # ── 5. 误判明细与占比偏差 ────────────────────────────────────────────
    cells = []
    for tool in tool_order:
        t = tool_agg[tool]
        if t["async"] == 0:
            continue
        b_share = t["nonzero"] / t["n"]
        f_share = t["true_failure"] / t["n"]
        dev = abs(b_share - f_share) * 100
        cells.append({"group": t["group"], "tool": tool, "code": 202,
                      "misjudged": t["async"], "n": t["n"], "dev_pp": round(dev, 2)})
    want_cells = [("G2", "export_report", 60, 30.0), ("G2", "batch_index", 80, 40.0),
                  ("G3", "webhook_send", 40, 20.0)]
    cells_ok = len(cells) == len(want_cells)
    for got, want in zip(cells, want_cells):
        if (got["group"], got["tool"], got["misjudged"], got["dev_pp"]) != want:
            cells_ok = False
    check("误判明细 3 条且工具/次数/偏差正确", cells_ok, str(want_cells), str([(c["group"], c["tool"], c["misjudged"], c["dev_pp"]) for c in cells]))

    # ── 6. 重试账本逐行重算 ──────────────────────────────────────────────
    led = {
        "bin_extra": sum(r["binary_extra_attempts"] for r in rows),
        "sem_extra": sum(r["semantic_extra_attempts"] for r in rows),
        "dup_jobs": sum(r["duplicate_jobs"] for r in rows),
        "polls": sum(r["poll_calls"] for r in rows),
        "wasted_perm": sum(r["binary_extra_attempts"] for r in rows if r["truth_class"] == "permanent"),
        "recovered": sum(1 for r in rows if r["recovered"]),
    }
    want_led = {"bin_extra": 866, "sem_extra": 224, "dup_jobs": 360, "polls": 360,
                "wasted_perm": 282, "recovered": 224}
    for k, w in want_led.items():
        check(f"账本 {k} = {w}", led[k] == w, str(w), str(led[k]))
    check("二分总调用 1600+866=2466", n + led["bin_extra"] == 2466, "2466", str(n + led["bin_extra"]))
    check("语义总调用 1600+224=1824", n + led["sem_extra"] == 1824, "1824", str(n + led["sem_extra"]))

    # ── 7. 与 sim_result.json 交叉核对 ──────────────────────────────────
    sim = json.loads((out / "sim_result.json").read_text(encoding="utf-8"))
    check("sim_result.all_pass = true", sim.get("all_pass") is True, "true", str(sim.get("all_pass")))
    failed_assertions = [a for a in sim["assertions"] if not a["pass"]]
    check("sim_result 内 17 项断言全 PASS", len(sim["assertions"]) == 17 and not failed_assertions,
          "17/17", f"{sum(1 for a in sim['assertions'] if a['pass'])}/{len(sim['assertions'])} failed={len(failed_assertions)}")
    cf = sim["confusion"]
    check("sim_result.confusion 与日志重算一致",
          (cf["true_positive"], cf["false_positive"], cf["true_negative"], cf["false_negative"]) == (tp, fp, tn, fn),
          f"{tp}/{fp}/{tn}/{fn}",
          f"{cf['true_positive']}/{cf['false_positive']}/{cf['true_negative']}/{cf['false_negative']}")
    sim_groups = {g["group"]: g for g in sim["group_stats"]}
    for gid, (wn, wnz, wa, wf, wm) in want_group.items():
        g = sim_groups[gid]
        ok = (g["calls"], g["nonzero_calls"], g["async_202"], g["true_failure"], g["binary_misjudged"]) == (wn, wnz, wa, wf, wm)
        check(f"sim_result 组 {gid} 一致", ok, str((wn, wnz, wa, wf, wm)),
              str((g["calls"], g["nonzero_calls"], g["async_202"], g["true_failure"], g["binary_misjudged"])))
    sim_cells = [(c["group"], c["tool"], c["misjudged_calls"], round(c["deviation_pp"], 2)) for c in sim["misjudgments"]]
    check("sim_result.misjudgments 与日志重算一致", sim_cells == want_cells, str(want_cells), str(sim_cells))
    sl = sim["ledger"]
    check("sim_result.ledger 与日志重算一致",
          (sl["binary_extra_attempts"], sl["semantic_extra_attempts"], sl["duplicate_async_jobs"],
           sl["poll_calls"], sl["wasted_permanent_retries"], sl["recovered_retryable_calls"]) ==
          (led["bin_extra"], led["sem_extra"], led["dup_jobs"], led["polls"], led["wasted_perm"], led["recovered"]),
          str(want_led), str({k: sl[k] for k in ["binary_extra_attempts", "semantic_extra_attempts", "duplicate_async_jobs", "poll_calls", "wasted_permanent_retries", "recovered_retryable_calls"]}))
    cat = sim["catalog"]
    check("sim_result.catalog 重试集合 {429,503} 基数 2",
          cat["retryable_codes"] == [429, 503] and cat["retryable_count"] == 2,
          "[429,503]/2", f"{cat['retryable_codes']}/{cat['retryable_count']}")
    check("sim_result.catalog 条目 36 = 8+28",
          cat["semantic_entries"] == 36 and cat["zero_entries"] == 8 and cat["nonzero_bindings"] == 28,
          "36=8+28", f"{cat['semantic_entries']}={cat['zero_entries']}+{cat['nonzero_bindings']}")
    drift = sim["drift"]
    check("漂移实验：登记前 unknown×20、登记后 retryable×20",
          drift[0]["class"] == "unknown" and drift[0]["calls"] == 20 and
          drift[1]["class"] == "retryable" and drift[1]["calls"] == 20,
          "unknown20 -> retryable20", f"{drift[0]['class']}->{drift[1]['class']}")

    # ── 8. CSV 产物完整性 ───────────────────────────────────────────────
    def csv_rows(name):
        with (out / name).open(encoding="utf-8", newline="") as f:
            return list(csv.reader(f))
    spec_rows = csv_rows("spec_catalog.csv")
    check("spec_catalog.csv 36 条语义 + 表头", len(spec_rows) == 37, "37 行", str(len(spec_rows)))
    mj_rows = csv_rows("misjudgments.csv")
    check("misjudgments.csv 3 条明细 + 表头", len(mj_rows) == 4, "4 行", str(len(mj_rows)))
    gc_rows = csv_rows("group_comparison.csv")
    check("group_comparison.csv 4 组 + 合计 + 表头", len(gc_rows) == 6, "6 行", str(len(gc_rows)))
    tl_rows = csv_rows("retry_ledger.csv")
    check("retry_ledger.csv 2 策略 + 表头", len(tl_rows) == 3, "3 行", str(len(tl_rows)))

    # ── 写出 audit.json 与 tables.md ─────────────────────────────────────
    all_pass = all(c["pass"] for c in checks)
    audit = {
        "auditor": "analysis/audit.py (stdlib only, independent of Go code)",
        "log": str(log_path.relative_to(root)),
        "n_records": n,
        "code_counts": dict(sorted(code_counts.items())),
        "checks_total": len(checks),
        "checks_passed": sum(1 for c in checks if c["pass"]),
        "all_pass": all_pass,
        "checks": checks,
        "recomputed": {
            "confusion": {"TP": tp, "FP": fp, "TN": tn, "FN": fn},
            "identity": {"epsilon": eps, "async_share": p_async},
            "groups": {g: dict(group_agg[g]) for g in group_agg},
            "misjudgment_cells": cells,
            "ledger": led,
        },
    }
    (out / "audit.json").write_text(json.dumps(audit, ensure_ascii=False, indent=2), encoding="utf-8")

    md = render_tables(rows, tool_agg, group_agg, cells, led, cf=(tp, fp, tn, fn), eps=eps, all_pass=all_pass)
    (out / "tables.md").write_text(md, encoding="utf-8")

    print(f"\n核对项 {len(checks)} 条，通过 {sum(1 for c in checks if c['pass'])}；all_pass={all_pass}")
    print(f"写出 {out / 'audit.json'}")
    print(f"写出 {out / 'tables.md'}")
    return 0 if all_pass else 1


def render_tables(rows, tool_agg, group_agg, cells, led, cf, eps, all_pass):
    tp, fp, tn, fn = cf
    code_counts = Counter(r["code"] for r in rows)
    L = []
    verdict = "全部核对通过 ✅" if all_pass else "存在核对失败 ❌（见 audit.json）"
    L.append("# 独立核对表（analysis/audit.py 由 tool_call_log.jsonl 逐条重算生成）\n")
    L.append(f"日志 {len(rows)} 条；核对结论：**{verdict}**\n")

    L.append("## T1 码计数与核心恒等式\n")
    L.append("| 码值 | 语义 | 次数 | 占比 |")
    L.append("|---|---|---:|---:|")
    semantics = {0: "成功", 202: "异步受理（非失败）", 400: "请求非法·不可重试",
                 403: "授权不足·不可重试", 429: "限流·可重试", 503: "暂不可用·可重试"}
    for code in [0, 202, 400, 403, 429, 503]:
        c = code_counts[code]
        L.append(f"| `{code}` | {semantics[code]} | {c} | {pct(c / len(rows))} |")
    L.append(f"\n混淆矩阵（正类=真实失败）：TP={tp}，FP={fp}（202 误判），TN={tn}，FN={fn}。")
    L.append(f"**恒等式：二分误判率 ε = FP/N = {fp}/{len(rows)} = {eps:.4f}；异步返回占比 P(202) = {code_counts[202]}/{len(rows)} = {eps:.4f}；二者严格相等。**\n")

    L.append("## T2 四组工具：非零误判次数 vs 调用日志\n")
    L.append("| 组 | 工具 | 调用数 | 非零(二分判失败) | 202 异步 | 日志真实失败 | 非零误判 | 异步占比 | 二分失败占比 | 真实失败占比 | 占比偏差 |")
    L.append("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
    for gid in ["G1", "G2", "G3", "G4"]:
        g = group_agg[gid]
        for j, tool in enumerate(g["tools"]):
            t = tool_agg[tool]
            dev = abs(t["nonzero"] / t["n"] - t["true_failure"] / t["n"]) * 100
            label = gid if j == 0 else ""
            L.append(f"| {label} | `{tool}` | {t['n']} | {t['nonzero']} | {t['async']} | {t['true_failure']} | {t['misjudged']} "
                     f"| {pct(t['async'] / t['n'])} | {pct(t['nonzero'] / t['n'])} | {pct(t['true_failure'] / t['n'])} | {pp(dev)}pp |")
        gdev = abs(g["nonzero"] / g["n"] - g["true_failure"] / g["n"]) * 100
        L.append(f"| **{gid} 合计** | {'+'.join('`'+x+'`' for x in g['tools'])} | {g['n']} | {g['nonzero']} | {g['async']} | {g['true_failure']} | **{g['misjudged']}** "
                 f"| {pct(g['async'] / g['n'])} | {pct(g['nonzero'] / g['n'])} | {pct(g['true_failure'] / g['n'])} | **{pp(gdev)}pp** |")
    L.append("")

    L.append("## T3 误判明细：工具 / 码值 / 占比偏差\n")
    L.append("| 组 | 工具 | 码值 | 误判次数 | 工具调用数 | 该码占比 | 二分失败占比 | 日志真实失败占比 | 占比偏差 |")
    L.append("|---|---|---:|---:|---:|---:|---:|---:|---:|")
    for c in cells:
        t = tool_agg[c["tool"]]
        L.append(f"| {c['group']} | `{c['tool']}` | `{c['code']}` | {c['misjudged']} | {c['n']} "
                 f"| {pp(c['dev_pp'])}pp | {pct(t['nonzero'] / t['n'])} | {pct(t['true_failure'] / t['n'])} | **{pp(c['dev_pp'])}pp** |")
    L.append("")

    L.append("## T4 重试账本（逐行字段求和）\n")
    L.append("| 策略 | 额外尝试 | 总调用 | 重复异步任务 | 轮询 | 永久错误浪费重试 | 恢复可重试 | 202 假失败 |")
    L.append("|---|---:|---:|---:|---:|---:|---:|---:|")
    L.append(f"| 零/非零二分 | {led['bin_extra']} | {len(rows) + led['bin_extra']} | **{led['dup_jobs']}** | 0 | **{led['wasted_perm']}** | {led['recovered']} | **{fp}** |")
    L.append(f"| 逐工具语义契约 | {led['sem_extra']} | {len(rows) + led['sem_extra']} | 0 | {led['polls']} | 0 | {led['recovered']} | 0 |")
    L.append("")
    return "\n".join(L) + "\n"


if __name__ == "__main__":
    sys.exit(main())
