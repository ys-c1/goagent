# -*- coding: utf-8 -*-
"""提示词组装与预算核算。

token 估算与 internal/chunk/chunk.go 的 EstimateTokens 同口径：
中文（r>127）一字一 token，ASCII 四字符一 token（向上取整）。
"""

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from materials import INSTRUCTION, EXAMPLES, build_questions


def estimate_tokens(s: str) -> int:
    cjk = sum(1 for ch in s if ord(ch) > 127)
    other = len(s) - cjk
    return cjk + (other + 3) // 4


def build_prompt(n_examples: int, question: str, context: str) -> str:
    parts = [INSTRUCTION, ""]
    for i in range(n_examples):
        q, ctx, ans = EXAMPLES[i]
        parts.append("示例 %d" % (i + 1))
        parts.append("参考资料：" + ctx)
        parts.append("问题：" + q)
        parts.append("回答：" + ans)
        parts.append("")
    parts.append("参考资料：" + context)
    parts.append("问题：" + question)
    parts.append("回答：")
    return "\n".join(parts)


def example_token_sizes():
    """每条示例各自的 token 大小（含示例标题与空行开销）。"""
    sizes = []
    for i, (q, ctx, ans) in enumerate(EXAMPLES):
        block = "示例 %d\n参考资料：%s\n问题：%s\n回答：%s\n\n" % (i + 1, ctx, q, ans)
        sizes.append(estimate_tokens(block))
    return sizes


def budget_table(total_budget: int, question_token: int):
    """给定总预算与真实请求段（指令+问题+上下文）token，反解示例数可用区间。"""
    base = estimate_tokens(INSTRUCTION + "\n\n")
    real_segment = base + question_token
    sizes = example_token_sizes()
    rows = []
    cum = 0
    for n, sz in enumerate(sizes, start=1):
        cum += sz
        remain = total_budget - real_segment - cum
        rows.append({
            "n": n,
            "example_tokens_cum": cum,
            "real_content_tokens": real_segment,
            "remaining_for_context_and_output": remain,
            "fits": remain >= 0,
        })
    return rows


if __name__ == "__main__":
    qs = build_questions()
    sizes = example_token_sizes()
    print("per-example tokens:", sizes, "sum=", sum(sizes))
    p1 = build_prompt(1, qs[0]["question"], qs[0]["context"])
    p6 = build_prompt(6, qs[0]["question"], qs[0]["context"])
    print("prompt n=1 tokens:", estimate_tokens(p1))
    print("prompt n=6 tokens:", estimate_tokens(p6))
    # 取 100 条里上下文最长的一条做最紧预算核算
    biggest = max(qs, key=lambda q: estimate_tokens(q["context"] + q["question"]))
    qtok = estimate_tokens(biggest["context"] + biggest["question"])
    print("tightest real segment tokens (q+ctx):", qtok, biggest["qid"])
    for r in budget_table(400, qtok):
        print(r)
