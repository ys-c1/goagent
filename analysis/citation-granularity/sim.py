#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
引用粒度核对实验（参数化、可复现的模拟，非真实用户实验）。

四组粒度：
  G1 块级   引用单元=块      e=300 字（题设块长）
  G2 组级   引用单元=句组×3  e=90  字
  G3 句级   引用单元=单句    e=30  字（题设句长）
  G4 从句级 引用单元=从句    e=10  字

单条结论核对耗时模型（每个引用标记 m）：
  定位扫描   = 0.5*e / v_scan        支持句在引用单元内位置均匀，期望扫一半
  确认阅读   = SENT / v_confirm      找到后只需精读那一句（30 字）
  标记开销   = m_overhead            点开引用、回找编号
  切分重组   = a_g（按概率发生）      证据被窗口切开，需跨块拼接
  错引惩罚   = p_mis（按概率发生）    标记指向单元不含支持句，需重找
  乘性噪声   = lognormal(sigma)      模拟个体差异
定位成功与否单独判定，不与耗时混为一谈。

所有阈值、速率、概率均为显式假设，集中在 CONST 区，校准真实数据后直接替换。
"""
import csv
import json
import math
import random

SEED = 20261203
N = 60                      # 每组结论条数
BLOCK, SENT = 300, 30       # 题设：块长 300，句长 30
TIMEOUT = 60.0              # 单条结论核对超时阈值（秒）
SHARE_BASELINE = 0.25       # 等占比基准：四组各 25%

V_SCAN = 10.0               # 扫读速率 字/秒
V_CONFIRM = 8.0             # 精读速率 字/秒
OVERHEAD = 2.0              # 每个引用标记的点开/回找开销（秒）
PENALTY_MIS = 15.0          # 错引一次的重找惩罚（秒）
SIGMA = 0.18                # 个体差异（对数正态 sigma）

GROUPS = [
    # key, 名称, 单元长度, 标记数范围, 错引概率/标记, 重组概率/标记, 重组耗时
    ("G1", "块级(300字)",   BLOCK, (1, 3), 0.05, 0.00, 0.0),
    ("G2", "句组(3句90字)", 90,    (1, 4), 0.07, 0.00, 0.0),
    ("G3", "句级(30字)",    SENT,  (1, 6), 0.12, 0.25, 1.2),
    ("G4", "从句(10字)",    10,    (2, 8), 0.18, 0.50, 2.5),
]

# 定位能力：块=无法定位到句；组=范围定位；句/从句=精确定位（从句可能缺语境）
POSITION = {"G1": "无法定位", "G2": "范围定位(90字内)", "G3": "精确定位(30字)", "G4": "精确定位(10字,语境易缺失)"}
POSITION_OK = {"G1": 0.0, "G2": 0.0, "G3": 1.0, "G4": 1.0}
CONTEXT_PENALTY = {"G1": -0.8, "G2": -0.2, "G3": 0.0, "G4": -0.15}


def marker_seconds(rng, e, p_mis, p_split, split_t):
    scan = 0.5 * e / V_SCAN
    confirm = SENT / V_CONFIRM
    t = scan + confirm + OVERHEAD
    if rng.random() < p_split:
        t += split_t
    if rng.random() < p_mis:
        t += PENALTY_MIS
    return t * rng.lognormvariate(0.0, SIGMA)


def feedback_score(rng, t, key, timed_out):
    if timed_out:
        return rng.uniform(1.0, 2.0)
    s = 5.0 - t / 25.0 + CONTEXT_PENALTY[key]
    return max(1.0, min(5.0, s + rng.uniform(-0.3, 0.3)))


def run():
    rng = random.Random(SEED)
    rows, timeouts = [], []
    for key, name, e, (mlo, mhi), p_mis, p_split, split_t in GROUPS:
        for cid in range(N):
            nmark = rng.randint(mlo, mhi)
            t = sum(marker_seconds(rng, e, p_mis, p_split, split_t) for _ in range(nmark))
            timed_out = t > TIMEOUT
            fb = feedback_score(rng, t, key, timed_out)
            rows.append({
                "group": key, "granularity": name, "claim_id": f"{key}-{cid:03d}",
                "unit_len": e, "markers": nmark, "seconds": round(t, 1),
                "timeout": timed_out, "positioning": POSITION[key],
                "position_ok": POSITION_OK[key], "feedback": round(fb, 2),
            })
            if timed_out:
                timeouts.append(rows[-1])
    return rows, timeouts


def summarize(rows):
    print("| 粒度 | 单元(字) | 平均标记数 | 平均核对耗时(s) | P50(s) | P90(s) | 最大(s) | 超时条数 | 超时率 | 占比偏差(vs25%) | 定位成功率 | 平均反馈 |")
    print("|---|---|---|---|---|---|---|---|---|---|---|---|")
    total_to = sum(1 for r in rows if r["timeout"])
    summary = []
    for key, name, *_ in GROUPS:
        g = [r for r in rows if r["group"] == key]
        ts = sorted(r["seconds"] for r in g)
        to = sum(1 for r in g if r["timeout"])
        rate = to / len(g)
        dev = rate - SHARE_BASELINE
        p50 = ts[len(ts) // 2]
        p90 = ts[int(len(ts) * 0.9)]
        pos = sum(r["position_ok"] for r in g) / len(g)
        summary.append({
            "group": key, "name": name, "avg_markers": round(sum(r["markers"] for r in g) / len(g), 2),
            "avg_sec": round(sum(ts) / len(ts), 1), "p50": round(p50, 1), "p90": round(p90, 1),
            "max": round(ts[-1], 1), "timeouts": to, "timeout_rate": round(rate, 3),
            "share_dev_pp": round(dev * 100, 1), "position_ok_rate": round(pos, 2),
            "avg_feedback": round(sum(r["feedback"] for r in g) / len(g), 2),
        })
        s = summary[-1]
        print(f"| {key} {name} | {g[0]['unit_len']} | {s['avg_markers']} | {s['avg_sec']} | {s['p50']} | {s['p90']} | {s['max']} | {to} | {rate:.1%} | {dev:+.1%} | {pos:.0%} | {s['avg_feedback']} |")
    print(f"\n超时总数 {total_to}；等占比基准下每组期望 {total_to/4:.1f} 条。")
    return summary


def answer_length_pass():
    """同 60 条结论，比较两种渲染方式下的答案长度与重复度。"""
    rng = random.Random(SEED + 1)
    TAG = 8  # 引用标记长度，如 [d#3:s7]
    print("\n## 答案长度与重复度（同一批结论，两种渲染）\n")
    print("| 粒度 | 平均标记数 | 标记总长(字) | 内联展开引用均长(字) | 重叠冗余(字/结论) | 重复引用率 |")
    print("|---|---|---|---|---|---|")
    for key, name, e, (mlo, mhi), *_ in GROUPS:
        totals = {"nmark": 0, "mark": 0, "expand": 0, "overlap": 0, "dup": 0}
        for _ in range(N):
            m = rng.randint(mlo, mhi)
            totals["nmark"] += m
            totals["mark"] += m * TAG
            totals["expand"] += m * e
            # 块/句组沿窗口滑动，相邻块重叠 24 字；句级做全局偏移去重后为 0
            totals["overlap"] += max(0, m - 1) * (24 if key in ("G1", "G2") else 0)
            cited = [rng.randint(0, 9) for _ in range(m)]
            totals["dup"] += (len(cited) - len(set(cited))) / m
        print(f"| {key} {name} | {totals['nmark']/N:.2f} | {totals['mark']/N:.0f} | "
              f"{totals['expand']/N:.0f} | {totals['overlap']/N:.1f} | {totals['dup']/N:.1%} |")


def main():
    rows, timeouts = run()
    with open("analysis/citation-granularity/results.csv", "w", newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=list(rows[0].keys()))
        w.writeheader()
        w.writerows(rows)
    print("# 四组粒度核对耗时与用户反馈（模拟，seed=%d，每组 n=%d）\n" % (SEED, N))
    print("假设：扫读 %g 字/秒、精读 %g 字/秒、单标记开销 %gs、错引惩罚 %gs、超时阈值 %gs。\n"
          % (V_SCAN, V_CONFIRM, OVERHEAD, PENALTY_MIS, TIMEOUT))
    summary = summarize(rows)
    answer_length_pass()
    print("\n## 超时样例（粒度 / 耗时 / 该组占比偏差）\n")
    print("| 结论 | 粒度 | 耗时(s) | 标记数 | 该组超时率 | 占比偏差(vs25%) | 反馈分 |")
    print("|---|---|---|---|---|---|---|")
    for r in timeouts[:12]:
        rate = next(s["timeout_rate"] for s in summary if s["group"] == r["group"])
        print(f"| {r['claim_id']} | {r['granularity']} | {r['seconds']} | {r['markers']} | "
              f"{rate:.1%} | {(rate-SHARE_BASELINE):+.1%} | {r['feedback']} |")
    with open("analysis/citation-granularity/summary.json", "w", encoding="utf-8") as f:
        json.dump({"constants": {"BLOCK": BLOCK, "SENT": SENT, "TIMEOUT": TIMEOUT,
                                 "V_SCAN": V_SCAN, "V_CONFIRM": V_CONFIRM, "SEED": SEED, "N": N},
                   "summary": summary, "timeout_samples": timeouts[:12]},
                  f, ensure_ascii=False, indent=2)


if __name__ == "__main__":
    main()
