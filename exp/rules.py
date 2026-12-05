#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""范围表达处理规则集。

规则数 = 可识别的例外标记数 = 4。每条规则是纯确定性的表层规则，三要素：
  detect: 标记是否出现
  parse:  按标记的句法槽位正则抽取（肯定主干 y / 例外项 x / 例外谓语 z）
  split:  强制改写为「肯定句 + 例外句」两句
规则不读金标、不调用模型；拆句结果另用金标做一致性自检（rules_selftest）。
"""
import json
import os
import re
from dataclasses import dataclass
from typing import Optional

HERE = os.path.dirname(os.path.abspath(__file__))

# 可识别的例外标记清单（规则数必须与此相等）
MARKERS = ["除了…以外", "…除外", "仅…不…", "除非…否则…"]

# 例外/否定线索词，供下游判定答案是否真的在“排除”而非“包含”
NEG_CUES = ("不", "除", "例外", "仅", "排除", "豁免", "非", "免")


@dataclass
class Split:
    rule_id: str
    marker: str
    affirmative: str  # 肯定主干句
    exception: str    # 例外句


@dataclass
class Rule:
    rule_id: str
    marker: str
    pattern: re.Pattern
    builder: callable

    def detect(self, text: str) -> bool:
        return self.pattern.search(text) is not None

    def split(self, text: str) -> Optional[Split]:
        m = self.pattern.search(text)
        if not m:
            return None
        g = m.groupdict()
        return self.builder(g, self.rule_id, self.marker)


def _b1(g, rid, marker):
    # 除了 X 以外，Y —— Y 本身即肯定主干；例外句由规则按构造语义补出
    return Split(rid, marker,
                 affirmative=g["y"].strip() + "。",
                 exception=f'{g["x"].strip()}不在上述适用范围内，属于例外情况。')


def _b2(g, rid, marker):
    # Y，X 除外
    return Split(rid, marker,
                 affirmative=g["y"].strip() + "。",
                 exception=f'{g["x"].strip()}不在上述适用范围内，属于例外情况。')


def _b3(g, rid, marker):
    # Y，仅 X（不…）—— 表层已带否定谓语 z，直接保留
    return Split(rid, marker,
                 affirmative=g["y"].strip() + "。",
                 exception=f'{g["x"].strip()}{g["z"].strip()}。')


def _b4(g, rid, marker):
    # 除非是 X，否则 Y
    return Split(rid, marker,
                 affirmative=g["y"].strip() + "。",
                 exception=f'{g["x"].strip()}不适用上述规则，属于例外情况。')


RULES = [
    Rule("R1", "除了…以外",
         re.compile(r"除了(?P<x>[^，。]+?)以外，(?P<y>[^，。]+)"), _b1),
    Rule("R2", "…除外",
         re.compile(r"(?P<y>[^，。]+)，(?P<x>[^，。]+?)除外"), _b2),
    Rule("R3", "仅…不…",
         re.compile(r"(?P<y>[^，。]+)，仅(?P<x>[^，。]+?)(?P<z>不[^，。]+)"), _b3),
    Rule("R4", "除非…否则…",
         re.compile(r"除非是(?P<x>[^，。]+?)，否则(?P<y>[^，。]+)"), _b4),
]

assert len(RULES) == len(MARKERS), "规则数必须等于可识别例外标记数"


def detect_and_split(text: str) -> Optional[Split]:
    """按标记命中的第一条规则拆句；无标记返回 None。"""
    for rule in RULES:
        if rule.detect(text):
            return rule.split(text)
    return None


def split_document(doc: dict) -> dict:
    """把文档里的目标句替换为肯定句+例外句两句；承载从句外壳无语义命题，随拆句剥离。

    返回 {rule_id, marker, affirmative, exception, split_text}。
    """
    sp = detect_and_split(doc["target_sentence"])
    if sp is None:
        raise ValueError(f"未命中任何规则: {doc['doc_id']}")
    fillers = doc["text"].replace(doc["target_sentence"], "")
    split_text = fillers + sp.affirmative + sp.exception
    return {
        "rule_id": sp.rule_id,
        "marker": sp.marker,
        "affirmative": sp.affirmative,
        "exception": sp.exception,
        "split_text": split_text,
    }


def selftest() -> None:
    """用 60 篇金标校验：每篇恰好命中一条规则，且抽出的例外项与金标一致。"""
    docs = json.load(open(os.path.join(HERE, "data", "corpus.json"), encoding="utf-8"))
    bad = []
    for d in docs:
        hits = [r for r in RULES if r.detect(d["target_sentence"])]
        if len(hits) != 1:
            bad.append((d["doc_id"], "命中数=%d" % len(hits)))
            continue
        sp = hits[0].split(d["target_sentence"])
        gold = d["gold"]
        item_ok = gold["exception_item"] in sp.exception
        main_ok = gold["scope"] in sp.affirmative and gold["main_claim"].rstrip("。") in sp.affirmative
        if not (item_ok and main_ok):
            bad.append((d["doc_id"], f"item_ok={item_ok} main_ok={main_ok}"))
    print(f"规则自检：{len(docs)} 篇，唯一命中且槽位一致 {len(docs) - len(bad)} 篇")
    if bad:
        for b in bad:
            print("  FAIL", b)
        raise SystemExit(1)
    # 四个句式各给一个拆句样例
    for p in ("P1_chule", "P2_chuwai", "P3_jin", "P4_chufei"):
        d = next(x for x in docs if x["pattern"] == p and x["depth"] == 1 and x["domain"] == "browser")
        sp = detect_and_split(d["target_sentence"])
        print(f"[{sp.rule_id} {sp.marker}] 原句: {d['target_sentence']}")
        print(f"    拆句: {sp.affirmative} {sp.exception}")


if __name__ == "__main__":
    selftest()
