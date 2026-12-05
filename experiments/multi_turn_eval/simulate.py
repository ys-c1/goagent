#!/usr/bin/env python3
"""多轮对话评测口径模拟实验.

目的: 论证三件事并给出一套多轮指标定义集.
  1) 单轮口径(只看最后一问)系统性高估多轮能力, 且高估幅度与轮数正相关;
  2) 按轮计分能反映全过程, 但前段错误会被后段回答掩盖, 仍不完整;
  3) 多轮指标定义集: 定义数 = 可考核的对话维度数(本实验取 4 维).

方法: 蒙特卡洛模拟. 不用真实模型, 因为论证需要的是"已知真值"——
模拟显式建模三种机制:
  - 上下文依赖: 第 t 轮以概率 dep(t) 依赖前文, 越往后依赖越强;
  - 错误传播: 上一轮答错后, 依赖上下文的轮次恢复概率大幅下降;
  - 表面恢复: 答错后的"恢复"有 45% 是表面的(自动判对, 人工复核判错).
人工复核 = 对每一轮用人工标签(剔除表面恢复)重判, 全程通过才算多轮能力达标.

轮数组: 2 / 4 / 6 / 10 (示例轮数取 2 与 10), 每组 50 段, 共 200 段.
固定随机种子, 结果可复现.
"""

import json
import math
import random

TURN_GROUPS = [2, 4, 6, 10]
N_PER_GROUP = 50
SEED = 20261206
SUPERFICIAL_P = 0.45  # 错误后"恢复"为表面恢复的概率


# ---------------------------------------------------------------- 对话生成

def gen_dialogue(rng, n_turns):
    """生成一段对话的逐轮真值标签.

    每轮记录:
      dep        是否上下文依赖轮
      auto       自动评测标签(表面恢复也算对)
      human      人工复核标签(表面恢复判错)
      superficial 是否表面恢复
    """
    skill = rng.betavariate(8.0, 2.5)  # 每段对话的模型水平, 均值约 0.76
    turns = []
    prev_auto = None
    for t in range(1, n_turns + 1):
        dep = t > 1 and rng.random() < min(0.30 + 0.06 * (t - 1), 0.85)
        if prev_auto is None or prev_auto:
            p_correct = skill
        else:  # 错误传播: 依赖上下文的轮次更难恢复
            p_correct = skill * (0.30 if dep else 0.75)
        auto = rng.random() < p_correct
        superficial = (
            auto and prev_auto is False and rng.random() < SUPERFICIAL_P
        )
        turns.append({
            "t": t,
            "dep": dep,
            "auto": auto,
            "superficial": superficial,
            "human": auto and not superficial,
        })
        prev_auto = auto
    return {"T": n_turns, "skill": skill, "turns": turns}


def gen_corpus(seed):
    rng = random.Random(seed)
    corpus = []
    for t in TURN_GROUPS:
        for _ in range(N_PER_GROUP):
            corpus.append(gen_dialogue(rng, t))
    return corpus


# ---------------------------------------------------------------- 指标定义

# 单轮口径与按轮计分
#   D_last  单轮口径: 只取每段对话最后一轮的自动标签
#   D_avg   按轮计分: 每段对话各轮自动标签的均值
# 多轮指标定义集(4 个可考核维度 -> 4 条定义):
#   M_task  任务完成维度: 全程完成率 = 整段各轮全对的对话占比
#   M_ctx   上下文保持维度: 上下文依赖轮的准确率
#   M_rec   错误恢复维度: P(第 t 轮对 | 第 t-1 轮错)
#   M_stab  稳定保持维度: P(第 t 轮对 | 第 t-1 轮对)
# 每条定义都有两个取值: 自动标签算出的值, 人工复核标签算出的值.

def dialogue_metrics(d, key):
    turns = d["turns"]
    labels = [t[key] for t in turns]
    return {
        "last": float(labels[-1]),
        "avg": sum(labels) / len(labels),
        "task": float(all(labels)),
    }


def group_metrics(dialogs, key):
    """组级指标: 前三个对对话取均值, 条件类指标在组内 pooled 计算."""
    n = len(dialogs)
    per = [dialogue_metrics(d, key) for d in dialogs]
    dep_hits = dep_tot = rec_hits = rec_tot = stab_hits = stab_tot = 0
    for d in dialogs:
        turns = d["turns"]
        for i, t in enumerate(turns):
            if t["dep"]:
                dep_tot += 1
                dep_hits += t[key]
            if i > 0:
                prev = turns[i - 1][key]
                if not prev:
                    rec_tot += 1
                    rec_hits += t[key]
                else:
                    stab_tot += 1
                    stab_hits += t[key]
    return {
        "D_last": sum(p["last"] for p in per) / n,
        "D_avg": sum(p["avg"] for p in per) / n,
        "M_task": sum(p["task"] for p in per) / n,
        "M_ctx": (dep_hits / dep_tot) if dep_tot else float("nan"),
        "M_rec": (rec_hits / rec_tot) if rec_tot else float("nan"),
        "M_stab": (stab_hits / stab_tot) if stab_tot else float("nan"),
        # 人工复核基准
        "human_task": sum(p["task"] for p in per) / n if key == "human" else None,
    }


# ---------------------------------------------------------------- 统计工具

def pearson(x, y):
    n = len(x)
    mx, my = sum(x) / n, sum(y) / n
    cov = sum((a - mx) * (b - my) for a, b in zip(x, y))
    vx = sum((a - mx) ** 2 for a in x)
    vy = sum((b - my) ** 2 for b in y)
    if vx == 0 or vy == 0:
        return float("nan")
    return cov / math.sqrt(vx * vy)


def _ranks(xs):
    order = sorted(range(len(xs)), key=lambda i: xs[i])
    ranks = [0.0] * len(xs)
    i = 0
    while i < len(order):
        j = i
        while j + 1 < len(order) and xs[order[j + 1]] == xs[order[i]]:
            j += 1
        avg = (i + j) / 2.0 + 1.0
        for k in range(i, j + 1):
            ranks[order[k]] = avg
        i = j + 1
    return ranks


def spearman(x, y):
    return pearson(_ranks(x), _ranks(y))


def t_stat(r, n):
    if r != r or abs(r) >= 1:  # nan 或退化
        return float("nan")
    return r * math.sqrt((n - 2) / (1 - r * r))


# ---------------------------------------------------------------- 实验流程

def run(seed):
    corpus = gen_corpus(seed)
    groups = {t: [d for d in corpus if d["T"] == t] for t in TURN_GROUPS}

    # 表 A: 各口径(自动标签) vs 人工复核全程通过率
    table_a = {}
    for t in TURN_GROUPS:
        auto = group_metrics(groups[t], "auto")
        human = group_metrics(groups[t], "human")
        table_a[t] = {
            "D_last": auto["D_last"],
            "D_avg": auto["D_avg"],
            "M_task": auto["M_task"],
            "human_task": human["M_task"],
            "human_turn_avg": human["D_avg"],
            "infl_last": auto["D_last"] - human["M_task"],
            "infl_avg": auto["D_avg"] - human["M_task"],
            "infl_task": auto["M_task"] - human["M_task"],
        }

    # 表 B: 同一指标定义, 自动标签值 vs 人工复核标签值
    defs = ["D_last", "D_avg", "M_task", "M_ctx", "M_rec", "M_stab"]
    table_b = {}
    for t in TURN_GROUPS:
        auto = group_metrics(groups[t], "auto")
        human = group_metrics(groups[t], "human")
        table_b[t] = {k: {"auto": auto[k], "human": human[k],
                          "diff": auto[k] - human[k]} for k in defs}

    # 逐对话: 单轮口径虚高指示变量 vs 轮数 (n=200 相关检验)
    xs = [d["T"] for d in corpus]
    ys = [dialogue_metrics(d, "auto")["last"] - dialogue_metrics(d, "human")["task"]
          for d in corpus]
    corr = {
        "pearson": pearson(xs, ys),
        "spearman": spearman(xs, ys),
        "t_pearson": t_stat(pearson(xs, ys), len(xs)),
        "n": len(xs),
    }

    # 按轮计分: 反映全过程的程度(与人工逐轮得分的相关), 对比单轮口径
    d_avg = [dialogue_metrics(d, "auto")["avg"] for d in corpus]
    d_last = [dialogue_metrics(d, "auto")["last"] for d in corpus]
    human_avg = [dialogue_metrics(d, "human")["avg"] for d in corpus]
    proc_corr = {"D_avg_vs_human": pearson(d_avg, human_avg),
                 "D_last_vs_human": pearson(d_last, human_avg)}

    # 按轮计分的掩盖效应: 前半程出过错、但按轮计分仍 >= 0.75 的对话
    masked = []
    for d in corpus:
        half = (d["T"] + 1) // 2
        early_err = any(not t["auto"] for t in d["turns"][:half])
        m = dialogue_metrics(d, "auto")
        h = dialogue_metrics(d, "human")
        if early_err and m["avg"] >= 0.75:
            masked.append({
                "T": d["T"],
                "avg_auto": m["avg"],
                "human_task": h["task"],
                "n_superficial": sum(t["superficial"] for t in d["turns"]),
            })
    mask_summary = {
        "n": len(masked),
        "avg_score": (sum(m["avg_auto"] for m in masked) / len(masked)) if masked else 0.0,
        "human_pass_rate": (sum(m["human_task"] for m in masked) / len(masked)) if masked else 0.0,
        "with_superficial": sum(1 for m in masked if m["n_superficial"] > 0),
    }

    return {"corpus": corpus, "table_a": table_a, "table_b": table_b,
            "corr": corr, "proc_corr": proc_corr, "mask": mask_summary,
            "masked_cases": masked}


def pick_examples(corpus):
    """示例轮数 2 与 10 各挑一段有代表性的对话."""
    ex2 = next(d for d in corpus if d["T"] == 2
               and not d["turns"][0]["auto"] and d["turns"][1]["auto"])
    ex10 = next(d for d in corpus if d["T"] == 10
                and not d["turns"][0]["auto"]
                and any(t["superficial"] for t in d["turns"])
                and sum(t["auto"] for t in d["turns"]) / 10 >= 0.7)
    return {"T=2": ex2, "T=10": ex10}


def main():
    res = run(SEED)
    corpus = res["corpus"]

    # 多种子稳健性: 轮数与单轮虚高的相关在 20 个种子下是否稳定为正
    rhos = []
    infl_by_group = {t: [] for t in TURN_GROUPS}
    for s in range(1000, 1020):
        r = run(s)
        rhos.append(r["corr"]["spearman"])
        for t in TURN_GROUPS:
            infl_by_group[t].append(r["table_a"][t]["infl_last"])
    robust = {"mean": sum(rhos) / len(rhos), "min": min(rhos),
              "frac_positive": sum(1 for x in rhos if x > 0) / len(rhos),
              "infl_last_by_group": {t: sum(v) / len(v)
                                     for t, v in infl_by_group.items()}}

    examples = pick_examples(corpus)

    out = {
        "seed": SEED,
        "turn_groups": TURN_GROUPS,
        "n_per_group": N_PER_GROUP,
        "table_a": res["table_a"],
        "table_b": res["table_b"],
        "corr_T_vs_inflation": res["corr"],
        "process_correlation": res["proc_corr"],
        "masking": res["mask"],
        "robustness_20seeds": robust,
        "examples": examples,
    }
    with open("experiments/multi_turn_eval/results.json", "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False, indent=2, default=str)

    # ---- 控制台摘要 ----
    print("== 表A: 口径值(自动) vs 人工复核全程通过率 ==")
    print(f"{'T':>3} {'D_last':>8} {'D_avg':>8} {'M_task':>8} "
          f"{'人工全程':>8} {'虚高_last':>9} {'虚高_avg':>9}")
    for t in TURN_GROUPS:
        a = res["table_a"][t]
        print(f"{t:>3} {a['D_last']:>8.3f} {a['D_avg']:>8.3f} {a['M_task']:>8.3f} "
              f"{a['human_task']:>8.3f} {a['infl_last']:>9.3f} {a['infl_avg']:>9.3f}")
    c = res["corr"]
    print(f"\n轮数 vs 单轮虚高(逐对话, n={c['n']}): "
          f"Pearson r={c['pearson']:.3f} (t={c['t_pearson']:.1f}), "
          f"Spearman rho={c['spearman']:.3f}")
    print(f"20 种子稳健性: Spearman 均值={robust['mean']:.3f}, "
          f"最小={robust['min']:.3f}, 为正比例={robust['frac_positive']:.0%}")
    print("20 种子分组虚高均值(D_last - 人工全程): " +
          ", ".join(f"T={t}: {robust['infl_last_by_group'][t]:.3f}"
                    for t in TURN_GROUPS))

    print("\n== 按轮计分: 与人工逐轮得分的相关 ==")
    p = res["proc_corr"]
    print(f"D_avg  vs 人工逐轮: r={p['D_avg_vs_human']:.3f}")
    print(f"D_last vs 人工逐轮: r={p['D_last_vs_human']:.3f}")
    m = res["mask"]
    print(f"掩盖案例(前半程有错且 D_avg>=0.75): {m['n']} 段, "
          f"平均 D_avg={m['avg_score']:.3f}, 人工全程通过率={m['human_pass_rate']:.3f}, "
          f"含表面恢复={m['with_superficial']} 段")

    print("\n== 表B: 同定义 自动值 vs 人工复核值 ==")
    defs = ["D_last", "D_avg", "M_task", "M_ctx", "M_rec", "M_stab"]
    print(f"{'定义':<8}" + "".join(f"{('T='+str(t)):>18}" for t in TURN_GROUPS))
    for k in defs:
        row = f"{k:<8}"
        for t in TURN_GROUPS:
            b = res["table_b"][t][k]
            row += f"{b['auto']:>7.3f}/{b['human']:>7.3f}{b['diff']:>+6.3f}"
        print(row)

    print("\n== 示例对话 ==")
    for name, d in examples.items():
        print(f"[{name}] skill={d['skill']:.2f}")
        for t in d["turns"]:
            print(f"  轮{t['t']:>2} dep={int(t['dep'])} "
                  f"auto={int(t['auto'])} human={int(t['human'])} "
                  f"{'<-- 表面恢复' if t['superficial'] else ''}")


if __name__ == "__main__":
    main()
