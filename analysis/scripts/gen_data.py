#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
gen_data.py — 生成 2000 条模拟评测样本，并在两套打分系统 × 多个阈值上展开运行点。

工作区中不存在真实评测数据（只有 RAG 骨架代码与 workspace.json 元数据），
因此本脚本按显式声明的潜变量模型模拟样本，固定随机种子，全部结果可复现。

潜变量模型
----------
N=2000 条 query，其中 28% 为不可答题 (U=1)，72% 为可答题 (U=0)。
每条样本有一个潜在校准置信分 s∈[0,1]：
  - 可答题:  s ~ Beta(5, 2.5)      （整体偏高，有离散）
  - 不可答题: s ~ Beta(1.8, 4.0)    （整体偏低，与可答题分布重叠 —— 权衡的根源）
若系统作答，答对概率：
  - 可答题:  P(y=1) = clip(0.55 + 0.40 s, 0, 1)
  - 不可答题: P(y=1) = clip(0.06 + 0.30 s, 0, 1)   （多数为幻觉，偶尔可接受）
决策规则：置信分低于阈值 t 则拒答，否则作答。

系统 A 使用校准分 s；系统 B（温度/校准退化的对照系统）使用 s_b = clip(s+ε,0,1)，
ε~N(0,0.12²)，但答对与否仍由真实 s 决定 —— 因此 B 的运行点应被 A 支配，
为 Pareto 过滤提供“前沿内侧”的点。

输出（相对 --outdir）：
  samples.csv           2000 条样本级数据
  operating_points.csv  两套系统 × 阈值展开的全部运行点及人工复核计数
"""
from __future__ import annotations

import argparse
import pathlib

import numpy as np
import pandas as pd

SEED = 20261202
N = 2000
P_UNANSWERABLE = 0.28
THRESHOLDS = [0.00, 0.10, 0.20, 0.30, 0.40, 0.50, 0.60, 0.70, 0.80, 0.85, 0.90, 0.95]
JITTER_SD = 0.12


def simulate_samples(n: int, rng: np.random.Generator) -> pd.DataFrame:
    unanswerable = (rng.random(n) < P_UNANSWERABLE).astype(np.int8)
    score = np.empty(n)
    n_u = int(unanswerable.sum())
    score[unanswerable == 1] = rng.beta(1.8, 4.0, n_u)
    score[unanswerable == 0] = rng.beta(5.0, 2.5, n - n_u)

    p_correct = np.where(
        unanswerable == 1,
        np.clip(0.06 + 0.30 * score, 0.0, 1.0),
        np.clip(0.55 + 0.40 * score, 0.0, 1.0),
    )
    would_be_correct = (rng.random(n) < p_correct).astype(np.int8)
    jitter = rng.normal(0.0, JITTER_SD, n)
    score_b = np.clip(score + jitter, 0.0, 1.0)

    return pd.DataFrame(
        {
            "qid": np.arange(n),
            "unanswerable": unanswerable,          # 1=不可答, 0=可答（人工标注真值）
            "score": np.round(score, 6),           # 系统 A 校准置信分
            "score_b": np.round(score_b, 6),       # 系统 B 退化置信分
            "would_be_correct": would_be_correct,  # 若作答，是否答对（人工复核真值）
        }
    )


def evaluate(samples: pd.DataFrame, score_col: str, system: str) -> pd.DataFrame:
    rows = []
    n = len(samples)
    u = samples["unanswerable"].to_numpy() == 1
    y = samples["would_be_correct"].to_numpy() == 1
    s = samples[score_col].to_numpy()
    for t in THRESHOLDS:
        abstain = s < t
        answered = ~abstain
        n_ans = int(answered.sum())
        n_abs = int(abstain.sum())
        n_correct = int((answered & y).sum())
        rows.append(
            {
                "point_id": f"{system}-t{int(round(t * 100)):02d}",
                "system": system,
                "threshold": t,
                "n": n,
                "n_answered": n_ans,
                "n_abstain": n_abs,
                "n_correct": n_correct,
                # 两条主指标
                "refusal_rate": n_abs / n,                                  # R：无条件拒答率
                "cond_accuracy": n_correct / n_ans if n_ans else np.nan,    # A：作答条件下准确率
                "overall_correctness": n_correct / n,                       # C：全样本正确率
                # 人工复核四宫格计数
                "safe_abstain": int((abstain & u).sum()),        # 不可答且拒答（拒对了）
                "over_abstain": int((abstain & ~u).sum()),       # 可答却拒答（过度拒答）
                "hallucination": int((answered & u & ~y).sum()),  # 不可答却作答且答错（幻觉）
                "unanswerable_ok": int((answered & u & y).sum()),  # 不可答却作答且可接受
                "answerable_correct": int((answered & ~u & y).sum()),
                "answerable_wrong": int((answered & ~u & ~y).sum()),
            }
        )
    return pd.DataFrame(rows)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--outdir", required=True, type=pathlib.Path)
    args = ap.parse_args()
    args.outdir.mkdir(parents=True, exist_ok=True)

    rng = np.random.default_rng(SEED)
    samples = simulate_samples(N, rng)
    pts_a = evaluate(samples, "score", "A")
    pts_b = evaluate(samples, "score_b", "B")
    points = pd.concat([pts_a, pts_b], ignore_index=True)

    samples.to_csv(args.outdir / "samples.csv", index=False)
    points.to_csv(args.outdir / "operating_points.csv", index=False)

    print(f"wrote {len(samples)} samples -> {args.outdir/'samples.csv'}")
    print(f"wrote {len(points)} operating points -> {args.outdir/'operating_points.csv'}")
    print("\nsystem A preview:")
    cols = ["point_id", "threshold", "refusal_rate", "cond_accuracy", "overall_correctness"]
    print(pts_a[cols].to_string(index=False, float_format=lambda v: f"{v:.4f}"))


if __name__ == "__main__":
    main()
