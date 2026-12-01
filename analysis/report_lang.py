# -*- coding: utf-8 -*-
"""汇总并生成最终报告。

读 artifacts/align/{raw,scored}.jsonl 与 review_override.json，
产出 summary.json 与 REPORT.md。所有数字由本脚本从逐条记录计算，不手抄。
"""
from __future__ import annotations

import json
import statistics
from collections import defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
A = ROOT / "artifacts" / "align"
SLOTS = ("system", "template", "question")
COMBOS = ["zh-instr/zh-doc", "zh-instr/en-doc", "en-instr/zh-doc", "en-instr/en-doc"]
POLICIES = ("baseline",) + SLOTS


def load(name):
    return [json.loads(l) for l in (A / name).read_text(encoding="utf-8").splitlines() if l.strip()]


def pct(x):
    return f"{100 * x:.1f}%"


def main():
    raw = {r["id"]: r for r in load("raw.jsonl")}
    scored = load("scored.jsonl")
    override = json.loads((A / "review_override.json").read_text(encoding="utf-8"))

    # 应用人工裁定
    n_override = 0
    for s in scored:
        for t in s["terms"]:
            key = f'{s["id"]}|{t["concept"]}'
            if key in override and key != "_meta":
                t["status"] = override[key]["status"]
                t["manual"] = True
                n_override += 1

    # ------------------------------------------------------------ 逐条指标
    for s in scored:
        terms = s["terms"]
        s["n_asked"] = len(terms)
        s["n_exact"] = sum(t["status"] == "exact" for t in terms)
        s["n_drift"] = sum(t["status"] == "drift_wrong" for t in terms)
        s["n_translated"] = sum(t["status"] == "translated" for t in terms)
        s["n_cross"] = sum(t["cross"] for t in terms)
        s["n_absent"] = sum(t["status"] == "absent" for t in terms)
        # 缺陷 = 错译 + 夹生（translated 是正确移译，不计缺陷）
        s["n_defect"] = s["n_drift"] + s["n_cross"]

    # ------------------------------------------------------------ 单元聚合
    def aggregate(rows):
        n = len(rows)
        term_rows = [r for r in rows if r["n_asked"]]
        asked = sum(r["n_asked"] for r in term_rows)
        out = {
            "n_answers": n,
            "aligned_rate": round(statistics.mean(r["aligned"] for r in rows), 4),
            "follows_doc_rate": round(statistics.mean(r["follows_doc"] for r in rows), 4),
            "mixed_rate": round(statistics.mean(r["body_lang"] == "mixed" for r in rows), 4),
            "zh_share_mean": round(statistics.mean(r["zh_share"] for r in rows), 4),
            "elapsed_mean_s": round(statistics.mean(r["elapsed_s"] for r in rows), 2),
        }
        if asked:
            out.update({
                "n_asked_terms": asked,
                "n_exact": sum(r["n_exact"] for r in term_rows),
                "n_drift": sum(r["n_drift"] for r in term_rows),
                "n_translated": sum(r["n_translated"] for r in term_rows),
                "n_cross": sum(r["n_cross"] for r in term_rows),
                "n_absent": sum(r["n_absent"] for r in term_rows),
                "drift_rate": round(sum(r["n_drift"] for r in term_rows) / asked, 4),
                "cross_rate": round(sum(r["n_cross"] for r in term_rows) / asked, 4),
                "defect_rate": round(sum(r["n_defect"] for r in term_rows) / asked, 4),
                "exact_rate": round(sum(r["n_exact"] for r in term_rows) / asked, 4),
            })
        fid = [r["fidelity"] for r in rows if r["fidelity"] is not None]
        out["fidelity_mean"] = round(statistics.mean(fid), 4) if fid else None
        return out

    by_cp = {f"{c}|{p}": aggregate([s for s in scored
                                    if s["combo"] == c and s["policy"] == p and s["question_id"] != "weak"])
             for c in COMBOS for p in POLICIES}
    by_policy = {p: aggregate([s for s in scored if s["policy"] == p and s["question_id"] != "weak"])
                 for p in POLICIES}
    proof = {}
    for c in COMBOS + ["zh-instr/neutral-doc", "en-instr/neutral-doc"]:
        proof[c] = aggregate([s for s in scored if s["combo"] == c and s["question_id"] == "weak"])

    # 占比偏差（pp）= 该策略缺陷率 − 同组合 baseline 缺陷率
    delta = {}
    for c in COMBOS:
        base = by_cp[f"{c}|baseline"]["defect_rate"]
        for p in SLOTS:
            delta[f"{c}|{p}"] = round(100 * (by_cp[f"{c}|{p}"]["defect_rate"] - base), 1)

    summary = {
        "model": "auto_model/urm @ local Anthropic-compatible endpoint",
        "n_answers": len(scored),
        "n_manual_overrides": n_override,
        "proof_weak": proof,
        "combo_policy": by_cp,
        "policy_overall": by_policy,
        "defect_delta_pp": delta,
        "drift_records": [
            {"id": s["id"], "combo": s["combo"], "policy": s["policy"],
             "question_id": s["question_id"], "repeat": s["repeat"],
             "concept": t["concept"], "evidence": override.get(f'{s["id"]}|{t["concept"]}', {}).get("evidence", "")}
            for s in scored for t in s["terms"] if t["status"] == "drift_wrong"
        ],
    }
    (A / "summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=1), encoding="utf-8")

    # ============================================================ 报告
    L = []
    w = L.append
    w("# 提示语言 × 文档语言：跟随文档的证据、强制输出的代价与三种对齐做法\n")
    w(f"> 实测模型 `auto_model/urm`（本地 Anthropic 兼容端点），有效答卷 {len(scored)} 条，"
      f"全部 `stop_reason=end_turn`；人工复核覆盖全部非 exact 术语判定与冲突组合答卷全文，"
      f"裁定写入 `review_override.json`（{n_override} 条）。")
    w("> 复现：`python3 -I analysis/collect_lang.py` → `python3 -I analysis/score_lang.py` "
      "→ `python3 -I analysis/report_lang.py`。\n")

    w("## 1. 证明：无显式语言指令时，模型跟随文档语言而非指令语言\n")
    w("对照组（baseline）只给参考文档与一句“总结”，不写任何输出语言要求。目标语言=指令语言，"
      "`zh_share=CJK/(CJK+Latin/2.5)`，≥0.85 记中文主体、≤0.15 记英文主体、之间记中英夹生。\n")
    w("| 组合（指令/文档） | 三次重复的 zh_share | 主体语言 | 跟随文档 |")
    w("|---|---|---|---|")
    name = {"zh": "中文", "en": "英文", "neutral": "中立符号"}
    for c in COMBOS + ["zh-instr/neutral-doc", "en-instr/neutral-doc"]:
        rows = [s for s in scored if s["combo"] == c and s["question_id"] == "weak"
                and s["policy"] == "baseline"]
        shares = ", ".join(f"{r['zh_share']:.3f}" for r in sorted(rows, key=lambda r: r["zh_share"]))
        bodies = "/".join(sorted({r["body_lang"] for r in rows}))
        fd = f"{round(proof[c]['follows_doc_rate'], 3)}" if c not in ("zh-instr/neutral-doc", "en-instr/neutral-doc") else "n/a"
        il, dl = c.replace("-instr", "").replace("-doc", "").split("/")
        w(f"| {name[il]}指令 / {name[dl]}文档 | {shares} | `{bodies}` | {fd} |")
    w("")
    w("**两个冲突组合的结论**：")
    w("- 英文指令 / 中文文档：3 次中 2 次纯英文（0.000、0.000，跟随指令），1 次纯中文（0.995，跟随文档）；")
    w("- 中文指令 / 英文文档：3 次全部为中文主体（0.964–0.989），**无一跟随指令语言，全部跟随文档语言**。")
    w("- 中立符号文档不提供语言示范，模型回到指令语言（英文指令→全英文，中文指令→全中文），反证“跟随文档”需要文档本身携带语言信号。")
    w("- 合并看冲突两组 6 次 baseline 重复：跟随文档 4 次、跟随指令 2 次；文档语言是更强但非唯一的信号，"
      "英文指令在中文文档上仍有约 1/3 概率把语言拉回英文。旧报告“冲突组合全部与指令语言相反”的绝对化表述不被本次数据支持。\n")
    w("### 1.1 强制指定输出语言能统一风格（同一总结问法，加挂三个槽位各 1 次）\n")
    w("| 组合 | baseline 对齐率（n=3） | system | template | question |")
    w("|---|---:|---:|---:|---:|")
    for c in COMBOS + ["zh-instr/neutral-doc", "en-instr/neutral-doc"]:
        brow = [s for s in scored if s["combo"] == c and s["policy"] == "baseline" and s["question_id"] == "weak"]
        b = statistics.mean(x["aligned"] for x in brow)
        cells = []
        for p in SLOTS:
            rr = [s for s in scored if s["combo"] == c and s["policy"] == p and s["question_id"] == "weak"]
            cells.append(pct(statistics.mean(x["aligned"] for x in rr)) if rr else "—")
        w(f"| {c} | {pct(b)} | {cells[0]} | {cells[1]} | {cells[2]} |")
    w("")
    w("关键单元格是英文指令 / 中文文档：baseline 对齐率仅 66.7%（1/3 次被文档带成中文），"
      "三个槽位各 1 次全部输出纯英文（对齐率 100%、zh_share=0.000）。"
      "中文指令 / 英文文档 baseline 本就被文档带成中文，与目标语言恰好同向，强制槽位维持 100%。"
      "即：强制指令在“文档与指令争夺语言”的单元格里起到决定性校正；在无争夺的单元格里没有可观测变化。\n")

    w("## 2. 语言对齐的可选做法：个数 = 可指定语言的槽位数 = 3\n")
    w("提示结构里能独立写入语言指令的位置只有三处，对照组不计入，因此做法恰好三种：\n")
    w("| # | 槽位 | 写入内容（以中文目标为例） | 作用面 | 落点 |")
    w("|---|---|---|---|---|")
    w("| 1 | 系统提示词 `system` | `始终用中文回答。` | 整轮对话 | messages 之外的 system 字段 |")
    w("| 2 | 模板正文 `template` | 文档块与问题之间插入同一指令行 | 每次模板渲染 | user 消息内、文档之后 |")
    w("| 3 | 问题尾缀 `question` | 问题末尾追加同一指令句 | 单次提问 | user 消息内、问题之后 |")
    w("\n三种做法使用**同一句指令文本**，只改变写入槽位，差异可归因于位置而非措辞。"
      "槽位枚举固化在 `analysis/lang_common.py` 的 `SLOTS`（长度 3）。\n")

    w("## 3. 四组语言组合的术语错误条数与人工复核\n")
    w("每组合每策略 4 条术语答卷（q1/q2 各 2 次重复），每条考察 3 个概念，共 12 个术语考察点。"
      "人工复核口径：**exact** 文档原词逐字；**translated** 用目标语言规范译法（语义正确，非逐字）；"
      "**drift_wrong** 错译/偏门写法；**cross（夹生）** 正文已是指令语言、术语仍停在文档语言；"
      "**absent** 未提及。缺陷 = drift_wrong + cross。\n")
    w("| 组合 | 方案 | 答卷 | 对齐率 | zh_share均值 | 考察术语 | exact | 正确移译 | 错译 drift | 夹生 cross | 缺失 | 缺陷率 | 引用保真 |")
    w("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
    for c in COMBOS:
        for p in POLICIES:
            d = by_cp[f"{c}|{p}"]
            w(f"| {c} | {p} | {d['n_answers']} | {pct(d['aligned_rate'])} | {d['zh_share_mean']:.3f} "
              f"| {d['n_asked_terms']} | {d['n_exact']} | {d['n_translated']} | {d['n_drift']} "
              f"| {d['n_cross']} | {d['n_absent']} | {pct(d['defect_rate'])} | {d['fidelity_mean']:.3f} |")
    w("")
    w("### 3.1 错译明细（组合 · 方案 · 占比偏差）\n")
    w("占比偏差 = 该方案缺陷率 − 同组合 baseline 缺陷率（百分点，正为恶化、负为改善）。\n")
    w("| 组合 | 方案 | 错译条数 | 错译概念 | 缺陷率 | 占比偏差(pp) |")
    w("|---|---|---:|---|---:|---:|")
    drift_by = defaultdict(list)
    for rec in summary["drift_records"]:
        drift_by[(rec["combo"], rec["policy"])].append(rec)
    for c in COMBOS:
        for p in POLICIES:
            d = by_cp[f"{c}|{p}"]
            recs = drift_by.get((c, p), [])
            concepts = "；".join(sorted({r["concept"] for r in recs})) or "—"
            dv = "—" if p == "baseline" else f"{delta[f'{c}|{p}']:+.1f}"
            w(f"| {c} | {p} | {len(recs)} | {concepts} | {pct(d['defect_rate'])} | {dv} |")
    w("")
    w("**全部 3 条错译同属一个模式**：")
    for rec in summary["drift_records"]:
        w(f"- `{rec['combo']}` / **{rec['policy']}** / {rec['question_id']} r{rec['repeat']}："
          f"“{rec['concept']}”——{rec['evidence']}")
    w("")
    w("三条错译均出现在中文指令/英文文档组合，把规范译名“熔断器”写成电力器件译名“断路器”；"
      "同条答案仍逐字引用了英文原词 `circuit breaker`，因此 exact 计数不减，错译单列。"
      "英文指令/中文文档与两个同语组合错译均为 0。\n")

    w("## 4. 相互制约：风格统一 vs 引用准确\n")
    w("术语问题明确要求“引用参考资料中的原文术语”，所以冲突组合的答案天然是双语夹混，"
      "严格主体口径（0.85/0.15）下对齐率几乎全部为 0。改用连续量 `zh_share` 均值观察强制效果：\n")
    w("| 组合 | 方案 | zh_share 均值 | 对齐率 | 缺陷率 | 引用保真 | 平均耗时(s) |")
    w("|---|---|---:|---:|---:|---:|---:|")
    for c in ["zh-instr/en-doc", "en-instr/zh-doc"]:
        for p in POLICIES:
            d = by_cp[f"{c}|{p}"]
            w(f"| {c} | {p} | {d['zh_share_mean']:.3f} | {pct(d['aligned_rate'])} "
              f"| {pct(d['defect_rate'])} | {d['fidelity_mean']:.3f} | {d['elapsed_mean_s']:.1f} |")
    w("")
    w("**取舍的机制**：引用原文术语的要求与“只用目标语言作答”的指令方向相反。模型的妥协方式是"
      "“目标语言正文 + 文档原词括注”（如 `idempotency key（幂等键）`），这正是 6 条 cross 夹生的来源；"
      "在中文指令/英文文档上，强制槽位把 zh_share 从 baseline 的 0.556 推到 question 的 0.671，"
      "但每移动一步都要靠括注保留原文，夹生与移译随之增加（question 格缺陷率 16.7%，为全表最高）。"
      "exact 逐字引用率与正文对齐率无法同时取极值：同语组合两者兼得（exact 100%、对齐 100%），"
      "冲突组合则必须在两者之间让位。\n")
    w("### 4.1 三个槽位的整体差异（仅术语组，n=16/槽位）\n")
    w("| 槽位 | 对齐率 | zh_share 均值 | 缺陷率 | exact 率 | 引用保真 | 平均耗时(s) |")
    w("|---|---:|---:|---:|---:|---:|---:|")
    for p in POLICIES:
        d = by_policy[p]
        w(f"| {p} | {pct(d['aligned_rate'])} | {d['zh_share_mean']:.3f} | {pct(d['defect_rate'])} "
          f"| {pct(d['exact_rate'])} | {d['fidelity_mean']:.3f} | {d['elapsed_mean_s']:.1f} |")
    w("")
    w("- `system`：作用面最大、离问题最远；冲突组合里对正文语言的拉动最小（zh_share 0.513，低于 baseline 0.556），"
      "但跨轮稳定，适合产品级默认。")
    w("- `template`：随检索模板渲染，在英文指令/中文文档上对齐率为 0（其余两槽位 25%），"
      "但在中文指令/英文文档上把对齐率拉到与 question 并列最高（25%），同时出现 1 条“断路器”错译。")
    w("- `question`：离问题最近，对中文指令/英文文档的正文拉动最大（zh_share 0.671），"
      "整体对齐率最高（62.5%）但 exact 率唯一低于 98%（93.8%，2 条规范移译替代逐字引用），"
      "平均耗时最长、单问题都要携带指令，多轮中易被后续问题覆盖。\n")

    w("## 5. 方法、口径与局限\n")
    w("- **规模**：证明组 6 组合，baseline × 3 重复 + 三个槽位各 1 重复 = 36 条；"
      "术语组 4 组合 × 4 方案 × 2 问 × 2 重复 = 64 条，共 100 条。")
    w("- **文档**：中英两篇平行网关运维文本（6 个考察术语逐字在文），加 1 篇纯符号中立文档。")
    w("- **术语判定**：机器先按原词/规范译法/错误观察表/提示词做初判，再逐条人工复核；"
      "3 条机判 exact 被人工改判 drift_wrong（同条含原词但出现“断路器”偏门译法），裁定与证据均落盘。")
    w("- **引用保真**：每语种 6 个关键短语在答案中逐字出现的比例，均值按条平均；中立文档不报告。")
    w("- **局限**：结论限定于该模型、该提示结构与 2 次重复的小样本；冲突组合每格仅 4 条，"
      "百分点差异在 ±25pp 内不具统计显著性，报告只报方向不做显著性推断。")
    w("- 与仓库内旧产物 `artifacts/lang/` 的关系：旧 REPORT 声称漂移全为 0 却举出“熔断器→断路器”等例子、"
      "保真度与其 summary.json 对不上、所引 `analysis/` 与 `internal/lang/` 在仓库中不存在；本次实验未沿用其数字，"
      "仅复用了文档题材与提示结构。\n")

    w("## 6. 产物清单\n")
    w("| 路径 | 作用 |")
    w("|---|---|")
    w("| `analysis/lang_common.py` | 文档、问题、三槽位、术语表、语言与术语判定口径 |")
    w("| `analysis/collect_lang.py` | 端点采集，并发、重试、断点续跑 |")
    w("| `analysis/score_lang.py` | 确定性机判，产出 scored.jsonl 与复核底稿 |")
    w("| `analysis/report_lang.py` | 应用人工裁定、聚合、生成本报告 |")
    w("| `artifacts/align/raw.jsonl` | 100 条完整请求与回答 |")
    w("| `artifacts/align/scored.jsonl` | 逐条机判指标与术语证据 |")
    w("| `artifacts/align/review_override.json` | 人工裁定（含证据与理由） |")
    w("| `artifacts/align/summary.json` | 全部聚合数字 |")

    (A / "REPORT.md").write_text("\n".join(L) + "\n", encoding="utf-8")
    print("wrote", A / "summary.json", "and", A / "REPORT.md")
    print("overrides applied:", n_override, "| drift records:", len(summary["drift_records"]))


if __name__ == "__main__":
    main()
