#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
internal/retrieve/retrieve.go 的忠实 Python 移植。
- terms() 与 Go 版逐分支对应：CJK 连续段长度 1 出 unigram，否则出相邻 bigram；
  拉丁/数字连续段长度 >=2 出整词；标点/空白切分。
- BM25-lite 参数 k1=1.2, b=0.75，idf = log(1 + (n-df+0.5)/(df+0.5))。
Go 验证程序 goverify/main.go 对同一语料打分，run_experiment.py 会校验两边一致。
"""
import math
from collections import Counter

# 与 Go retrieve.terms 的分隔字符一一对应
SEPARATORS = set(" \n\t，。；,.？！：")


def terms(s: str):
    """对应 retrieve.terms。"""
    s = s.lower()
    out = []
    cjk = []
    word = []

    def flush_cjk():
        if len(cjk) == 1:
            out.append("".join(cjk))
        else:
            for i in range(0, len(cjk) - 1):
                out.append("".join(cjk[i:i + 2]))
        cjk.clear()

    def flush_word():
        if len(word) >= 2:
            out.append("".join(word))
        word.clear()

    for r in s:
        if r in SEPARATORS:
            flush_cjk()
            flush_word()
        elif ord(r) > 127:
            flush_word()
            cjk.append(r)
        else:
            flush_cjk()
            word.append(r)
    flush_cjk()
    flush_word()
    return out


class BM25Index:
    def __init__(self, chunks):
        """chunks: [{'id':..., 'text':...}, ...]"""
        self.chunks = chunks
        self.tf = []
        self.length = []
        self.df = Counter()
        total = 0
        for c in chunks:
            tfc = Counter(terms(c["text"]))
            self.tf.append(tfc)
            n = sum(tfc.values())
            self.length.append(n)
            total += n
            for t in tfc:
                self.df[t] += 1
        self.n = len(chunks)
        self.avg_len = total / self.n if self.n else 0.0

    def idf(self, t):
        df = self.df.get(t, 0)
        if df == 0:
            return 0.0
        n = float(self.n)
        return math.log(1 + (n - df + 0.5) / (df + 0.5))

    def score_all(self, query):
        """返回每个 chunk 的 BM25 分（未排序，含 0），与 Go Search 同一表达式顺序。"""
        q = terms(query) if isinstance(query, str) else query
        scores = [0.0] * self.n
        k1, b = 1.2, 0.75
        avg = max(self.avg_len, 1.0)
        for i in range(self.n):
            fmap = self.tf[i]
            dl = float(self.length[i])
            s = 0.0
            for t in q:
                f = float(fmap.get(t, 0))
                if f == 0:
                    continue
                den = f + k1 * (1 - b + b * dl / avg)
                s += self.idf(t) * f * (k1 + 1) / den
            scores[i] = s
        return scores

    def search(self, query, k=10):
        scores = self.score_all(query)
        order = sorted(range(self.n), key=lambda i: (-scores[i], i))
        out = []
        for i in order:
            if scores[i] <= 0:
                continue
            out.append({"id": self.chunks[i]["id"], "score": scores[i], "idx": i})
            if len(out) >= k:
                break
        return out


def doc_aggregate(sent_hits_by_sid, sid_to_doc):
    """句子级分数聚合到文档：取每篇文档最高分句子（max-pool）。"""
    doc_score = {}
    for sid, sc in sent_hits_by_sid.items():
        did = sid_to_doc[sid]
        if sc > doc_score.get(did, -1e18):
            doc_score[did] = sc
    return doc_score
