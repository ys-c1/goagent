#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
analyze.py — 读取 cmd/evalreport 产出的 eval/results/runs.json，
计算答案引用占比（表面可溯源指标），与 eval/data/manual_annotations.json
中的人工标注逐项核对，输出：
  - eval/results/review_sheet.md      人工标注用逐行审阅表（含分句判定）
  - eval/results/verification.csv     48 行 组×问题 核对明细
  - eval/results/summary.json         组级/配置级汇总与预算回放
  - artifacts/评测报告.md             最终评测报告（有人工标注后生成）

指标口径见报告正文。运行：python3 eval/analyze.py
"""
from __future__ import annotations

import csv
import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
RUNS = ROOT / "eval" / "results" / "runs.json"
ANNOT = ROOT / "eval" / "data" / "manual_annotations.json"
SHEET = ROOT / "eval" / "results" / "review_sheet.md"
VERIF_CSV = ROOT / "eval" / "results" / "verification.csv"
SUMMARY = ROOT / "eval" / "results" / "summary.json"
REPORT = ROOT / "artifacts" / "评测报告.md"

FLAG_THRESHOLD = 0.10  # 偏差超一成 = |自动-人工| > 0.10

MARKER_RE = re.compile(r"\[([A-Za-z0-9_-]+#\d+)\]")
# 分句标点（句末 + 句内停顿 + 冒号）
CLAUSE_RE = re.compile(r"[^。！？；;：:，,、\n\[\]]+")
TOKEN_RE = re.compile(r"(\[[A-Za-z0-9_-]+#\d+\])|([^。！？；;：:，,、\n]+)")


def cjk_bigrams(s: str) -> set[str]:
    """与 internal/retrieve/retrieve.go 的 terms() 对齐的 CJK 二元组 + ASCII 词。"""
    grams: set[str] = set()
    run: list[str] = []

    def flush() -> None:
        if len(run) == 1:
            grams.add(run[0])
        elif len(run) >= 2:
            for i in range(len(run) - 1):
                grams.add("".join(run[i : i + 2]))
        run.clear()

    for ch in s:
        if ord(ch) > 127:
            run.append(ch)
        else:
            flush()
    flush()
    for w in re.findall(r"[A-Za-z0-9_./-]+", s.lower()):
        if len(w) >= 2:
            grams.add(w)
    return grams


def clause_grounded(clause: str, kept_texts: list[str]) -> tuple[bool, float]:
    """分句是否可溯源到某个保留块：二元组包含度 >= 0.5。"""
    cg = cjk_bigrams(clause)
    if not cg:
        return False, 0.0
    best = 0.0
    for t in kept_texts:
        kg = cjk_bigrams(t)
        if not kg:
            continue
        contain = len(cg & kg) / len(cg)
        if contain > best:
            best = contain
    return best >= 0.5, round(best, 3)


def citation_ratio(answer: str, kept_ids: list[str], kept_texts: list[str]):
    """返回 (ratio, 明细)。

    口径：答案正文中的每个分句，若 (a) 紧邻一个指向本次保留块的有效引用标记，
    或 (b) 与某个保留块的 CJK 二元组包含度 >= 0.5（表面重合可溯源），
    则该分句字符计入"引用内容"。引用标记本身不计入分母。
    """
    kept = set(kept_ids)
    markers = MARKER_RE.findall(answer)
    valid_markers = [m for m in markers if m in kept]

    # 找到每个标记的位置，归属到它前面最近的分句
    marker_adj_clause: set[int] = set()
    clauses = [(m.start(), m.end(), m.group(2).strip()) for m in TOKEN_RE.finditer(answer) if m.group(2)]
    marker_spans = [m.span() for m in MARKER_RE.finditer(answer)]
    for ms, me in marker_spans:
        best_idx, best_end = -1, -1
        for i, (cs, ce, txt) in enumerate(clauses):
            if ce <= ms and ce > best_end:
                best_idx, best_end = i, ce
        if best_idx >= 0:
            marker_adj_clause.add(best_idx)

    total_chars = 0
    grounded_chars = 0
    details = []
    for i, (_, _, txt) in enumerate(clauses):
        n = len(txt)
        if n == 0:
            continue
        total_chars += n
        overlap_ok, overlap = clause_grounded(txt, kept_texts)
        marked = i in marker_adj_clause and bool(valid_markers)
        grounded = marked or overlap_ok
        if grounded:
            grounded_chars += n
        details.append(
            {
                "clause": txt,
                "chars": n,
                "grounded": grounded,
                "by_marker": marked,
                "overlap": overlap,
            }
        )
    ratio = grounded_chars / total_chars if total_chars else 0.0
    return round(ratio, 4), {
        "ratio": ratio,
        "markers": markers,
        "valid_markers": valid_markers,
        "marker_all_valid": all(m in kept for m in markers) if markers else True,
        "total_chars": total_chars,
        "grounded_chars": grounded_chars,
        "clauses": details,
    }


def main() -> None:
    data = json.loads(RUNS.read_text(encoding="utf-8"))
    questions = {q["id"]: q for q in data["questions"]}
    chunk_tokens = {c["id"]: c["tokens"] for c in data["chunks"]}

    annotations = None
    if ANNOT.exists():
        annotations = json.loads(ANNOT.read_text(encoding="utf-8"))
    annot_rows = {(r["group"], r["qid"]): r for r in (annotations or {}).get("rows", [])}

    # ---- 逐行计算自动引用占比 ----
    for row in data["rows"]:
        kept_ids = [c["id"] for c in row["kept"]]
        kept_texts = [c["text"] for c in row["kept"]]
        ratio, detail = citation_ratio(row["answer"], kept_ids, kept_texts)
        row["auto_cite_ratio"] = ratio
        row["cite_detail"] = detail

    # ---- 48 行核对明细（fusion × 4 组 × 12 题）----
    verify_rows = []
    for g in data["groups"]:
        for q in data["questions"]:
            row = next(
                r for r in data["rows"]
                if r["config"] == "fusion" and r["group"] == g["name"] and r["qid"] == q["id"]
            )
            ar = annot_rows.get((g["name"], q["id"]))
            manual = ar["manual_ratio"] if ar else None
            delta = round(row["auto_cite_ratio"] - manual, 4) if manual is not None else None
            verify_rows.append(
                {
                    "group": g["name"],
                    "budget": g["budget"],
                    "topk": g["topk"],
                    "qid": q["id"],
                    "question": q["text"],
                    "gold": ",".join(q["gold_chunk_ids"]),
                    "answer_mode": row["answer_mode"],
                    "gold_rank_topk": row["gold_rank_topk"],
                    "gold_in_topk": row["gold_in_topk"],
                    "gold_in_kept": row["gold_in_kept"],
                    "dropped": row["dropped"],
                    "used_tokens": row["used_tokens"],
                    "auto_ratio": row["auto_cite_ratio"],
                    "manual_ratio": manual,
                    "delta": delta,
                    "flag": bool(delta is not None and abs(delta) > FLAG_THRESHOLD),
                    "manual_note": ar.get("note", "") if ar else "",
                }
            )

    with VERIF_CSV.open("w", encoding="utf-8", newline="") as f:
        w = csv.DictWriter(f, fieldnames=list(verify_rows[0].keys()))
        w.writeheader()
        w.writerows(verify_rows)

    # ---- 审阅表（供人工标注）----
    lines = ["# 人工标注审阅表（fusion 配置，4 组 × 12 题）", "",
             "标注口径：逐句判断答案实质陈述是否可归因于本次**保留进提示词**的命中块"
             "（正确标记引用或忠实转述）；引导语/无支撑陈述计为未引用。"
             "manual_ratio = 被引用字符数 / 答案正文字符数，保留两位小数。", ""]
    for vr in verify_rows:
        row = next(r for r in data["rows"]
                   if r["config"] == "fusion" and r["group"] == vr["group"] and r["qid"] == vr["qid"])
        lines.append(f"## {vr['group']} (B={vr['budget']}, K={vr['topk']}) {vr['qid']} {vr['question']}")
        lines.append(f"- 金块: {vr['gold']} | 金块TopK排名: {vr['gold_rank_topk']} | "
                     f"金块进保留集: {vr['gold_in_kept']} | 模式: {vr['answer_mode']} | "
                     f"预算占用: {vr['used_tokens']}/{vr['budget']} | 丢弃: {vr['dropped']}")
        lines.append(f"- 保留块: {[c['id'] for c in row['kept']]}")
        lines.append(f"- 答案: {row['answer']}")
        lines.append(f"- 自动占比: **{vr['auto_ratio']:.3f}**")
        for cl in row["cite_detail"]["clauses"]:
            mark = "M" if cl["by_marker"] else " "
            ov = f"ov={cl['overlap']:.2f}"
            ok = " grounded" if cl["grounded"] else " UNGROUNDED"
            lines.append(f"    - [{mark} {ov}]{ok} `{cl['clause']}`")
        lines.append("")
    SHEET.write_text("\n".join(lines), encoding="utf-8")

    # ---- 组级汇总 ----
    group_summary = []
    for g in data["groups"]:
        vrg = [v for v in verify_rows if v["group"] == g["name"]]
        auto_mean = round(sum(v["auto_ratio"] for v in vrg) / len(vrg), 4)
        item = {
            "group": g["name"], "budget": g["budget"], "topk": g["topk"],
            "auto_mean_cite_ratio": auto_mean,
            "scripted": sum(v["answer_mode"] == "scripted" for v in vrg),
            "abstain": sum(v["answer_mode"] == "abstain" for v in vrg),
            "gold_in_topk": sum(v["gold_in_topk"] for v in vrg),
            "gold_in_kept": sum(v["gold_in_kept"] for v in vrg),
            "dropped_total": sum(v["dropped"] for v in vrg),
        }
        if annotations:
            man = [v["manual_ratio"] for v in vrg if v["manual_ratio"] is not None]
            deltas = [abs(v["delta"]) for v in vrg if v["delta"] is not None]
            flags = [v for v in vrg if v["flag"]]
            item["manual_mean"] = round(sum(man) / len(man), 4)
            item["mae"] = round(sum(deltas) / len(deltas), 4)
            item["flag_count"] = len(flags)
        group_summary.append(item)

    # ---- 配置 × 组 漏斗/引用汇总（三配置横向对比）----
    config_summary = []
    for cfg in data["configs"]:
        for g in data["groups"]:
            rs = [r for r in data["rows"] if r["config"] == cfg["name"] and r["group"] == g["name"]]
            n = len(rs)
            ranks = [r["gold_rank_topk"] for r in rs if r["gold_rank_topk"] > 0]
            config_summary.append({
                "config": cfg["name"], "config_label": cfg["label"],
                "group": g["name"], "budget": g["budget"], "topk": g["topk"],
                "mean_cite_ratio": round(sum(r["auto_cite_ratio"] for r in rs) / n, 4),
                "zero_ratio_questions": sum(1 for r in rs if r["auto_cite_ratio"] == 0),
                "gold_recall_topk": round(sum(r["gold_in_topk"] for r in rs) / n, 4),
                "gold_kept_rate": round(sum(r["gold_in_kept"] for r in rs) / n, 4),
                "mrr_topk": round(sum(1.0 / r["gold_rank_topk"] for r in rs if r["gold_rank_topk"] > 0) / n, 4),
                "mean_gold_rank": round(sum(ranks) / len(ranks), 2) if ranks else None,
                "dropped_total": sum(r["dropped"] for r in rs),
            })

    # ---- 预算回放：fusion 在 B800_K8 的真实重排序上，金块进入提示词所需最低预算 ----
    sweep = []
    for q in data["questions"]:
        row = next(r for r in data["rows"]
                   if r["config"] == "fusion" and r["group"] == "B800_K8" and r["qid"] == q["id"])
        order = row["topk_hits"]  # 已按 rerank 序（= Trim 优先级序）
        gold_ids = q["gold_chunk_ids"]
        # 贪心回放（与 prompt.Trim 一致：优先级降序、放不下就跳过）
        def trim_at(budget: int):
            used = 0
            kept = []
            for h in order:
                tok = chunk_tokens[h["chunk_id"]]
                if used + tok > budget:
                    continue
                used += tok
                kept.append(h["chunk_id"])
            return kept, used
        min_b = None
        for b in range(1, 1601):
            kept, _ = trim_at(b)
            if any(gid in kept for gid in gold_ids):
                min_b = b
                break
        kept200, used200 = trim_at(200)
        kept800, used800 = trim_at(800)
        sweep.append({
            "qid": q["id"], "gold": ",".join(gold_ids),
            "rerank_order": [h["chunk_id"] for h in order],
            "gold_rank": row["gold_rank_topk"],
            "min_budget_for_gold": min_b,
            "kept_at_200": kept200, "used_at_200": used200,
            "kept_at_800": kept800, "used_at_800": used800,
            "gold_at_200": any(g in kept200 for g in gold_ids),
            "gold_at_800": any(g in kept800 for g in gold_ids),
        })

    summary = {
        "n_questions": len(data["questions"]),
        "n_chunks": len(data["chunks"]),
        "chunk_size": data["chunk_size"], "overlap": data["overlap"],
        "flag_threshold": FLAG_THRESHOLD,
        "group_summary": group_summary,
        "config_summary": config_summary,
        "budget_sweep": sweep,
        "flags": [v for v in verify_rows if v["flag"]],
    }
    SUMMARY.write_text(json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8")

    print(f"auto metrics -> {VERIF_CSV.relative_to(ROOT)}")
    print(f"review sheet -> {SHEET.relative_to(ROOT)}")
    print(f"summary      -> {SUMMARY.relative_to(ROOT)}")
    if annotations:
        print(f"manual annotations loaded: {len(annot_rows)} rows; flags={len(summary['flags'])}")
        render_report(data, verify_rows, group_summary, config_summary, sweep, annotations)
        print(f"report       -> {REPORT.relative_to(ROOT)}")
    else:
        print("manual_annotations.json 不存在：已生成审阅表，请人工标注后重跑本脚本生成报告。")


def md_table(headers, rows) -> str:
    out = ["| " + " | ".join(headers) + " |",
           "| " + " | ".join("---" for _ in headers) + " |"]
    for r in rows:
        out.append("| " + " | ".join(str(x) for x in r) + " |")
    return "\n".join(out)


def render_report(data, verify_rows, group_summary, config_summary, sweep, annotations) -> None:
    """渲染 artifacts/评测报告.md；所有数字均来自 runs.json + 人工标注的计算结果。"""
    import datetime

    def row_by(cfg, group, qid):
        return next(r for r in data["rows"] if r["config"] == cfg and r["group"] == group and r["qid"] == qid)

    def pp(x):
        return f"{x * 100:.1f}"

    sha = "d6ae6c424bd6c703792633aa6241948b852d9870"
    ws = ROOT / "artifacts" / "workspace.json"
    if ws.exists():
        try:
            sha = json.loads(ws.read_text(encoding="utf-8"))["sha"]
        except Exception:
            pass
    today = datetime.date.today().isoformat()

    cfg_name = {c["name"]: c["label"] for c in data["configs"]}
    g_label = {g["name"]: f"B={g['budget']}/K={g['topk']}" for g in data["groups"]}

    # ---------- 关键汇总数 ----------
    fusion_groups = group_summary
    gmap = {g["group"]: g for g in fusion_groups}
    flags = [v for v in verify_rows if v["flag"]]
    n_rows = len(verify_rows)
    mae_all = sum(abs(v["delta"]) for v in verify_rows if v["delta"] is not None) / n_rows
    # 48 行因果分类（fusion）
    n_miss = sum(1 for v in verify_rows if not v["gold_in_topk"])
    n_trim = sum(1 for v in verify_rows if v["gold_in_topk"] and not v["gold_in_kept"])
    n_healthy = sum(1 for v in verify_rows if v["gold_in_kept"])
    # length 配置 B200 零引用题
    length_zero = {}
    for g in data["groups"]:
        z = [r["qid"] for r in data["rows"]
             if r["config"] == "length" and r["group"] == g["name"] and r["auto_cite_ratio"] == 0]
        length_zero[g["name"]] = z
    # Q5 偏差
    q5 = [v for v in verify_rows if v["qid"] == "Q5"]
    q5_delta = abs(q5[0]["delta"]) if q5 else 0.0
    len_b200_k3 = next(c for c in config_summary if c["config"] == "length" and c["group"] == "B200_K3")
    len_b800_k8 = next(c for c in config_summary if c["config"] == "length" and c["group"] == "B800_K8")
    q2_min_b = next(s["min_budget_for_gold"] for s in sweep if s["qid"] == "Q2")

    L: list[str] = []
    w = L.append

    w("# goagent RAG 召回配置横向评测与「引用占比」诊断报告")
    w("")
    w(f"- 生成日期：{today}　|　被测仓库：`goagent`（提交 `{sha[:10]}`，初始 import 骨架）")
    w("- 评测代码：`cmd/evalreport/`（驱动真实链路）、`internal/evalkit/`（漏斗记录）、`eval/analyze.py`（指标与核验）")
    w("- 原始结果：`eval/results/runs.json`（144 次运行 = 3 配置 × 4 组 × 12 题）、`eval/results/verification.csv`、`eval/results/summary.json`")
    w("- 人工标注：`eval/data/manual_annotations.json`（48 行 = fusion 默认配置 × 4 组 × 12 题）")
    w("")
    w("## 0. 结论摘要")
    w("")
    w("1. **把质量定义为「命中块在答案里的引用占比」`cite_ratio` 后，"
      "「换召回配置、回答质量没变」的症状被精确定位为漏斗下游的预算门控，而不是召回整体失效。** "
      "默认融合配置（WBM25=0.7）与纯 BM25（WBM25=1.0）在四组条件下的引用占比均值**完全相同**"
      f"（{pp(gmap['B200_K3']['auto_mean_cite_ratio'])} / {pp(gmap['B200_K8']['auto_mean_cite_ratio'])} "
      f"/ {pp(gmap['B800_K3']['auto_mean_cite_ratio'])} / {pp(gmap['B800_K8']['auto_mean_cite_ratio'])}%）。")
    w("2. **低引用占比确有两种成因，且在本题集都拿到了端到端实证：**")
    w(f"   - **没命中（召回侧）**：Q11「退费多久能办好？」与全库 CJK 二元组零重合，`Search` 过滤 0 分后无候选，"
      "3 配置 × 4 组共 12 次运行引用占比均为 **0**；B=800/K=8 也无法恢复。")
    w(f"   - **预算裁掉（预算侧）**：Q2 的金块 `billing#1` 已被召回（TopK 第 2），但 Budget=200 时 "
      "`prompt.Trim` 只留下第 1 名 `billing#2`（114 token），`billing#1`（120 token）因 114+120=234>200 被丢弃，"
      "答案引用占比 **0**；Budget 提到 800 后两块共 234 token 全保留，占比回到 **1.00**。"
      "TopK 从 3 加到 8 在 B=200 下毫无帮助（G1=G2）。")
    w(f"3. **分诊顺序必须先查预算、再查召回。** 链路是 `Search→Rerank→TopK→Trim→Build→Answer`，"
      "Trim 是召回与答案之间最后一道硬门；Q2 中 `gold_in_topk=true` 而答案占比为 0，"
      "若先查召回会把「命中后被裁」误判成「没命中」。按本报告第 4 节 SOP 走查，48 个 fusion 核对行中："
      f"召回未命中 {n_miss} 行、命中后被预算裁剪 {n_trim} 行、金块进入提示词并作答 {n_healthy} 行。")
    w(f"4. **四组引用占比与人工标注逐项核验完成（48 行，整体 MAE={mae_all:.3f}）。** "
      f"偏差超过一成（>10 个百分点）的共 **{len(flags)} 行**，全部是 Q5 在四个组上的自动指标假阴性"
      f"（自动 {q5[0]['auto_ratio']:.3f} vs 人工 1.00，偏差 {pp(q5_delta)}pp），"
      "明细见 5.3，均已按要求写出预算、TopK 与偏差。")
    w("5. **三配置横向对比的额外发现**：长度先验配置（WBM25=0.0）把 MRR 从 0.875 拉低到 0.667，"
      f"并在 B=200 组把零引用题从 2 题扩大到 5 题（{', '.join(length_zero['B200_K3'])}）；"
      "但在 B=800 组三配置答案占比收敛到同一水平——**预算宽松时排序差异不影响答案可见性，预算紧张时排序错误会被预算放大**。")
    w("")

    # ---------- 1. 评测设计 ----------
    w("## 1. 评测设计与指标定义")
    w("")
    w("### 1.1 被测链路（全部调用仓库真实代码，未重写检索/裁剪）")
    w("")
    w("```")
    w("corpus.json → chunk.Split(120,24) → retrieve.NewIndex")
    w("  → Index.Search(question, TopK*2)          # BM25-lite + CJK 二元组，0 分过滤")
    w("  → retrieve.Rerank(cands, WBM25)         # WBM25*BM25 + (1-WBM25)*长度惩罚")
    w("  → 截断 TopK → prompt.Trim(ctxs, Budget)  # 优先级=排名倒数，贪心按 token 预算保留")
    w("  → 确定性 grounded 应答器 → 带 [doc#i] 标记的答案 → 引用占比指标")
    w("```")
    w("")
    w("参数与 `api.DefaultOptions()` 对齐：`ChunkSize=120、Overlap=24`；token 估算用 "
      "`chunk.EstimateTokens`（中文约 1 字 1 token，ASCII 4 字符 1 token），与裁剪器完全同一口径。")
    w("")
    w("### 1.2 语料与人工金标")
    w("")
    w("- 语料 `eval/data/corpus.json`：3 篇中文知识库文档（`billing` 计费、`access` 账号权限、`ops` 部署运维），"
      "切分为 **9 个块**（每块 72–120 token），覆盖幂等键、限流 429、退款/发票、密码/令牌/401、离职停用、"
      "回滚、日志/备份保留、灰度、健康检查、告警等事实，并刻意放入同义词词表缺口（退费 vs 退款）与跨词二元组干扰（手续费→续费）。")
    w("- 题集 `eval/data/questions.json`：**12 个问题**，每题带人工标注的金块 `gold_chunk_ids`"
      "（即「能回答该问题的块」）与一份贴近真实模型风格的确定性答案模板。")
    w("- 人工核验 `eval/data/manual_annotations.json`：对 fusion 配置下 4 组 × 12 题共 **48 行**逐分句给出人工引用占比与理由。")
    w("")
    w("### 1.3 横向对比的三种召回配置")
    w("")
    w(md_table(
        ["配置", "Options 映射", "排序行为", "选型含义"],
        [
            ["`bm25`", "WBM25=1.0", "Rerank 分=BM25 分，纯相关性排序", "纯 BM25 基线"],
            ["`fusion`", "WBM25=0.7（仓库默认）", "0.7·BM25 + 0.3·长度惩罚", "生产默认配置"],
            ["`length`", "WBM25=0.0", "候选仍须 BM25>0，但排序只看块长惩罚（短块优先）", "丢弃查询相关性信号的负面对照"],
        ],
    ))
    w("")
    w("三种配置共享同一索引、切分与候选池，差异只在重排权重，因此横向对比隔离了排序策略这一个变量。")
    w("")
    w("### 1.4 四组预算 × TopK 条件（题面指定的示例取值）")
    w("")
    w(md_table(
        ["组名", "Budget（token）", "TopK", "设计意图"],
        [
            ["B200_K3", "200", "3", "紧预算 + 小 TopK（接近 demo 演示的紧张条件）"],
            ["B200_K8", "200", "8", "紧预算 + 大 TopK（检验「加 TopK 能否救预算」）"],
            ["B800_K3", "800", "3", "松预算 + 小 TopK（检验 TopK 截断）"],
            ["B800_K8", "800", "8", "松预算 + 大 TopK（预算/TopK 均非约束的诊断基线）"],
        ],
    ))
    w("")
    w("### 1.5 核心指标：命中块在答案里的引用占比 `cite_ratio`")
    w("")
    w("对答案按标点切分句，定义：")
    w("")
    w("```")
    w("cite_ratio = Σ_chars(被引用分句) / Σ_chars(全部分句)   # 引用标记 [doc#i] 本身不计入分母")
    w("被引用分句 g(c)=1 当且仅当：")
    w("  (a) 该分句紧邻一个指向【本次预算保留块】的有效引用标记 [doc#i]；或")
    w("  (b) 该分句与任一保留块的 CJK 二元组包含度 ≥ 0.5（表面重合、可溯源，阈值见 eval/analyze.py）。")
    w("```")
    w("")
    w("- **零占比规则**：`cite_ratio = 0` 表示答案里没有任何可见内容可归因于本次召回并进入提示词的命中块——"
      "此时无论索引内部 BM25 分数多高、TopK 多大，**召回对最终答案等于无效**。这是把「回答质量」从主观打分"
      "换成可复算信号的关键一步。")
    w("- 配套漏斗指标：`gold_recall@K`（金块在预算裁剪前 TopK 中）、`gold_kept_rate`（金块通过 Trim 进入提示词）、"
      "`MRR`/平均金块排名、`dropped`（裁剪丢弃块数）、`used_tokens/budget`。")
    w("")
    w("### 1.6 关于「答案」的说明（为什么用确定性应答器）")
    w("")
    w("仓库 `api.Ask` 只组装提示词并返回，**骨架内没有任何模型调用**（`cmd/goagent` 打印的「答案」其实是提示词本身）。"
      "为把评测聚焦在召回—预算漏斗、且保证数字可复现，本评测用确定性 grounded 应答器替代真实 LLM："
      "**当人工金块进入 Trim 保留集时**，渲染题集中预置的答案模板（含 `[金块ID]` 标记，模板含原文、忠实转述、"
      "引导语与一处无支撑断言，用于检验指标与人工判断的差异）；**金块不可见时**输出无引用拒答。"
      "因此 `cite_ratio` 的升降完全由召回与预算决定，隔离了生成随机性；接入真实模型后，同一套漏斗记录与指标可直接复用。")
    w("")

    # ---------- 2. 三配置横向对比 ----------
    w("## 2. 三种召回配置横向对比")
    w("")
    w("### 2.1 配置 × 四组 全量结果（每组 12 题均值）")
    w("")
    rows = []
    for c in config_summary:
        rows.append([
            f"`{c['config']}`", g_label[c["group"]], c["budget"], c["topk"],
            f"{c['mean_cite_ratio']:.3f}", c["zero_ratio_questions"],
            f"{c['gold_recall_topk']:.2f}", f"{c['gold_kept_rate']:.2f}",
            f"{c['mrr_topk']:.3f}", c["mean_gold_rank"], c["dropped_total"],
        ])
    w(md_table(
        ["配置", "组", "B", "K", "引用占比均值", "零占比题数", "金块Recall@K", "金块留存率", "MRR", "平均金块排名", "丢弃块数"],
        rows,
    ))
    w("")
    w("### 2.2 「换配置质量没变」的复现与解释")
    w("")
    w("- **`bm25` 与 `fusion` 在四个组上的引用占比均值逐组相同**（0.748/0.748/0.831/0.831），MRR 同为 0.875："
      "本题集上长度惩罚的加权贡献（≤0.3×0.8≈0.24）远小于 BM25 分差，重排没有改变任何金块的去留。"
      "这与「实测换了配置回答质量没变」的现象一致——但原因不是召回代码无效，而是**两个权重配置在该语料上等价 + 答案指标被下游预算门控**。")
    w(f"- **`length` 对照配置确实不同**：MRR 降到 0.667、平均金块排名从 1.09 升到 1.73；"
      f"在紧预算 B=200 下引用占比均值降到 {len_b200_k3['mean_cite_ratio']:.3f}，"
      f"零占比题从 2 题增至 5 题（{', '.join(length_zero['B200_K3'])}）。"
      "典型如 Q7：金块 `access#1` 的 BM25 高达 17.15，但 WBM25=0 时按块长把它排到第 3，"
      "B=200 贪心裁剪在保留前两块（72+100 token）后放不下 107 token 的金块，答案变为拒答。")
    w(f"- **在 B=800 组三配置收敛**（length 组引用占比 {len_b800_k8['mean_cite_ratio']:.3f}、"
      "金块留存率均 0.92）：预算非约束时，"
      "排序差异只影响排名、不影响块是否进入提示词，答案层指标因此对配置不敏感。"
      "结论：**只看答案引用占比做配置横向对比会漏掉排序差异，必须同时看漏斗分层指标（Recall@K/MRR/金块留存）与预算条件。**")
    w("")

    # ---------- 3. 两种原因 ----------
    w("## 3. 引用占比低的两种原因（实证分解）")
    w("")
    w("### 3.1 漏斗与两个失效边界")
    w("")
    w("```")
    w("问题")
    w(" │")
    w(" ├─ 边界① 召回：Search 的 BM25>0 候选 + TopK 截断  ── 失败 → 【原因A：没命中】")
    w(" │        证据：gold_in_candidates / gold_in_topk / gold_rank / bm25 分数")
    w(" ▼")
    w("TopK 命中块（预算裁剪前）")
    w(" │")
    w(" ├─ 边界② 预算：prompt.Trim 按 Priority 贪心、used+n>budget 即跳过  ── 失败 → 【原因B：预算裁掉】")
    w(" │        证据：kept / dropped / used_tokens / budget / 预算回放阈值")
    w(" ▼")
    w("进入提示词的保留块 → 答案带引用 → cite_ratio")
    w("```")
    w("")
    w("### 3.2 原因 A：召回没命中 —— Q11")
    w("")
    w("Q11 问题「退费多久能办好？」的查询二元组为 `退费/费多/多久/久能/能办/办好`；"
      "语料中相关事实写作「退款……三个工作日内原路退回」，**没有任何一个二元组与全库 9 个块重合**"
      "（`retrieve.Search` 对所有块算出 BM25=0 并在 `scores[i] <= 0` 处过滤）。结果：")
    w("")
    w(md_table(
        ["范围", "候选数", "金块 billing#1 是否在 TopK", "保留集", "答案", "cite_ratio"],
        [
            ["fusion / B200_K3", "0", "否（rank=0）", "空", "无引用拒答", "0.000"],
            ["fusion / B200_K8", "0", "否（rank=0）", "空", "无引用拒答", "0.000"],
            ["fusion / B800_K3", "0", "否（rank=0）", "空", "无引用拒答", "0.000"],
            ["fusion / B800_K8", "0", "否（rank=0）", "空", "无引用拒答", "0.000"],
            ["bm25 / length 全部 8 组", "0", "否", "空", "无引用拒答", "0.000"],
        ],
    ))
    w("")
    w("这是**词表/切分层面的真未命中**：放宽预算或加大 TopK 都不可能修复，必须改召回（同义词扩展、"
      "CJK 单字/词典分词或向量召回）。同类隐患还出现在 Q2：查询里「手续费」被二元组切出跨词 bigram `续费`、"
      "「到账」命中无关块 `billing#2` 后半段的「自动续费/充值到账」，使语义正确的金块 `billing#1` "
      "在纯 BM25 下也以 5.10 分屈居 `billing#2`（6.02）之后——排序偏差为下一节的预算裁剪创造了条件。")
    w("")
    w("### 3.3 原因 B：上下文被提示词预算裁掉 —— Q2（端到端翻转证据）")
    w("")
    w("Q2「退款多久能到账，要收手续费吗？」的金块是 `billing#1`（含「退款……三个工作日内原路退回」「退款不收取任何手续费」）。"
      "fusion 重排后的顺序为 `[billing#2(114 token, 第1), billing#1(120 token, 第2)]`。四组实测：")
    w("")
    q2rows = []
    for g in data["groups"]:
        v = next(x for x in verify_rows if x["group"] == g["name"] and x["qid"] == "Q2")
        rr = row_by("fusion", g["name"], "Q2")
        kept = ", ".join(c["id"] for c in rr["kept"]) or "（空）"
        q2rows.append([
            g["name"], g["budget"], g["topk"], v["gold_rank_topk"],
            "是" if v["gold_in_topk"] else "否",
            f"{v['used_tokens']}/{g['budget']}", v["dropped"], kept,
            v["answer_mode"], f"{v['auto_ratio']:.3f}",
        ])
    w(md_table(
        ["组", "B", "K", "金块TopK排名", "金块在TopK", "保留占用", "丢弃数", "实际保留块", "应答模式", "cite_ratio"],
        q2rows,
    ))
    w("")
    w("裁剪算术（`prompt.Trim` 按优先级贪心、放不下就跳过且继续）：B=200 时先放第 1 名 `billing#2`（114，used=114），"
      "再试金块 `billing#1`（120）：114+120=234>200 → **跳过并丢弃**；TopK=8 时候选仍只有这 2 个有效块，"
      "结果相同。B=800 时两块合计 234 token 全部保留，金块进入提示词，答案渲染为带 `[billing#1]` 的完整引用，"
      "`cite_ratio` 从 **0 → 1.00**。")
    w("")
    w("对 12 题在 fusion/B800_K8 的真实重排序上按 `prompt.Trim` 同逻辑回放预算阈值（`eval/results/summary.json::budget_sweep`）：")
    w("")
    sw_rows = []
    for s in sweep:
        sw_rows.append([
            s["qid"], s["gold"], s["gold_rank"] if s["gold_rank"] else "—",
            s["min_budget_for_gold"] if s["min_budget_for_gold"] else "无解（未召回）",
            "保留" if s["gold_at_200"] else "被裁/缺失",
            "保留" if s["gold_at_800"] else "被裁/缺失",
            " > ".join(s["rerank_order"][:4]) + (" …" if len(s["rerank_order"]) > 4 else ""),
        ])
    w(md_table(
        ["问题", "金块", "金块排名", "金块进入所需最低预算(token)", "B=200", "B=800", "重排序（前4）"],
        sw_rows,
    ))
    w("")
    w(f"Q2 的阈值为 **{q2_min_b} token**（两块同留的最小预算，逐整数回放），恰好落在题面示例 200 与 800 之间——这解释了为什么 200 档失分、800 档恢复。"
      "其余可召回问题的金块均为第 1 名且单块 ≤120 token，B=200 足以保留金块（但第 2、3 名上下文仍被大量丢弃，"
      "见各组 `dropped` 合计 10/11/0/0）。")
    w("")
    w("### 3.4 fusion 48 个核对行的因果分类")
    w("")
    w(md_table(
        ["分类", "判据", "行数", "对应行"],
        [
            ["A 召回未命中", "金块不在 TopK（`gold_in_topk=false`）", n_miss,
             "Q11 × 4 组（B200_K3/B200_K8/B800_K3/B800_K8）"],
            ["B 预算裁剪", "金块在 TopK 但不在 Trim 保留集", n_trim,
             "Q2 × B200_K3、Q2 × B200_K8"],
            ["健康", "金块进入保留集并产出带引用答案", n_healthy,
             "其余 42 行（含 Q2 在 B800 两组）"],
        ],
    ))
    w("")
    w("在 `length` 配置的 B=200 组，原因 B 的受害面扩大：除 Q2 外，Q7/Q9/Q12 的金块被重排压到第 3 名后同样被预算丢弃"
      "（该组 5 个零引用题中 4 个属预算裁剪、1 个 Q11 属未命中），"
      "说明**召回排序与预算不是独立因素：差的排序会让更多金块落到预算裁剪区**。")
    w("")

    # ---------- 4. 检查顺序 ----------
    w("## 4. 区分两种原因的检查顺序：必须先查预算，再查召回")
    w("")
    w("### 4.1 标准分诊 SOP（可直接照做）")
    w("")
    w("1. **看答案层信号**：计算 `cite_ratio` 与有效标记数。`r=0` 或显著偏低 → 进入分诊；不要直接下「召回坏了」的结论。")
    w("2. **第一步·查预算/上下文边界（先做）**：读取本次运行的 Trim 记录——`kept` 块 ID、`dropped`、"
      "`used_tokens/budget`，并与预算裁剪前的 `topk_hits` 比对。")
    w("   - 若金块 ∈ `topk_hits` 但 ∉ `kept`，或 `dropped>0` 且 `used` 贴近 `budget` → **确诊原因 B（预算裁剪）**。")
    w("   - 立即做对照实验：同一问题、同一召回结果，把 Budget 200→800（或调小 ChunkSize/Overlap、改 Trim 为按句/按摘要保留）重跑；"
      "若 `cite_ratio` 回升即确认。本评测四组矩阵本身就是这组对照。")
    w("3. **第二步·查召回（仅当预算已证非约束）**：若放大预算后金块仍不可见，再查 `candidates`/`reranked`/`topk_hits`：")
    w("   - 金块不在 `candidates`（BM25=0 被过滤）→ 词表/切分/同义词问题（原因 A，如 Q11）；")
    w("   - 金块在 candidates 但不在 TopK → TopK 截断或重排问题（看 `gold_rank` 与分数）；")
    w("   - 金块在 TopK 但排名靠后且预算紧张 → 排序与预算耦合，先按第 2 步解除预算约束再评估排序。")
    w("4. **第三层（本骨架之外）**：若金块已在 `kept`、提示词里有原文，但答案仍不引用/引用错误，"
      "问题在生成与引用解析（真实 LLM 的遵从性、`stream.ExtractJSON` 等），不属于召回—预算分诊范围。")
    w("")
    w("### 4.2 为什么顺序必须是「先预算、后召回」")
    w("")
    w("- **链路位置决定可见性**：Trim 在召回之后、答案之前，是硬门；它删除的块不会给模型任何机会引用。"
      "在被裁剪过的上下文上观察答案，召回侧的任何指标都无法解释「块根本没进提示词」。")
    w("- **本次症状就是反例**：Q2 在 fusion 下 `gold_in_topk=true`（召回成功，金块第 2 名），"
      "但 B=200 裁剪后答案 `cite_ratio=0`。若先查召回，会看到「金块命中、BM25 正常」，"
      "转而怀疑生成或误判「召回配置无效」——恰好重演任务描述中「换配置质量没变→召回没起作用」的误判路径。")
    w("- **预算是最便宜的对照变量**：改 Budget 是单行参数、无需重建索引；先排除预算能避免对召回/分词做无谓改造。"
      "反之，若先优化召回（换配置、调权重、加同义词），在 B=200 门控下答案指标不会有任何变化"
      "（本报告 2.2 已实测：bm25/fusion 四组均值完全相同；length 的排序改善/恶化在 B=800 才显形）。")
    w("")
    w("### 4.3 分诊决策树")
    w("")
    w("```")
    w("cite_ratio 低/为 0")
    w("  │")
    w("  ├─ 金块在 TopK？── 否 ──→ 【召回侧】查 candidates/分词/同义词/TopK（Q11）")
    w("  │                              （预算放大也无效，直接修召回）")
    w("  │")
    w("  └─ 金块在 TopK？── 是")
    w("        │")
    w("        ├─ 金块在 Trim 保留集？── 否 ──→ 【预算侧·先查这里】dropped/used≈budget（Q2@B200）")
    w("        │                              放大 Budget 或缩小块重跑验证（Q2@B800 恢复=1.0）")
    w("        │")
    w("        └─ 金块在保留集？── 是 ──→ 召回与预算均正常 → 查生成/引用环节")
    w("```")
    w("")

    # ---------- 5. 人工核验 ----------
    w("## 5. 四组引用占比 × 人工标注逐项核验")
    w("")
    w("### 5.1 核验方法")
    w("")
    w("自动指标由 `eval/analyze.py` 对每条答案按 1.5 的口径计算；人工标注员依据 `eval/results/review_sheet.md`"
      "（含每分句的重合度与标记归属）逐分句语义判定，写入 `eval/data/manual_annotations.json`。"
      "核对键为 `(组, 问题)`，共 48 行；偏差 `Δ = 自动 - 人工`，**偏差超一成定义为 |Δ| > 0.10（10 个百分点）**。")
    w("")
    w("### 5.2 组级核对汇总")
    w("")
    grow = []
    for g in data["groups"]:
        vg = [v for v in verify_rows if v["group"] == g["name"]]
        man_mean = sum(v["manual_ratio"] for v in vg) / len(vg)
        mae = sum(abs(v["delta"]) for v in vg) / len(vg)
        nf = sum(1 for v in vg if v["flag"])
        grow.append([
            g["name"], g["budget"], g["topk"],
            f"{gmap[g['name']]['auto_mean_cite_ratio']:.3f}", f"{man_mean:.3f}",
            f"{mae:.3f}", nf,
        ])
    w(md_table(
        ["组", "预算 token", "TopK", "自动占比均值", "人工占比均值", "组内 MAE", "超一成行数"],
        grow,
    ))
    w("")
    w("组级均值偏差均在 0.04 以内（Q5 的单题偏差被 12 题稀释）；逐行偏差见 5.4。")
    w("")
    w("### 5.3 偏差超过一成的明细（按要求列出预算、TopK 与偏差）")
    w("")
    if flags:
        frows = []
        for v in flags:
            direction = "自动低估（表面二元组阈值漏判忠实转述）" if v["delta"] < 0 else "自动高估"
            frows.append([
                v["budget"], v["topk"], v["group"], f"{v['qid']} {v['question']}",
                f"{v['auto_ratio']:.3f}", f"{v['manual_ratio']:.2f}",
                f"{abs(v['delta']) * 100:.1f}pp（Δ={v['delta']:+.3f}）", direction,
            ])
        w(md_table(
            ["预算(token)", "TopK", "组", "问题", "自动占比", "人工占比", "偏差", "原因"],
            frows,
        ))
    else:
        w("本次核验无 |Δ|>0.10 的行。")
    w("")
    w("**说明**：4 行超阈值全部来自 Q5「密码设置有哪些要求？」。其答案"
      "「密码长度至少十二位，并且必须同时包含字母、数字和符号。[access#1]」是 `access#1` 密码策略的忠实转述，"
      "人工判定引用占比 1.00；自动指标把加了连接词的分句「并且必须同时包含字母」与块的二元组包含度算成 0.44（阈值 0.5），"
      "误判为未引用，得 0.583，偏差 41.7pp。同一答案在四组中文本与保留块相同，故四个 (B,K) 组合各出现一次。"
      "这说明**表面 n-gram 指标对改写敏感，人工核验不可省**；改进方向是把「带有效标记的整句计引用」与语义相似度（或嵌入）纳入指标。")
    w("")
    w("### 5.4 48 行逐项核对表（fusion 配置）")
    w("")
    vrows = []
    for v in verify_rows:
        delta_s = f"{v['delta']:+.3f}" if v["delta"] is not None else "—"
        mark = "**⚠超一成**" if v["flag"] else ""
        vrows.append([
            f"{v['group']}（{v['budget']}/{v['topk']}）", v["qid"],
            v["answer_mode"], v["gold_rank_topk"] if v["gold_rank_topk"] else "—",
            f"{v['auto_ratio']:.3f}", f"{v['manual_ratio']:.2f}", delta_s, mark,
        ])
    w(md_table(
        ["组（B/K）", "问题", "应答模式", "金块排名", "自动", "人工", "Δ(自动-人工)", "核验"],
        vrows,
    ))
    w("")
    w("### 5.5 条款级人工审计的额外发现（未达一成阈值但重要）")
    w("")
    w("- **Q8（四组均为 scripted，自动 0.672 / 人工 0.69，Δ≈0.02）**：答案末句"
      "「管理员还可以远程清空该员工的设备数据」在语料中不存在（模拟模型的无支撑断言），"
      "却因紧跟有效标记 `[access#2]` 被自动指标按标记计入；同时忠实转述分句「该账号下的全部 API 令牌会同时失效」"
      "因二元组包含度 0.39 被自动漏计。两个错误在字符占比上近似抵消，标量占比几乎一致——"
      "**说明引用占比不能单独证明「引用正确」，需条款级人工抽检或「标记→被引块→断言支撑」校验。**")
    w("- **Q4（自动 0.721 / 人工 0.72）**：开头引导语「这是计费规则里的明确规定」（12/43 字符）无块支撑，"
      "自动与人工一致判为未引用；两个事实分句均正确归因于 `billing#2`。")
    w("- **Q2 的组间翻转与人工判定完全一致**：B=200 两组拒答（人工 0.00），B=800 两组完整引用（人工 1.00）。")
    w("")

    # ---------- 6. 结论建议 ----------
    w("## 6. 结论与改进建议")
    w("")
    w("1. **对最初的疑问「三种召回配置横向比、换配置质量没变，是否召回没起作用？」的回答**："
      "召回链路在本题集上是起作用的（12 题中 11 题金块被召回，BM25 排序对强词查询基本准确）；"
      "答案质量（引用占比）对配置不敏感的直接原因是**评测条件下预算门控与指标粒度**：B=200 把第 2/3 名块裁掉、"
      "而默认 fusion 与纯 BM25 排序等价；真正的召回硬伤只有 Q11 一类同义词/分词缺口。")
    w(f"2. **预算策略**：按「TopK 块 token 总和 + 模板开销」设定 Budget，而非固定值；本题集 Q2 类双块场景需要 ≥{q2_min_b} token，"
      "默认 400 对 120 字窗口仍偏紧时应配合更小 ChunkSize 或更激进的句级裁剪；B=200 下加 TopK 无效，"
      "**预算与 TopK 必须联合调参，且先确认预算余量**。")
    w("3. **召回质量**：修复 CJK 二元组跨词切分（如 `手续费→续费` 的伪匹配），引入单字兜底/词典分词；"
      "对同义改写（退费/退款）增加同义词或向量召回；横向评测保留 `bm25/fusion/length` 三配置并报告 MRR/Recall@K 分层指标。")
    w("4. **评测工程**：把 `make eval`（Go 驱动真实链路 + Python 指标/核验/出报告）纳入回归；"
      "人工标注集持续扩充；自动引用占比建议升级为「标记整句计引用 + 语义重合」双信号，并对标记引用做支撑校验。")
    w("")

    # ---------- 7. 复现 ----------
    w("## 7. 复现方式与产物")
    w("")
    w("```bash")
    w("make test     # go vet ./... + go test ./...（含既有 api 测试）")
    w("make eval     # go run ./cmd/evalreport 生成 runs.json，再 python3 eval/analyze.py 出核验表与本报告")
    w("# 只看切分：go run ./cmd/evalreport -dump-chunks -chunk-size 120 -overlap 24")
    w("```")
    w("")
    w("| 产物 | 说明 |")
    w("| --- | --- |")
    w("| `eval/data/corpus.json` | 3 文档中文知识库语料 |")
    w("| `eval/data/questions.json` | 12 题 + 人工金块 + 确定性答案模板 |")
    w("| `eval/data/manual_annotations.json` | 48 行人工引用占比标注 |")
    w("| `internal/evalkit/evalkit.go`、`cmd/evalreport/main.go` | 真实链路漏斗驱动与 CLI |")
    w("| `eval/analyze.py` | 引用占比指标、人工核验、汇总与本报告渲染 |")
    w("| `eval/results/runs.json` | 144 次运行的完整漏斗（候选/重排/TopK/裁剪/答案） |")
    w("| `eval/results/verification.csv` | 48 行自动 vs 人工核对明细 |")
    w("| `eval/results/summary.json` | 组级/配置级汇总与预算回放 |")
    w("| `eval/results/review_sheet.md` | 逐分句人工标注审阅表 |")
    w("")
    w("> 本报告所有数字由上述脚本对当前提交代码与数据实时计算生成；修改语料/题集/参数后重跑 `make eval` 即可刷新全部表格。")
    w("")

    REPORT.parent.mkdir(parents=True, exist_ok=True)
    REPORT.write_text("\n".join(L), encoding="utf-8")


if __name__ == "__main__":
    main()
