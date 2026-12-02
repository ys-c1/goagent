#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
否定处理实验主运行器
====================
1. 用 Go 程序 goverify 产出的真实 retrieve 打分校验 bm25_port 移植一致性；
2. Exp1：四组复杂度查询 × (原始 BM25 / 剔除否定词项) 对照，
   计算命中质量、否定词得分占比、与结构复杂度的秩相关；
3. Exp2：R1–R4 规则驱动的否定感知检索（查询跨度改写 + 规则排除句索引 +
   否定目标约束降权），与 naive BM25 对比排序修正；
4. 规则评测：四组句式的命中/误召(误杀)/漏判，及朴素窗口基线对照。
全部结果写入 artifacts/negation/。
"""
import csv
import json
import math
import sys
from collections import Counter, defaultdict
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

from bm25_port import BM25Index, terms
import rules as R

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
OUT = ROOT / "artifacts" / "negation"

# ---------------------------------------------------------------- Exp1b 受控复杂度阶梯
# 4 级否定结构（对应 N1..N4），每级 8 个刺激句；所有级别共用同一正向控制句
# T0（只含正向意图词，不含任何否定结构）。级间唯一系统变量是否定结构复杂度。
# 严格组合设计：每条刺激 = 固定正向控制句 T0 + 否定结构后缀 S_g。
# 后缀一律以逗号起首（分词边界与 T0 隔离），只含否定结构+被否定目标，
# 不引入新的正向词；级间唯一系统变量是否定结构复杂度（L1..L4 对应 N1..N4）。
# BM25 分数按查询项可加，故 full 分数 - T0 分数 = 否定结构带来的增量打分。
LADDER_CONTROL = "新版接口文档"
LADDER_SUFFIX = {
    1: [  # L1 邻接简单否定：单标记、与目标跨距 ≤4、单小句
        "，不包含旧版接口内容。",
        "，结果中没有旧版接口章节。",
        "，未涉及旧版接口说明。",
        "，本手册不含旧版接口历史部分。",
        "，没有旧版接口调用示例。",
        "，该章节未列出旧版接口字段。",
        "，本页不提供旧版接口下载。",
        "，附录中没有旧版接口报文样例。",
        "，本章不讨论旧版接口部署细节。",
        "，目录里没有旧版接口条目。",
    ],
    2: [  # L2 宽域祈使否定：祈使标记 + 3~12 字状语跨距
        "，请不要在返回结果中继续出现旧版接口文档。",
        "，请不要为了凑数而加入旧版接口资料。",
        "，请勿在检索结果里使用旧版接口内容。",
        "，不要通过旧版接口关键词召回旧文档。",
        "，请不要把旧版接口参考手册排在前面。",
        "，请勿将旧版接口地址放进返回结果。",
        "，不要在生产结果中混入旧版接口资料。",
        "，请不要在新系统中引用旧版接口。",
        "，不要为了兼容而保留旧版接口章节。",
        "，请勿在对外文档中引用旧版接口废弃端点。",
    ],
    3: [  # L3 双重否定/否定转移：两层否定、抵消/纠正构式
        "，并非要保留旧版接口说明，也不是要包含旧版接口内容。",
        "，我们并非不认可旧版接口，但结果中不要旧版资料。",
        "，不能不区分旧版接口，但旧版内容不要进入结果。",
        "，不是要把旧版接口内容也包含进来。",
        "，我们不否认旧版接口有价值，但检索结果不要旧版。",
        "，并非所有旧版接口内容都要保留。",
        "，不能不排除旧版接口章节，也不能保留旧版说明。",
        "，旧版接口不是不能看，而是本次检索不要旧版内容。",
        "，这份对比并非不涉及旧版接口，但旧版文档不召回。",
        "，不得不提到旧版接口差异，但不要旧版接口文档。",
    ],
    4: [  # L4 复句转折/条件嵌套：框架连接词 + 跨小句辖域 + 多标记
        "，虽然旧版接口文档很多，但请不要把旧版排在前面。",
        "，尽管旧版接口资料仍能搜到，也请不要把旧版排在前面。",
        "，如果结果混进旧版接口文档，那么请不要保留旧版条目。",
        "，旧版接口虽然已经废弃，但是不要在结果中返回旧版。",
        "，即使旧版接口关键词命中很高，也不应优先展示旧版文档。",
        "，虽然旧版接口调用量很大，但是请不要引用旧版。",
        "，尽管迁移资料里旧版接口出现很多，也不要返回旧版。",
        "，如果查询命中旧版接口，那么请不要返回旧版接口。",
        "，虽然旧版接口报文相似，但是不要混用旧版签名。",
        "，一旦流量指向旧版接口，就不要展示旧版文档。",
    ],
}


# ---------------------------------------------------------------- 工具
def load_corpus():
    return json.loads((OUT / "corpus.json").read_text(encoding="utf-8"))


def write_csv(name, rows, fields):
    p = OUT / name
    with p.open("w", newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=fields)
        w.writeheader()
        for r in rows:
            w.writerow(r)
    return p


def spearman(xs, ys):
    """Spearman 秩相关（并列取平均秩）。"""
    def ranks(v):
        order = sorted(range(len(v)), key=lambda i: v[i])
        r = [0.0] * len(v)
        i = 0
        while i < len(order):
            j = i
            while j + 1 < len(order) and v[order[j + 1]] == v[order[i]]:
                j += 1
            avg = (i + j) / 2.0 + 1.0
            for k in range(i, j + 1):
                r[order[k]] = avg
            i = j + 1
        return r
    rx, ry = ranks(xs), ranks(ys)
    n = len(xs)
    mx = sum(rx) / n
    my = sum(ry) / n
    cov = sum((a - mx) * (b - my) for a, b in zip(rx, ry))
    vx = sum((a - mx) ** 2 for a in rx)
    vy = sum((b - my) ** 2 for b in ry)
    if vx == 0 or vy == 0:
        return None
    return cov / math.sqrt(vx * vy)


def dcg(rels):
    return sum((2 ** r - 1) / math.log2(i + 2) for i, r in enumerate(rels))


def doc_metrics(doc_scores, docs_by_id, k=10):
    """doc_scores: {did: score}；返回 top-k 排序指标。"""
    ranked = sorted(doc_scores.items(), key=lambda kv: (-kv[1], kv[0]))
    top = ranked[:k]
    top_ids = [d for d, _ in top]
    grades = [docs_by_id[d]["grade"] for d in top_ids]
    idcg = dcg(sorted((d["grade"] for d in docs_by_id.values()), reverse=True)[:k])
    ndcg = dcg(grades) / idcg if idcg > 0 else 0.0
    old_count = sum(1 for d in top_ids if docs_by_id[d]["category"] == "old_api")
    rel_count = sum(1 for d in top_ids if docs_by_id[d]["grade"] >= 1)
    new3 = sum(1 for d in top_ids[:3] if docs_by_id[d]["grade"] == 2)
    mrr2 = 0.0
    for rank, (d, _) in enumerate(ranked[:k], 1):
        if docs_by_id[d]["grade"] == 2:
            mrr2 = 1.0 / rank
            break
    return {"ndcg@10": round(ndcg, 4), "OldApi@10": old_count,
            "Rel@10": rel_count, "New@3": new3, "MRR2@10": round(mrr2, 4),
            "top10": top_ids}


def aggregate_doc(scores_by_chunk, chunks, id_field="id", did_field="did"):
    """句子/块分数 -> 文档 max-pool 分数。"""
    sid2did = {c[id_field]: c[did_field] for c in chunks}
    doc = defaultdict(float)
    for cid, sc in scores_by_chunk.items():
        did = sid2did[cid]
        if sc > doc[did]:
            doc[did] = sc
    return dict(doc)


def term_contributions(index: BM25Index, qterms, chunk_idx):
    """复刻 BM25 逐项贡献，返回 {term: contrib}。"""
    k1, b = 1.2, 0.75
    avg = max(index.avg_len, 1.0)
    dl = float(index.length[chunk_idx])
    out = {}
    for t in qterms:
        f = float(index.tf[chunk_idx].get(t, 0))
        if f == 0:
            out[t] = 0.0
            continue
        den = f + k1 * (1 - b + b * dl / avg)
        out[t] = index.idf(t) * f * (k1 + 1) / den
    return out


# ---------------------------------------------------------------- 主流程
def main():
    corpus = load_corpus()
    docs = corpus["docs"]
    docs_by_id = {d["id"]: d for d in docs}
    go = json.loads((OUT / "go_baseline.json").read_text(encoding="utf-8"))

    # 块：正文句 + 标题伪句
    body_chunks = []
    full_chunks = []
    for d in docs:
        full_chunks.append({"id": f"{d['id']}#title", "did": d["id"],
                             "text": d["title"], "kind": "title",
                             "gold": "OTHER", "group": "NONE"})
        for s in d["sentences"]:
            rec = {"id": s["sid"], "did": d["id"], "text": s["text"],
                   "kind": "sentence", "gold": s["gold"], "group": s["group"],
                   "effective": s.get("effective")}
            body_chunks.append(rec)
            full_chunks.append(rec)

    # ---- 0) 移植校验：正文句索引 vs Go sent_scores ----
    ix_body = BM25Index(body_chunks)
    max_diff = 0.0
    mismatches = []
    for q in corpus["queries"]:
        py = ix_body.score_all(q["text"])
        py_map = {body_chunks[i]["id"]: py[i] for i in range(len(body_chunks)) if py[i] > 0}
        go_rows = go["sent_scores"][q["qid"]]
        go_map = {r["id"]: r["score"] for r in go_rows}
        if set(py_map) != set(go_map):
            mismatches.append({"qid": q["qid"],
                               "py_only": sorted(set(py_map) - set(go_map))[:5],
                               "go_only": sorted(set(go_map) - set(py_map))[:5]})
        for sid, gs in go_map.items():
            ps = py_map.get(sid, 0.0)
            max_diff = max(max_diff, abs(ps - gs))
        # 顺序一致性
        py_order = [cid for cid, _ in sorted(py_map.items(), key=lambda kv: (-kv[1], kv[0]))]
        go_order = [r["id"] for r in go_rows]
        if py_order != go_order:
            mismatches.append({"qid": q["qid"], "order": "rank order differs"})
    validation = {"max_abs_score_diff": max_diff, "mismatches": mismatches,
                  "ok": max_diff < 1e-9 and not mismatches}
    (OUT / "port_validation.json").write_text(
        json.dumps(validation, ensure_ascii=False, indent=2), encoding="utf-8")
    print(f"[validate] Python<->Go BM25 max diff = {max_diff:.3e}, ok={validation['ok']}")

    ix_all = BM25Index(full_chunks)

    # ---- 规则预测（全部正文句 + 标题）----
    preds = []
    for c in full_chunks:
        cls = R.classify(c["text"])
        sw, sw_fired = R.baseline_window_flag(c["text"])
        preds.append({**c, "primary": cls["primary"] or "",
                      "primary_group": cls["primary_group"] or "",
                      "fired": "|".join(cls["fired"]),
                      "action": cls["action"],
                      "hits": json.dumps(cls["hits"], ensure_ascii=False),
                      "excluded_targets": "|".join(cls["excluded_targets"]),
                      "strawman": "EXCLUDE" if sw else "KEEP"})
    pred_by_id = {p["id"]: p for p in preds}
    write_csv("rule_predictions.csv",
              [{k: p[k] for k in ["id", "did", "kind", "gold", "group", "effective",
                                  "primary", "primary_group", "fired", "action",
                                  "excluded_targets", "strawman", "text"]}
               for p in preds if p["kind"] == "sentence"],
              ["id", "did", "kind", "gold", "group", "effective", "primary",
               "primary_group", "fired", "action", "excluded_targets",
               "strawman", "text"])

    # 规则排除句索引（rule_rewrite / rule_fix 用）
    keep_chunks = [c for c in full_chunks if pred_by_id[c["id"]]["action"] == "KEEP"]
    ix_keep = BM25Index(keep_chunks)
    keep_ids = {c["id"] for c in keep_chunks}

    # ---------------------------------------------------------------- Exp1
    exp1_rows = []
    exp2_rows = []
    top10_dir = OUT / "top10"
    top10_dir.mkdir(exist_ok=True)

    for q in corpus["queries"]:
        qid, qtext, g, C = q["qid"], q["text"], q["group"], q["complexity"]
        qterms = terms(qtext)
        neg_terms = [t for t in qterms if any(ch in R.NEG_CHARS for ch in t)]
        qterms_pos = [t for t in qterms if t not in neg_terms]

        raw_scores = ix_all.score_all(qtext)
        off_scores = ix_all.score_all(qterms_pos)

        raw_doc = aggregate_doc({c["id"]: raw_scores[i] for i, c in enumerate(full_chunks)},
                                full_chunks)
        off_doc = aggregate_doc({c["id"]: off_scores[i] for i, c in enumerate(full_chunks)},
                                full_chunks)
        m_raw = doc_metrics(raw_doc, docs_by_id)
        m_off = doc_metrics(off_doc, docs_by_id)

        # 否定词得分占比：raw top10 文档各自最高分块的逐项贡献
        neg_shares = []
        for did in m_raw["top10"]:
            cand = [(i, raw_scores[i]) for i, c in enumerate(full_chunks) if c["did"] == did]
            bi, bs = max(cand, key=lambda x: x[1])
            if bs <= 0:
                continue
            contrib = term_contributions(ix_all, qterms, bi)
            neg_sum = sum(v for t, v in contrib.items() if t in neg_terms)
            neg_shares.append(neg_sum / bs)
        neg_share = round(sum(neg_shares) / len(neg_shares), 4) if neg_shares else 0.0

        # 结构复杂度特征
        cls_q = R.classify(qtext)
        markers = R.MARKER_RE.findall(qtext)
        clauses = R.split_clauses(qtext)
        tspan = R.find_targets(qtext)
        mspans = [(m.start(), m.end()) for m in R.MARKER_RE.finditer(qtext)]
        gaps = []
        for ms, me in mspans:
            for ts, te in tspan:
                gaps.append(abs((ts - me) if ms < ts else (ms - te)))
        features = {
            "n_qterms": len(qterms), "n_neg_terms": len(neg_terms),
            "n_neg_chars": sum(1 for ch in qtext if ch in R.NEG_CHARS),
            "n_markers": len(markers), "n_clauses": len(clauses),
            "min_mt_gap": min(gaps) if gaps else -1,
            "has_R3": int("R3" in cls_q["fired"]), "has_R4": int("R4" in cls_q["fired"]),
        }

        row1 = {"qid": qid, "group": g, "complexity": C, "query": qtext,
                "mode": "naive_bm25", **{k: m_raw[k] for k in ["ndcg@10", "OldApi@10",
                "Rel@10", "New@3", "MRR2@10"]},
                "neg_term_share_top10": neg_share, **features}
        row1b = {"qid": qid, "group": g, "complexity": C, "query": qtext,
                 "mode": "negterm_dropped", **{k: m_off[k] for k in ["ndcg@10", "OldApi@10",
                 "Rel@10", "New@3", "MRR2@10"]},
                 "neg_term_share_top10": 0.0, **features}
        exp1_rows.append(row1)
        exp1_rows.append(row1b)

        # Q0 与每组代表查询落 top10 明细
        if qid in ("Q0", "Q11", "Q21", "Q31", "Q41"):
            with (top10_dir / f"{qid}_naive.csv").open("w", newline="", encoding="utf-8") as f:
                w = csv.writer(f)
                w.writerow(["rank", "doc_id", "category", "grade", "score", "title"])
                for rank, did in enumerate(m_raw["top10"], 1):
                    d = docs_by_id[did]
                    w.writerow([rank, did, d["category"], d["grade"],
                                round(raw_doc[did], 4), d["title"]])

        # -------------------------------------------------------- Exp2 rule_fix
        q_keep, excl_targets, _ = R.rewrite_query(qtext)
        pos_scores = ix_keep.score_all(q_keep if q_keep else qterms_pos)
        pos_doc = aggregate_doc({keep_chunks[i]["id"]: pos_scores[i]
                                 for i in range(len(keep_chunks))}, keep_chunks)
        excl_text = max(excl_targets, key=len) if excl_targets else (
            corpus["targets"][0] if R.find_targets(qtext) else "")
        if excl_text:
            excl_scores = ix_keep.score_all(excl_text)
            excl_doc = aggregate_doc({keep_chunks[i]["id"]: excl_scores[i]
                                      for i in range(len(keep_chunks))}, keep_chunks)
        else:
            excl_doc = {}

        for W in (0.0, 0.5, 1.0, 2.0):
            combo = {}
            for d in docs:
                did = d["id"]
                combo[did] = pos_doc.get(did, 0.0) - W * excl_doc.get(did, 0.0)
            mm = doc_metrics(combo, docs_by_id)
            mode_name = "rule_rewrite_only" if W == 0.0 else f"rule_fix_W{W}"
            exp2_rows.append({"qid": qid, "group": g, "complexity": C,
                              "mode": mode_name, "q_keep": q_keep,
                              "excl_target": excl_text,
                              **{k: mm[k] for k in ["ndcg@10", "OldApi@10", "Rel@10",
                                                    "New@3", "MRR2@10"]}})
            if qid in ("Q0", "Q11", "Q21", "Q31", "Q41") and W == 1.0:
                with (top10_dir / f"{qid}_rule_fix.csv").open("w", newline="",
                                                              encoding="utf-8") as f:
                    w = csv.writer(f)
                    w.writerow(["rank", "doc_id", "category", "grade",
                                "final_score", "pos", "excl_aff", "title"])
                    for rank, did in enumerate(mm["top10"], 1):
                        d = docs_by_id[did]
                        w.writerow([rank, did, d["category"], d["grade"],
                                    round(combo[did], 4), round(pos_doc.get(did, 0), 4),
                                    round(excl_doc.get(did, 0), 4), d["title"]])

    write_csv("exp1_query_metrics.csv", exp1_rows,
              ["qid", "group", "complexity", "mode", "ndcg@10", "OldApi@10", "Rel@10",
               "New@3", "MRR2@10", "neg_term_share_top10", "n_qterms", "n_neg_terms",
               "n_neg_chars", "n_markers", "n_clauses", "min_mt_gap", "has_R3",
               "has_R4", "query"])
    write_csv("exp2_metrics.csv", exp2_rows,
              ["qid", "group", "complexity", "mode", "ndcg@10", "OldApi@10", "Rel@10",
               "New@3", "MRR2@10", "q_keep", "excl_target"])

    # ---- Exp1 组级汇总 + 相关 ----
    groups = ["N1", "N2", "N3", "N4"]
    gsum = []
    for g in groups:
        rows_raw = [r for r in exp1_rows if r["group"] == g and r["mode"] == "naive_bm25"]
        rows_off = [r for r in exp1_rows if r["group"] == g and r["mode"] == "negterm_dropped"]
        d_ndcg = [o["ndcg@10"] - r["ndcg@10"] for r, o in zip(rows_raw, rows_off)]
        d_old = [r["OldApi@10"] - o["OldApi@10"] for r, o in zip(rows_raw, rows_off)]
        gsum.append({
            "group": g, "complexity": rows_raw[0]["complexity"], "n_queries": len(rows_raw),
            "ndcg_raw_mean": round(sum(r["ndcg@10"] for r in rows_raw) / len(rows_raw), 4),
            "ndcg_negoff_mean": round(sum(o["ndcg@10"] for o in rows_off) / len(rows_off), 4),
            "damage_ndcg_delta": round(sum(d_ndcg) / len(d_ndcg), 4),
            "OldApi_raw_mean": round(sum(r["OldApi@10"] for r in rows_raw) / len(rows_raw), 3),
            "OldApi_negoff_mean": round(sum(o["OldApi@10"] for o in rows_off) / len(rows_off), 3),
            "damage_old_delta": round(sum(d_old) / len(d_old), 3),
            "neg_share_mean": round(sum(r["neg_term_share_top10"] for r in rows_raw)
                                    / len(rows_raw), 4),
            "n_neg_terms_mean": round(sum(r["n_neg_terms"] for r in rows_raw) / len(rows_raw), 2),
            "n_neg_chars_mean": round(sum(r["n_neg_chars"] for r in rows_raw) / len(rows_raw), 2),
            "min_mt_gap_mean": round(sum(r["min_mt_gap"] for r in rows_raw) / len(rows_raw), 2),
        })
    write_csv("exp1_group_summary.csv", gsum, list(gsum[0].keys()))

    C = [g["complexity"] for g in gsum]
    rho_delta = spearman(C, [g["damage_ndcg_delta"] for g in gsum])
    rho_share = spearman(C, [g["neg_share_mean"] for g in gsum])
    # 查询级（20 条组查询）
    qrows = [r for r in exp1_rows if r["mode"] == "naive_bm25" and r["group"] in groups]
    qoff = {(r["qid"]): r for r in exp1_rows if r["mode"] == "negterm_dropped"}
    q_damage = [qoff[r["qid"]]["ndcg@10"] - r["ndcg@10"] for r in qrows]
    rho_qC = spearman([r["complexity"] for r in qrows], q_damage)
    rho_qnegterms = spearman([r["n_neg_terms"] for r in qrows], q_damage)
    rho_qnegchars = spearman([r["n_neg_chars"] for r in qrows], q_damage)
    rho_qshare = spearman([r["neg_term_share_top10"] for r in qrows], q_damage)

    # -------------------------------------------------------- Exp1b 受控复杂度阶梯
    ctrl_scores = ix_all.score_all(LADDER_CONTROL)
    ctrl_doc = aggregate_doc({c["id"]: ctrl_scores[i] for i, c in enumerate(full_chunks)},
                             full_chunks)
    m_ctrl = doc_metrics(ctrl_doc, docs_by_id)
    ctrl_rank = {d: i for i, (d, _) in enumerate(
        sorted(ctrl_doc.items(), key=lambda kv: (-kv[1], kv[0])))}
    cat_of_chunk = {c["id"]: docs_by_id[c["did"]]["category"] for c in full_chunks}
    ladder_rows = []
    for Clev, suffixes in LADDER_SUFFIX.items():
        for vi, suffix in enumerate(suffixes, 1):
            qtext = LADDER_CONTROL + suffix
            qterms = terms(qtext)
            neg_terms = [t for t in qterms if any(ch in R.NEG_CHARS for ch in t)]
            sc = ix_all.score_all(qtext)
            # 可加分解：sc - ctrl_scores 即否定结构后缀带来的增量打分（同索引同长度归一）
            added = [max(0.0, sc[i] - ctrl_scores[i]) for i in range(len(full_chunks))]
            add_old = sum(added[i] for i, c in enumerate(full_chunks)
                          if cat_of_chunk[c["id"]] == "old_api")
            add_new = sum(added[i] for i, c in enumerate(full_chunks)
                          if cat_of_chunk[c["id"]] == "new_api")
            ddoc = aggregate_doc({c["id"]: sc[i] for i, c in enumerate(full_chunks)},
                                 full_chunks)
            m = doc_metrics(ddoc, docs_by_id)
            full_rank = {d: i for i, (d, _) in enumerate(
                sorted(ddoc.items(), key=lambda kv: (-kv[1], kv[0])))}
            rho_rank = spearman([ctrl_rank[d] for d in docs_by_id],
                                [full_rank[d] for d in docs_by_id])
            ctrl_top10 = set(m_ctrl["top10"])
            top10_overlap = len(ctrl_top10 & set(m["top10"]))
            neg_shares = []
            for did in m["top10"]:
                cand = [(i, sc[i]) for i, c in enumerate(full_chunks) if c["did"] == did]
                bi, bs = max(cand, key=lambda x: x[1])
                if bs <= 0:
                    continue
                contrib = term_contributions(ix_all, qterms, bi)
                neg_sum = sum(v for t, v in contrib.items() if t in neg_terms)
                neg_shares.append(neg_sum / bs)
            cls_q = R.classify(qtext)
            # 否定标记词消融：剔除含否定语素的 bigram 后重排，nDCG 增量 >0 表示否定词在伤害命中
            off_sc = ix_all.score_all([t for t in qterms if t not in neg_terms])
            off_doc = aggregate_doc({c["id"]: off_sc[i] for i, c in enumerate(full_chunks)},
                                    full_chunks)
            m_off = doc_metrics(off_doc, docs_by_id)
            # 成对排序：新版文档得分高于旧版文档的配对比例（不饱和的排序质量指标）
            new_ids = [d["id"] for d in docs if d["category"] == "new_api"]
            old_ids = [d["id"] for d in docs if d["category"] == "old_api"]
            pair_wins = sum(1 for p in new_ids for n in old_ids
                            if ddoc.get(p, 0.0) > ddoc.get(n, 0.0))
            pair_acc = pair_wins / (len(new_ids) * len(old_ids))
            n_markers = len(R.MARKER_RE.findall(qtext))
            n_clauses = len(R.split_clauses(qtext))
            n_tgt = len(R.find_targets(qtext))
            n_neg_chars = sum(1 for ch in qtext if ch in R.NEG_CHARS)
            cobj = n_neg_chars + n_markers + n_clauses + n_tgt
            ladder_rows.append({
                "level": Clev, "variant": vi, "suffix": suffix.strip("。，"),
                "query": qtext,
                "ctrl_ndcg": m_ctrl["ndcg@10"], "full_ndcg": m["ndcg@10"],
                "damage_ndcg": round(m_ctrl["ndcg@10"] - m["ndcg@10"], 4),
                "ctrl_OldApi": m_ctrl["OldApi@10"], "full_OldApi": m["OldApi@10"],
                "dOldApi": m["OldApi@10"] - m_ctrl["OldApi@10"],
                "top10_overlap_ctrl": top10_overlap,
                "rank_spearman_vs_ctrl": round(rho_rank, 4),
                "added_score_old": round(add_old, 2),
                "added_score_new": round(add_new, 2),
                "full_New3": m["New@3"],
                "marker_ablation_ndcg_delta": round(m_off["ndcg@10"] - m["ndcg@10"], 4),
                "pair_new_gt_old_acc": round(pair_acc, 4),
                "neg_marker_share": round(sum(neg_shares) / len(neg_shares), 4)
                if neg_shares else 0.0,
                "n_neg_chars": n_neg_chars, "n_markers": n_markers,
                "n_clauses": n_clauses, "n_target_mentions": n_tgt,
                "complexity_obj": cobj,
                "has_R3": int("R3" in cls_q["fired"]),
                "has_R4": int("R4" in cls_q["fired"]),
            })
    write_csv("exp1_ladder_metrics.csv", ladder_rows,
               ["level", "variant", "suffix", "query", "ctrl_ndcg", "full_ndcg",
                "damage_ndcg", "ctrl_OldApi", "full_OldApi", "dOldApi",
                "top10_overlap_ctrl", "rank_spearman_vs_ctrl",
                "added_score_old", "added_score_new", "full_New3",
                "marker_ablation_ndcg_delta", "pair_new_gt_old_acc",
                "neg_marker_share",
                "n_neg_chars", "n_markers", "n_clauses", "n_target_mentions",
                "complexity_obj", "has_R3", "has_R4"])
    ladder_summary = []
    for Clev in range(1, 5):
        rs = [r for r in ladder_rows if r["level"] == Clev]
        ladder_summary.append({
            "level": Clev, "n": len(rs),
            "ctrl_ndcg": round(rs[0]["ctrl_ndcg"], 4),
            "full_ndcg_mean": round(sum(r["full_ndcg"] for r in rs) / len(rs), 4),
            "damage_ndcg_mean": round(sum(r["damage_ndcg"] for r in rs) / len(rs), 4),
            "full_OldApi_mean": round(sum(r["full_OldApi"] for r in rs) / len(rs), 3),
            "dOldApi_mean": round(sum(r["dOldApi"] for r in rs) / len(rs), 3),
            "top10_overlap_mean": round(sum(r["top10_overlap_ctrl"] for r in rs) / len(rs), 2),
            "rank_spearman_mean": round(sum(r["rank_spearman_vs_ctrl"] for r in rs) / len(rs), 4),
            "added_old_mean": round(sum(r["added_score_old"] for r in rs) / len(rs), 1),
            "added_new_mean": round(sum(r["added_score_new"] for r in rs) / len(rs), 1),
            "marker_abl_damage_mean": round(
                sum(r["marker_ablation_ndcg_delta"] for r in rs) / len(rs), 4),
            "pair_new_gt_old_mean": round(
                sum(r["pair_new_gt_old_acc"] for r in rs) / len(rs), 4),
            "neg_marker_share_mean": round(sum(r["neg_marker_share"] for r in rs) / len(rs), 4),
            "complexity_obj_mean": round(sum(r["complexity_obj"] for r in rs) / len(rs), 2),
        })
    write_csv("exp1_ladder_summary.csv", ladder_summary, list(ladder_summary[0].keys()))
    rho_ladder_C = spearman([s["level"] for s in ladder_summary],
                            [s["damage_ndcg_mean"] for s in ladder_summary])
    rho_ladder_qC = spearman([r["level"] for r in ladder_rows],
                             [r["damage_ndcg"] for r in ladder_rows])
    rho_ladder_obj = spearman([r["complexity_obj"] for r in ladder_rows],
                              [r["damage_ndcg"] for r in ladder_rows])
    rho_ladder_share = spearman([r["neg_marker_share"] for r in ladder_rows],
                                [r["damage_ndcg"] for r in ladder_rows])
    rho_ladder_rankC = spearman([s["level"] for s in ladder_summary],
                               [s["rank_spearman_mean"] for s in ladder_summary])
    rho_ladder_oldaddC = spearman([s["level"] for s in ladder_summary],
                                  [s["added_old_mean"] for s in ladder_summary])
    rho_ladder_oldadd_obj = spearman([r["complexity_obj"] for r in ladder_rows],
                                     [r["added_score_old"] for r in ladder_rows])
    rho_ladder_ablC = spearman([s["level"] for s in ladder_summary],
                              [s["marker_abl_damage_mean"] for s in ladder_summary])
    rho_ladder_pairC = spearman([s["level"] for s in ladder_summary],
                                 [s["pair_new_gt_old_mean"] for s in ladder_summary])
    print("\n=== Exp1b 受控复杂度阶梯（控制句=%s, ctrl nDCG=%.3f Old=%d）==="
          % (LADDER_CONTROL, m_ctrl["ndcg@10"], m_ctrl["OldApi@10"]))
    for s in ladder_summary:
        print(f"L{s['level']}: full nDCG={s['full_ndcg_mean']:.3f} "
              f"D={s['damage_ndcg_mean']:+.3f} Old@10={s['full_OldApi_mean']:.2f} "
              f"dOld={s['dOldApi_mean']:+.2f} rankRho={s['rank_spearman_mean']:.3f} "
              f"top10ov={s['top10_overlap_mean']:.1f} addOld={s['added_old_mean']:.1f} "
              f"addNew={s['added_new_mean']:.1f} share={s['neg_marker_share_mean']:.3f} "
              f"Cobj={s['complexity_obj_mean']:.1f}")
    print("Spearman D组~C =", rho_ladder_C, " 逐句D~C =", rho_ladder_qC,
          " D~Cobj =", rho_ladder_obj, " D~negShare =", rho_ladder_share)
    print("Spearman rankRho~C =", rho_ladder_rankC,
          " addOld组~C =", rho_ladder_oldaddC,
          " addOld逐句~Cobj =", rho_ladder_oldadd_obj)
    print("Spearman 消融损伤~C =", rho_ladder_ablC,
          " pairNew>Old~C =", rho_ladder_pairC)

    # ---- Exp2 组级汇总（naive vs rule_fix W=1）----
    exp2_gsum = []
    for g in groups + ["Q0"]:
        if g == "Q0":
            qids = ["Q0"]
        else:
            qids = [q["qid"] for q in corpus["queries"] if q["group"] == g]
        def get(qid, mode):
            return next(r for r in exp2_rows if r["qid"] == qid and r["mode"] == mode)
        nr = [next(r for r in exp1_rows if r["qid"] == q and r["mode"] == "naive_bm25")
              for q in qids]
        fr = [get(q, "rule_fix_W1.0") for q in qids]
        rw = [get(q, "rule_rewrite_only") for q in qids]
        exp2_gsum.append({
            "group": g, "n_queries": len(qids),
            "ndcg_naive": round(sum(r["ndcg@10"] for r in nr) / len(nr), 4),
            "ndcg_rewrite_only": round(sum(r["ndcg@10"] for r in rw) / len(rw), 4),
            "ndcg_rule_fix": round(sum(r["ndcg@10"] for r in fr) / len(fr), 4),
            "OldApi_naive": round(sum(r["OldApi@10"] for r in nr) / len(nr), 3),
            "OldApi_rewrite_only": round(sum(r["OldApi@10"] for r in rw) / len(rw), 3),
            "OldApi_rule_fix": round(sum(r["OldApi@10"] for r in fr) / len(fr), 3),
            "New3_naive": round(sum(r["New@3"] for r in nr) / len(nr), 3),
            "New3_rule_fix": round(sum(r["New@3"] for r in fr) / len(fr), 3),
        })
    write_csv("exp2_group_summary.csv", exp2_gsum, list(exp2_gsum[0].keys()))

    # W 敏感性（全查询均值）
    w_sens = []
    for mode in ["naive_bm25", "rule_rewrite_only", "rule_fix_W0.5", "rule_fix_W1.0",
                 "rule_fix_W2.0"]:
        if mode == "naive_bm25":
            rows = [r for r in exp1_rows if r["mode"] == "naive_bm25"]
        else:
            rows = [r for r in exp2_rows if r["mode"] == mode]
        w_sens.append({"mode": mode,
                       "ndcg_mean": round(sum(r["ndcg@10"] for r in rows) / len(rows), 4),
                       "OldApi_mean": round(sum(r["OldApi@10"] for r in rows) / len(rows), 3)})
    write_csv("exp2_weight_sensitivity.csv", w_sens, ["mode", "ndcg_mean", "OldApi_mean"])

    # ---------------------------------------------------------------- 规则评测
    body_preds = [p for p in preds if p["kind"] == "sentence"]
    gold_neg = lambda p: p["gold"] == "NEG"
    # 动作级混淆
    tp = [p for p in body_preds if p["action"] == "EXCLUDE" and gold_neg(p)]
    fp = [p for p in body_preds if p["action"] == "EXCLUDE" and not gold_neg(p)]
    fn = [p for p in body_preds if p["action"] == "KEEP" and gold_neg(p)]
    tn = [p for p in body_preds if p["action"] == "KEEP" and not gold_neg(p)]
    action_confusion = {"TP": len(tp), "FP_误召误杀": len(fp), "FN_漏判": len(fn),
                        "TN": len(tn),
                        "precision_EXCLUDE": round(len(tp) / max(1, len(tp) + len(fp)), 4),
                        "recall_NEG": round(len(tp) / max(1, len(tp) + len(fn)), 4)}

    # 四组 strata 表
    rule_eval_rows = []
    for g in ["N1", "N2", "N3", "N4"]:
        rg = f"R{g[1]}"
        strata = [p for p in body_preds if p["group"] in (g, f"TRAP{g[1]}")]
        ng = [p for p in strata if p["group"] == g]
        tr = [p for p in strata if p["group"] == f"TRAP{g[1]}"]
        fps = [p for p in strata if p["action"] == "EXCLUDE" and not gold_neg(p)]
        fns = [p for p in strata if p["action"] == "KEEP" and gold_neg(p)]
        fp_by_rule = Counter(p["primary"] or "NONE" for p in fps)
        rule_eval_rows.append({
            "stratum": f"G{g[1]}/{g}",
            "rule": rg,
            "pattern_sentences": len(ng),
            "trap_sentences": len(tr),
            "Rg_fired_on_pattern": sum(1 for p in ng if rg in p["fired"].split("|")),
            "Rg_primary_on_pattern": sum(1 for p in ng if p["primary"] == rg),
            "pattern_gold_NEG": sum(1 for p in ng if gold_neg(p)),
            "stratum_EXCLUDE": sum(1 for p in strata if p["action"] == "EXCLUDE"),
            "误召_误杀_FP": len(fps),
            "FP_by_primary_rule": json.dumps(dict(fp_by_rule), ensure_ascii=False),
            "漏判_FN": len(fns),
            "rule_neg_rate": round(sum(1 for p in strata if p["action"] == "EXCLUDE")
                                   / max(1, len(strata)), 4),
            "gold_neg_rate": round(sum(1 for p in strata if gold_neg(p)) / max(1, len(strata)), 4),
            "rate_deviation_pp": round(100 * abs(
                sum(1 for p in strata if p["action"] == "EXCLUDE") / max(1, len(strata))
                - sum(1 for p in strata if gold_neg(p)) / max(1, len(strata))), 1),
        })
    write_csv("rule_group_eval.csv", rule_eval_rows, list(rule_eval_rows[0].keys()))

    # 每条主规则的 FP/TP 归因
    rule_attrib = []
    for rg in ["R1", "R2", "R3", "R4"]:
        prim = [p for p in body_preds if p["primary"] == rg]
        rule_attrib.append({
            "rule": rg, "primary_count": len(prim),
            "TP_exclude_goldNEG": sum(1 for p in prim if p["action"] == "EXCLUDE" and gold_neg(p)),
            "FP_误杀": sum(1 for p in prim if p["action"] == "EXCLUDE" and not gold_neg(p)),
            "KEEP_AFF_correct": sum(1 for p in prim if p["action"] == "KEEP" and not gold_neg(p)),
            "KEEP_goldNEG_miss": sum(1 for p in prim if p["action"] == "KEEP" and gold_neg(p)),
        })
    write_csv("rule_attribution.csv", rule_attrib, list(rule_attrib[0].keys()))

    # 朴素窗口基线
    sw_tp = sw_fp = sw_fn = sw_tn = 0
    sw_fp_rows = []
    for p in body_preds:
        flag = p["strawman"] == "EXCLUDE"
        gneg = gold_neg(p)
        if flag and gneg:
            sw_tp += 1
        elif flag and not gneg:
            sw_fp += 1
            sw_fp_rows.append({"sid": p["id"], "group": p["group"], "text": p["text"]})
        elif not flag and gneg:
            sw_fn += 1
        else:
            sw_tn += 1
    strawman = {"window": 6, "TP": sw_tp, "FP_误杀": sw_fp, "FN_漏判": sw_fn, "TN": sw_tn,
                "precision": round(sw_tp / max(1, sw_tp + sw_fp), 4),
                "recall": round(sw_tp / max(1, sw_tp + sw_fn), 4),
                "fp_by_group": dict(Counter(r["group"] for r in sw_fp_rows)),
                "fp_examples": sw_fp_rows[:15]}
    (OUT / "strawman_eval.json").write_text(
        json.dumps(strawman, ensure_ascii=False, indent=2), encoding="utf-8")

    # 被规则误杀的完整清单（供报告/人工核对）
    write_csv("false_kill_list.csv",
              [{"sid": p["id"], "did": p["did"], "category": docs_by_id[p["did"]]["category"],
                "gold_group": p["group"], "primary_rule": p["primary"], "fired": p["fired"],
                "text": p["text"]} for p in fp],
              ["sid", "did", "category", "gold_group", "primary_rule", "fired", "text"])

    summary = {
        "corpus": {"docs": len(docs), "sentences": len(body_chunks),
                   "queries": len(corpus["queries"]), "seed": corpus["seed"]},
        "port_validation": validation,
        "exp1_group": gsum,
        "exp1_correlation": {"spearman_delta_vs_complexity": rho_delta,
                             "spearman_share_vs_complexity": rho_share,
                             "spearman_qdamage_vs_ordinal": rho_qC,
                             "spearman_qdamage_vs_neg_terms": rho_qnegterms,
                             "spearman_qdamage_vs_neg_chars": rho_qnegchars,
                             "spearman_qdamage_vs_neg_share": rho_qshare},
        "exp1_ladder": {"control_query": LADDER_CONTROL,
                       "control_metrics": m_ctrl,
                       "design": "每条刺激 = 固定控制句 + 否定结构后缀；BM25 分数可加分解",
                       "summary": ladder_summary,
                       "spearman_group_damage_vs_C": rho_ladder_C,
                       "spearman_query_damage_vs_C": rho_ladder_qC,
                       "spearman_query_damage_vs_Cobj": rho_ladder_obj,
                       "spearman_query_damage_vs_negshare": rho_ladder_share,
                       "spearman_group_rankrho_vs_C": rho_ladder_rankC,
                       "spearman_group_added_old_vs_C": rho_ladder_oldaddC,
                       "spearman_query_added_old_vs_Cobj": rho_ladder_oldadd_obj,
                       "spearman_group_abl_damage_vs_C": rho_ladder_ablC,
                       "spearman_group_pairacc_vs_C": rho_ladder_pairC,
                       "rows": ladder_rows},
        "exp2_group": exp2_gsum,
        "weight_sensitivity": w_sens,
        "action_confusion": action_confusion,
        "rule_group_eval": rule_eval_rows,
        "rule_attribution": rule_attrib,
        "strawman": {k: v for k, v in strawman.items() if k != "fp_examples"},
        "false_kill_total": len(fp),
    }
    (OUT / "summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2),
                                      encoding="utf-8")

    # 控制台摘要
    print("\n=== Exp1 组级（naive vs 剔除否定词项）===")
    for g in gsum:
        print(f"{g['group']} C={g['complexity']} n={g['n_queries']} "
              f"nDCG {g['ndcg_raw_mean']:.3f} -> {g['ndcg_negoff_mean']:.3f} "
              f"Δ损伤={g['damage_ndcg_delta']:+.4f} | OldApi {g['OldApi_raw_mean']:.1f}->"
              f"{g['OldApi_negoff_mean']:.1f} Δ={g['damage_old_delta']:+.2f} | "
              f"negShare={g['neg_share_mean']:.3f} negTerms={g['n_neg_terms_mean']:.2f}")
    print("Spearman Δ~C =", rho_delta, " share~C =", rho_share,
          " qΔ~C =", rho_qC, " qΔ~negTerms =", rho_qnegterms)
    print("\n=== Exp2 组级 ===")
    for g in exp2_gsum:
        print(f"{g['group']:3s} n={g['n_queries']} nDCG naive={g['ndcg_naive']:.3f} "
              f"rewrite={g['ndcg_rewrite_only']:.3f} fix={g['ndcg_rule_fix']:.3f} | "
              f"OldApi {g['OldApi_naive']:.2f}->{g['OldApi_rule_fix']:.2f} | "
              f"New@3 {g['New3_naive']:.2f}->{g['New3_rule_fix']:.2f}")
    print("\n=== 规则动作混淆 ===", action_confusion)
    print("=== 四组 strata 误召 ===")
    for r in rule_eval_rows:
        print(r["stratum"], "pattern=", r["pattern_sentences"], "trap=", r["trap_sentences"],
              "Rg命中=", r["Rg_fired_on_pattern"], "FP误杀=", r["误召_误杀_FP"],
              r["FP_by_primary_rule"], "FN=", r["漏判_FN"],
              "偏差pp=", r["rate_deviation_pp"])
    print("=== 朴素窗口基线 ===", {k: v for k, v in strawman.items() if k != "fp_examples"})
    print("\nOK ->", OUT)


if __name__ == "__main__":
    main()
