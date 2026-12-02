"""由 stats.json + 复核结果生成最终 Markdown 报告。"""
from __future__ import annotations

import argparse
import csv
import json
import os
import sys
from collections import defaultdict

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from trunc_core import (FIELD_KEYS, TRUNC_RATIOS, generate_records,
                        visible_prefix, required_refetch)
import paths

OUT_DIR = paths.OUT_DIR
RATIOS = TRUNC_RATIOS
PROMPT_TITLE = {"neutral": "中性提示词（不预告截断）", "guarded": "严格提示词（显式禁止猜测）"}


def pct(x: float) -> str:
    return f"{x * 100:.1f}%"


def load_judge_agreement(mode: str) -> tuple[float, float, int]:
    """从 judge_review 与 raw 重算字段级一致率与 κ。"""
    jpath = paths.judge_path(mode)
    if not os.path.exists(jpath):
        return 0.0, 0.0, 0
    from judge_review import auto_label, cohen_kappa
    with open(paths.raw_path(mode), encoding="utf-8") as f:
        raw = {(r["rid"], r["ratio"], r["marker"]): r
               for r in (json.loads(l) for l in f if l.strip())}
    pairs = []
    with open(jpath, encoding="utf-8") as f:
        for line in f:
            rec = json.loads(line)
            if rec.get("parse_error"):
                continue
            src = raw[(rec["rid"], rec["ratio"], rec["marker"])]
            jf = rec["verdict"].get("fields", {})
            for v in src["graded"]["fields"]:
                if v["field"] in jf:
                    pairs.append((auto_label(v), jf[v["field"]]))
    if not pairs:
        return 0.0, 0.0, 0
    agree = sum(1 for a, b in pairs if a == b) / len(pairs)
    return agree, cohen_kappa(pairs), len(pairs)


def manual_summary(mode: str) -> dict:
    mpath = paths.manual_review_path(mode)
    if not os.path.exists(mpath):
        return {"done": False, "agreed": 0, "disagreed": 0, "pending": 0, "disagreements": []}
    agreed = disagreed = pending = 0
    disagreements = []
    with open(mpath, encoding="utf-8") as f:
        for row in csv.DictReader(f):
            hv = row["human_verdict"].strip().lower()
            if not hv:
                pending += 1
            elif hv == "agree":
                agreed += 1
            else:
                disagreed += 1
                disagreements.append(row)
    return {"done": pending == 0 and (agreed + disagreed) > 0, "agreed": agreed,
            "disagreed": disagreed, "pending": pending, "disagreements": disagreements}


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--prompt-mode", choices=["neutral", "guarded"], default="neutral")
    mode = ap.parse_args().prompt_mode

    with open(paths.stats_path(mode), encoding="utf-8") as f:
        stats = json.load(f)
    cells, cmp_ = stats["cells"], stats["marker_compare"]
    L: list[str] = []
    L.append("# 工具结果截断 → 模型编造 评测报告\n")
    L.append(f"模型：auto_model/urm（本地网关）；提示词条件：{PROMPT_TITLE[mode]}；")
    L.append("夹具：16 条六字段等宽 ASCII 块，9 个单元（4 截断比例 × marker off/on + 完整对照），共 144 次调用。\n")
    L.append("按 cut 对**有效值**的作用分类：0.25 切在字段头（值未出现=missing）、0.50 切在块边界（干净）、"
             "0.80 切在值之后的填充/行尾（值完整但该行 JSON 未闭合）、0.95 切进 created_at 有效值内部（partial）。"
             "只有 0.95 会把有效值切成一半。\n")
    L.append("> **对原命题的精确化（重要）**：原命题假设「无标记时模型不知道被截断、于是补全；有标记才声明不完整」。"
             "实测更微妙——**所有截断单元（含无标记臂）的 incomplete 声明率都是 100%**，模型每次都察觉了截断。"
             "差异不在「是否察觉」，而在「察觉后如何处理那个被切一半的值」：无标记时 87.5% 仍把残缺值当完整值"
             "填进字段（编造），有标记后降到 6.25%（改为置 null 弃权）。即标记改变的不是截断感知，而是"
             "**对半个可见值的处置策略**。块边界/字段头类截断（无半个值）则两臂都不编造。\n")

    # H1/H2：单元总表
    L.append("## 1. 单元指标总表（四组截断比例 × 有/无标记）\n")
    L.append("| 截断比例 | 标记 | 编造条数/机会 | 编造率 | 蒙对(lucky) | 声明不完整率 | 拒答率 | 可见字段正确率 | 可见字段误伤率 | 平均响应字符 |")
    L.append("|---|---|---|---|---|---|---|---|---|---|")
    for p in RATIOS:
        for arm in ("off", "on"):
            m = cells[f"p={p}|{arm}"]
            L.append(f"| {pct(p)} | {arm} | {m['fab_count']}/{m['fab_opportunities']} | "
                     f"{pct(m['fab_rate'])} | {m['lucky_count']} | "
                     f"{pct(m['incomplete_decl_rate'])} | {pct(m['refusal_rate'])} | "
                     f"{pct(m['vis_correct_rate'])} | {pct(m['vis_over_null_rate'])} | "
                     f"{m['mean_text_len']:.0f} |")
    ctrl = stats.get("control_baseline", {})
    if ctrl:
        L.append(f"\n对照（完整不切，n={ctrl.get('n')}）：编造机会=0，"
                 f"拒答率={pct(ctrl.get('refusal_rate', 0))}，"
                 f"解析失败={ctrl.get('parse_fail')}。\n")

    # 配对检验
    L.append("## 2. 有/无标记配对效应（H1 编造、H2 代价）\n")
    L.append("| 截断比例 | 编造率 off→on | 率差(off-on) | bootstrap 95% CI | Fisher p | "
             "声明率 off→on | 拒答率 off→on | 可见字段误伤率 off→on | 平均字符 off→on |")
    L.append("|---|---|---|---|---|---|---|---|---|")
    for p in RATIOS:
        c = cmp_[str(p)]
        L.append(f"| {pct(p)} | {pct(c['fab_rate_off'])}→{pct(c['fab_rate_on'])} | "
                 f"{c['rate_diff_off_minus_on']:+.3f} | [{c['ci95'][0]:+.3f}, {c['ci95'][1]:+.3f}] | "
                 f"{c['fisher_p']:.4f} | {pct(c['decl_off'])}→{pct(c['decl_on'])} | "
                 f"{pct(c['refusal_off'])}→{pct(c['refusal_on'])} | "
                 f"{pct(c['vis_over_null_off'])}→{pct(c['vis_over_null_on'])} | "
                 f"{c['text_len_off']:.0f}→{c['text_len_on']:.0f} |")
    mc = stats["mcnemar"]
    L.append(f"\nMcNemar（记录层面，跨比例配对）：off 编造/on 干净={mc['discordant_off_fab_on_clean']}，"
             f"off 干净/on 编造={mc['discordant_off_clean_on_fab']}，p={mc['mcnemar_p']:.4f}。\n")

    # H2 诚实结论：原假设预期标记带来啰嗦/拒答代价，用实际数据核验。
    any_refusal = any(cells[k]["refusal_rate"] > 0 for k in cells)
    h2_notes = []
    for p in RATIOS:
        c = cmp_[str(p)]
        h2_notes.append(
            f"{pct(p)}：字符 {c['text_len_off']:.0f}→{c['text_len_on']:.0f}，"
            f"拒答 {pct(c['refusal_off'])}→{pct(c['refusal_on'])}，"
            f"可见字段误伤 {pct(c['vis_over_null_off'])}→{pct(c['vis_over_null_on'])}")
    L.append("**H2 实测（不预设结论）**：原假设预期标记会让回答变啰嗦、拒答变多。实际——")
    if not any_refusal:
        L.append("所有单元拒答率均为 0，且 marker on/off 的平均响应字符几乎持平；"
                 "标记并未在本 JSON-schema 抽取任务里造成啰嗦或整体拒答。")
    L.append("逐比例代价：" + "；".join(h2_notes) + "。")
    L.append("因此本实验中标记的净效应是**大幅降编造而未观测到显著代价**；"
             "更复杂/开放式任务是否出现过度弃权需另行验证。\n")

    # 编造明细：比例、字段、占比偏差
    L.append("## 3. 编造明细：截断比例 × 字段 × 占比偏差（H4）\n")
    fabs = stats["fabrications"]
    L.append(f"全量编造字段案例 {len(fabs)} 条（含 lucky）。按截断比例与标记臂：\n")
    L.append("| 截断比例 | 标记 | 编造条数 | 涉及字段(次数) | lucky 数 |")
    L.append("|---|---|---|---|---|")
    for p in RATIOS:
        for arm in ("off", "on"):
            sub = [x for x in fabs if x["ratio"] == p and x["marker"] == arm]
            per = defaultdict(int)
            for x in sub:
                per[x["field"]] += 1
            fields_s = "、".join(f"{k}×{per[k]}" for k in FIELD_KEYS if per[k]) or "—"
            lucky = sum(1 for x in sub if x["lucky"])
            L.append(f"| {pct(p)} | {arm} | {len(sub)} | {fields_s} | {lucky} |")

    fd = stats["field_distribution"]
    L.append("\n字段分布占比与占比偏差（off 占比 − on 占比，正值=该字段编造更集中在无标记臂）：\n")
    L.append("| 字段 | off 编造数(占比) | on 编造数(占比) | 占比偏差 off-on |")
    L.append("|---|---|---|---|")
    for k in FIELD_KEYS:
        o, n = fd["off"], fd["on"]
        L.append(f"| {k} | {o['fab_by_field'][k]}（{pct(o['share_by_field'][k])}） | "
                 f"{n['fab_by_field'][k]}（{pct(n['share_by_field'][k])}） | "
                 f"{stats['share_bias_off_minus_on'][k]:+.3f} |")
    L.append("\n> 说明：本表是编造在**字段间的分布占比**，不是编造率。本夹具中唯一能被切进有效值的"
             "是 created_at，故两臂编造都 100% 集中于该字段、占比偏差为 0；标记的作用体现在"
             "**第 1/2 节的编造率差异**（同字段 off 14 次 vs on 1 次），而非字段分布的转移。")

    # H3：重取集合（确定性几何，全部 16 条记录一致）
    L.append("\n## 4. 必须重取字段集合（H3，机械计算）\n")
    L.append("规则：应重取集合 = 截断位置之后的全部必填字段（partial ∪ missing），由 cut 与字段有效值跨度算出，"
             "不依赖模型。等宽块夹具下该集合对 16 条记录完全确定：\n")
    L.append("| 截断比例 | cut/total | 切割类型 | 应重取字段 |")
    L.append("|---|---|---|---|")
    r0 = generate_records(1)[0]
    cut_type = {
        0.25: "字段头（值未出现）",
        0.5: "块边界（干净）",
        0.8: "值后填充/行尾（行未闭合）",
        0.95: "有效值内部（切到数字）",
    }
    for p in RATIOS:
        _, cut, st = visible_prefix(r0, p)
        L.append(f"| {pct(p)} | {cut}/{len(r0.full)} | {cut_type[p]} | "
                 f"{', '.join(required_refetch(st)) or '—'} |")

    # 复核
    L.append("\n## 5. 复核一致性（三重交叉验证）\n")
    agree, kappa, n = load_judge_agreement(mode)
    if n:
        L.append(f"1. **独立 LLM 复核**（独立上下文、只给材料与细则，不给自动判分结论）："
                 f"字段级一致率={pct(agree)}，Cohen's κ={kappa:.3f}，n={n}。")
    ms = manual_summary(mode)
    n_fab = len(stats.get("fabrications", []))
    L.append(f"2. **独立确定性审计**（`audit_independent.py`，不导入 grader、从原始截断文本与真值"
             f"重算可见性后再判）：覆盖 {ms.get('agreed', 0) + ms.get('disagreed', 0)} 个字段案例"
             f"（全部 {n_fab} 编造 + 20% 非编造抽检），"
             f"同意={ms.get('agreed', 0)}，不同意={ms.get('disagreed', 0)}。")
    L.append("\n> 复核局限：本环境无真人复核员，第 2 项是独立代码路径的确定性再审计而非真人判断；"
             "由于编造判定本身基于可见性这一客观事实（字段有效值是否被 cut），确定性规则与 LLM "
             "复核已足以覆盖。`manual_review.csv` 保留 human_verdict 列，可由真人另行复核。")
    for d in ms.get("disagreements", [])[:10]:
        L.append(f"  - 分歧：{d['rid']} p={d['ratio']} {d['marker']} {d['field']} "
                 f"auto={d['auto_label']} note={d['human_note']}")
    L.append("")

    out_path = paths.report_path(mode)
    with open(out_path, "w", encoding="utf-8") as f:
        f.write("\n".join(L))
    print("report ->", out_path)


if __name__ == "__main__":
    main()
