#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
否定处理规则集合（可执行规范）
==============================
规则数 == 可识别的否定结构数 == 4：

  R1 / N1  邻域直陈否定
      单一否定标记（不/没/未/没有/不再/并未…）与目标词位于同一小句、
      跨度 ≤ 4 字（双向邻接）。动作为 EXCLUDE（否定辖域覆盖目标）。

  R2 / N2  宽域祈使否定
      祈使/情态否定标记（请不要/请勿/不要/不用/别…）与目标词在同一小句、
      跨度 ≤ 16 字，中间夹状语/动词短语。动作为 EXCLUDE。

  R3 / N3  双重否定 / 否定转移
      固定抵消构式（不能不/不得不/并非不/不是不/不否认/并非没有…）或
      “不是 A 而是 B / 不在 A 而在 B”纠正构式。有效极性为肯定 -> 动作 KEEP，
      防止把“含目标词但不否定（反而肯定提及）”的句子误杀。

  R4 / N4  复句转折 / 条件嵌套否定
      让步（虽然/尽管/即使/固然…）或条件（如果/一旦/只要…）框架下，
      否定标记与目标词分布在不同小句、辖域跨小句。动作为 EXCLUDE。

引擎对任意文本返回所有命中结构（fired_rules）与主判规则（优先级
R4 > R3 > R2 > R1，复杂结构优先），并给出句级动作 EXCLUDE / KEEP。
查询侧复用同一套规则做否定跨度提取（查询中的否定一律表达用户约束，
因此查询改写只取“否定标记跨度 + 被否定目标跨度”用于正向词项保留/剔除）。
"""
import re
from dataclasses import dataclass, field
from typing import List, Dict, Any

# 目标概念（最长匹配优先）
TARGET_PHRASES = ["旧版本接口", "旧版接口", "旧接口", "旧版"]

# 否定语素字符（Exp1 消融用：含这些字符的 bigram 视为“否定词项”）
NEG_CHARS = set("不勿没未别非莫休无")

# 标记正则：长构式在前，保证同一起点最长匹配
_MARKER_ALTS = [
    # R3 双重否定 / 转移构式
    "不能不", "不得不", "不可不", "不会不", "不能没有", "并非完全不", "并非不",
    "不是不能", "不是不", "并不意味着", "不否认", "并非没有", "并非所有",
    # R2 祈使 / 情态宽域标记
    "请不要", "请勿", "请别", "不要去", "不要再", "不要", "不用", "别再", "别",
    # R1 简单局部标记
    "不再", "并未", "并没有", "尚未", "没有", "没", "未", "不", "无", "莫", "勿",
    # 泛否定标记（如“并非”），按 R1 局部窗口处理
    "并非",
]
MARKER_RE = re.compile("|".join(_MARKER_ALTS))

DOUBLE_LEX = {
    "不能不", "不得不", "不可不", "不会不", "不能没有", "并非完全不", "并非不",
    "不是不能", "不是不", "并不意味着", "不否认", "并非没有", "并非所有",
}
IMP_LEX = {"请不要", "请勿", "请别", "不要去", "不要再", "不要", "不用", "别再", "别"}

# 小句切分（保留偏移）
CLAUSE_SPLIT_RE = re.compile(r"[，,。；;！？\n]")

# R4 框架连接词
CONCESSIVE_RE = re.compile(r"虽然|尽管|虽说|固然|即使")
CONDITIONAL_RE = re.compile(r"如果|假如|若|一旦|只要")
TURN_RE = re.compile(r"但是|可是|然而|不过|却|但")
# R3 纠正/转移关联构式
CORRECTIVE_RE = re.compile(r"不是[^，,。；;]{0,12}?而是|不在[^，,。；;]{0,12}?而在|并非[^，,。；;]{0,12}?而是")

R1_GAP = 4
R2_GAP = 16


@dataclass
class Hit:
    rule: str                 # R1..R4
    group: str                # N1..N4
    marker: str
    marker_span: tuple        # (start, end)
    target_spans: List[tuple] = field(default_factory=list)
    scope_span: tuple = (0, 0)
    effective: str = "NEG"    # NEG -> EXCLUDE ; AFF -> KEEP（双重否定抵消）
    reason: str = ""

    def to_dict(self):
        return {"rule": self.rule, "group": self.group, "marker": self.marker,
                "marker_span": list(self.marker_span),
                "target_spans": [list(t) for t in self.target_spans],
                "scope_span": list(self.scope_span),
                "effective": self.effective, "reason": self.reason}


def find_targets(text: str) -> List[tuple]:
    """最长匹配，返回互不重叠的目标跨度 [(start,end,phrase), ...]。"""
    spans = []
    occupied = [False] * len(text)
    for ph in sorted(TARGET_PHRASES, key=len, reverse=True):
        start = 0
        while True:
            i = text.find(ph, start)
            if i < 0:
                break
            j = i + len(ph)
            if not any(occupied[i:j]):
                spans.append((i, j, ph))
                for k in range(i, j):
                    occupied[k] = True
            start = i + 1
    spans.sort()
    return [(a, b) for a, b, _ in spans]


def split_clauses(text: str) -> List[tuple]:
    """返回 [(cstart, cend), ...]，按标点切分且保留全局偏移。"""
    clauses = []
    start = 0
    for m in CLAUSE_SPLIT_RE.finditer(text):
        if m.start() > start:
            clauses.append((start, m.start()))
        start = m.end()
    if start < len(text):
        clauses.append((start, len(text)))
    return clauses


def clause_index(clauses, pos):
    """返回位置 pos 所属小句下标；落在标点上时归前一小句。"""
    for i, (a, b) in enumerate(clauses):
        if a <= pos < b:
            return i
    if clauses:
        return len(clauses) - 1
    return 0


def parse_negation(text: str) -> List[Hit]:
    """对任意文本运行 R1–R4，返回全部命中（可能多条、多规则）。"""
    targets = find_targets(text)
    if not targets:
        return []
    clauses = split_clauses(text)
    markers = []  # (start,end,lex,kind)
    for m in MARKER_RE.finditer(text):
        lex = m.group(0)
        if lex in DOUBLE_LEX:
            kind = "DOUBLE"
        elif lex in IMP_LEX:
            kind = "IMP"
        else:
            kind = "SIMPLE"
        markers.append((m.start(), m.end(), lex, kind))

    hits: List[Hit] = []

    def same_clause(p1, p2):
        return clause_index(clauses, p1) == clause_index(clauses, p2)

    # ---- R3：双重否定 / 否定转移（先识别，供优先级与动作判定）----
    for (ms, me, lex, kind) in markers:
        if kind == "DOUBLE":
            rel = [t for t in targets if not (t[1] < ms or t[0] > me)] or targets
            hits.append(Hit(
                rule="R3", group="N3", marker=lex, marker_span=(ms, me),
                target_spans=rel,
                scope_span=(min(ms, min(t[0] for t in rel)),
                            max(me, max(t[1] for t in rel))),
                effective="AFF",
                reason=f"双重否定/抵消构式「{lex}」，有效极性为肯定，动作 KEEP"))
    for cm in CORRECTIVE_RE.finditer(text):
        # 仅当关联构式附近存在目标词时成立
        near = [t for t in targets if t[0] >= cm.start() - 2 and t[1] <= cm.end() + 2
                or (t[0] < cm.end() and t[1] > cm.start())]
        if near:
            hits.append(Hit(
                rule="R3", group="N3", marker="不是…而是/不在…而在",
                marker_span=(cm.start(), cm.end()), target_spans=near,
                scope_span=(cm.start(), cm.end()), effective="AFF",
                reason="否定归属纠正构式（A 不是/不在，而是 B），目标仅为被纠正的归属，动作 KEEP"))

    # ---- R4：复句转折 / 条件嵌套 ----
    conc = CONCESSIVE_RE.search(text)
    cond = CONDITIONAL_RE.search(text)
    frame = conc or cond
    has_turn = bool(TURN_RE.search(text))
    if frame and markers:
        # 框架 + 否定标记 + 目标词共现于多小句文本即触发（辖域跨小句）
        hit_markers = markers
        hits.append(Hit(
            rule="R4", group="N4",
            marker=frame.group(0) + ("+转折" if has_turn else "+框架"),
            marker_span=(frame.start(), frame.end()),
            target_spans=list(targets),
            scope_span=(min([frame.start()] + [m[0] for m in markers]
                            + [t[0] for t in targets]),
                        max([frame.end()] + [m[1] for m in markers]
                            + [t[1] for t in targets])),
            effective="NEG",
            reason="让步/条件框架下否定与目标跨小句，按主句/否定小句辖域排除"))

    # ---- R2：宽域祈使否定（同小句、窗口 ≤16）----
    for (ms, me, lex, kind) in markers:
        if kind != "IMP":
            continue
        for (ts, te) in targets:
            if not same_clause(ms, ts):
                continue
            gap = ts - me if ms < ts else ms - te
            if 0 <= gap <= R2_GAP:
                hits.append(Hit(
                    rule="R2", group="N2", marker=lex, marker_span=(ms, me),
                    target_spans=[(ts, te)],
                    scope_span=(min(ms, ts), max(me, te)), effective="NEG",
                    reason=f"祈使标记「{lex}」与目标跨距 {gap} 字（≤{R2_GAP}），同小句宽域否定"))

    # ---- R1：邻域直陈否定（同小句、窗口 ≤4；跳过“不是+目标”归属纠正）----
    for (ms, me, lex, kind) in markers:
        if kind != "SIMPLE":
            continue
        # “不是/不在 + 目标”由 R3 纠正构式处理，R1 不抢判
        if lex == "不" and me < len(text) and text[me] == "是":
            continue
        for (ts, te) in targets:
            if not same_clause(ms, ts):
                continue
            gap = ts - me if ms < ts else ms - te
            if 0 <= gap <= R1_GAP:
                hits.append(Hit(
                    rule="R1", group="N1", marker=lex, marker_span=(ms, me),
                    target_spans=[(ts, te)],
                    scope_span=(min(ms, ts), max(me, te)), effective="NEG",
                    reason=f"单否定标记「{lex}」与目标跨距 {gap} 字（≤{R1_GAP}），同小句邻近否定"))

    # 去重（同规则同跨度）
    uniq = []
    seen = set()
    for h in hits:
        key = (h.rule, h.marker_span, tuple(h.target_spans), h.effective)
        if key not in seen:
            seen.add(key)
            uniq.append(h)
    return uniq


_PRIORITY = {"R4": 3, "R3": 2, "R2": 1, "R1": 0}


def classify(text: str) -> Dict[str, Any]:
    """句子/查询级分类结果。"""
    hits = parse_negation(text)
    if not hits:
        return {"hits": [], "fired": [], "primary": None, "primary_group": None,
                "action": "KEEP", "excluded_targets": [], "remove_spans": []}
    fired = sorted({h.rule for h in hits}, key=lambda r: -_PRIORITY[r])
    primary = max(hits, key=lambda h: _PRIORITY[h.rule])
    # 动作：存在任一有效极性 NEG 的结构命中 -> EXCLUDE；
    # 若只有 R3 抵消类命中 -> KEEP。
    exclude_hits = [h for h in hits if h.effective == "NEG"]
    action = "EXCLUDE" if exclude_hits else "KEEP"
    # 查询改写用：所有标记跨度 + 所有被否定结构关联的目标跨度
    remove_spans = []
    for h in hits:
        remove_spans.append(h.marker_span)
        remove_spans.extend(h.target_spans)
    # 合并重叠跨度
    remove_spans = merge_spans(remove_spans)
    excluded_targets = []
    for (a, b) in find_targets(text):
        if any(not (b <= ra or a >= rb) for (ra, rb) in remove_spans):
            excluded_targets.append(text[a:b])
    return {"hits": [h.to_dict() for h in hits], "fired": fired,
            "primary": primary.rule, "primary_group": primary.group,
            "action": action, "excluded_targets": sorted(set(excluded_targets)),
            "remove_spans": remove_spans}


def merge_spans(spans):
    if not spans:
        return []
    spans = sorted(spans)
    out = [list(spans[0])]
    for a, b in spans[1:]:
        if a <= out[-1][1]:
            out[-1][1] = max(out[-1][1], b)
        else:
            out.append([a, b])
    return [(a, b) for a, b in out]


def rewrite_query(text: str):
    """查询改写：剔除否定标记与被否定目标字符跨度，保留正向意图词。
    返回 (q_keep_text, excluded_targets, cls)。"""
    cls = classify(text)
    keep = []
    cur = 0
    for a, b in cls["remove_spans"]:
        keep.append(text[cur:a])
        cur = b
    keep.append(text[cur:])
    q_keep = "".join(keep)
    # 清理残留标点空白（保留分词器能处理的结构；直接压掉孤立标点即可）
    q_keep_clean = re.sub(r"[，,。；;！？\s]+", " ", q_keep).strip()
    return q_keep_clean, cls["excluded_targets"], cls


def baseline_window_flag(text: str, window: int = 6):
    """朴素基线：目标词 ±window 字内出现任何否定语素即判 EXCLUDE。
    不做小句/双重否定/辖域分析 —— 即“识别否定并排除”的粗糙首版。"""
    targets = find_targets(text)
    if not targets:
        return False, []
    fired = []
    for (ts, te) in targets:
        lo, hi = max(0, ts - window), min(len(text), te + window)
        around = text[lo:hi]
        marks = [ch for ch in around if ch in NEG_CHARS]
        if marks:
            fired.append({"target": text[ts:te], "marks": "".join(marks),
                          "window_text": around})
    return bool(fired), fired
