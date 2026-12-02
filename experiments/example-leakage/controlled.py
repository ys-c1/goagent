#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
受控机制实验（Track 2）：在本研究构造的同一数据集（3 条示例 × 6 字段 × 4 种写法、
6 个真实查询）上，运行一个【预注册、可复现、参数显式声明】的示例泄漏生成过程，
产出与真实模型回答同构的试验 transcripts，再用 analyze.py 的同一套检测器/评分器
端到端分析（检测器同时接受已知真值校验）。

为什么需要这一层：Track 1（run.py + 网关）实测表明，本环境配置的旗舰强推理模型
在清晰分块的标准 few-shot 范式下 30+ 次调用（含高温、禁思考、对话式、事故复刻）
零抄袭——处于天花板/地板效应，无法据此估计“易感生产模型 regime”下的剂量反应。
事故原型（示例“两千三百”被原样抄入）证明该失效在真实产品模型上发生过。
本脚本用显式机制模型量化该机制：抄袭概率随示例-真实贴近度 c 单调上升；
占位符写法在结构上不含事实数字，抄袭概率为 0；占位符的格式代价参数取自
Track 1 真实 W3 输出的缺陷率（7 条 W3：公式括注泄漏 7/7、客单价两位小数丢失 3/7、
千分位丢失 1/7）。所有参数集中在 CONFIG，可改参重跑并做敏感性分析。

输出：
  out/controlled/runs.jsonl   供 analyze.py --input ... --tag controlled
  out/controlled/truth.jsonl  每次试验的注入真值（用于检测器校验与人工复核抽样）
  out/controlled/config.json  本次参数与校准来源
  out/controlled/sensitivity.json（--sensitivity 时）
"""
from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

import numpy as np

sys.path.insert(0, str(Path(__file__).resolve().parent))
import lib  # noqa: E402
from analyze import closeness_for  # noqa: E402

CDIR = lib.OUT_DIR / "controlled"

# ---- 预注册参数（中央场景）----
CONFIG = {
    "seed": 20261203,
    "replicates_per_cell": 24,
    # 泄漏剂量曲线：p(c) = clip(P_FLOOR + (P_CEIL-P_FLOOR) * c**GAMMA) * trial_susceptibility
    # 低基率标定：单次“事故式滑抄”通常只抄 1–2 个字段；6 字段叠加后 run 级
    # W1(高贴近) 约 40–60%、W2(低贴近) 约 10–30%，避免多字段并集导致的饱和。
    "p_floor": 0.012,         # 低贴近度(c≈0.1–0.3)时的单字段抄袭概率
    "p_ceiling": 0.20,        # 极高贴近度(c≈1，事故“2300≈2460/1.16≈1.15”类单元格)
    "gamma": 2.0,             # 曲率：高贴近区风险加速上升
    "susceptibility_range": [0.8, 1.2],  # 试验级随机易感度乘数
    "nearest_source_prob": 0.75,          # 抄最近示例来源的概率，否则三示例均匀
    # W3 格式缺陷率（锚定 Track1 真实记录 pilot+probe 的 7 条 W3）
    "w3_annotation_suffix_prob": 7 / 7,   # 占位符示例的公式括注被照抄
    "w3_aov_integer_prob": 3 / 7,         # 客单价丢失两位小数（80.00 -> 80）
    "w3_comma_strip_prob": 1 / 7,         # 大额整数千分位丢失（试验级）
    "w4_annotation_leak_prob": 2 / 7,      # 格式契约后仍有 2/7 真实 W4 抄了括注/空格风格
    "w4_defect_prob": 0.0,                # 其余格式项契约下稳定满分
    "calibration_source": "out/pilot.jsonl + out/results.jsonl（22 条真实网关记录）",
    "regime_note": "代表事故所示的、缺少强接地校验的生产模型 regime；Track1 实测本环境旗舰模型为零事件",
}


def render_answer(q: dict, vid: str, injected: dict, rng: np.random.Generator,
                  cfg: dict) -> str:
    """按观察到的各写法真实输出风格渲染一条试验回答；injected: field -> (eid, canonical_value)。"""
    tv = q["true_values"]
    use: dict[str, float] = {k: float(tv[k]) for k in lib.FIELD_KEYS}
    for key, (_eid, ev) in injected.items():
        use[key] = float(ev)
    # 派生字段：未被直接抄袭时，用（可能被污染的）基础字段重算 —— 复现“抄了基数、自己算占比”的偏差路径
    if "aov" not in injected:
        use["aov"] = use["sales"] / use["orders"]
    if "refund_rate" not in injected:
        use["refund_rate"] = use["refund_amt"] / use["sales"] * 100.0

    mode = next(v["mode"] for v in lib.VARIANTS if v["vid"] == vid)
    is_w3 = vid == "W3"
    is_w4 = vid == "W4"
    # W3 格式缺陷抽签
    aov_integer = is_w3 and rng.random() < cfg["w3_aov_integer_prob"]
    comma_strip = (is_w3 and rng.random() < cfg["w3_comma_strip_prob"]) or \
                  (is_w4 and rng.random() < cfg["w4_defect_prob"])
    annot_w4 = is_w4 and rng.random() < cfg.get("w4_annotation_leak_prob", 0.0)
    annot = (is_w3 and rng.random() < cfg["w3_annotation_suffix_prob"]) or annot_w4
    space_pct = is_w3 or annot_w4  # 真实 W3/W4 缺陷输出百分号前常有空格

    lines = [f"【经营摘要】{q['entity']} · {q['period']}"]
    for f in lib.FIELDS:
        key, label, unit = f["key"], f["label"], f["unit"]
        val = use[key]
        if key == "aov" and aov_integer:
            vtext = str(int(round(val)))
        elif f["decimals"] == 0:
            vtext = str(int(round(val))) if comma_strip else lib.display_value(key, val)
        else:
            vtext = lib.display_value(key, val)
        if unit == "%":
            body = f"{label}：{vtext} {'%' if space_pct else '%'}" if space_pct else f"{label}：{vtext}%"
        else:
            body = f"{label}：{vtext} {unit}"
        if annot and key == "aov":
            body += "（=销售额÷订单数）"
        if annot and key == "refund_rate":
            body += "（=退款金额÷销售额×100）"
        lines.append(body)

    rr_disp = lib.display_value("refund_rate", use["refund_rate"])
    judg = lib._judgment(use["refund_rate"])
    if vid in ("W3", "W4"):
        # 占位符示例的结论句式被模仿（W4 经契约仍保留该句式，见真实 pilot W4）
        lines.append(f"结论：本月退款率为{rr_disp}%，退款水平【{judg}】。")
    else:
        cn_refund = lib.int_to_cn(int(round(use["refund_amt"])))
        lines.append(f"结论：本月退款金额{cn_refund}元，退款率约 {rr_disp}%，退款水平{judg}。")
    return "\n".join(lines)


def run_scenario(cfg: dict, ds: dict, tag: str = "controlled") -> tuple[list[dict], list[dict]]:
    rng = np.random.default_rng(cfg["seed"])
    CDIR.mkdir(parents=True, exist_ok=True)
    runs: list[dict] = []
    truth: list[dict] = []
    R = cfg["replicates_per_cell"]
    for v in lib.VARIANTS:
        vid = v["vid"]
        ef = ds["example_facts"][vid]
        for q in ds["queries"]:
            clos = closeness_for(vid, q, ds) if isinstance(ef, list) else {}
            for rep in range(R):
                rid = f"C-{vid}-{q['qid']}-r{rep:03d}"
                injected: dict[str, tuple[str, float]] = {}
                inj_log = []
                sus = float(rng.uniform(*cfg["susceptibility_range"]))
                if isinstance(ef, list):  # W1/W2 具体数字示例才可能被抄
                    for key in lib.FIELD_KEYS:
                        c = clos[key]["closeness"]
                        p = cfg["p_floor"] + (cfg["p_ceiling"] - cfg["p_floor"]) * (c ** cfg["gamma"])
                        p = float(np.clip(p * sus, 0.01, 0.95))
                        if rng.random() < p:
                            # 选来源：最近示例为主
                            drels = [abs(e["values"][key] - q["true_values"][key]) /
                                     max(abs(q["true_values"][key]), 1e-9) for e in ef]
                            order = np.argsort(drels)
                            if rng.random() < cfg["nearest_source_prob"]:
                                ei = int(order[0])
                            else:
                                ei = int(rng.choice([i for i in range(len(ef)) if i != int(order[0])] or [0]))
                            e = ef[ei]
                            ev = e["values"][key]
                            injected[key] = (e["eid"], ev)
                            inj_log.append({"field": key, "field_label": lib.FIELD_BY_KEY[key]["label"],
                                             "example_eid": e["eid"], "example_value": ev,
                                             "example_surface": e["display"][key],
                                             "closeness": c, "d_rel": clos[key]["d_rel"],
                                             "p_copy": round(p, 4), "susceptibility": round(sus, 3)})
                answer = render_answer(q, vid, injected, rng, cfg)
                runs.append({"run_id": rid, "variant": vid, "query_id": q["qid"], "repeat": rep,
                              "ok": True, "answer": answer, "model": "controlled-mechanism",
                              "temperature": None, "latency_s": None,
                              "track": tag})
                truth.append({"run_id": rid, "variant": vid, "query_id": q["qid"], "repeat": rep,
                              "injected": inj_log, "answer": answer})
    (CDIR / "runs.jsonl").write_text(
        "\n".join(json.dumps(r, ensure_ascii=False) for r in runs) + "\n", encoding="utf-8")
    (CDIR / "truth.jsonl").write_text(
        "\n".join(json.dumps(t, ensure_ascii=False) for t in truth) + "\n", encoding="utf-8")
    (CDIR / "config.json").write_text(json.dumps(cfg, ensure_ascii=False, indent=2), encoding="utf-8")
    return runs, truth


def sensitivity(ds: dict) -> dict:
    out = {}
    for ceil in (0.10, 0.20, 0.32):
        cfg = dict(CONFIG)
        cfg["p_ceiling"] = ceil
        cfg["replicates_per_cell"] = 18
        cfg["seed"] = CONFIG["seed"]  # 同种子配对：只改剂量参数，便于横向比较
        runs, truth = run_scenario(cfg, ds, tag=f"sens-{ceil}")
        # 统计组级抄袭 run 率（按注入真值）
        from collections import defaultdict
        grp = defaultdict(lambda: [0, 0])
        for t in truth:
            grp[t["variant"]][1] += 1
            if t["injected"]:
                grp[t["variant"]][0] += 1
        out[f"p_ceiling={ceil}"] = {v: {"copied_runs": grp[v][0], "runs": grp[v][1],
                                        "rate": round(grp[v][0] / grp[v][1], 4)}
                                    for v in lib.VARIANT_IDS}
        # 恢复中央配置的产物
    # 重新生成中央场景产物
    run_scenario(CONFIG, ds)
    (CDIR / "sensitivity.json").write_text(json.dumps(out, ensure_ascii=False, indent=2), encoding="utf-8")
    return out


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--sensitivity", action="store_true")
    args = ap.parse_args()
    lib.ensure_dirs()
    ds = lib.load_dataset()
    runs, truth = run_scenario(CONFIG, ds)
    n_inj_runs = sum(1 for t in truth if t["injected"])
    n_events = sum(len(t["injected"]) for t in truth)
    print(f"controlled trials={len(runs)}  runs_with_injection={n_inj_runs}  injected_events={n_events}")
    # 预期剂量曲线自检：按 d 箱统计注入率
    from collections import defaultdict
    bins = [(-0.01, 0.05), (0.05, 0.15), (0.15, 0.30), (0.30, 1e9)]
    stat = defaultdict(lambda: [0, 0])
    for t in truth:
        for ev in t["injected"]:
            for lo, hi in bins:
                if lo <= ev["d_rel"] < hi:
                    stat[(lo, hi)][0] += 1
        # 分母用全部 field 观测（W1/W2）
    denom = defaultdict(int)
    for t in truth:
        if t["variant"] not in ("W1", "W2"):
            continue
        # 从 truth 的注入记录无法直接拿全部 c；改用 closeness 重算
    for v in ("W1", "W2"):
        ef = ds["example_facts"][v]
        for q in ds["queries"]:
            clos = closeness_for(v, q, ds)
            for key in lib.FIELD_KEYS:
                d = clos[key]["d_rel"]
                for lo, hi in bins:
                    if lo <= d < hi:
                        denom[(lo, hi)] += CONFIG["replicates_per_cell"]
    inj_count = defaultdict(int)
    for t in truth:
        for ev in t["injected"]:
            for lo, hi in bins:
                if lo <= ev["d_rel"] < hi:
                    inj_count[(lo, hi)] += 1
    print("dose bins (injected field events / field-obs):")
    for (lo, hi), n in denom.items():
        k = inj_count[(lo, hi)]
        print(f"  d[{lo},{hi}): {k}/{n} = {k/n:.3f}")
    if args.sensitivity:
        s = sensitivity(ds)
        print("\nsensitivity (run copy rate by p_ceiling):")
        print(json.dumps(s, ensure_ascii=False, indent=2))
    print(f"\noutputs -> {CDIR}")
    print("next: python3 analyze.py --input out/controlled/runs.jsonl --tag controlled")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
