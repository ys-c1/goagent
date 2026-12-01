"""近重复字符重叠率度量 —— 与 Go 包 internal/dedup 严格同构。

归一化：保留 Unicode 字母(L*)与数字(N*)，其余字符（空白、标点、符号、
控制符）全部剔除；拉丁字母小写。
重叠率：相邻字符二元组多重集的 Dice 系数
    ov(A,B) = 2 * Σ_g min(cnt_A(g), cnt_B(g)) / (|B(A)| + |B(B)|)
"""
from __future__ import annotations

import unicodedata
from collections import Counter


def normalize(s: str) -> str:
    out = []
    for ch in s:
        cat = unicodedata.category(ch)
        if cat[0] in ("L", "N"):  # 字母、数字；等价于 Go 保留非 Space/Punct/Symbol
            out.append(ch.lower())
    return "".join(out)


def bigram_counts(norm: str) -> Counter:
    return Counter(norm[i : i + 2] for i in range(len(norm) - 1))


def overlap(a: str, b: str) -> float:
    """字符二元组多重集 Dice 重叠率，∈[0,1]。"""
    ga, gb = bigram_counts(normalize(a)), bigram_counts(normalize(b))
    sa, sb = sum(ga.values()), sum(gb.values())
    if sa == 0 or sb == 0:
        return 1.0 if sa == 0 and sb == 0 else 0.0
    inter = sum(min(c, gb[g]) for g, c in ga.items())
    return 2.0 * inter / (sa + sb)


def char_jaccard(a: str, b: str) -> float:
    """辅助度量：归一化后单字集合 Jaccard，仅作台账对照。"""
    sa, sb = set(normalize(a)), set(normalize(b))
    if not sa and not sb:
        return 1.0
    if not sa or not sb:
        return 0.0
    return len(sa & sb) / len(sa | sb)
